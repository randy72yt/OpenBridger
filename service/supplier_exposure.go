package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"

	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

var errSupplierCostOverrun = errors.New("invoiced cost exceeds reserved amount")

func budgetNano(amount decimal.Decimal, roundUp bool) (int64, bool) {
	if !boundedQuoteNumber(amount) || !amount.IsPositive() {
		return 0, false
	}
	n := amount.Shift(9)
	if roundUp {
		n = n.Ceil()
	} else {
		n = n.Floor()
	}
	if !n.IsPositive() || n.GreaterThan(decimal.NewFromInt(math.MaxInt64)) {
		return 0, false
	}
	return n.IntPart(), true
}

func reserveCostAttempt(info *relaycommon.RelayInfo, channel int, c DrillCandidate, bound decimal.Decimal) (string, error) {
	if info.RequestId == "" {
		return "", errors.New("missing request ID")
	}
	limit, ok := budgetNano(c.Purchase.MaxOutstandingUSD, false)
	if !ok {
		return "", errors.New("invalid outstanding limit")
	}
	// Even a quoted-free operation occupies one unit until it has a receipt.
	hold, ok := budgetNano(decimal.Max(bound, decimal.New(1, -9)), true)
	if !ok {
		return "", errors.New("invalid supplier reservation")
	}
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d/%s", channel, info.RequestId))))
	r := model.SupplierReservation{ID: id, ChannelID: channel, ModelName: info.OriginModelName, UpstreamModel: c.UpstreamModel, KeyRef: c.KeyRef, RequestID: info.RequestId,
		HeldNanoUSD: hold, USDPerQuota: c.Purchase.USDPerSupplierQuota.String()}
	return id, model.ReserveSupplierSpend(r, limit)
}

// Before dispatch, or after an evidenced uncharged rejection.
func ReleaseUndispatchedCostRoute(ctx *gin.Context) {
	v, _ := ctx.Get("cost_route_decision")
	d, _ := v.(*CostRouteDecision)
	if d == nil || d.reservationID == "" {
		return
	}
	if err := model.ReleaseSupplierSpend(d.reservationID, "not_charged"); err != nil {
		logger.LogError(ctx, "failed to release supplier reservation: "+err.Error())
	}
}

// Only a unique bill matched to this OB request, credential, model and
// comparable usage releases its reservation. Late and ambiguous rows remain held.
func ReconcileSupplierReservations(ctx context.Context, channel int, key string) error {
	var after string
	var discrepancy error
	for {
		var holds []model.SupplierReservation
		err := model.DB.WithContext(ctx).Where("channel_id = ? AND key_ref = ? AND state = ? AND id > ?", channel, key, "pending", after).Order("id").Limit(100).Find(&holds).Error
		if err != nil {
			return err
		}
		for _, r := range holds {
			var logs []model.Log
			if err := model.LOG_DB.WithContext(ctx).Select("upstream_request_id").Where("channel_id = ? AND request_id = ? AND type = ?", channel, r.RequestID, model.LogTypeConsume).Limit(2).Find(&logs).Error; err != nil {
				return err
			}
			if len(logs) != 1 || logs[0].UpstreamRequestId == "" {
				continue
			}
			var bills []model.SupplierCharge
			if err := model.DB.WithContext(ctx).Where("channel_id = ? AND key_ref = ? AND request_id = ?", channel, key, logs[0].UpstreamRequestId).Limit(2).Find(&bills).Error; err != nil {
				return err
			}
			if len(bills) != 1 || bills[0].UpstreamModel != r.UpstreamModel {
				continue
			}
			match, err := ReconcileSupplierCharges(channel, key, bills[0].LineID)
			if err != nil {
				return err
			}
			if len(match) != 1 || match[0].Match != "request_id" || match[0].OBModel != r.ModelName || match[0].OBRequestID != r.RequestID {
				continue
			}
			q, err := decimal.NewFromString(bills[0].SupplierQuota)
			if err != nil || !boundedQuoteNumber(q) {
				return errors.New("invalid supplier quota")
			}
			rate, err := decimal.NewFromString(r.USDPerQuota)
			if err != nil || !boundedQuoteNumber(rate) || !rate.IsPositive() {
				return errors.New("invalid supplier conversion")
			}
			if q.Mul(rate).GreaterThan(decimal.New(r.HeldNanoUSD, -9)) {
				if err := model.FreezeSupplierSpend(r.ID); err != nil {
					return err
				}
				discrepancy = fmt.Errorf("channel %d model %s: %w", channel, r.ModelName, errSupplierCostOverrun)
				continue
			}
			if match[0].UsageCheck != "matched" {
				continue
			}
			if err := model.ReleaseSupplierSpend(r.ID, "reconciled"); err != nil {
				return err
			}
		}
		if len(holds) < 100 {
			return discrepancy
		}
		after = holds[len(holds)-1].ID
	}
}

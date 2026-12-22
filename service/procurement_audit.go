package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

func supplierKeyRef(key string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(key)))
	return hex.EncodeToString(sum[:])
}

// Preserve the unrounded upstream quantity independently from the float used by
// legacy calibration. A missing quota must never become a zero-cost invoice.
func (r *upstreamUsageLogRecord) UnmarshalJSON(data []byte) error {
	type record upstreamUsageLogRecord
	var row struct {
		record
		Quota      json.Number     `json:"quota"`
		Prompt     *float64        `json:"prompt_tokens"`
		Completion *float64        `json:"completion_tokens"`
		Cache      *float64        `json:"cache_read_tokens"`
		Other      json.RawMessage `json:"other"`
	}
	if err := common.Unmarshal(data, &row); err != nil {
		return err
	}
	*r = upstreamUsageLogRecord(row.record)
	terms, cache, invalid := supplierLogDetails(row.Other)
	r.Settlement, r.SettlementInvalid = terms, invalid
	if row.Cache == nil {
		row.Cache = cache
	}
	r.TokenFields.Prompt, r.TokenFields.Completion, r.TokenFields.Cache = row.Prompt, row.Completion, row.Cache
	if row.Prompt != nil {
		r.PromptTokens = *row.Prompt
	}
	if row.Completion != nil {
		r.CompletionTokens = *row.Completion
	}
	if row.Cache != nil {
		r.CacheReadTokens = *row.Cache
	}
	if row.Quota == "" {
		return nil
	}
	value, err := row.Quota.Float64()
	if err != nil || !validPriceNumber(value) || len(row.Quota.String()) > 100 {
		return errors.New("invalid provider quota")
	}
	r.Quota = value
	r.OriginalQuota = row.Quota.String()
	return nil
}

// Compatible providers send "other" either as an object or a JSON-encoded
// string. Keep only settlement fields; request metadata can contain user data.
func supplierLogDetails(raw json.RawMessage) (*model.SupplierSettlementTerms, *float64, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil, false
	}
	if raw[0] == '"' {
		var encoded string
		if err := common.Unmarshal(raw, &encoded); err != nil {
			return nil, nil, true
		}
		if encoded == "" {
			return nil, nil, false
		}
		raw = []byte(encoded)
	}
	var details struct {
		model.SupplierSettlementTerms
		Cache *float64 `json:"cache_tokens"`
	}
	if err := common.Unmarshal(raw, &details); err != nil {
		return nil, nil, true
	}
	if details.SupplierSettlementTerms == (model.SupplierSettlementTerms{}) {
		return nil, details.Cache, false
	}
	return &details.SupplierSettlementTerms, details.Cache, false
}

func storeSupplierUsage(channel int, records []upstreamUsageLogRecord) error {
	rows := make([]model.SupplierCharge, 0, len(records))
	var evidence []model.SupplierChargeSettlement
	for _, r := range records {
		if (r.Type != 0 && r.Type != model.LogTypeConsume) || r.ID <= 0 || r.OriginalQuota == "" || r.KeyRef == "" {
			continue
		}
		line := model.SupplierCharge{ChannelID: channel, KeyRef: r.KeyRef, LineID: r.ID, RequestID: r.RequestID, OccurredAt: r.CreatedAt, UpstreamModel: r.ModelName,
			SettlementGroup: r.Group, SupplierQuota: r.OriginalQuota, PromptTokens: r.TokenFields.Prompt, CompletionTokens: r.TokenFields.Completion, CacheReadTokens: r.TokenFields.Cache}
		data, err := common.Marshal(line)
		if err != nil {
			return err
		}
		digest := sha256.Sum256(data)
		line.ID = hex.EncodeToString(digest[:])
		rows = append(rows, line)
		if r.Settlement != nil {
			data, err := common.Marshal(r.Settlement)
			if err != nil {
				return err
			}
			digest := sha256.Sum256(data)
			evidence = append(evidence, model.SupplierChargeSettlement{
				ChargeID: line.ID, Digest: hex.EncodeToString(digest[:]), Terms: *r.Settlement,
			})
		}
	}
	return model.StoreSupplierCharges(rows, evidence)
}

func supplierLogKeyRef(other string) string {
	var v struct {
		Admin struct {
			KeyRef string `json:"supplier_key_ref"`
		} `json:"admin_info"`
	}
	if err := common.UnmarshalJsonStr(other, &v); err != nil {
		return ""
	}
	return v.Admin.KeyRef
}

// The order receipt is the gross payment for the whole subscription. It
// cannot establish the cash income from a single request or a net margin.
type RequestFundingEvidence struct {
	FullUseEstimate *SubscriptionFullUseEstimate `json:"full_utilization_estimate,omitempty"`
	OrderReceipt    *model.PaymentReceipt        `json:"order_receipt,omitempty"`
	Source          string                       `json:"source"`
	Status          string                       `json:"status"`
	SubscriptionID  int                          `json:"subscription_id,omitempty"`
	OrderID         int                          `json:"order_id,omitempty"`
	TradeNo         string                       `json:"trade_no,omitempty"`
	PaymentProvider string                       `json:"payment_provider,omitempty"`
}

// A gross receipt allocation at full use of the originally scheduled allowance.
// Refunds, fees, manual resets and unused quota are not settled by this estimate.
type SubscriptionFullUseEstimate struct {
	Amount             decimal.Decimal  `json:"gross_amount"`
	AfterFeeAmount     *decimal.Decimal `json:"after_fee_amount,omitempty"`
	Currency           string           `json:"currency"`
	ConsumedQuota      int64            `json:"subscription_consumed"`
	ScheduledTermQuota int64            `json:"scheduled_term_quota"`
}

func estimateSubscriptionFullUse(receipt *model.PaymentReceipt, consumed, scheduled *int64) *SubscriptionFullUseEstimate {
	if receipt == nil || consumed == nil || scheduled == nil {
		return nil
	}
	if *scheduled <= 0 || *consumed < 0 || *consumed > *scheduled {
		return nil
	}
	gross, err := decimal.NewFromString(receipt.Amount)
	if err != nil {
		return nil
	}
	// Quota is int64 and receipts may have eight decimal places.
	estimate := &SubscriptionFullUseEstimate{
		Amount:             gross.Mul(decimal.NewFromInt(*consumed)).DivRound(decimal.NewFromInt(*scheduled), 28),
		Currency:           receipt.Currency,
		ConsumedQuota:      *consumed,
		ScheduledTermQuota: *scheduled,
	}
	if net, known := receipt.AfterGatewayFee(); known {
		portion := net.Mul(decimal.NewFromInt(*consumed)).DivRound(decimal.NewFromInt(*scheduled), 28)
		estimate.AfterFeeAmount = &portion
	}
	return estimate
}

// Read the successful provider callback already saved with the order.
// Never substitute the catalog price, wallet quota or current plan currency.
func subscriptionOrderReceipt(order *model.SubscriptionOrder) *model.PaymentReceipt {
	if order.Status != common.TopUpStatusSuccess || order.PaymentProvider == model.PaymentProviderBalance || order.PaymentMethod == model.PaymentMethodBalance {
		return nil
	}
	if order.PaidReceipt != nil {
		receipt := model.NewPaymentReceipt(order.PaidReceipt.Amount, order.PaidReceipt.Currency)
		if receipt != nil {
			receipt.GatewayFeeBPS = order.PaidReceipt.GatewayFeeBPS
		}
		return receipt
	}
	if order.ProviderPayload == "" {
		return nil
	}
	switch order.PaymentProvider {
	case model.PaymentProviderEpay:
		var event struct {
			Money, ServiceTradeNo, TradeStatus string
			VerifyStatus                       bool
		}
		if common.UnmarshalJsonStr(order.ProviderPayload, &event) != nil || !event.VerifyStatus || event.TradeStatus != "TRADE_SUCCESS" || event.ServiceTradeNo != order.TradeNo {
			return nil
		}
		return model.NewPaymentReceipt(event.Money, "CNY")
	case model.PaymentProviderStripe:
		var event struct {
			Type     string `json:"event_type"`
			Amount   string `json:"amount_total"`
			Currency string `json:"currency"`
		}
		if common.UnmarshalJsonStr(order.ProviderPayload, &event) != nil || (event.Type != "checkout.session.completed" && event.Type != "checkout.session.async_payment_succeeded") {
			return nil
		}
		return model.PaymentReceiptFromMinorUnits(event.Amount, event.Currency)
	case model.PaymentProviderCreem:
		var event struct {
			Type   string `json:"eventType"`
			Object struct {
				RequestID string `json:"request_id"`
				Order     struct {
					Status, Currency string
					AmountPaid       int64 `json:"amount_paid"`
				} `json:"order"`
			} `json:"object"`
		}
		if common.UnmarshalJsonStr(order.ProviderPayload, &event) != nil || event.Type != "checkout.completed" || event.Object.RequestID != order.TradeNo || event.Object.Order.Status != "paid" {
			return nil
		}
		return model.PaymentReceiptFromMinorUnits(strconv.FormatInt(event.Object.Order.AmountPaid, 10), event.Object.Order.Currency)
	default:
		return nil
	}
}

func subscriptionOrderForInstance(subscriptionID, userID int) (*model.SubscriptionOrder, error) {
	if subscriptionID <= 0 || userID <= 0 {
		return nil, nil
	}
	var order model.SubscriptionOrder
	err := model.DB.Select("id", "plan_id", "trade_no", "payment_provider", "payment_method", "status", "provider_payload", "paid_receipt", "scheduled_term_quota").
		Where("user_subscription_id = ? AND user_id = ? AND status = ?", subscriptionID, userID, common.TopUpStatusSuccess).Take(&order).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &order, nil
}

func requestFundingEvidence(log *model.Log) (*RequestFundingEvidence, error) {
	var fields struct {
		Source         string `json:"billing_source"`
		SubscriptionID int    `json:"subscription_id"`
		ConsumedQuota  *int64 `json:"subscription_consumed"`
	}
	result := &RequestFundingEvidence{Status: "funding_unrecorded"}
	if err := common.UnmarshalJsonStr(log.Other, &fields); err != nil {
		return result, nil
	}
	result.Source = fields.Source
	switch fields.Source {
	case "wallet":
		result.Status = "wallet_cash_unallocated"
	case "subscription":
		result.Status = "subscription_order_unconfirmed"
		if fields.SubscriptionID <= 0 || log.UserId <= 0 {
			return result, nil
		}
		result.SubscriptionID = fields.SubscriptionID
		order, err := subscriptionOrderForInstance(fields.SubscriptionID, log.UserId)
		if err != nil {
			return nil, err
		}
		if order == nil {
			return result, nil
		}
		result.OrderID, result.TradeNo, result.PaymentProvider = order.Id, order.TradeNo, order.PaymentProvider
		if order.PaymentProvider == model.PaymentProviderBalance || order.PaymentMethod == model.PaymentMethodBalance {
			result.Status = "subscription_paid_from_wallet"
		} else {
			result.Status = "subscription_order_linked"
			result.OrderReceipt = subscriptionOrderReceipt(order)
			result.FullUseEstimate = estimateSubscriptionFullUse(result.OrderReceipt, fields.ConsumedQuota, order.ScheduledTermQuota)
		}
	}
	return result, nil
}

type supplierResponseUsage struct {
	Present             bool `json:"usage_present"`
	Prompt              *int `json:"prompt_tokens,omitempty"`
	Completion          *int `json:"completion_tokens,omitempty"`
	PromptEstimated     bool `json:"prompt_estimated,omitempty"`
	CompletionEstimated bool `json:"completion_estimated,omitempty"`
}
type SupplierReconciliation struct {
	ResponseUsage      *supplierResponseUsage           `json:"response_usage,omitempty"`
	OBFunding          *RequestFundingEvidence          `json:"ob_funding,omitempty"`
	Settlements        []model.SupplierChargeSettlement `json:"settlement_observations,omitempty"`
	Line               model.SupplierCharge             `json:"line"`
	Match              string                           `json:"match"`
	OBRequestID        string                           `json:"ob_request_id,omitempty"`
	OBQuota            *int                             `json:"ob_quota,omitempty"`
	OBChannelTestQuote *int                             `json:"ob_channel_test_quote,omitempty"`
	OBModel            string                           `json:"ob_model,omitempty"`
	OBPromptTokens     *int                             `json:"ob_prompt_tokens,omitempty"`
	OBCompletionTokens *int                             `json:"ob_completion_tokens,omitempty"`
	OBCacheReadTokens  *float64                         `json:"ob_cache_read_tokens,omitempty"`
	UsageCheck         string                           `json:"usage_check,omitempty"`
	OBLogType          int                              `json:"ob_log_type,omitempty"`
}

// Compare the values each party recorded. Different counts call for review
// even if each ledger reproduces its own charge. Missing cache evidence never
// confirms a cache match. A token discrepancy is not an instruction to rebill.
func supplierUsageCheck(prompt, completion, cache *float64, log model.Log) string {
	if log.Type != model.LogTypeConsume {
		return "no_consumption"
	}
	if prompt != nil && *prompt != float64(log.PromptTokens) || completion != nil && *completion != float64(log.CompletionTokens) {
		return "mismatch"
	}
	logCache := supplierLogCacheRead(log)
	if cache != nil && logCache != nil && *cache != *logCache {
		return "mismatch"
	}
	if prompt == nil || completion == nil || cache == nil || logCache == nil {
		return "incomplete"
	}
	return "matched"
}

func supplierLogCacheRead(log model.Log) *float64 {
	var other struct {
		Cache *float64 `json:"cache_tokens"`
	}
	if err := common.UnmarshalJsonStr(log.Other, &other); err != nil {
		return nil
	}
	return other.Cache
}

// Reconcile by the provider's request ID on the actual channel. Multiple local
// attempts or supplier revisions require review; time/token matches stay unproven.
func ReconcileSupplierCharges(channel int, key string, lineID int64) ([]SupplierReconciliation, error) {
	if channel <= 0 || len(key) != 64 || lineID <= 0 {
		return nil, errors.New("channel, key reference and supplier line id are required")
	}
	var rows []model.SupplierCharge
	if err := model.DB.Where("channel_id = ? AND key_ref = ? AND line_id = ?", channel, key, lineID).Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	result := make([]SupplierReconciliation, 0, len(rows))
	for _, line := range rows {
		r := SupplierReconciliation{Line: line, Match: "unmatched"}
		if err := model.DB.Where("charge_id = ?", line.ID).Order("digest").Find(&r.Settlements).Error; err != nil {
			return nil, err
		}
		if len(rows) > 1 {
			r.Match = "supplier_revision_requires_review"
		} else if len(r.Settlements) > 1 {
			r.Match = "settlement_revision_requires_review"
		} else if line.RequestID == "" {
			r.Match = "no_supplier_request_id"
		} else {
			var otherLines int64
			if err := model.DB.Model(&model.SupplierCharge{}).Where("channel_id = ? AND key_ref = ? AND request_id = ? AND line_id <> ?", channel, key, line.RequestID, lineID).Count(&otherLines).Error; err != nil {
				return nil, err
			}
			if otherLines > 0 {
				r.Match = "multiple_invoice_lines_require_review"
				result = append(result, r)
				continue
			}
			logs, err := model.SupplierChargeLogs(channel, line.RequestID)
			if err != nil {
				return nil, err
			}
			switch len(logs) {
			case 1:
				var trace struct {
					Admin struct {
						Wire *supplierResponseUsage `json:"chat_response_usage"`
					} `json:"admin_info"`
				}
				if err := common.UnmarshalJsonStr(logs[0].Other, &trace); err == nil {
					r.ResponseUsage = trace.Admin.Wire
				}
				if logs[0].Type == model.LogTypeConsume {
					r.OBPromptTokens = &logs[0].PromptTokens
					r.OBCompletionTokens = &logs[0].CompletionTokens
					r.OBCacheReadTokens = supplierLogCacheRead(logs[0])
				}
				r.OBRequestID = logs[0].RequestId
				r.UsageCheck = supplierUsageCheck(line.PromptTokens, line.CompletionTokens, line.CacheReadTokens, logs[0])
				if supplierLogKeyRef(logs[0].Other) != line.KeyRef {
					r.Match = "key_unconfirmed"
					break
				}
				r.Match = "request_id"
				r.OBModel = logs[0].ModelName
				r.OBLogType = logs[0].Type
				if logs[0].Type == model.LogTypeConsume {
					log := &logs[0]
					r.OBQuota = &log.Quota
					if log.TokenId == 0 && log.TokenName == model.ChannelTestLogLabel && log.Content == model.ChannelTestLogLabel {
						r.OBChannelTestQuote = &log.Quota
						r.OBQuota = new(int) // channel tests do not settle user quota
						r.OBFunding = &RequestFundingEvidence{Source: "channel_test", Status: "no_user_charge"}
					} else if r.OBFunding, err = requestFundingEvidence(log); err != nil {
						return nil, err
					}
				}
			case 2:
				r.Match = "ambiguous"
			}
		}
		result = append(result, r)
	}
	return result, nil
}

type CatalogObservation struct {
	ResolvedGroupPricing map[string]supplierResolvedGroup `json:"resolved_group_pricing,omitempty"`
	MediaPricing         map[string]supplierMediaTerms    `json:"media_pricing,omitempty"`
	Currency             string                           `json:"catalog_currency,omitempty"`
	Digest               string                           `json:"digest"`
	VerifiedGroups       []SupplierGroupTerm              `json:"verified_groups,omitempty"`
	ScopeExpiresAt       int64                            `json:"scope_expires_at,omitempty"`
	ID                   int64                            `json:"id"`
	KeyRef               string                           `json:"key_ref"`
	CollectedAt          int64                            `json:"collected_at"`
	ExpiresAt            int64                            `json:"expires_at"`
	Status               string                           `json:"status"`
	Prices               []upstreamPriceItem              `json:"prices"`
	GroupRatio           map[string]float64               `json:"group_ratio"`
	ModelGroupRatio      map[string]float64               `json:"model_group_ratio"`
	AutoGroups           []string                         `json:"catalog_auto_groups"`
}

// When either price depends on cache reads, qualify an uncached forecast
// only with explicit, matching zeroes on the supplier and OB consumption rows.
func (v CatalogObservation) supportsZeroCacheProjection(line SupplierReconciliation, retailUsesCache bool) bool {
	if line.UsageCheck == "matched" && line.Line.CacheReadTokens != nil && *line.Line.CacheReadTokens == 0 {
		return true
	}
	if retailUsesCache || len(v.Prices) != 1 {
		return false
	}
	price := v.Prices[0]
	switch price.BillingMode {
	case "tiered_expr":
		return !billingexpr.UsedVars(sanitizeUpstreamTokenExpr(price.BillingExpr))["cr"]
	case "", "ratio":
		return price.CacheRatio != nil && *price.CacheRatio == 1
	default:
		return false
	}
}

func (v CatalogObservation) termsDigest() (string, error) {
	terms, err := common.Marshal([]any{v.Prices, v.Currency, v.GroupRatio, v.ModelGroupRatio, v.ResolvedGroupPricing, v.MediaPricing, v.AutoGroups})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(terms)
	return hex.EncodeToString(sum[:]), nil
}

func (v CatalogObservation) versionlessTermsDigest() (string, error) {
	prices := make([]upstreamPriceItem, len(v.Prices))
	copy(prices, v.Prices)
	for i := range prices {
		prices[i].PricingVersion = ""
	}
	terms, err := common.Marshal([]any{prices, v.Currency, v.GroupRatio, v.ModelGroupRatio, v.ResolvedGroupPricing, v.MediaPricing, v.AutoGroups})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(terms)
	return hex.EncodeToString(sum[:]), nil
}

func ReadSupplierCatalog(channel int, key, upstreamModel string) (CatalogObservation, error) {
	return readSupplierCatalog(model.DB, channel, key, upstreamModel)
}
func readSupplierCatalog(db *gorm.DB, channel int, key, upstreamModel string) (CatalogObservation, error) {
	var out CatalogObservation
	if channel <= 0 || len(key) != 64 || upstreamModel == "" {
		return out, fmt.Errorf("channel, key reference and upstream model are required")
	}
	row, err := model.LatestSupplierCatalog(db, channel, key)
	if err != nil {
		return out, err
	}
	var catalog upstreamPricingResponse
	if err := common.UnmarshalJsonStr(row.Payload, &catalog); err != nil {
		return out, err
	}
	out = CatalogObservation{ResolvedGroupPricing: catalog.resolvedGroups(upstreamModel), MediaPricing: catalog.MediaPricing[upstreamModel], Currency: catalog.Currency, ID: row.ID, KeyRef: key, CollectedAt: row.ObservedAt, ExpiresAt: supplierCatalogExpiry(row), Status: "settlement_groups_unverified", GroupRatio: catalog.GroupRatio, AutoGroups: catalog.AutoGroups, ModelGroupRatio: catalog.ModelGroupRatio[upstreamModel]}
	for _, item := range catalog.Data {
		if item.ModelName == upstreamModel {
			out.Prices = append(out.Prices, item)
		}
	}
	// Bind permission evidence to pricing terms, including group multipliers
	// and the candidate order. Re-observing identical terms retains evidence.
	if len(out.Prices) == 1 {
		legacyDigest, err := out.termsDigest()
		if err != nil {
			return out, err
		}
		sort.Strings(out.Prices[0].EnableGroups)
		versionedDigest, err := out.termsDigest()
		if err != nil {
			return out, err
		}
		out.Digest, err = out.versionlessTermsDigest()
		if err != nil {
			return out, err
		}
		var scope model.SupplierScope
		err = db.Where("channel_id = ? AND key_ref = ? AND upstream_model = ?", channel, key, upstreamModel).Order("id DESC").First(&scope).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return out, err
		}
		if err == nil && (scope.CatalogDigest == out.Digest || scope.CatalogDigest == versionedDigest || scope.CatalogDigest == legacyDigest) && scope.ExpiresAt > common.GetTimestamp() {
			if err := common.UnmarshalJsonStr(scope.GroupsJSON, &out.VerifiedGroups); err != nil {
				return out, err
			}
			out.ScopeExpiresAt = scope.ExpiresAt
			if len(out.VerifiedGroups) > 0 {
				out.Status = "verified"
			}
		}
	}
	if len(out.Prices) == 0 {
		out.Status = "model_missing"
	}
	if out.ExpiresAt <= common.GetTimestamp() {
		out.Status = "expired"
		out.VerifiedGroups = nil
	}
	return out, nil
}

type SupplierGroupTerm struct {
	Group string `json:"group"`
	// Select exactly one evidenced rate basis from this specific supplier catalog.
	Basis string `json:"basis"`
}

func (t SupplierGroupTerm) multiplier(view CatalogObservation) (float64, bool) {
	var ratio float64
	switch t.Basis {
	case "included":
		return 1, true
	case "resolved_base_group_ratio":
		term := view.ResolvedGroupPricing[t.Group]
		if term.Resolved == nil {
			return 0, false
		}
		ratio = *term.Resolved
	case "group_ratio":
		ratio = view.GroupRatio[t.Group]
		if term := view.ResolvedGroupPricing[t.Group]; term.Resolved != nil && *term.Resolved != ratio {
			return 0, false
		}
	case "model_group_ratio":
		ratio = view.ModelGroupRatio[t.Group]
	default:
		return 0, false
	}
	return ratio, validPriceNumber(ratio) && ratio > 0
}

type SupplierScopeReview struct {
	ChannelID     int                 `json:"channel_id"`
	KeyRef        string              `json:"key_ref"`
	UpstreamModel string              `json:"upstream_model"`
	CatalogDigest string              `json:"catalog_digest"`
	Evidence      string              `json:"evidence"`
	ExpiresAt     int64               `json:"expires_at"`
	Groups        []SupplierGroupTerm `json:"groups"`
}

// An empty group list explicitly withdraws prior verification.
func ReviewSupplierScope(input SupplierScopeReview, operator int) error {
	if operator < 1 || strings.TrimSpace(input.Evidence) == "" || input.ExpiresAt <= common.GetTimestamp() {
		return errors.New("scope requires evidence, a reviewer and a future expiry")
	}
	view, err := ReadSupplierCatalog(input.ChannelID, input.KeyRef, input.UpstreamModel)
	if err != nil {
		return err
	}
	if len(view.Prices) != 1 || view.Status == "expired" || view.Digest == "" || input.CatalogDigest != view.Digest {
		return errors.New("catalog missing, ambiguous, changed or expired")
	}
	allowed := make(map[string]bool)
	for _, g := range view.Prices[0].EnableGroups {
		allowed[g] = true
	}
	for _, term := range input.Groups {
		if !allowed[term.Group] {
			return errors.New("unknown or duplicate settlement group")
		}
		if _, ok := term.multiplier(view); !ok {
			return errors.New("settlement group lacks an evidenced multiplier")
		}
		delete(allowed, term.Group)
	}
	groups, err := common.Marshal(input.Groups)
	if err != nil {
		return err
	}
	row := model.SupplierScope{ChannelID: input.ChannelID, KeyRef: input.KeyRef, UpstreamModel: input.UpstreamModel, CatalogDigest: view.Digest, ExpiresAt: input.ExpiresAt, Evidence: input.Evidence, GroupsJSON: string(groups), OperatorID: operator}
	if err := model.DB.Create(&row).Error; err != nil {
		return err
	}
	supplierTermsCache.Lock()
	delete(supplierTermsCache.terms, supplierCacheKey{input.ChannelID, input.KeyRef, input.UpstreamModel})
	supplierTermsCache.Unlock()
	return nil
}

func (view CatalogObservation) highestVerifiedMultiplier() (float64, string, bool) {
	var max float64
	group := ""
	if view.Status != "verified" || len(view.VerifiedGroups) == 0 {
		return 0, "", false
	}
	for _, term := range view.VerifiedGroups {
		r, ok := term.multiplier(view)
		if !ok {
			return 0, "", false
		}
		if r > max || r == max && term.Group < group {
			max = r
			group = term.Group
		}
	}
	return max, group, true
}

type ModelSalesGroup struct {
	Group         string             `json:"group"`
	ChannelIDs    []int              `json:"channel_ids"`
	Multiplier    *float64           `json:"multiplier"`
	UserOverrides map[string]float64 `json:"user_group_overrides,omitempty"`
}

func ModelSalesInventory(name string) ([]ModelSalesGroup, error) {
	var abilities []model.Ability
	err := model.DB.Model(&model.Ability{}).Joins("JOIN channels ON channels.id = abilities.channel_id").
		Where("abilities.enabled = ? AND channels.status = ? AND abilities.model = ?", true, common.ChannelStatusEnabled, name).Order("abilities.channel_id").Find(&abilities).Error
	if err != nil {
		return nil, err
	}
	ids := map[string][]int{}
	for _, a := range abilities {
		ids[a.Group] = append(ids[a.Group], a.ChannelId)
	}
	ratios := ratio_setting.GetGroupRatioCopy()
	overrides := ratio_setting.GetGroupRatioSetting().GroupGroupRatio.ReadAll()
	result := make([]ModelSalesGroup, 0, len(ids))
	for group, channels := range ids {
		row := ModelSalesGroup{Group: group, ChannelIDs: channels, UserOverrides: map[string]float64{}}
		if r, ok := ratios[group]; ok {
			row.Multiplier = &r
		}
		for user, groups := range overrides {
			if r, ok := groups[group]; ok {
				row.UserOverrides[user] = r
			}
		}
		result = append(result, row)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Group < result[j].Group })
	return result, nil
}

// PlanModelAccess evaluates group-level eligibility. Token-level restrictions
// and quota availability remain specific to each request.
func PlanModelAccess(upgradeGroup string, routes []ModelSalesGroup) (string, []string) {
	if len(routes) == 0 {
		return "unavailable", nil
	}
	userGroup := strings.TrimSpace(upgradeGroup)
	if userGroup == "" {
		return "depends_on_user_group", nil
	}
	var groups []string
	for _, route := range routes {
		if route.Group == userGroup || IsUserSelectableGroup(userGroup, route.Group) {
			groups = append(groups, route.Group)
		}
	}
	if len(groups) == 0 {
		return "unavailable", nil
	}
	return "eligible", groups
}

type SupplierEstimate struct {
	Status    string           `json:"status"`
	CatalogID int64            `json:"catalog_id,omitempty"`
	Digest    string           `json:"catalog_digest,omitempty"`
	CostGroup string           `json:"cost_group,omitempty"`
	Tier      string           `json:"tier,omitempty"`
	USD       *decimal.Decimal `json:"estimated_usd,omitempty"`
}

// Estimate one text request. This adapter's group terms share the catalog
// model's complete price expression. Explicit per-group rate cards with
// different price shapes go through PreviewChannelPricing.
func EstimateSupplierText(view CatalogObservation, usage *dto.Usage, claude bool, request *billingexpr.RequestInput) SupplierEstimate {
	out := SupplierEstimate{Status: view.Status, CatalogID: view.ID, Digest: view.Digest}
	factor, group, ok := view.highestVerifiedMultiplier()
	if !ok || len(view.Prices) != 1 {
		return out
	}
	item := view.Prices[0]
	for _, group := range view.VerifiedGroups {
		if media := view.MediaPricing[group.Group]; media.Image || media.Video {
			out.Status = "media_specification_unverified"
			return out
		}
	}
	for _, currency := range []string{view.Currency, item.Currency} {
		if currency != "" && !strings.EqualFold(strings.TrimSpace(currency), "USD") {
			out.Status = "currency_requires_conversion"
			return out
		}
	}
	if item.QuotaType == 1 && item.ModelPrice > 0 && validPriceNumber(item.ModelPrice) && item.BillingMode != "tiered_expr" {
		cost := decimal.NewFromFloat(item.ModelPrice).Mul(decimal.NewFromFloat(factor))
		out.Status = "estimated"
		out.USD = &cost
		out.CostGroup = group
		return out
	}
	if usage == nil || usage.PromptTokens < 0 || usage.CompletionTokens < 0 || usage.PromptTokensDetails.CachedTokens < 0 || (!claude && usage.PromptTokensDetails.CachedTokens > usage.PromptTokens) || (usage.PromptTokens == 0 && usage.CompletionTokens == 0 && (!claude || usage.PromptTokensDetails.CachedTokens == 0 && usage.PromptTokensDetails.CacheCreationTokensTotal() == 0)) {
		out.Status = "usage_unavailable"
		return out
	}
	if item.QuotaType != 0 {
		out.Status = "unsupported_billing_mode"
		return out
	}
	out.Status = "pricing_incomplete"
	var base float64
	switch item.BillingMode {
	case "tiered_expr":
		expr := sanitizeUpstreamTokenExpr(item.BillingExpr)
		if expr == "" {
			return out
		}
		// Request-specific rules need a captured request snapshot.
		if request == nil && (strings.Contains(expr, "param") || strings.Contains(expr, "header") || strings.Contains(expr, "u(")) {
			return out
		}
		var input billingexpr.RequestInput
		if request != nil {
			input = *request
		}
		params := BuildTieredTokenParams(usage, claude, billingexpr.UsedVars(expr))
		v, trace, err := billingexpr.RunExprWithRequest(expr, params, input)
		if err != nil || !validPriceNumber(v) {
			return out
		}
		base = v
		out.Tier = trace.MatchedTier
	case "", "ratio":
		params := BuildTieredTokenParams(usage, claude, map[string]bool{"cr": true, "cc": true, "cc1h": true, "ai": true, "ao": true, "img": true, "img_o": true})
		if !validPriceNumber(item.ModelRatio) || item.ModelRatio <= 0 || item.CompletionRatio <= 0 || params.AI+params.AO+params.Img+params.ImgO > 0 {
			return out
		}
		units := params.P + params.C*item.CompletionRatio
		for _, r := range []struct {
			qty   float64
			ratio *float64
		}{{params.CR, item.CacheRatio}, {params.CC, item.CacheCreationRatio}, {params.CC1h, item.CacheCreation1hRatio}} {
			if r.qty == 0 {
				continue
			}
			if r.qty < 0 || r.ratio == nil || !validPriceNumber(*r.ratio) {
				return out
			}
			units += r.qty * *r.ratio
		}
		base = units * item.ModelRatio * 2
	default:
		return out
	}
	if !validPriceNumber(base) {
		return out
	}
	cost := decimal.NewFromFloat(base).Mul(decimal.NewFromFloat(factor)).Shift(-6)
	out.USD = &cost
	out.CostGroup = group
	out.Status = "estimated"
	return out
}

type supplierCacheKey struct {
	channel    int
	key, model string
}
type cachedSupplierTerms struct {
	view  CatalogObservation
	until int64
}

var supplierTermsCache = struct {
	sync.Mutex
	terms map[supplierCacheKey]cachedSupplierTerms
}{terms: map[supplierCacheKey]cachedSupplierTerms{}}

// Capture the procurement quote selected for this attempt independently of the
// OB price. Cache only estimations. Certification and release checks read the DB.
func CaptureSupplierTerms(c *gin.Context, channel *model.Channel, publicName, key string) {
	if !strings.EqualFold(os.Getenv("PRICING_CONTROL_ENABLED"), "true") {
		return
	}
	name, _, err := model.ResolveChannelModel(publicName, channel.GetModelMapping())
	if err != nil {
		c.Set("supplier_catalog_terms", CatalogObservation{Status: "model_mapping_unverified"})
		return
	}
	ck := supplierCacheKey{channel.Id, supplierKeyRef(key), name}
	now := time.Now().Unix()
	supplierTermsCache.Lock()
	cached, ok := supplierTermsCache.terms[ck]
	supplierTermsCache.Unlock()
	if ok && now < cached.until {
		c.Set("supplier_catalog_terms", cached.view)
		return
	}
	view, err := ReadSupplierCatalog(ck.channel, ck.key, ck.model)
	if err != nil {
		view = CatalogObservation{Status: "quote_unavailable"}
	}
	until := now + 30
	if view.Status == "verified" {
		until = min(until, view.ExpiresAt, view.ScopeExpiresAt)
	}
	supplierTermsCache.Lock()
	if len(supplierTermsCache.terms) >= 1024 {
		clear(supplierTermsCache.terms)
	}
	supplierTermsCache.terms[ck] = cachedSupplierTerms{view, until}
	supplierTermsCache.Unlock()
	c.Set("supplier_catalog_terms", view)
}

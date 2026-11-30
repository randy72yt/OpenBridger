package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

type supplierLedgerHandler struct{}

func (supplierLedgerHandler) Type() string { return model.SystemTaskTypeSupplierLedger }
func (supplierLedgerHandler) Enabled() bool {
	return strings.EqualFold(os.Getenv("PRICING_CONTROL_ENABLED"), "true")
}
func (supplierLedgerHandler) Interval() time.Duration { return 6 * time.Hour }
func (supplierLedgerHandler) NewPayload() any         { return map[string]bool{"scheduled": true} }
func (supplierLedgerHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	// Only channels explicitly participating in price collection are polled.
	var ids []int
	err := model.DB.WithContext(ctx).Model(&model.SupplierCatalog{}).Distinct("channel_id").Pluck("channel_id", &ids).Error
	var failures []error
	completed := 0
	unmatched := int64(0)
	if err != nil {
		failures = append(failures, err)
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			failures = append(failures, ctx.Err())
			break
		}
		channel, err := model.GetChannelById(id, true)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if channel.Status != common.ChannelStatusEnabled {
			continue
		}
		// Only collect credentials actually used for the configured channel.
		for _, key := range enabledSupplierKeys(channel) {
			copy := *channel
			copy.ChannelInfo.IsMultiKey = false
			copy.Key = key
			ran, err := collectSupplierLedger(ctx, &copy, common.GetTimestamp())
			if err != nil {
				failures = append(failures, fmt.Errorf("channel %d: %w", id, err))
			} else if ran {
				completed++
				// Allow both log writers two hours to settle before raising a mismatch.
				// The overlap covers the daily run and a delayed preceding pass.
				now := common.GetTimestamp()
				n, matchErr := unmatchedSupplierLines(ctx, id, supplierKeyRef(key), now-48*3600, now-2*3600)
				if matchErr != nil {
					failures = append(failures, fmt.Errorf("channel %d reconciliation: %w", id, matchErr))
				} else {
					unmatched += n
				}
			}
		}
	}
	state := model.SystemTaskStatusSucceeded
	message := ""
	if err := errors.Join(failures...); err != nil {
		state = model.SystemTaskStatusFailed
		message = err.Error()
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, state, map[string]any{"completed_scopes": completed, "unmatched_invoice_lines": unmatched}, message); err != nil {
		logSystemTaskLockError(ctx, task, err)
		return
	}
	if (state == model.SystemTaskStatusFailed || unmatched > 0) && ctx.Err() == nil {
		NotifyRootUser("supplier_ledger", "上游账单采集需要复核", fmt.Sprintf("请查看后台账单任务。等待入账后仍未能唯一匹配的上游账单行有 %d 条。", unmatched))
	}
}
func init() { RegisterSystemTaskHandler(supplierLedgerHandler{}) }

func enabledSupplierKeys(ch *model.Channel) []string {
	if !ch.ChannelInfo.IsMultiKey {
		return []string{ch.Key}
	}
	var keys []string
	for i, key := range ch.GetKeys() {
		if status, ok := ch.ChannelInfo.MultiKeyStatusList[i]; ok && status != common.ChannelStatusEnabled {
			continue
		}
		if strings.TrimSpace(key) != "" {
			keys = append(keys, key)
		}
	}
	return keys
}

func collectSupplierLedger(ctx context.Context, ch *model.Channel, now int64) (bool, error) {
	key := supplierKeyRef(ch.Key)
	var cursor model.SupplierLedgerCursor
	err := model.DB.WithContext(ctx).Where("channel_id = ? AND key_ref = ?", ch.Id, key).First(&cursor).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, err
	}
	const day = int64(24 * time.Hour / time.Second)
	if cursor.Through > 0 && now-cursor.Through < day {
		if now-cursor.Through < 6*3600 {
			return false, nil
		}
		var count int64
		// Cutovers and normal traffic both produce consume/error log rows.
		if err := model.LOG_DB.WithContext(ctx).Model(&model.Log{}).Where("channel_id = ? AND created_at > ? AND type IN ?", ch.Id, cursor.Through, []int{model.LogTypeConsume, model.LogTypeError}).Limit(1).Count(&count).Error; err != nil {
			return false, err
		}
		if count == 0 {
			// A new upstream quote can need review even before another model call.
			var quotes []model.SupplierCatalog
			if err := model.DB.WithContext(ctx).Select("id", "payload").Where("channel_id = ? AND key_ref = ?", ch.Id, key).Order("observed_at DESC, id DESC").Limit(2).Find(&quotes).Error; err != nil {
				return false, err
			}
			if len(quotes) == 2 && quotes[0].Payload != quotes[1].Payload {
				count = 1
			}
		}
		if count == 0 {
			return false, nil
		}
	}
	since := cursor.Through - day // overlap catches late postings and is idempotent
	if cursor.Through == 0 {
		since = now - 7*day
	}
	client, err := newUpstreamUsageLogClient(ctx, ch)
	if err != nil {
		return false, err
	}
	if err := importSupplierWindow(ctx, client, ch.Id, since, now); err != nil {
		return false, err
	}
	return true, model.AdvanceSupplierLedgerCursor(ctx, ch.Id, key, now)
}

func importSupplierWindow(ctx context.Context, client *upstreamUsageLogClient, channel int, since, until int64) error {
	// Never advance the checkpoint for a truncated, ambiguous, or failed window.
	seen := map[int64]bool{}
	for page := 1; client.requests < pricingCalibrationWindowRequestBudget; page++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		rows, err := client.fetchPage(page, since, until, "")
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		data := make([]upstreamUsageLogRecord, 0, len(rows))
		fresh := 0
		for _, row := range rows {
			if row.ID <= 0 || row.CreatedAt <= 0 || row.OriginalQuota == "" {
				return errors.New("provider line lacks an id, time or precise amount")
			}
			if !seen[row.ID] {
				fresh++
				seen[row.ID] = true
			}
			if row.CreatedAt >= since && row.CreatedAt <= until {
				data = append(data, row)
			}
		}
		if fresh == 0 {
			return errors.New("provider repeated a page; reconciliation window is incomplete")
		}
		if err := storeSupplierUsage(channel, data); err != nil {
			return err
		}
	}
	return errors.New("upstream page budget exhausted; reconciliation window is incomplete")
}

// Compare a page of distinct invoice lines with the independent consumption-log database.
// Scanning by line ID avoids offset drift and bounds the number of database round trips.
func unmatchedSupplierLines(ctx context.Context, channel int, key string, since, until int64) (int64, error) {
	const pageSize = 200
	var unresolved, last int64
	for {
		var page []struct {
			LineID    int64
			RequestID string
			Revisions int64
		}
		err := model.DB.WithContext(ctx).Model(&model.SupplierCharge{}).
			Joins("LEFT JOIN supplier_charge_settlements ON supplier_charge_settlements.charge_id = supplier_charges.id").
			Select("line_id, MIN(request_id) AS request_id, COUNT(*) AS revisions").
			Where("channel_id = ? AND key_ref = ? AND occurred_at >= ? AND occurred_at <= ? AND line_id > ?", channel, key, since, until, last).
			Group("line_id").Order("line_id").Limit(pageSize).Scan(&page).Error
		if err != nil {
			return 0, err
		}
		if len(page) == 0 {
			return unresolved, nil
		}
		ids := make([]string, 0, len(page))
		for _, line := range page {
			if line.Revisions == 1 && line.RequestID != "" {
				ids = append(ids, line.RequestID)
			}
		}
		var logs []model.Log
		if len(ids) > 0 {
			err = model.LOG_DB.WithContext(ctx).Select("upstream_request_id", "other").Where("channel_id = ? AND upstream_request_id IN ? AND type IN ?", channel, ids, []int{model.LogTypeConsume, model.LogTypeError}).Find(&logs).Error
			if err != nil {
				return 0, err
			}
		}
		counts := map[string]int{}
		verified := map[string]bool{}
		for _, log := range logs {
			counts[log.UpstreamRequestId]++
			verified[log.UpstreamRequestId] = supplierLogKeyRef(log.Other) == key
		}
		for _, line := range page {
			if line.Revisions != 1 || line.RequestID == "" || counts[line.RequestID] != 1 || !verified[line.RequestID] {
				unresolved++
			}
		}
		if len(page) < pageSize {
			return unresolved, nil
		}
		last = page[len(page)-1].LineID
	}
}

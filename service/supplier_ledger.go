package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"sort"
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
	// Include configured statement sources even before their first pricing snapshot.
	var ids []int
	err := model.DB.WithContext(ctx).Model(&model.SupplierCatalog{}).Distinct("channel_id").Pluck("channel_id", &ids).Error
	var failures []error
	completed := 0
	var unmatched, unbilled int64
	reasons := make(map[string]int64)
	if err != nil {
		failures = append(failures, err)
	}
	var configured []model.Channel
	if err := model.DB.WithContext(ctx).Select("id", "setting").Where("status IN ? AND setting LIKE ?", []int{common.ChannelStatusEnabled, common.ChannelStatusManuallyDisabled}, "%supplier_ledger_source%").Find(&configured).Error; err != nil {
		failures = append(failures, err)
	}
	for _, ch := range configured {
		source := ch.GetSetting().SupplierLedgerSource
		if (source == "krill_web" || source == "token_api" || source == "dddai_web") && !slices.Contains(ids, ch.Id) {
			ids = append(ids, ch.Id)
		}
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
		if !shouldCollectSupplierLedger(channel) {
			continue
		}
		if channel.GetSetting().SupplierLedgerSource == "krill_web" {
			if err := collectBrowserStatement(ctx, id); err != nil {
				failures = append(failures, err)
			} else {
				completed++
			}
			continue
		}
		// Only collect credentials actually used for the configured channel.
		for _, key := range enabledSupplierKeys(channel) {
			copy := *channel
			copy.ChannelInfo.IsMultiKey = false
			copy.Key = key
			pass, err := collectSupplierLedger(ctx, &copy, common.GetTimestamp())
			if err != nil {
				failures = append(failures, fmt.Errorf("channel %d: %w", id, err))
			}
			if pass.Completed {
				completed++
				unmatched += pass.Unmatched
				for reason, n := range pass.Reasons {
					reasons[reason] += n
				}
				unbilled += pass.Unbilled
			}
		}
	}
	var overdue int64
	if err := model.DB.WithContext(ctx).Model(&model.SupplierReservation{}).Where("state = ? AND created_at < ?", "pending", common.GetTimestamp()-24*3600).Count(&overdue).Error; err != nil {
		failures = append(failures, err)
	}
	state := model.SystemTaskStatusSucceeded
	message := ""
	if err := errors.Join(failures...); err != nil {
		state = model.SystemTaskStatusFailed
		message = err.Error()
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, state, map[string]any{"completed_scopes": completed, "overdue_reservations": overdue, "unmatched_invoice_lines": unmatched, "invoice_review_reasons": reasons, "ob_requests_without_invoice": unbilled}, message); err != nil {
		logSystemTaskLockError(ctx, task, err)
		return
	}
	if (state == model.SystemTaskStatusFailed || unmatched > 0 || unbilled > 0 || overdue > 0) && ctx.Err() == nil {
		NotifyRootUser("supplier_ledger", "上游账单采集需要复核", fmt.Sprintf("请查看后台账单任务。等待入账后，%d 条上游账单有身份、版本或用量差异，另有 %d 条已确认 Key 的 OB 消费缺上游账单，%d 笔采购预留超过一天。", unmatched, unbilled, overdue))
	}
}
func init() { RegisterSystemTaskHandler(supplierLedgerHandler{}) }

// An explicitly configured statement source can reconcile an isolated channel
// before launch and after traffic stops. Automatic routing remains disabled.
func shouldCollectSupplierLedger(ch *model.Channel) bool {
	if ch.Status == common.ChannelStatusEnabled {
		return true
	}
	source := ch.GetSetting().SupplierLedgerSource
	return ch.Status == common.ChannelStatusManuallyDisabled && (source == "token_api" || source == "dddai_web" || source == "krill_web")
}

func enabledSupplierKeys(ch *model.Channel) []string {
	if !ch.ChannelInfo.IsMultiKey {
		return []string{ch.Key}
	}
	var keys []string
	seen := make(map[string]bool)
	for i, key := range ch.GetKeys() {
		if status, ok := ch.ChannelInfo.MultiKeyStatusList[i]; ok && status != common.ChannelStatusEnabled {
			continue
		}
		key = strings.TrimSpace(key)
		if key != "" && !seen[key] {
			keys = append(keys, key)
			seen[key] = true
		}
	}
	return keys
}

type supplierLedgerPass struct {
	Completed           bool
	Reasons             map[string]int64
	Unmatched, Unbilled int64
}

func collectSupplierLedger(ctx context.Context, ch *model.Channel, now int64) (supplierLedgerPass, error) {
	var pass supplierLedgerPass
	key := supplierKeyRef(ch.Key)
	var cursor model.SupplierLedgerCursor
	err := model.DB.WithContext(ctx).Where("channel_id = ? AND key_ref = ?", ch.Id, key).First(&cursor).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return pass, err
	}
	const day = int64(24 * time.Hour / time.Second)
	if cursor.Through > 0 && now-cursor.Through < day {
		if now-cursor.Through < 6*3600 {
			return pass, nil
		}
		var count int64
		// Cutovers and normal traffic both produce consume/error log rows.
		if err := model.LOG_DB.WithContext(ctx).Model(&model.Log{}).Where("channel_id = ? AND created_at > ? AND type IN ?", ch.Id, cursor.Through, []int{model.LogTypeConsume, model.LogTypeError}).Limit(1).Count(&count).Error; err != nil {
			return pass, err
		}
		if count == 0 {
			// A new upstream quote can need review even before another model call.
			var quotes []model.SupplierCatalog
			if err := model.DB.WithContext(ctx).Select("id", "payload").Where("channel_id = ? AND key_ref = ?", ch.Id, key).Order("observed_at DESC, id DESC").Limit(2).Find(&quotes).Error; err != nil {
				return pass, err
			}
			if len(quotes) == 2 && !sameSupplierQuotes(quotes[0].Payload, quotes[1].Payload) {
				count = 1
			}
		}
		if count == 0 {
			return pass, nil
		}
	}
	since := cursor.Through - day // overlap catches late postings and is idempotent
	if cursor.Through == 0 {
		since = now - 7*day
	}
	client, err := newUpstreamUsageLogClient(ctx, ch)
	if err != nil {
		return pass, err
	}
	through := now
	cutoff := now - 2*3600
	if ch.GetSetting().SupplierLedgerSource == "dddai_web" {
		through, err = importDDDaiStatement(ctx, client, ch.Id, since, cursor.Through, now)
		cutoff = through
	} else {
		err = importSupplierWindow(ctx, client, ch.Id, since, now)
	}
	if err != nil {
		return pass, err
	}
	if through == cursor.Through {
		return pass, nil
	}
	// Allow both systems two hours to finish writing, and reconcile the
	// entire imported range before checkpointing even after a long outage.
	pass.Reasons = make(map[string]int64)
	pass.Unmatched, err = countSupplierReviews(ctx, ch.Id, key, since, cutoff, pass.Reasons)
	if err != nil {
		return pass, err
	}
	pass.Unbilled, err = supplierRequestsWithoutInvoices(ctx, ch.Id, key, since, cutoff)
	if err != nil {
		return pass, err
	}
	// A verified overrun freezes the affected model. It must not prevent the
	// channel's complete invoice window from advancing for its other models.
	reviewErr := ReconcileSupplierReservations(ctx, ch.Id, key)
	if reviewErr != nil && !errors.Is(reviewErr, errSupplierCostOverrun) {
		return pass, reviewErr
	}
	if err = model.AdvanceSupplierLedgerCursor(ctx, ch.Id, key, through); err != nil {
		return pass, err
	}
	pass.Completed = true
	return pass, reviewErr
}

// Preserve every raw pricing field, including unknown media specifications.
// Catalog listing order and the order of membership in enable_groups carry
// no priority. The separate auto_groups array is an ordered routing rule.
func sameSupplierQuotes(left, right string) bool {
	if left == right {
		return true
	}
	var normalized [2]map[string]any
	for i, raw := range []string{left, right} {
		d := json.NewDecoder(strings.NewReader(raw))
		d.UseNumber()
		if err := d.Decode(&normalized[i]); err != nil {
			return false
		}
		items, ok := normalized[i]["data"].([]any)
		if !ok {
			return false
		}
		byName := make(map[string]any, len(items))
		for _, item := range items {
			model, ok := item.(map[string]any)
			if !ok {
				return false
			}
			name, ok := model["model_name"].(string)
			if !ok || name == "" || byName[name] != nil {
				return false
			}
			if groups, ok := model["enable_groups"].([]any); ok {
				names := make([]string, 0, len(groups))
				for _, g := range groups {
					group, ok := g.(string)
					if !ok {
						return false
					}
					names = append(names, group)
				}
				sort.Strings(names)
				model["enable_groups"] = names
			}
			byName[name] = model
		}
		normalized[i]["data"] = byName
	}
	return reflect.DeepEqual(normalized[0], normalized[1])
}

func importSupplierWindow(ctx context.Context, client *upstreamUsageLogClient, channel int, since, until int64) error {
	// Never advance the checkpoint for a truncated, ambiguous, or failed window.
	seen := map[int64]bool{}
	var firstPageIDs []int64
	var oldestCreatedAt int64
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
		pageIDs := make([]int64, 0, len(rows))
		overlap := false
		for _, row := range rows {
			if row.Type != 0 && row.Type != model.LogTypeConsume {
				if row.OriginalQuota == "" || row.Quota != 0 {
					return errors.New("unexpected non-consumption line with an unverified charge")
				}
				continue
			}
			if row.ID <= 0 || row.CreatedAt <= 0 || row.OriginalQuota == "" {
				return errors.New("provider line lacks an id, time or precise amount")
			}
			pageIDs = append(pageIDs, row.ID)
			if page == 1 && (oldestCreatedAt == 0 || row.CreatedAt < oldestCreatedAt) {
				oldestCreatedAt = row.CreatedAt
			}
			if seen[row.ID] {
				overlap = true
			}
			seen[row.ID] = true
			if row.CreatedAt >= since && row.CreatedAt <= until {
				data = append(data, row)
			}
		}
		if page == 2 && len(pageIDs) > 0 && slices.Equal(pageIDs, firstPageIDs) {
			// Unpaginated /api/log/token feeds ignore ?p=2 and return the identical
			// newest-first list. Accept the single snapshot only when it either
			// extends before `since` or is smaller than one page (not truncated).
			if oldestCreatedAt < since || len(firstPageIDs) < pricingCalibrationPageSize {
				return nil
			}
			return errors.New("unpaginated supplier feed may be truncated before window start")
		}
		if page == 1 {
			firstPageIDs = pageIDs
		}
		if err := storeSupplierUsage(channel, data); err != nil {
			return err
		}
		if overlap {
			return errors.New("overlapping supplier lines; retry the window before advancing its checkpoint")
		}
	}
	return errors.New("upstream page budget exhausted; reconciliation window is incomplete")
}

// Compare a page of distinct invoice lines with the independent consumption-log database.
// Scanning by line ID avoids offset drift and bounds the number of database round trips.
func unmatchedSupplierLines(ctx context.Context, channel int, key string, since, until int64) (int64, error) {
	return countSupplierReviews(ctx, channel, key, since, until, nil)
}

func countSupplierReviews(ctx context.Context, channel int, key string, since, until int64, reasons map[string]int64) (int64, error) {
	const pageSize = 200
	var unresolved, last int64
	for {
		var page []struct {
			LineID                                          int64
			RequestID                                       string
			Revisions                                       int64
			PromptTokens, CompletionTokens, CacheReadTokens *float64
		}
		err := model.DB.WithContext(ctx).Model(&model.SupplierCharge{}).
			Joins("LEFT JOIN supplier_charge_settlements ON supplier_charge_settlements.charge_id = supplier_charges.id").
			Select("line_id, MIN(request_id) AS request_id, COUNT(*) AS revisions, MIN(prompt_tokens) AS prompt_tokens, MIN(completion_tokens) AS completion_tokens, MIN(cache_read_tokens) AS cache_read_tokens").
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
		var splitIDs []string
		var logs []model.Log
		if len(ids) > 0 {
			err = model.DB.WithContext(ctx).Model(&model.SupplierCharge{}).
				Where("channel_id = ? AND key_ref = ? AND request_id IN ?", channel, key, ids).
				Group("request_id").Having("COUNT(DISTINCT line_id) > 1").Pluck("request_id", &splitIDs).Error
			if err != nil {
				return 0, err
			}
			err = model.LOG_DB.WithContext(ctx).Select("type", "upstream_request_id", "other", "prompt_tokens", "completion_tokens").Where("channel_id = ? AND upstream_request_id IN ? AND type IN ?", channel, ids, []int{model.LogTypeConsume, model.LogTypeError}).Find(&logs).Error
			if err != nil {
				return 0, err
			}
		}
		counts := map[string]int{}
		matched := map[string]model.Log{}
		split := make(map[string]bool, len(splitIDs))
		for _, id := range splitIDs {
			split[id] = true
		}
		for _, log := range logs {
			counts[log.UpstreamRequestId]++
			matched[log.UpstreamRequestId] = log
		}
		for _, line := range page {
			log := matched[line.RequestID]
			review := false
			record := func(reason string) {
				review = true
				if reasons != nil {
					reasons[reason]++
				}
			}
			switch {
			case line.Revisions != 1 || split[line.RequestID] || counts[line.RequestID] > 1:
				record("ambiguous_identity")
			case line.RequestID == "":
				record("missing_supplier_request_id")
			case counts[line.RequestID] == 0:
				record("missing_ob_request")
			default:
				ref := supplierLogKeyRef(log.Other)
				if ref == "" {
					record("missing_ob_key")
				} else if ref != key {
					record("different_ob_key")
				}
				if log.Type != model.LogTypeConsume {
					record("ob_error_log")
				} else if supplierUsageCheck(line.PromptTokens, line.CompletionTokens, line.CacheReadTokens, log) == "mismatch" {
					record("usage_mismatch")
				}
			}
			if review {
				unresolved++
			}
		}
		if len(page) < pageSize {
			return unresolved, nil
		}
		last = page[len(page)-1].LineID
	}
}

// Look in the opposite direction as well: starting only from supplier charges
// cannot detect a billed OB request that the supplier never included.
// Historical requests without a captured key remain unattributed.
func supplierRequestsWithoutInvoices(ctx context.Context, channel int, key string, since, until int64) (int64, error) {
	const pageSize = 200
	var missing int64
	for offset := 0; ; offset += pageSize {
		var logs []model.Log
		err := model.LOG_DB.WithContext(ctx).Select("upstream_request_id", "other").
			Where("channel_id = ? AND type = ? AND created_at >= ? AND created_at <= ?", channel, model.LogTypeConsume, since, until).
			Order("created_at, request_id, upstream_request_id").Limit(pageSize).Offset(offset).Find(&logs).Error
		if err != nil {
			return 0, err
		}
		var ids []string
		for _, log := range logs {
			if supplierLogKeyRef(log.Other) != key {
				continue
			}
			if log.UpstreamRequestId == "" {
				missing++
				continue
			}
			ids = append(ids, log.UpstreamRequestId)
		}
		if len(ids) > 0 {
			var found []string
			err := model.DB.WithContext(ctx).Model(&model.SupplierCharge{}).Distinct("request_id").
				Where("channel_id = ? AND key_ref = ? AND request_id IN ?", channel, key, ids).
				Pluck("request_id", &found).Error
			if err != nil {
				return 0, err
			}
			invoiced := make(map[string]bool, len(found))
			for _, id := range found {
				invoiced[id] = true
			}
			for _, id := range ids {
				if !invoiced[id] {
					missing++
				}
			}
		}
		if len(logs) < pageSize {
			return missing, nil
		}
	}
}

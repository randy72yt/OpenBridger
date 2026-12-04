package service

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/shopspring/decimal"
)

// A closed statement supplies independent controls for the wallet. Amounts in
// quota are integers; monetary inputs are in the single statement currency.
type WalletStatement struct {
	// For timestamps shared by several events, list their references in the posted statement order.
	SameSecondOrder map[string]int              `json:"same_second_order,omitempty"`
	UserID          int                         `json:"user_id"`
	From            int64                       `json:"from"`
	Until           int64                       `json:"until_exclusive"`
	Currency        string                      `json:"currency"`
	Evidence        string                      `json:"statement_ref"`
	Opening         *int64                      `json:"opening_quota"`
	Closing         *int64                      `json:"closing_quota"`
	Credits         *int64                      `json:"total_credits"`
	Debits          *int64                      `json:"total_debits"`
	Adjustments     []WalletStatementAdjustment `json:"adjustments,omitempty"`
	// Merchant statement amounts include any refunds and actual fee adjustments.
	// Without bank evidence only the contractual after-fee estimate is reported.
	Settlements map[string]MerchantSettlement   `json:"settlements,omitempty"`
	Costs       map[string]RequestCostStatement `json:"costs,omitempty"`
}

type MerchantSettlement struct {
	Reference   string `json:"reference"`
	Currency    string `json:"currency"`
	Gross       string `json:"gross"`
	Fee         string `json:"fee"`
	Refund      string `json:"refund"`
	FeeReturned string `json:"fee_returned"`
	// Credited units actually withdrawn with this refund, on the wallet statement.
	QuotaReturned int64 `json:"quota_returned,omitempty"`
	ReversedAt    int64 `json:"reversed_at,omitempty"`
}
type RequestCostStatement struct {
	// A closed supplier statement covering every billed attempt for the request.
	Reference string                `json:"reference"`
	Currency  string                `json:"currency"`
	Lines     []RequestPurchaseLine `json:"lines"`
}
type RequestPurchaseLine struct {
	Channel int    `json:"channel_id"`
	KeyRef  string `json:"key_ref"`
	LineID  int64  `json:"line_id"`
	Batch   string `json:"purchase_batch"`
	Paid    string `json:"batch_cash"`
	Units   string `json:"batch_supplier_quota"`
}
type WalletStatementAdjustment struct {
	At        int64  `json:"at"`
	Kind      string `json:"kind"` // gift, unknown_credit, other_debit
	Reference string `json:"reference"`
	Quota     int64  `json:"quota"`
}
type WalletCashSlice struct {
	Source  string           `json:"source"`
	Quota   int64            `json:"quota"`
	Net     *decimal.Decimal `json:"allocated_after_fee,omitempty"`
	Settled bool             `json:"merchant_settled"`
}
type WalletCashUse struct {
	SupplierStatement *RequestCostStatement `json:"supplier_statement,omitempty"`
	RequestID         string                `json:"request_id"`
	Quota             int64                 `json:"quota"`
	Sources           []WalletCashSlice     `json:"sources"`
	Net               *decimal.Decimal      `json:"after_fee_amount,omitempty"`
	Cost              *decimal.Decimal      `json:"supplier_cost,omitempty"`
	Contribution      *decimal.Decimal      `json:"contribution,omitempty"`
}
type WalletOrderEvidence struct {
	CreditedQuota int64                 `json:"credited_quota"`
	Receipt       *model.PaymentReceipt `json:"receipt,omitempty"`
	Settlement    *MerchantSettlement   `json:"settlement,omitempty"`
}

type WalletCashReport struct {
	Orders              map[string]WalletOrderEvidence `json:"orders,omitempty"`
	UnallocatedOrderNet map[string]decimal.Decimal     `json:"unallocated_order_net,omitempty"`
	Remaining           []WalletCashSlice              `json:"remaining_sources,omitempty"`
	StatementRef        string                         `json:"statement_ref"`
	Currency            string                         `json:"currency"`
	Requests            []WalletCashUse                `json:"requests"`
}

type walletCashEvent struct {
	at           int64
	quota        int64
	ref, request string
	net          *decimal.Decimal
	settled      bool
	reversed     int64
	reversal     bool
}

// Reject exponents and unbounded decimal inputs before doing financial arithmetic.
var statementDecimal = regexp.MustCompile(`^[0-9]{1,15}(\.[0-9]{1,8})?$`)

func statementAmount(s string) (decimal.Decimal, error) {
	if !statementDecimal.MatchString(s) {
		return decimal.Zero, errors.New("invalid statement amount")
	}
	return decimal.NewFromString(s)
}

func (s MerchantSettlement) net(receipt *model.PaymentReceipt) (decimal.Decimal, error) {
	if strings.TrimSpace(s.Reference) == "" || receipt == nil || s.Currency != receipt.Currency {
		return decimal.Zero, errors.New("settlement reference or currency mismatch")
	}
	gross, err := statementAmount(s.Gross)
	if err != nil {
		return decimal.Zero, err
	}
	original, err := statementAmount(receipt.Amount)
	if err != nil || !gross.Equal(original) {
		return decimal.Zero, errors.New("settlement gross differs from order receipt")
	}
	fee, err := statementAmount(s.Fee)
	if err != nil {
		return decimal.Zero, err
	}
	refund, err := statementAmount(s.Refund)
	if err != nil {
		return decimal.Zero, err
	}
	returned, err := statementAmount(s.FeeReturned)
	if err != nil {
		return decimal.Zero, err
	}
	if fee.GreaterThan(gross) || refund.GreaterThan(gross) || returned.GreaterThan(fee) {
		return decimal.Zero, errors.New("settlement adjustment exceeds original amount")
	}
	return gross.Sub(fee).Sub(refund).Add(returned), nil
}

type billedAttempt struct {
	Channel    int
	ProviderID string
}

type purchaseBatchUse struct{ paid, units, billed decimal.Decimal }
type purchaseBatchID struct {
	channel   int
	reference string
}

func (s RequestCostStatement) cost(userID int, request, currency string, batches map[purchaseBatchID]purchaseBatchUse) (decimal.Decimal, error) {
	if strings.TrimSpace(s.Reference) == "" || s.Currency != currency || len(s.Lines) == 0 || len(s.Lines) > 32 {
		return decimal.Zero, errors.New("complete supplier statement in matching currency is required")
	}
	total := decimal.Zero
	var attempts []model.Log
	if err := model.LOG_DB.Select("channel_id", "upstream_request_id", "other", "type").Where("user_id = ? AND request_id = ? AND type IN ?", userID, request, []int{model.LogTypeConsume, model.LogTypeError}).Limit(33).Find(&attempts).Error; err != nil {
		return total, err
	}
	if len(attempts) != len(s.Lines) {
		return total, errors.New("incomplete supplier attempts")
	}
	outstanding := make(map[billedAttempt]bool, len(attempts))
	for _, attempt := range attempts {
		if attempt.Type == model.LogTypeConsume {
			var trace struct {
				Admin struct {
					Channels []string `json:"use_channel"`
				} `json:"admin_info"`
			}
			if err := common.UnmarshalJsonStr(attempt.Other, &trace); err != nil || len(trace.Admin.Channels) > len(attempts) {
				return total, errors.New("incomplete billed attempt history")
			}
		}
		key := billedAttempt{attempt.ChannelId, attempt.UpstreamRequestId}
		if key.ProviderID == "" || outstanding[key] {
			return total, errors.New("ambiguous supplier attempts")
		}
		outstanding[key] = true
	}
	for _, l := range s.Lines {
		rows, err := ReconcileSupplierCharges(l.Channel, l.KeyRef, l.LineID)
		if err != nil {
			return total, err
		}
		if len(rows) != 1 || rows[0].Match != "request_id" || rows[0].OBRequestID != request || strings.TrimSpace(l.Batch) == "" {
			return total, errors.New("unverified supplier line or batch")
		}
		row := rows[0].Line
		key := billedAttempt{row.ChannelID, row.RequestID}
		if !outstanding[key] {
			return total, errors.New("ambiguous supplier charge ownership")
		}
		delete(outstanding, key)
		units, err := statementAmount(l.Units)
		if err != nil || !units.IsPositive() {
			return total, errors.New("invalid purchased quota")
		}
		paid, err := statementAmount(l.Paid)
		if err != nil {
			return total, err
		}
		billed, err := decimal.NewFromString(row.SupplierQuota)
		if err != nil || billed.IsNegative() || billed.GreaterThan(units) {
			return total, errors.New("invalid supplier charge quantity")
		}
		id := purchaseBatchID{l.Channel, l.Batch}
		prior, exists := batches[id]
		if exists && (!prior.paid.Equal(paid) || !prior.units.Equal(units)) {
			return total, errors.New("inconsistent purchase batch terms")
		}
		used := prior.billed.Add(billed)
		if used.GreaterThan(units) {
			return total, errors.New("supplier charges exceed purchased batch")
		}
		batches[id] = purchaseBatchUse{paid: paid, units: units, billed: used}
		total = total.Add(billed.Mul(paid).DivRound(units, 28))
	}
	return total, nil
}

const walletStatementLimit = 10000

func ReconcileWalletStatement(s WalletStatement) (*WalletCashReport, error) {
	if s.UserID <= 0 || s.From <= 0 || s.Until <= s.From || s.Until > common.GetTimestamp() || strings.TrimSpace(s.Evidence) == "" || (s.Currency != "CNY" && s.Currency != "USD") {
		return nil, errors.New("closed wallet interval, user, currency and statement reference are required")
	}
	for _, v := range []*int64{s.Opening, s.Closing, s.Credits, s.Debits} {
		if v == nil || *v < 0 || *v > int64(common.MaxWalletQuota) {
			return nil, errors.New("invalid balance or movement controls")
		}
	}
	if *s.Opening+*s.Credits-*s.Debits != *s.Closing {
		return nil, errors.New("statement control totals do not balance")
	}
	var topups []model.TopUp
	subs := model.DB.Model(&model.SubscriptionOrder{}).Select("trade_no").Where("user_id = ?", s.UserID)
	err := model.DB.Where("user_id = ? AND status = ? AND complete_time >= ? AND complete_time < ? AND trade_no NOT IN (?)", s.UserID, common.TopUpStatusSuccess, s.From, s.Until, subs).Limit(walletStatementLimit + 1).Find(&topups).Error
	if err != nil {
		return nil, err
	}
	events := make([]walletCashEvent, 0, len(topups))
	orders := make(map[string]WalletOrderEvidence, len(topups))
	settlements := 0
	receiptsSeen := map[string]bool{}
	for _, t := range topups {
		if t.CreditQuota <= 0 {
			return nil, errors.New("historical top-up lacks credited quota")
		}
		e := walletCashEvent{at: t.CompleteTime, quota: t.CreditQuota, ref: "topup:" + t.TradeNo}
		evidence := WalletOrderEvidence{CreditedQuota: t.CreditQuota, Receipt: t.PaidReceipt}
		if t.PaidReceipt != nil && t.PaidReceipt.Currency == s.Currency {
			if net, ok := t.PaidReceipt.AfterGatewayFee(); ok {
				e.net = &net
			}
		}
		if bank, ok := s.Settlements[t.TradeNo]; ok {
			if bank.Currency != s.Currency {
				return nil, errors.New("settlement currency differs from report")
			}
			net, err := bank.net(t.PaidReceipt)
			if err != nil {
				return nil, err
			}
			if receiptsSeen[bank.Reference] {
				return nil, errors.New("duplicate merchant settlement reference")
			}
			receiptsSeen[bank.Reference] = true
			evidence.Settlement = &bank
			if bank.QuotaReturned < 0 || bank.QuotaReturned > t.CreditQuota {
				return nil, errors.New("invalid reversed order quota")
			}
			if bank.QuotaReturned > 0 {
				refund, _ := statementAmount(bank.Refund)
				if !refund.IsPositive() || bank.ReversedAt < t.CompleteTime || bank.ReversedAt >= s.Until {
					return nil, errors.New("refund movement outside order period")
				}
				e.reversed = bank.QuotaReturned
				events = append(events, walletCashEvent{at: bank.ReversedAt, ref: "reversal:" + t.TradeNo, quota: -bank.QuotaReturned, reversal: true})
			}
			e.net = &net
			e.settled = true
			settlements++
		}
		orders[e.ref] = evidence
		events = append(events, e)
	}
	if settlements != len(s.Settlements) {
		return nil, errors.New("settlement refers to an order outside this statement")
	}
	var gifts []model.Checkin
	if err := model.DB.Where("user_id = ? AND created_at >= ? AND created_at < ?", s.UserID, s.From, s.Until).Limit(walletStatementLimit + 1).Find(&gifts).Error; err != nil {
		return nil, err
	}
	for _, g := range gifts {
		if g.QuotaAwarded <= 0 {
			return nil, errors.New("invalid check-in credit")
		}
		z := decimal.Zero
		events = append(events, walletCashEvent{at: g.CreatedAt, quota: int64(g.QuotaAwarded), ref: fmt.Sprintf("checkin:%d", g.Id), net: &z, settled: true})
	}
	var logs []model.Log
	if err := model.LOG_DB.Where("user_id = ? AND type IN ? AND created_at >= ? AND created_at < ?", s.UserID, []int{model.LogTypeConsume, model.LogTypeRefund}, s.From, s.Until).Limit(walletStatementLimit + 1).Find(&logs).Error; err != nil {
		return nil, err
	}
	if len(logs) > walletStatementLimit {
		return nil, errors.New("statement exceeds log limit")
	}
	for _, l := range logs {
		if l.Quota == 0 && l.Type != model.LogTypeRefund {
			continue
		}
		var fields struct {
			Source string `json:"billing_source"`
		}
		if err := common.UnmarshalJsonStr(l.Other, &fields); err != nil || fields.Source == "" {
			return nil, errors.New("consumption lacks funding evidence")
		}
		if fields.Source == "subscription" {
			continue
		}
		if l.Type == model.LogTypeRefund {
			return nil, errors.New("wallet includes an application usage reversal requiring review")
		}
		if fields.Source != "wallet" || l.Quota < 0 || l.RequestId == "" {
			return nil, errors.New("unidentified wallet consumption")
		}
		events = append(events, walletCashEvent{at: l.CreatedAt, quota: -int64(l.Quota), ref: "usage:" + l.RequestId, request: l.RequestId})
	}
	for _, a := range s.Adjustments {
		if a.Quota <= 0 || a.Quota > int64(common.MaxWalletQuota) || a.At < s.From || a.At >= s.Until || strings.TrimSpace(a.Reference) == "" {
			return nil, errors.New("invalid external wallet movement")
		}
		e := walletCashEvent{at: a.At, quota: a.Quota, ref: "statement:" + a.Reference}
		switch a.Kind {
		case "gift":
			z := decimal.Zero
			e.net = &z
			e.settled = true
		case "unknown_credit":
		case "other_debit":
			e.quota = -e.quota
		default:
			return nil, errors.New("unknown wallet movement type")
		}
		events = append(events, e)
	}
	if len(events) > walletStatementLimit {
		return nil, errors.New("statement exceeds event limit")
	}
	report, err := allocateWalletStatement(s, events)
	if err != nil {
		return nil, err
	}
	report.Orders = orders
	return report, nil
}

func allocateWalletStatement(s WalletStatement, events []walletCashEvent) (*WalletCashReport, error) {
	sort.Slice(events, func(i, j int) bool {
		if events[i].at != events[j].at {
			return events[i].at < events[j].at
		}
		return s.SameSecondOrder[events[i].ref] < s.SameSecondOrder[events[j].ref]
	})
	for i := 1; i < len(events); i++ {
		prev, cur := events[i-1], events[i]
		if prev.at == cur.at && (s.SameSecondOrder[prev.ref] <= 0 || s.SameSecondOrder[cur.ref] <= s.SameSecondOrder[prev.ref]) {
			return nil, errors.New("same-second events require distinct positive statement sequence numbers")
		}
	}
	lots := []walletCashEvent{}
	if *s.Opening > 0 {
		lots = append(lots, walletCashEvent{quota: *s.Opening, ref: "unattributed_opening"})
	}
	var consumed, credits, debits int64
	head := 0
	matchedCosts := 0
	batches := map[purchaseBatchID]purchaseBatchUse{}
	seen := map[string]bool{}
	report := &WalletCashReport{StatementRef: s.Evidence, Currency: s.Currency, Requests: []WalletCashUse{}}
	for _, e := range events {
		if seen[e.ref] || e.quota == 0 {
			return nil, errors.New("duplicate or empty movement")
		}
		seen[e.ref] = true
		if e.quota > 0 {
			if e.quota > *s.Credits-credits {
				return nil, errors.New("credits exceed control total")
			}
			credits += e.quota
			e.quota -= e.reversed
			if e.quota == 0 {
				if e.net != nil && !e.net.IsZero() {
					if report.UnallocatedOrderNet == nil {
						report.UnallocatedOrderNet = map[string]decimal.Decimal{}
					}
					report.UnallocatedOrderNet[e.ref] = *e.net
				}
				continue
			}
			lots = append(lots, e)
			continue
		}
		remaining := -e.quota
		if remaining > *s.Debits-debits {
			return nil, errors.New("debits exceed control total")
		}
		debits += remaining
		if e.reversal {
			continue
		}
		use := WalletCashUse{RequestID: e.request, Quota: remaining}
		net := decimal.Zero
		known, settled := true, true
		for remaining > 0 {
			if head >= len(lots) {
				return nil, errors.New("wallet statement overdrawn")
			}
			lot := lots[head]
			take := min(remaining, lot.quota-consumed)
			slice := WalletCashSlice{Source: lot.ref, Quota: take, Settled: lot.settled}
			if lot.net == nil {
				known = false
			} else {
				denom := decimal.NewFromInt(lot.quota)
				previous := lot.net.Mul(decimal.NewFromInt(consumed)).DivRound(denom, 28)
				next := lot.net.Mul(decimal.NewFromInt(consumed+take)).DivRound(denom, 28)
				value := next.Sub(previous)
				slice.Net = &value
				net = net.Add(value)
			}
			settled = settled && lot.settled
			use.Sources = append(use.Sources, slice)
			remaining -= take
			consumed += take
			if consumed == lot.quota {
				head++
				consumed = 0
			}
		}
		if e.request == "" {
			continue
		}
		if known {
			use.Net = &net
		}
		if evidence, ok := s.Costs[e.request]; ok {
			cost, err := evidence.cost(s.UserID, e.request, s.Currency, batches)
			if err != nil {
				return nil, err
			}
			matchedCosts++
			use.Cost = &cost
			use.SupplierStatement = &evidence
			if known && settled {
				profit := net.Sub(cost)
				use.Contribution = &profit
			}
		}
		report.Requests = append(report.Requests, use)
	}
	if credits != *s.Credits || debits != *s.Debits || matchedCosts != len(s.Costs) {
		return nil, errors.New("unmatched statement controls or supplier evidence")
	}
	for ; head < len(lots); head++ {
		lot := lots[head]
		left := lot.quota - consumed
		row := WalletCashSlice{Source: lot.ref, Quota: left, Settled: lot.settled}
		if lot.net != nil {
			amount := lot.net.Sub(lot.net.Mul(decimal.NewFromInt(consumed)).DivRound(decimal.NewFromInt(lot.quota), 28))
			row.Net = &amount
		}
		report.Remaining = append(report.Remaining, row)
		consumed = 0
	}
	return report, nil
}

// Close a paid subscription against lifetime metered usage, including reset
// periods. The mutable current-period AmountUsed is not a lifetime control.
type SubscriptionCashStatement struct {
	UserID     int                             `json:"user_id"`
	TradeNo    string                          `json:"trade_no"`
	Until      int64                           `json:"until_exclusive"`
	Metered    *int64                          `json:"term_consumed_quota"`
	Evidence   string                          `json:"statement_ref"`
	Settlement *MerchantSettlement             `json:"settlement"`
	Costs      map[string]RequestCostStatement `json:"costs,omitempty"`
}
type SubscriptionCashReport struct {
	Receipt      *model.PaymentReceipt `json:"receipt"`
	Settlement   *MerchantSettlement   `json:"settlement"`
	StatementRef string                `json:"statement_ref"`
	TradeNo      string                `json:"trade_no"`
	Currency     string                `json:"currency"`
	Net          decimal.Decimal       `json:"settled_after_fee"`
	Unallocated  decimal.Decimal       `json:"unallocated"`
	Requests     []WalletCashUse       `json:"requests"`
}

func ReconcileSubscriptionStatement(s SubscriptionCashStatement) (*SubscriptionCashReport, error) {
	if s.UserID <= 0 || strings.TrimSpace(s.TradeNo) == "" || s.Until <= 0 || s.Until > common.GetTimestamp() || s.Metered == nil || *s.Metered < 0 || strings.TrimSpace(s.Evidence) == "" || s.Settlement == nil {
		return nil, errors.New("closed term, meter total and merchant statement are required")
	}
	var order model.SubscriptionOrder
	if err := model.DB.Where("user_id = ? AND trade_no = ? AND status = ?", s.UserID, s.TradeNo, common.TopUpStatusSuccess).Take(&order).Error; err != nil {
		return nil, err
	}
	if order.UserSubscriptionID == nil {
		return nil, errors.New("order has no subscription instance")
	}
	var sub model.UserSubscription
	if err := model.DB.Where("id = ? AND user_id = ?", *order.UserSubscriptionID, s.UserID).Take(&sub).Error; err != nil {
		return nil, err
	}
	if sub.PlanId != order.PlanId || sub.StartTime <= 0 || sub.EndTime <= sub.StartTime || sub.EndTime >= s.Until {
		return nil, errors.New("subscription term is still open or doesn't match its order")
	}
	receipt := subscriptionOrderReceipt(&order)
	net, err := s.Settlement.net(receipt)
	if err != nil {
		return nil, err
	}
	var logs []model.Log
	if err := model.LOG_DB.Where("user_id = ? AND type IN ? AND created_at >= ? AND created_at < ?", s.UserID, []int{model.LogTypeConsume, model.LogTypeRefund}, sub.StartTime, s.Until).Order("id").Limit(walletStatementLimit + 1).Find(&logs).Error; err != nil {
		return nil, err
	}
	if len(logs) > walletStatementLimit {
		return nil, errors.New("subscription statement exceeds log limit")
	}
	report := &SubscriptionCashReport{Receipt: receipt, Settlement: s.Settlement, StatementRef: s.Evidence, TradeNo: s.TradeNo, Currency: receipt.Currency, Net: net, Unallocated: net, Requests: []WalletCashUse{}}
	seen := map[string]bool{}
	var used int64
	allocated := decimal.Zero
	costs := 0
	batches := map[purchaseBatchID]purchaseBatchUse{}
	for _, l := range logs {
		if l.Quota == 0 && l.Type != model.LogTypeRefund {
			continue
		}
		var fields struct {
			Source string `json:"billing_source"`
			SubID  int    `json:"subscription_id"`
			Used   *int64 `json:"subscription_consumed"`
		}
		if err := common.UnmarshalJsonStr(l.Other, &fields); err != nil || (fields.Source != "wallet" && fields.Source != "subscription") || (fields.Source == "subscription" && fields.SubID <= 0) {
			return nil, errors.New("unclassified term movement")
		}
		if fields.Source != "subscription" || fields.SubID != sub.Id {
			continue
		}
		if l.Type == model.LogTypeRefund {
			return nil, errors.New("term includes a usage reversal requiring review")
		}
		if fields.Used == nil || *fields.Used <= 0 || *fields.Used != int64(l.Quota) || *fields.Used > *s.Metered-used || l.RequestId == "" || seen[l.RequestId] {
			return nil, errors.New("unverified term usage")
		}
		used += *fields.Used
		seen[l.RequestId] = true
		cumulative := net.Mul(decimal.NewFromInt(used)).DivRound(decimal.NewFromInt(*s.Metered), 28)
		share := cumulative.Sub(allocated)
		allocated = cumulative
		item := WalletCashUse{RequestID: l.RequestId, Quota: *fields.Used, Net: &share, Sources: []WalletCashSlice{{Source: "subscription:" + s.TradeNo, Quota: *fields.Used, Net: &share, Settled: true}}}
		if invoice, ok := s.Costs[l.RequestId]; ok {
			cost, err := invoice.cost(s.UserID, l.RequestId, receipt.Currency, batches)
			if err != nil {
				return nil, err
			}
			item.Cost = &cost
			item.SupplierStatement = &invoice
			profit := share.Sub(cost)
			item.Contribution = &profit
			costs++
		}
		report.Requests = append(report.Requests, item)
	}
	if used != *s.Metered || costs != len(s.Costs) {
		return nil, errors.New("term meter or supplier evidence did not reconcile")
	}
	report.Unallocated = net.Sub(allocated)
	return report, nil
}

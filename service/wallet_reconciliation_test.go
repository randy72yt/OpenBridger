package service

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/common/testdb"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClosedCashStatements(t *testing.T) {
	oldDB, oldLog := model.DB, model.LOG_DB
	db := testdb.Open()
	model.DB, model.LOG_DB = db, db
	t.Cleanup(func() { model.DB, model.LOG_DB = oldDB, oldLog })
	require.NoError(t, db.AutoMigrate(&model.TopUp{}, &model.SubscriptionOrder{}, &model.UserSubscription{}, &model.Checkin{}, &model.Log{}, &model.SupplierCharge{}, &model.SupplierChargeSettlement{}))
	const user = 94103
	const trade = "cash-accept-100"
	t.Cleanup(func() {
		require.NoError(t, db.Where("user_id = ?", user).Delete(&model.Log{}).Error)
		require.NoError(t, db.Where("user_id = ?", user).Delete(&model.TopUp{}).Error)
		require.NoError(t, db.Where("user_id = ?", user).Delete(&model.SubscriptionOrder{}).Error)
		require.NoError(t, db.Where("user_id = ?", user).Delete(&model.UserSubscription{}).Error)
		require.NoError(t, db.Where("id = ?", strings.Repeat("b", 64)).Delete(&model.SupplierCharge{}).Error)
	})
	key := strings.Repeat("a", 64)
	receipt := model.NewPaymentReceipt("100", "CNY").AtPayment()
	top := model.TopUp{UserId: user, TradeNo: trade, Status: common.TopUpStatusSuccess, CompleteTime: 100, CreditQuota: 120, PaidReceipt: receipt, PaymentProvider: model.PaymentProviderEpay}
	require.NoError(t, db.Create(&top).Error)
	other := model.NewLogOther()
	other.SetPublic("billing_source", "wallet")
	other.SetAdmin("supplier_key_ref", key)
	usage := model.Log{UserId: user, RequestId: "cash-use", Type: model.LogTypeConsume, Quota: 12, CreatedAt: 110, UpstreamRequestId: "cash-paid", ChannelId: 51, Other: other.JSONString()}
	require.NoError(t, db.Create(&usage).Error)
	line := model.SupplierCharge{ID: strings.Repeat("b", 64), ChannelID: 51, KeyRef: key, LineID: 1, RequestID: "cash-paid", SupplierQuota: "30"}
	require.NoError(t, db.Create(&line).Error)
	bank := MerchantSettlement{Reference: "merchant-1", Currency: "CNY", Gross: "100.00", Fee: "8", Refund: "0", FeeReturned: "0.00"}
	item := RequestCostStatement{Reference: "upstream-closed", Currency: "CNY", Lines: []RequestPurchaseLine{{Channel: 51, KeyRef: key, LineID: 1, Batch: "purchase-A", Paid: "10", Units: "100"}}}
	s := WalletStatement{UserID: user, From: 50, Until: 200, Currency: "CNY", Evidence: "posted-wallet", Opening: common.GetPointer(int64(0)), Closing: common.GetPointer(int64(108)), Credits: common.GetPointer(int64(120)), Debits: common.GetPointer(int64(12)), Costs: map[string]RequestCostStatement{"cash-use": item}, Settlements: map[string]MerchantSettlement{trade: bank}}
	for i := 0; i < 2; i++ {
		report, err := ReconcileWalletStatement(s)
		require.NoError(t, err)
		require.Len(t, report.Requests, 1)
		r := report.Requests[0]
		require.NotNil(t, r.Contribution)
		assert.Equal(t, "9.2", r.Net.String())
		assert.Equal(t, "3", r.Cost.String())
		assert.Equal(t, "6.2", r.Contribution.String())
		require.Len(t, report.Remaining, 1)
		assert.Equal(t, "82.8", report.Remaining[0].Net.String())
	}
	delete(s.Settlements, trade)
	preview, err := ReconcileWalletStatement(s)
	require.NoError(t, err)
	assert.Nil(t, preview.Requests[0].Contribution)
	assert.Equal(t, "9.2", preview.Requests[0].Net.String())
	bank.Refund = "90"
	bank.QuotaReturned = 108
	bank.ReversedAt = 140
	s.Settlements[trade] = bank
	s.Debits = common.GetPointer(int64(120))
	s.Closing = common.GetPointer(int64(0))
	refunded, err := ReconcileWalletStatement(s)
	require.NoError(t, err)
	assert.Equal(t, "-1", refunded.Requests[0].Contribution.String())
	assert.Empty(t, refunded.Remaining)
	s.Adjustments = []WalletStatementAdjustment{{At: 100, Kind: "gift", Reference: "grant", Quota: 12}}
	s.Credits = common.GetPointer(int64(132))
	s.Closing = common.GetPointer(int64(12))
	_, err = ReconcileWalletStatement(s)
	require.ErrorContains(t, err, "same-second")
	s.SameSecondOrder = map[string]int{"statement:grant": 1, "topup:" + trade: 2}
	gift, err := ReconcileWalletStatement(s)
	require.NoError(t, err)
	assert.Equal(t, "-3", gift.Requests[0].Contribution.String())
	assert.Equal(t, "0", gift.Requests[0].Net.String())
	s.Opening = common.GetPointer(int64(12))
	s.Closing = common.GetPointer(int64(24))
	legacy, err := ReconcileWalletStatement(s)
	require.NoError(t, err)
	assert.Nil(t, legacy.Requests[0].Net)
	assert.Nil(t, legacy.Requests[0].Contribution)
	term := model.UserSubscription{UserId: user, PlanId: 301, StartTime: 300, EndTime: 400, Status: "expired", AmountTotal: 1000, AmountUsed: 2}
	require.NoError(t, db.Create(&term).Error)
	suborder := model.SubscriptionOrder{UserId: user, TradeNo: "cash-sub", PlanId: term.PlanId, UserSubscriptionID: &term.Id, Status: common.TopUpStatusSuccess, PaidReceipt: receipt, PaymentProvider: model.PaymentProviderEpay}
	require.NoError(t, db.Create(&suborder).Error)
	for i, amount := range []int{3, 7} {
		data := model.NewLogOther()
		data.SetPublic("billing_source", "subscription")
		data.SetPublic("subscription_id", term.Id)
		data.SetPublic("subscription_consumed", amount)
		require.NoError(t, db.Create(&model.Log{UserId: user, Type: model.LogTypeConsume, Quota: amount, RequestId: []string{"term-1", "term-2"}[i], CreatedAt: int64(310 + i), Other: data.JSONString()}).Error)
	}
	termBank := MerchantSettlement{Reference: "merchant-2", Currency: "CNY", Gross: "100", Fee: "8", Refund: "10", FeeReturned: "0"}
	termInput := SubscriptionCashStatement{UserID: user, TradeNo: suborder.TradeNo, Until: 450, Metered: common.GetPointer(int64(10)), Evidence: "term-meter", Settlement: &termBank}
	closed, err := ReconcileSubscriptionStatement(termInput)
	require.NoError(t, err)
	require.Len(t, closed.Requests, 2)
	assert.Equal(t, "24.6", closed.Requests[0].Net.String())
	assert.Equal(t, "57.4", closed.Requests[1].Net.String())
	assert.True(t, closed.Unallocated.IsZero())
	termInput.Metered = common.GetPointer(int64(11))
	_, err = ReconcileSubscriptionStatement(termInput)
	require.ErrorContains(t, err, "did not reconcile")
}

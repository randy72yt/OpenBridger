package model

import (
	"errors"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func seedSubscriptionPlan(t *testing.T, id int, price float64, enabled bool, allowBalance bool) *SubscriptionPlan {
	t.Helper()
	allow := allowBalance
	plan := &SubscriptionPlan{
		Id:              id,
		Title:           "plan-" + common.GetRandomString(4),
		PriceAmount:     price,
		Currency:        "USD",
		DurationUnit:    "month",
		DurationValue:   1,
		Enabled:         enabled,
		AllowBalancePay: &allow,
	}
	require.NoError(t, DB.Create(plan).Error)
	return plan
}

// 余额购买套餐：成功扣减余额；余额不足、套餐禁用、不允许余额支付全部拒绝。
func TestPurchaseSubscriptionWithBalance(t *testing.T) {
	truncateTables(t)

	plan := seedSubscriptionPlan(t, 1201, 10.0, true, true)
	expectedCost := int(10.0 * common.QuotaPerUnit)

	// 成功购买
	rich := createReserveTestUser(t, expectedCost*10)
	require.NoError(t, PurchaseSubscriptionWithBalance(rich.Id, plan.Id))
	assert.Equal(t, expectedCost*10-expectedCost, getUserQuotaFromDB(t, rich.Id))
	subs, err := GetAllUserSubscriptions(rich.Id)
	require.NoError(t, err)
	require.Len(t, subs, 1)
	require.NotNil(t, subs[0].Subscription)
	var order SubscriptionOrder
	require.NoError(t, DB.Where("user_subscription_id = ?", subs[0].Subscription.Id).Take(&order).Error)
	assert.Equal(t, rich.Id, order.UserId)
	assert.Equal(t, PaymentProviderBalance, order.PaymentProvider)
	assert.Equal(t, plan.Id, subs[0].Subscription.PlanId)

	// 余额不足
	poor := createReserveTestUser(t, expectedCost-1)
	require.Error(t, PurchaseSubscriptionWithBalance(poor.Id, plan.Id))
	assert.Equal(t, expectedCost-1, getUserQuotaFromDB(t, poor.Id))
	poorSubs, err := GetAllUserSubscriptions(poor.Id)
	require.NoError(t, err)
	assert.Empty(t, poorSubs)

	// 套餐禁用
	disabled := seedSubscriptionPlan(t, 1202, 10.0, false, true)
	buyer := createReserveTestUser(t, expectedCost*10)
	require.Error(t, PurchaseSubscriptionWithBalance(buyer.Id, disabled.Id))
	assert.Equal(t, expectedCost*10, getUserQuotaFromDB(t, buyer.Id))

	// 不允许余额支付
	noBalance := seedSubscriptionPlan(t, 1203, 10.0, true, false)
	require.Error(t, PurchaseSubscriptionWithBalance(buyer.Id, noBalance.Id))
	assert.Equal(t, expectedCost*10, getUserQuotaFromDB(t, buyer.Id))

	// 无效参数
	require.Error(t, PurchaseSubscriptionWithBalance(0, plan.Id))
	require.Error(t, PurchaseSubscriptionWithBalance(buyer.Id, 0))
}

func TestLimitedSubscriptionOrders(t *testing.T) {
	truncateTables(t)
	plan := seedSubscriptionPlan(t, 1210, 9.9, true, false)
	plan.MaxPurchasePerUser = 1
	require.NoError(t, DB.Save(plan).Error)
	buyer := createReserveTestUser(t, 0)
	newOrder := func(trade string) *SubscriptionOrder {
		return &SubscriptionOrder{TradeNo: trade, UserId: buyer.Id, PlanId: plan.Id, Money: 9.9, PaymentProvider: PaymentProviderEpay, Status: common.TopUpStatusPending}
	}
	first, second := newOrder("limit-a"), newOrder("limit-b")
	result := make(chan error, 1)
	go func() { result <- first.InsertForPlan(plan) }()
	secondErr := second.InsertForPlan(plan)
	firstErr := <-result
	if secondErr == nil {
		first = second
		firstErr, secondErr = secondErr, firstErr
	}
	require.NoError(t, firstErr)
	require.ErrorIs(t, secondErr, ErrSubscriptionOrderPending)
	require.NoError(t, DB.Model(first).Update("create_time", common.GetTimestamp()-61).Error)
	retry := newOrder("limit-retry")
	require.NoError(t, retry.InsertForPlan(plan))
	receipt := NewPaymentReceipt("9.90", "CNY")
	for _, order := range []*SubscriptionOrder{first, retry, retry} {
		require.NoError(t, CompleteSubscriptionOrder(order.TradeNo, "confirmed", PaymentProviderEpay, "alipay", receipt))
	}
	paid := GetSubscriptionOrderByTradeNo(retry.TradeNo)
	require.NotNil(t, paid)
	assert.Equal(t, SubscriptionOrderStatusOverLimit, paid.Status)
	assert.Nil(t, paid.UserSubscriptionID)
	assert.Equal(t, receipt.AtPayment(), paid.PaidReceipt)
	assert.Positive(t, paid.CompleteTime)
	var count int64
	require.NoError(t, DB.Model(&TopUp{}).Where("trade_no = ?", retry.TradeNo).Count(&count).Error)
	assert.Zero(t, count)
	count, err := CountUserSubscriptionsByPlan(buyer.Id, plan.Id)
	require.NoError(t, err)
	assert.EqualValues(t, 1, count)
	require.ErrorIs(t, newOrder("limit-c").InsertForPlan(plan), ErrSubscriptionPurchaseLimit)
}

func TestRefundSubscriptionPreConsumeAtomic(t *testing.T) {
	truncateTables(t)
	require.NoError(t, DB.AutoMigrate(&SubscriptionPreConsumeRecord{}))
	sub := &UserSubscription{UserId: 11, AmountUsed: 75}
	require.NoError(t, DB.Create(sub).Error)
	record := &SubscriptionPreConsumeRecord{RequestId: common.GetRandomString(24), UserSubscriptionId: sub.Id, PreConsumed: 50, Status: "consumed"}
	require.NoError(t, DB.Create(record).Error)
	t.Cleanup(func() { DB.Delete(record) })
	failedWrite := errors.New("refund status write failed")
	t.Run("rollback", func(t *testing.T) {
		updates := DB.Callback().Update()
		require.NoError(t, updates.Before("gorm:update").Register("test:refund_status_write", func(tx *gorm.DB) {
			if row, ok := tx.Statement.Dest.(*SubscriptionPreConsumeRecord); ok && row.RequestId == record.RequestId {
				tx.AddError(failedWrite)
			}
		}))
		t.Cleanup(func() { require.NoError(t, updates.Remove("test:refund_status_write")) })
		require.ErrorIs(t, RefundSubscriptionPreConsume(record.RequestId), failedWrite)
		require.NoError(t, DB.First(sub, sub.Id).Error)
		assert.EqualValues(t, 75, sub.AmountUsed)
		require.NoError(t, DB.First(record, record.Id).Error)
		assert.Equal(t, "consumed", record.Status)
	})
	require.NoError(t, RefundSubscriptionPreConsume(record.RequestId))
	require.NoError(t, RefundSubscriptionPreConsume(record.RequestId))
	require.NoError(t, DB.First(sub, sub.Id).Error)
	assert.EqualValues(t, 25, sub.AmountUsed)
	require.NoError(t, DB.First(record, record.Id).Error)
	assert.Equal(t, "refunded", record.Status)
}

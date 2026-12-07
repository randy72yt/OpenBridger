package model

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedSubscriptionResetPlan(t *testing.T, plan *SubscriptionPlan) {
	t.Helper()
	require.NoError(t, DB.Create(plan).Error)
}

func seedSubscriptionResetSub(t *testing.T, sub *UserSubscription) {
	t.Helper()
	require.NoError(t, DB.Create(sub).Error)
}

func getSubscriptionResetSub(t *testing.T, id int) UserSubscription {
	t.Helper()
	var sub UserSubscription
	require.NoError(t, DB.Where("id = ?", id).First(&sub).Error)
	return sub
}

func TestAdminResetUserSubscriptionsByPlanResetsAllActiveMatchesAndAdvancesTime(t *testing.T) {
	truncateTables(t)

	now := GetDBTimestamp()
	plan := &SubscriptionPlan{
		Id:               9101,
		Title:            "Pro",
		PriceAmount:      10,
		DurationUnit:     SubscriptionDurationMonth,
		DurationValue:    1,
		TotalAmount:      1000,
		QuotaResetPeriod: SubscriptionResetDaily,
	}
	otherPlan := &SubscriptionPlan{
		Id:               9102,
		Title:            "Basic",
		PriceAmount:      1,
		DurationUnit:     SubscriptionDurationMonth,
		DurationValue:    1,
		TotalAmount:      100,
		QuotaResetPeriod: SubscriptionResetDaily,
	}
	seedSubscriptionResetPlan(t, plan)
	seedSubscriptionResetPlan(t, otherPlan)

	activeEnd := now + 30*24*3600
	expiredEnd := now - 1
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9201, UserId: 101, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 300, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 120})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9202, UserId: 101, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 500, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 120})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9203, UserId: 101, PlanId: otherPlan.Id, AmountTotal: 100, AmountUsed: 60, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 120})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9204, UserId: 101, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 700, StartTime: now - 7200, EndTime: expiredEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now - 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9205, UserId: 102, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 800, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 120})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9206, UserId: 101, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 900, StartTime: now - 3600, EndTime: activeEnd, Status: "cancelled", LastResetTime: now - 3600, NextResetTime: now + 120})

	beforeReset := GetDBTimestamp()
	result, err := AdminResetUserSubscriptionsByPlan(101, plan.Id, true)
	afterReset := GetDBTimestamp()

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, plan.Id, result.PlanId)
	assert.Equal(t, 2, result.MatchedCount)
	assert.Equal(t, 2, result.ResetCount)
	assert.Equal(t, 1, result.UserCount)
	assert.Equal(t, []int{101}, result.AffectedUserIds)
	assert.True(t, result.AdvanceResetTime)

	for _, id := range []int{9201, 9202} {
		sub := getSubscriptionResetSub(t, id)
		assert.Zero(t, sub.AmountUsed)
		assert.GreaterOrEqual(t, sub.LastResetTime, beforeReset)
		assert.LessOrEqual(t, sub.LastResetTime, afterReset)
		assert.Equal(t, calcNextResetTime(time.Unix(sub.LastResetTime, 0), plan, sub.EndTime), sub.NextResetTime)
	}
	assert.EqualValues(t, 60, getSubscriptionResetSub(t, 9203).AmountUsed)
	assert.EqualValues(t, 700, getSubscriptionResetSub(t, 9204).AmountUsed)
	assert.EqualValues(t, 800, getSubscriptionResetSub(t, 9205).AmountUsed)
	assert.EqualValues(t, 900, getSubscriptionResetSub(t, 9206).AmountUsed)
}

func TestAdminResetUserSubscriptionsByPlanKeepsResetTimes(t *testing.T) {
	truncateTables(t)

	now := GetDBTimestamp()
	plan := &SubscriptionPlan{
		Id:               9301,
		Title:            "Team",
		PriceAmount:      20,
		DurationUnit:     SubscriptionDurationMonth,
		DurationValue:    1,
		TotalAmount:      2000,
		QuotaResetPeriod: SubscriptionResetMonthly,
	}
	seedSubscriptionResetPlan(t, plan)

	lastReset := now - 86400
	nextReset := now + 86400
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9302, UserId: 201, PlanId: plan.Id, AmountTotal: 2000, AmountUsed: 1200, StartTime: now - 172800, EndTime: now + 30*24*3600, Status: "active", LastResetTime: lastReset, NextResetTime: nextReset})

	result, err := AdminResetUserSubscriptionsByPlan(201, plan.Id, false)

	require.NoError(t, err)
	assert.False(t, result.AdvanceResetTime)
	sub := getSubscriptionResetSub(t, 9302)
	assert.Zero(t, sub.AmountUsed)
	assert.Equal(t, lastReset, sub.LastResetTime)
	assert.Equal(t, nextReset, sub.NextResetTime)
}

func TestAdminResetUserSubscriptionsByPlanNoActiveMatchReturnsError(t *testing.T) {
	truncateTables(t)

	now := GetDBTimestamp()
	plan := &SubscriptionPlan{
		Id:            9401,
		Title:         "Expired",
		PriceAmount:   10,
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
		TotalAmount:   1000,
	}
	seedSubscriptionResetPlan(t, plan)
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9402, UserId: 301, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 500, StartTime: now - 7200, EndTime: now - 1, Status: "active"})

	result, err := AdminResetUserSubscriptionsByPlan(301, plan.Id, true)

	require.Error(t, err)
	assert.Nil(t, result)
	assert.True(t, strings.Contains(err.Error(), "该用户没有有效的此套餐订阅"))
}

func TestAdminResetPlanSubscriptionsResetsAllActiveUsers(t *testing.T) {
	truncateTables(t)

	now := GetDBTimestamp()
	plan := &SubscriptionPlan{
		Id:               9501,
		Title:            "Business",
		PriceAmount:      30,
		DurationUnit:     SubscriptionDurationMonth,
		DurationValue:    1,
		TotalAmount:      3000,
		QuotaResetPeriod: SubscriptionResetNever,
	}
	seedSubscriptionResetPlan(t, plan)

	activeEnd := now + 30*24*3600
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9502, UserId: 401, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1000, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9503, UserId: 401, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1100, StartTime: now - 3500, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9504, UserId: 402, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1200, StartTime: now - 3400, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9505, UserId: 403, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1300, StartTime: now - 7200, EndTime: now - 1, Status: "active", LastResetTime: now - 3600, NextResetTime: now - 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9506, UserId: 404, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1400, StartTime: now - 3600, EndTime: activeEnd, Status: "cancelled", LastResetTime: now - 3600, NextResetTime: now + 10})

	result, err := AdminResetPlanSubscriptions(plan.Id, true)

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, 3, result.MatchedCount)
	assert.Equal(t, 3, result.ResetCount)
	assert.Equal(t, 2, result.UserCount)
	assert.Equal(t, []int{401, 402}, result.AffectedUserIds)
	for _, id := range []int{9502, 9503, 9504} {
		sub := getSubscriptionResetSub(t, id)
		assert.Zero(t, sub.AmountUsed)
		assert.Zero(t, sub.LastResetTime)
		assert.Zero(t, sub.NextResetTime)
	}
	assert.EqualValues(t, 1300, getSubscriptionResetSub(t, 9505).AmountUsed)
	assert.EqualValues(t, 1400, getSubscriptionResetSub(t, 9506).AmountUsed)
}

func TestAdminResetPlanSubscriptionsNoMatchSucceeds(t *testing.T) {
	truncateTables(t)

	plan := &SubscriptionPlan{
		Id:            9601,
		Title:         "Empty",
		PriceAmount:   10,
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
		TotalAmount:   1000,
	}
	seedSubscriptionResetPlan(t, plan)

	result, err := AdminResetPlanSubscriptions(plan.Id, true)

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Zero(t, result.MatchedCount)
	assert.Zero(t, result.ResetCount)
	assert.Zero(t, result.UserCount)
	assert.Empty(t, result.AffectedUserIds)
}

func TestCalcSubscriptionBalanceQuotaConvertsPlanCurrency(t *testing.T) {
	truncateTables(t)
	originalPrice := operation_setting.Price
	originalQuotaPerUnit := common.QuotaPerUnit
	t.Cleanup(func() {
		operation_setting.Price = originalPrice
		common.QuotaPerUnit = originalQuotaPerUnit
	})
	operation_setting.Price = 7.3
	common.QuotaPerUnit = 500000

	// USD plans convert 1:1 with quota-per-unit.
	quota, err := calcSubscriptionBalanceQuota(&SubscriptionPlan{PriceAmount: 10, Currency: "USD"})
	require.NoError(t, err)
	assert.Equal(t, 5000000, quota)

	// CNY plans convert via the recharge unit price: ¥19 / 7.3 ≈ $2.60.
	quota, err = calcSubscriptionBalanceQuota(&SubscriptionPlan{PriceAmount: 19, Currency: "CNY"})
	require.NoError(t, err)
	assert.Equal(t, 1301370, quota)

	// Unknown/empty currencies normalize to USD.
	assert.Equal(t, "USD", NormalizePlanCurrency(""))
	assert.Equal(t, "CNY", NormalizePlanCurrency("rmb"))
	assert.Equal(t, "USD", NormalizePlanCurrency("EUR"))

	// Zero-price plans cost nothing.
	quota, err = calcSubscriptionBalanceQuota(&SubscriptionPlan{PriceAmount: 0, Currency: "CNY"})
	require.NoError(t, err)
	assert.Equal(t, 0, quota)
}

func TestScheduledTermQuota(t *testing.T) {
	// A Saturday purchase before the US DST transition and a Monday reset.
	loc, err := time.LoadLocation("America/Los_Angeles")
	require.NoError(t, err)
	prev := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = prev })
	start := time.Date(2026, 3, 7, 12, 0, 0, 0, loc)
	monday := time.Date(2026, 3, 9, 0, 0, 0, 0, loc)
	april := time.Date(2026, 4, 1, 0, 0, 0, 0, loc)
	for _, tc := range []struct {
		period               string
		end                  time.Time
		quota, seconds, want int64
	}{
		{SubscriptionResetNever, april, 100, 0, 100},
		{SubscriptionResetDaily, monday, 100, 0, 200},
		{SubscriptionResetDaily, monday.Add(time.Second), 100, 0, 300},
		{SubscriptionResetWeekly, monday, 100, 0, 100},
		{SubscriptionResetWeekly, monday.AddDate(0, 0, 7).Add(time.Second), 100, 0, 300},
		{SubscriptionResetMonthly, april, 100, 0, 100},
		{SubscriptionResetMonthly, april.AddDate(0, 1, 0).Add(time.Second), 100, 0, 300},
		{SubscriptionResetCustom, start.Add(20 * time.Second), 100, 10, 200},
		{SubscriptionResetCustom, start.Add(21 * time.Second), 100, 10, 300},
		{SubscriptionResetCustom, april, 100, 0, 0},
		{SubscriptionResetWeekly, april, math.MaxInt64, 0, 0},
		{SubscriptionResetNever, april, 0, 0, 0},
	} {
		got := scheduledTermQuota(&SubscriptionPlan{QuotaResetPeriod: tc.period, QuotaResetCustomSeconds: tc.seconds}, &UserSubscription{StartTime: start.Unix(), EndTime: tc.end.Unix(), AmountTotal: tc.quota})
		if tc.want == 0 {
			assert.Nil(t, got, tc)
			continue
		}
		require.NotNil(t, got, tc)
		assert.Equal(t, tc.want, *got, tc)
	}
}

func TestSettleUserSubscriptionDeltaTailOverflow(t *testing.T) {
	truncateTables(t)

	now := GetDBTimestamp()
	user := &User{
		Username:    "sub_overflow_user",
		Password:    "hashed-password-placeholder",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		Quota:       300,
		AuthVersion: 1,
	}
	require.NoError(t, DB.Create(user).Error)

	sub := &UserSubscription{
		UserId:      user.Id,
		PlanId:      9201,
		Status:      "active",
		StartTime:   now - 60,
		EndTime:     now + 86400,
		AmountTotal: 1000,
		AmountUsed:  850,
	}
	seedSubscriptionResetSub(t, sub)

	// 1. Delta within remaining subscription allowance (100 <= 150 remaining): wallet untouched.
	subApplied, walletOverflow, err := SettleUserSubscriptionDelta(sub.Id, user.Id, 100)
	require.NoError(t, err)
	assert.Equal(t, int64(100), subApplied)
	assert.Equal(t, 0, walletOverflow)
	afterFirst := getSubscriptionResetSub(t, sub.Id)
	assert.Equal(t, int64(950), afterFirst.AmountUsed)
	var reloadedUser User
	require.NoError(t, DB.First(&reloadedUser, user.Id).Error)
	assert.Equal(t, 300, reloadedUser.Quota)

	// 2. Tail overshoot (delta=500 > 50 remaining): drains remaining 50 from subscription and charges 450 to wallet (-150 debt).
	subApplied, walletOverflow, err = SettleUserSubscriptionDelta(sub.Id, user.Id, 500)
	require.NoError(t, err)
	assert.Equal(t, int64(50), subApplied)
	assert.Equal(t, 450, walletOverflow)
	afterSecond := getSubscriptionResetSub(t, sub.Id)
	assert.Equal(t, int64(1000), afterSecond.AmountUsed)
	require.NoError(t, DB.First(&reloadedUser, user.Id).Error)
	assert.Equal(t, -150, reloadedUser.Quota)

	// 3. Negative delta refunds back to subscription and clamps at 0.
	subApplied, walletOverflow, err = SettleUserSubscriptionDelta(sub.Id, user.Id, -1200)
	require.NoError(t, err)
	assert.Equal(t, int64(-1200), subApplied)
	assert.Equal(t, 0, walletOverflow)
	afterRefund := getSubscriptionResetSub(t, sub.Id)
	assert.Equal(t, int64(0), afterRefund.AmountUsed)
}

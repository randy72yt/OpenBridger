package service

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCostRouteRequestScopesAndRecovery(t *testing.T) {
	for _, body := range []string{
		`{"messages":[{"role":"user","content":[{"type":"image_url"}]}],"max_tokens":3}`,
		`{"messages":[{"role":"user","content":"hi"}],"max_tokens":3,"tools":[]}`,
		`{"messages":[{"role":"user","content":"hi"}],"max_tokens":0}`,
		`{"messages":[{"role":"user","content":"hi"}],"max_tokens":3,"max_completion_tokens":1}`,
		`{"messages":[{"role":"user","content":"hi","audio":{}}],"max_tokens":3}`,
	} {
		_, _, err := costRouteChat([]byte(body))
		require.Error(t, err)
	}
	n, stream, err := costRouteChat([]byte(`{"messages":[{"role":"user","content":"hi"}],"max_completion_tokens":3,"stream":true}`))
	require.NoError(t, err)
	assert.Equal(t, 3, n)
	assert.True(t, stream)
	health := routeHealth{failed: map[routeHealthKey]routeFailure{}}
	route := routeHealthKey{"m", 1, "digest"}
	now := time.Unix(1000, 0)
	health.record(route, false, now.Add(-time.Second), now)
	health.record(route, true, now.Add(-2*time.Second), now.Add(time.Second))
	assert.False(t, health.available(route, now, true))
	assert.True(t, health.available(routeHealthKey{"other", 1, "digest"}, now, true))
	probe := now.Add(16 * time.Second)
	assert.True(t, health.available(route, probe, false), "shadow check does not claim the probe")
	assert.True(t, health.available(route, probe, true))
	assert.False(t, health.available(route, probe, true))
	health.record(route, true, probe, probe)
	assert.True(t, health.available(route, probe, true))
}

func TestTextRouteBoundsCoverCacheAndTierChanges(t *testing.T) {
	for _, tc := range []struct {
		expr string
		want float64
		ok   bool
	}{
		{`len <= 100 ? tier("std", p + cr * 0.1 + c) : tier("long", p * 2 + c * 3)`, 115, true},
		{`len < 100 ? tier("std", p + cr * 0.1 + c) : tier("long", p * 2 + c * 3)`, 215, true},
		{`len < 100 ? tier("short", p * 8) : tier("long", p)`, 800, true},
		{`tier("std",p+cc+cc1h+c)*(param("service_tier")=="priority"?2:1)`, 610, true},
		{`tier("std", p - cr)`, 0, false},
		{`tier("image", img * 2)`, 0, false},
	} {
		got, ok := billingexpr.TextCostUpperBound(tc.expr, 100, 5)
		assert.Equal(t, tc.ok, ok, tc.expr)
		if tc.ok {
			assert.InDelta(t, tc.want, got, 1e-12, tc.expr)
		}
	}
}

func TestSupplierChargeRoundingChangesWholeRequestCost(t *testing.T) {
	step := decimal.RequireFromString("0.000002")
	minimum := step
	v := PurchaseScenario{USDPerQuoteUSD: decimal.RequireFromString("0.4"), MinimumUSD: &minimum, IncrementUSD: &step, Rounding: "nearest"}
	for _, tc := range []struct{ quoted, want string }{{"0.000002", "0.000002"}, {"0.0000075", "0.000004"}} {
		got, ok := v.cashCost(decimal.RequireFromString(tc.quoted))
		require.True(t, ok)
		assert.Equal(t, tc.want, got.String())
	}
	v.Rounding = ""
	_, ok := v.cashCost(decimal.Zero)
	assert.False(t, ok)
}

func TestCandidateUserQuotaLuna(t *testing.T) {
	const expr = `tier("standard", p * 0.12 + c * 0.72 + cr * 0.012)`
	snap := billingexpr.BillingSnapshot{ExprString: expr, ExprHash: billingexpr.ExprHashString(expr), QuotaPerUnit: 500000, GroupRatio: 1}
	for _, tc := range []struct{ prompt, cached, output, want int }{
		{4400, 4224, 5, 38}, {3574, 3328, 5, 37}, {18, 0, 5, 3},
		{7012, 4224, 18, 199}, {6186, 3328, 5, 193}, {2630, 0, 5, 160},
		{7012, 4224, 5, 194}, {6186, 6016, 5, 48}, {2630, 2432, 5, 28},
		{3568, 3328, 5, 36}, {6569, 3328, 5, 216}, {1, 0, 0, 0},
	} {
		u := dto.Usage{PromptTokens: tc.prompt, CompletionTokens: tc.output}
		u.PromptTokensDetails.CachedTokens = tc.cached
		q := projectedTextQuota(&snap, &u, billingexpr.RequestInput{})
		require.Equal(t, &tc.want, q)
	}
	require.Nil(t, projectedTextQuota(&snap, &dto.Usage{}, billingexpr.RequestInput{}))
}

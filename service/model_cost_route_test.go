package service

import (
	"testing"
	"time"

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

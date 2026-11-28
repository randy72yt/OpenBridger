package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestChannelPricingPreviewKeepsChannelsAndRuleDimensionsSeparate(t *testing.T) {
	d := decimal.RequireFromString
	half := d("0.5")
	dimensions := []ChannelQuoteDimension{
		{ID: "standard-input", Tier: "standard", Condition: "len <= 272000", Metric: "input", Unit: "per_million_tokens"},
		{ID: "long-write", Tier: "long_context", Condition: "len > 272000", Metric: "cache_write", Unit: "per_million_tokens"},
	}
	quote := ChannelModelQuote{
		PublicModel: "luna", UpstreamModel: "supplier-luna", GroupsVerified: true,
		Dimensions: dimensions,
		SettlementGroups: []ChannelSettlementQuote{
			{Group: "A", Multiplier: &half, Costs: map[string]decimal.Decimal{"standard-input": d("2"), "long-write": d("0.4")}},
			{Group: "B", MultiplierIncluded: true, Multiplier: &half, Costs: map[string]decimal.Decimal{"standard-input": d("0.7"), "long-write": d("0.35")}},
		},
	}
	first, err := PreviewChannelPricing(ChannelPricingInput{ChannelID: 1, Currency: "USD", MarginBPS: 3000, Models: []ChannelModelQuote{quote}})
	require.NoError(t, err)
	require.Empty(t, first.Models[0].BlockedReason)
	rates := first.Models[0].Rates
	require.Len(t, rates, 2)
	require.Equal(t, dimensions[1], rates[1].Dimension)
	require.Equal(t, "A", rates[0].CostGroup)
	require.Equal(t, "1.42857143", rates[0].Sell.String())
	require.Equal(t, "B", rates[1].CostGroup)
	require.Equal(t, "0.35", rates[1].Cost.String())
	require.Equal(t, "0.5", rates[1].Sell.String())

	// The second channel has its own premium and independently verified fixed group.
	quote.UpstreamModel = "backup-luna"
	quote.SettlementGroups = []ChannelSettlementQuote{
		{Group: "C", MultiplierIncluded: true, Costs: map[string]decimal.Decimal{"standard-input": d("1.4"), "long-write": d("0")}},
	}
	second, err := PreviewChannelPricing(ChannelPricingInput{ChannelID: 2, Currency: "USD", MarginBPS: 3000, Models: []ChannelModelQuote{quote}})
	require.NoError(t, err)
	require.Equal(t, "backup-luna", second.Models[0].UpstreamModel)
	require.Equal(t, "2", second.Models[0].Rates[0].Sell.String())
	require.True(t, second.Models[0].Rates[1].Sell.IsZero(), "a verified zero is not a missing price")
	require.Equal(t, "1.42857143", first.Models[0].Rates[0].Sell.String())
}

func TestChannelPricingPreviewBlocksUnverifiedOrIncompleteQuotes(t *testing.T) {
	for _, tc := range []struct {
		name            string
		verified        bool
		bakedMultiplier bool
		costs           map[string]decimal.Decimal
		want            string
	}{
		{"directory only", false, true, nil, "unverified"},
		{"missing multiplier", true, false, nil, "multiplier missing"},
		{"missing cache price", true, true, nil, "missing or invalid cost"},
		{"unexpected dimension", true, true, map[string]decimal.Decimal{"legacy": decimal.NewFromInt(1)}, "unrecognized billing dimension"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			preview, err := PreviewChannelPricing(ChannelPricingInput{
				ChannelID: 1, Currency: "USD", MarginBPS: 3000,
				Models: []ChannelModelQuote{{
					PublicModel: "luna", UpstreamModel: "luna", GroupsVerified: tc.verified,
					Dimensions: []ChannelQuoteDimension{{ID: "read", Metric: "cache_read", Unit: "per_million_tokens"}},
					SettlementGroups: []ChannelSettlementQuote{{Group: "only-group",
						MultiplierIncluded: tc.bakedMultiplier, Costs: tc.costs}},
				}},
			})
			require.NoError(t, err)
			require.Contains(t, preview.Models[0].BlockedReason, tc.want)
			require.Empty(t, preview.Models[0].Rates)
		})
	}
}

func TestModelFallbackPreviewUsesCurrentRetailAndIndependentChannelCosts(t *testing.T) {
	truncate(t)
	const name = "fallback-preview-fixture"
	now := common.GetTimestamp()
	for _, channel := range []model.Channel{
		{Id: 51, Name: "primary", Status: common.ChannelStatusEnabled, Key: "fixture-key"},
		{Id: 52, Name: "backup", Status: common.ChannelStatusEnabled, Key: "fixture-key"},
	} {
		require.NoError(t, model.DB.Create(&channel).Error)
	}
	require.NoError(t, model.UpsertModelPricePolicy(&model.ModelPricePolicy{
		PublicModel: name, ServiceTier: "default", Enabled: true,
		PrimaryChannelID: 51, BackupChannelID: 52, MinimumMarginBPS: 1000,
	}))
	quoteFactor := 0.5
	require.NoError(t, ValidateAndImportPricingOffers([]model.UpstreamModelOffer{
		{ChannelID: 51, PublicModel: name, UpstreamModel: "primary-luna", InputCost: 2, OutputCost: 8,
			CacheReadCost: 0.1, UpstreamGroupRatio: &quoteFactor, Currency: "USD", Enabled: true,
			CollectedAt: now, ExpiresAt: now + 1200, SourceType: "api"},
		{ChannelID: 52, PublicModel: name, UpstreamModel: "backup-luna", InputCost: 6, OutputCost: 16,
			UpstreamGroupRatio: &quoteFactor, Currency: "USD", Enabled: true,
			CollectedAt: now, ExpiresAt: now + 1200, SourceType: "api"},
	}))
	base, err := model.GetModelPricingSnapshot([]string{name})
	require.NoError(t, err)
	require.NoError(t, model.UpdateModelPricing([]model.ModelPricingChange{{
		ModelName: name, ExpectedVersion: base.Entries[0].Version, Pricing: model.PricingValues{
			"billing_setting.billing_mode": "tiered_expr",
			"billing_setting.billing_expr": `len <= 100 ? tier("standard", p * 2 + c * 10 + cr * 0.2) : tier("long", p * 4 + c * 20 + cr * 0.4)`,
		},
	}}))
	before, err := model.GetModelPricingSnapshot([]string{name})
	require.NoError(t, err)

	view, err := GetModelFallbackPreview(name)
	require.NoError(t, err)
	require.Equal(t, "standard", view.SellTier)
	require.Equal(t, 2.0, *view.Sell[0].USD)
	require.Equal(t, 1.0, *view.Primary.Costs[0].USD)
	require.InDelta(t, 5000, *view.Primary.Costs[0].MarginBPS, 1)
	require.Equal(t, 3.0, *view.Backup.Costs[0].USD)
	require.Nil(t, view.Backup.Costs[2].USD, "unknown cache cost must not become zero")
	require.Contains(t, view.Primary.Blockers, "incomplete_billing_dimensions")
	require.Contains(t, view.Backup.Blockers, "below_margin_floor")
	require.Contains(t, view.Backup.Blockers, "routing_unverified")
	after, err := model.GetModelPricingSnapshot([]string{name})
	require.NoError(t, err)
	require.Equal(t, before.Entries, after.Entries)

	cal := model.UpstreamCostCalibration{
		ChannelID: 52, PublicModel: name, UpstreamModel: "previous-alias", EffectiveRatio: 0.1,
		ObservedGroup: "old-group", Source: model.PricingCalibrationSourceUpstreamLog, WindowEnd: now, Applied: true,
	}
	require.NoError(t, model.UpsertUpstreamCostCalibration(&cal))
	view, err = GetModelFallbackPreview(name)
	require.NoError(t, err)
	require.Equal(t, "policy", view.Backup.Source, "a changed upstream model invalidates calibration")
	require.Equal(t, 3.0, *view.Backup.Costs[0].USD)

	cal.UpstreamModel = "backup-luna"
	cal.Source = model.PricingCalibrationSourceManual
	require.NoError(t, model.UpsertUpstreamCostCalibration(&cal))
	view, err = GetModelFallbackPreview(name)
	require.NoError(t, err)
	require.Equal(t, "adjusted", view.Backup.Source, "manual factors are not provider settlement evidence")
	require.Empty(t, view.Backup.SettlementGroup)
	require.Contains(t, view.Backup.Blockers, "settlement_cost_unverified")
}

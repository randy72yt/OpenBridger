package service

import (
	"testing"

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

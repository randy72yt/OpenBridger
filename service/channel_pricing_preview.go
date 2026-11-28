package service

import (
	"fmt"
	"sort"
	"strings"

	"github.com/shopspring/decimal"
)

// ChannelPricingInput is a normalized, read-only input for exactly one channel.
// A catalog importer must verify key visibility and settlement groups before
// setting GroupsVerified; public catalog visibility alone cannot establish it.
type ChannelPricingInput struct {
	ChannelID int
	Currency  string
	MarginBPS int
	Models    []ChannelModelQuote
}

type ChannelModelQuote struct {
	PublicModel      string
	UpstreamModel    string
	GroupsVerified   bool
	Dimensions       []ChannelQuoteDimension
	SettlementGroups []ChannelSettlementQuote
}

// ChannelQuoteDimension identifies a price slot such as cache-write in the
// long-context tier. Condition and unit are preserved in the resulting preview.
type ChannelQuoteDimension struct {
	ID        string
	Tier      string
	Condition string
	Metric    string
	Unit      string
}

type ChannelSettlementQuote struct {
	Group string
	// Costs may already include the settlement multiplier. Otherwise use the
	// explicitly verified positive multiplier once. A nil multiplier is unknown.
	MultiplierIncluded bool
	Multiplier         *decimal.Decimal
	Costs              map[string]decimal.Decimal
}

type ChannelPricingPreview struct {
	ChannelID int
	Currency  string
	MarginBPS int
	Models    []ChannelModelPricePreview
}

type ChannelModelPricePreview struct {
	PublicModel   string
	UpstreamModel string
	Rates         []ChannelPricePreviewRate
	BlockedReason string
}

type ChannelPricePreviewRate struct {
	Dimension ChannelQuoteDimension
	CostGroup string
	Cost      decimal.Decimal
	Sell      decimal.Decimal
}

// PreviewChannelPricing computes prices without selecting a route, writing
// configuration or publishing. Each model uses its highest eligible cost per
// dimension, not a blend with a backup. If the caller has verified a fixed group
// it supplies that single group. Partial quotes never produce a sell rule.
func PreviewChannelPricing(input ChannelPricingInput) (ChannelPricingPreview, error) {
	if input.ChannelID <= 0 || input.Currency != "USD" || input.MarginBPS < 0 || input.MarginBPS >= 10_000 {
		return ChannelPricingPreview{}, fmt.Errorf("channel pricing preview requires a channel, normalized USD and margin in [0, 10000)")
	}
	result := ChannelPricingPreview{
		ChannelID: input.ChannelID, Currency: input.Currency, MarginBPS: input.MarginBPS,
		Models: make([]ChannelModelPricePreview, 0, len(input.Models)),
	}
	seen := make(map[string]bool, len(input.Models))
	retainedBPS := decimal.NewFromInt(int64(10_000 - input.MarginBPS))
	for _, quote := range input.Models {
		if strings.TrimSpace(quote.PublicModel) != quote.PublicModel || quote.PublicModel == "" || seen[quote.PublicModel] {
			return ChannelPricingPreview{}, fmt.Errorf("invalid or duplicate public model %q", quote.PublicModel)
		}
		seen[quote.PublicModel] = true
		row := ChannelModelPricePreview{PublicModel: quote.PublicModel, UpstreamModel: quote.UpstreamModel}
		row.Rates, row.BlockedReason = previewChannelModelRates(quote, retainedBPS)
		result.Models = append(result.Models, row)
	}
	sort.Slice(result.Models, func(i, j int) bool { return result.Models[i].PublicModel < result.Models[j].PublicModel })
	return result, nil
}

func previewChannelModelRates(quote ChannelModelQuote, retainedBPS decimal.Decimal) ([]ChannelPricePreviewRate, string) {
	if !quote.GroupsVerified || quote.UpstreamModel == "" || len(quote.SettlementGroups) == 0 {
		return nil, "model availability or settlement groups are unverified"
	}
	if len(quote.Dimensions) == 0 {
		return nil, "billing dimensions are missing"
	}
	dimensions := make(map[string]bool, len(quote.Dimensions))
	for _, d := range quote.Dimensions {
		if d.ID == "" || d.Metric == "" || d.Unit == "" || dimensions[d.ID] {
			return nil, "billing dimensions are invalid or ambiguous"
		}
		dimensions[d.ID] = true
	}
	groups := make(map[string]bool, len(quote.SettlementGroups))
	for _, g := range quote.SettlementGroups {
		if g.Group == "" || groups[g.Group] {
			return nil, "settlement groups are invalid or ambiguous"
		}
		groups[g.Group] = true
		if !g.MultiplierIncluded && (g.Multiplier == nil || !g.Multiplier.IsPositive()) {
			return nil, fmt.Sprintf("settlement multiplier missing for group %s", g.Group)
		}
		for id := range g.Costs {
			if !dimensions[id] {
				return nil, fmt.Sprintf("unrecognized billing dimension %s in group %s", id, g.Group)
			}
		}
	}

	rates := make([]ChannelPricePreviewRate, 0, len(quote.Dimensions))
	for _, d := range quote.Dimensions {
		rate := ChannelPricePreviewRate{Dimension: d}
		for _, g := range quote.SettlementGroups {
			cost, present := g.Costs[d.ID]
			if !present || cost.IsNegative() {
				return nil, fmt.Sprintf("missing or invalid cost for %s in group %s", d.ID, g.Group)
			}
			if !g.MultiplierIncluded {
				cost = cost.Mul(*g.Multiplier)
			}
			if rate.CostGroup == "" || cost.GreaterThan(rate.Cost) ||
				(cost.Equal(rate.Cost) && g.Group < rate.CostGroup) {
				rate.Cost, rate.CostGroup = cost, g.Group
			}
		}
		// Round the quotient upward in integer 1e-8 units so rounding never
		// reduces the requested margin. QuoRem avoids a rounded division first.
		units, remainder := rate.Cost.Shift(8).Mul(decimal.NewFromInt(10_000)).QuoRem(retainedBPS, 0)
		if remainder.IsPositive() {
			units = units.Add(decimal.NewFromInt(1))
		}
		rate.Sell = units.Shift(-8)
		rates = append(rates, rate)
	}
	return rates, ""
}

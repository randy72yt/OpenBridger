package service

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// ChannelPricingInput is a normalized, read-only input for exactly one channel.
// A catalog importer must verify key visibility and settlement groups before
// setting GroupsVerified; public catalog visibility alone cannot establish it.
type ChannelPricingInput struct {
	ChannelID int                 `json:"channel_id"`
	Currency  string              `json:"currency"`
	MarginBPS int                 `json:"margin_bps"`
	Models    []ChannelModelQuote `json:"models"`
}

type ChannelModelQuote struct {
	PublicModel    string `json:"public_model"`
	UpstreamModel  string `json:"upstream_model"`
	GroupsVerified bool   `json:"groups_verified"`
	// Units contains measured quantities expressed in the matching quote unit
	// after tier selection (e.g. 165 tokens = 0.000165 million tokens).
	// Require an explicit quantity including zero for every dimension.
	Units            map[string]decimal.Decimal `json:"units,omitempty"`
	Dimensions       []ChannelQuoteDimension    `json:"dimensions"`
	SettlementGroups []ChannelSettlementQuote   `json:"settlement_groups"`
}

// ChannelQuoteDimension identifies a price slot such as cache-write in the
// long-context tier. Condition and unit are preserved in the resulting preview.
type ChannelQuoteDimension struct {
	ID        string `json:"id"`
	Tier      string `json:"tier"`
	Condition string `json:"condition"`
	Metric    string `json:"metric"`
	Unit      string `json:"unit"`
}

type ChannelSettlementQuote struct {
	Group string `json:"group"`
	// Costs may already include the settlement multiplier. Otherwise use the
	// explicitly verified positive multiplier once. A nil multiplier is unknown.
	MultiplierIncluded bool                       `json:"multiplier_included"`
	Multiplier         *decimal.Decimal           `json:"multiplier"`
	Costs              map[string]decimal.Decimal `json:"costs"`
}

type ChannelPricingPreview struct {
	ChannelID int                        `json:"channel_id"`
	Currency  string                     `json:"currency"`
	MarginBPS int                        `json:"margin_bps"`
	Models    []ChannelModelPricePreview `json:"models"`
}

type ChannelModelPricePreview struct {
	PublicModel      string                    `json:"public_model"`
	UpstreamModel    string                    `json:"upstream_model"`
	RequestCost      *decimal.Decimal          `json:"request_cost,omitempty"`
	RequestCostGroup string                    `json:"request_cost_group,omitempty"`
	Rates            []ChannelPricePreviewRate `json:"rates"`
	BlockedReason    string                    `json:"blocked_reason"`
}

type ChannelPricePreviewRate struct {
	Dimension ChannelQuoteDimension `json:"dimension"`
	CostGroup string                `json:"cost_group"`
	Cost      decimal.Decimal       `json:"cost"`
	Sell      decimal.Decimal       `json:"sell"`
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
		if row.BlockedReason == "" && quote.Units != nil {
			if len(quote.Units) != len(quote.Dimensions) {
				row.BlockedReason = "usage dimensions are incomplete"
			} else {
				for _, d := range quote.Dimensions {
					u, ok := quote.Units[d.ID]
					if !ok || !boundedQuoteNumber(u) {
						row.BlockedReason = "usage dimension is missing or invalid"
						break
					}
				}
			}
			if row.BlockedReason == "" {
				for _, g := range quote.SettlementGroups {
					total := decimal.Zero
					for _, d := range quote.Dimensions {
						total = total.Add(g.Costs[d.ID].Mul(quote.Units[d.ID]))
					}
					if !g.MultiplierIncluded {
						total = total.Mul(*g.Multiplier)
					}
					if row.RequestCost == nil || total.GreaterThan(*row.RequestCost) || (total.Equal(*row.RequestCost) && g.Group < row.RequestCostGroup) {
						row.RequestCost = &total
						row.RequestCostGroup = g.Group
					}
				}
			}
		}
		result.Models = append(result.Models, row)
	}
	sort.Slice(result.Models, func(i, j int) bool { return result.Models[i].PublicModel < result.Models[j].PublicModel })
	return result, nil
}

// Bound decimal scale before arithmetic, including scientific-notation input
// supplied to the administrative simulation endpoint.
func boundedQuoteNumber(d decimal.Decimal) bool {
	return !d.IsNegative() && d.Exponent() >= -24 && d.Exponent() <= 18 && d.NumDigits() <= 40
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
		if !g.MultiplierIncluded && (g.Multiplier == nil || !boundedQuoteNumber(*g.Multiplier) || !g.Multiplier.IsPositive()) {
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
			if !present || !boundedQuoteNumber(cost) {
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

// ModelFallbackPreview is a comparison of the saved primary/backup policy, not
// a routing decision. Legacy upstream offers are estimates for only part of
// the bill and cannot qualify a route for automatic fallback.
type ModelFallbackPreview struct {
	Model            string                `json:"model"`
	PolicyEnabled    bool                  `json:"policy_enabled"`
	MinimumMarginBPS int                   `json:"minimum_margin_bps"`
	SellTier         string                `json:"sell_tier"`
	Sell             []FallbackPriceMetric `json:"sell"`
	Primary          FallbackChannelView   `json:"primary"`
	Backup           FallbackChannelView   `json:"backup"`
}

type FallbackPriceMetric struct {
	Metric       string   `json:"metric"`
	USD          *float64 `json:"usd"`
	MarginBPS    *float64 `json:"margin_bps,omitempty"`
	SuggestedUSD *float64 `json:"suggested_usd,omitempty"`
}

type FallbackChannelView struct {
	ChannelID       int                   `json:"channel_id"`
	Name            string                `json:"name"`
	Enabled         bool                  `json:"enabled"`
	SettlementGroup string                `json:"settlement_group"`
	Source          string                `json:"source"`
	ExpiresAt       int64                 `json:"expires_at"`
	Costs           []FallbackPriceMetric `json:"costs"`
	Blockers        []string              `json:"blockers"`
}

func GetModelFallbackPreview(name string) (ModelFallbackPreview, error) {
	view := ModelFallbackPreview{Model: name}
	var policy model.ModelPricePolicy
	err := model.DB.Where("public_model = ? AND service_tier = ?", name, "default").First(&policy).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return view, ErrFallbackPolicyMissing
	}
	if err != nil {
		return view, err
	}
	global, err := model.GlobalPricePolicy()
	if err != nil {
		return view, err
	}
	policy.ApplyGlobalDefaults(global)
	view.PolicyEnabled, view.MinimumMarginBPS = policy.Enabled, policy.MinimumMarginBPS

	prices, err := model.GetModelPricingSnapshot([]string{name})
	if err != nil {
		return view, err
	}
	if len(prices.Entries) > 0 {
		view.SellTier, view.Sell = fallbackBaseSellPrices(prices.Entries[0].Effective)
	}
	now := common.GetTimestamp()
	for _, binding := range []struct {
		id  int
		out *FallbackChannelView
	}{{policy.PrimaryChannelID, &view.Primary}, {policy.BackupChannelID, &view.Backup}} {
		out := binding.out
		out.ChannelID = binding.id
		if binding.id <= 0 {
			out.Blockers = []string{"not_configured"}
			continue
		}
		var channel model.Channel
		err := model.DB.Select("id", "name", "status").First(&channel, binding.id).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return view, err
		}
		out.Name, out.Enabled = channel.Name, channel.Status == common.ChannelStatusEnabled
		out.Blockers = []string{"routing_unverified", "incomplete_billing_dimensions"}
		if !policy.Enabled {
			out.Blockers = append(out.Blockers, "policy_disabled")
		}
		if !out.Enabled {
			out.Blockers = append(out.Blockers, "channel_disabled")
		}
		if len(view.Sell) == 0 {
			out.Blockers = append(out.Blockers, "sell_price_unavailable")
		}
		offer, err := currentOffer(name, binding.id, now)
		if errors.Is(err, ErrPricingCostInvalid) {
			out.Blockers = append(out.Blockers, "settlement_cost_unverified")
			continue
		}
		if errors.Is(err, ErrPricingOfferMissing) {
			out.Blockers = append(out.Blockers, "no_current_quote")
			continue
		}
		if err != nil {
			return view, err
		}
		out.ExpiresAt = offer.ExpiresAt
		calibration, err := model.FindUpstreamCostCalibration(offer.ChannelID, offer.PublicModel)
		if err != nil {
			return view, err
		}
		var calibrations map[string]model.UpstreamCostCalibration
		if calibration != nil && calibration.UpstreamModel == offer.UpstreamModel {
			calibrations = map[string]model.UpstreamCostCalibration{
				model.UpstreamCostCalibrationKey(offer.ChannelID, offer.PublicModel): *calibration,
			}
		}
		scale, source, ok := costMultiplierForOffer(offer, calibrations, now)
		if !ok || offer.Currency != "USD" {
			out.Blockers = append(out.Blockers, "settlement_cost_unverified")
			continue
		}
		out.Source, out.SettlementGroup = source, offer.UpstreamGroup
		if source == "calibration" {
			if calibration.Source == model.PricingCalibrationSourceUpstreamLog {
				out.SettlementGroup = calibration.ObservedGroup
			} else {
				out.SettlementGroup = ""
				out.Source = "adjusted"
			}
		}
		if (out.Source != "calibration" && out.Source != "verified_groups") || out.SettlementGroup == "" {
			out.Blockers = append(out.Blockers, "settlement_cost_unverified")
		}
		for _, metric := range []struct {
			name string
			cost float64
		}{{"input", offer.InputCost}, {"output", offer.OutputCost}, {"cache_read", offer.CacheReadCost}} {
			raw := metric.cost * scale
			point := FallbackPriceMetric{Metric: metric.name}
			// The legacy schema cannot distinguish unreported zero from free.
			if raw > 0 && validPriceNumber(raw) {
				point.USD = &raw
				if policy.Enabled && policy.TargetMarginBPS >= 0 && policy.TargetMarginBPS < 10000 {
					candidate := decimal.NewFromFloat(raw).Mul(decimal.NewFromInt(int64(10000+policy.OverheadBPS))).DivRound(decimal.NewFromInt(int64(10000-policy.TargetMarginBPS)), 16).RoundCeil(8).InexactFloat64()
					point.SuggestedUSD = &candidate
				}
				for _, sell := range view.Sell {
					if sell.Metric == point.Metric && sell.USD != nil && *sell.USD > 0 {
						bps := math.Floor((1 - raw / *sell.USD) * 10_000)
						if !math.IsInf(bps, 0) && !math.IsNaN(bps) {
							point.MarginBPS = &bps
						}
					}
				}
			}
			out.Costs = append(out.Costs, point)
		}
		for _, point := range out.Costs {
			if point.MarginBPS != nil && *point.MarginBPS < float64(policy.MinimumMarginBPS) {
				out.Blockers = append(out.Blockers, "below_margin_floor")
				break
			}
		}
	}
	return view, nil
}

var ErrFallbackPolicyMissing = errors.New("no default pricing policy is configured for this model")

// Evaluate only the base token scenario, before any OpenBridger group or plan
// adjustment. Complex or unsupported cases must not be turned into a quote.
func fallbackBaseSellPrices(values model.PricingValues) (string, []FallbackPriceMetric) {
	if _, fixed := values["ModelPrice"]; fixed {
		return "", nil
	}
	if values["billing_setting.billing_mode"] != "tiered_expr" {
		ratio, ratioOK := values["ModelRatio"].(float64)
		output, outputOK := values["CompletionRatio"].(float64)
		if !ratioOK || !outputOK || !validPriceNumber(2*ratio) || !validPriceNumber(2*ratio*output) {
			return "", nil
		}
		input, completion := 2*ratio, 2*ratio*output
		rates := []FallbackPriceMetric{{Metric: "input", USD: &input}, {Metric: "output", USD: &completion}}
		if cache, ok := values["CacheRatio"].(float64); ok && validPriceNumber(input*cache) {
			read := input * cache
			rates = append(rates, FallbackPriceMetric{Metric: "cache_read", USD: &read})
		}
		return "ratio", rates
	}
	expr, _ := values["billing_setting.billing_expr"].(string)
	if expr == "" {
		return "", nil
	}
	base, trace, err := billingexpr.RunExpr(expr, billingexpr.TokenParams{Len: 1})
	if err != nil || base != 0 {
		return "", nil
	}
	var result []FallbackPriceMetric
	for _, point := range []struct {
		name string
		args billingexpr.TokenParams
	}{{"input", billingexpr.TokenParams{P: 1, Len: 1}},
		{"output", billingexpr.TokenParams{C: 1, Len: 1}},
		{"cache_read", billingexpr.TokenParams{CR: 1, Len: 1}}} {
		rate, next, err := billingexpr.RunExpr(expr, point.args)
		if err == nil && trace.MatchedTier == next.MatchedTier && rate > 0 && validPriceNumber(rate) {
			result = append(result, FallbackPriceMetric{Metric: point.name, USD: &rate})
		}
	}
	return trace.MatchedTier, result
}

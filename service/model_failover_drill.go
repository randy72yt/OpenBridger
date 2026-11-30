package service

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/shopspring/decimal"
)

// A drill is read-only. The order is supplied by the operator and belongs to
// this public model. It never changes the gateway's active routing decisions.
type ModelFailoverDrill struct {
	EvaluatedAt          time.Time `json:"evaluated_at"`
	PublicModel          string    `json:"public_model"`
	ModelVersion         string    `json:"model_version"`
	SalesGroup           string    `json:"sales_group"`
	UserGroup            string    `json:"user_group"`
	RequiredCapabilities []string  `json:"required_capabilities"`
	Usage                dto.Usage `json:"usage"`
	// Request facts for e.g. service_tier. Do not persist request bodies.
	RequestParams map[string]any `json:"request_params"`
	Funding       string         `json:"funding"`
	PlanID        int            `json:"plan_id,omitempty"`
	// Attributable net revenue for this usage and plan in comparable USD.
	// Wallet quota face value is displayed separately.
	NetRevenueUSD   *decimal.Decimal `json:"net_revenue_usd"`
	RevenueEvidence string           `json:"revenue_evidence"`
	Candidates      []DrillCandidate `json:"candidates"`
	FailedChannels  []int            `json:"failed_channels"`
	OutputStarted   bool             `json:"output_started"`
}
type DrillCandidate struct {
	ChannelID          int      `json:"channel_id"`
	KeyRef             string   `json:"key_ref"`
	UpstreamModel      string   `json:"upstream_model"`
	ModelVersion       string   `json:"model_version"`
	CapabilityEvidence string   `json:"capability_evidence"`
	Capabilities       []string `json:"capabilities"`
	InvoiceLineID      int64    `json:"invoice_line_id"`
}
type DrillResult struct {
	Model           string            `json:"model"`
	RetailVersion   string            `json:"retail_version"`
	Quota           int               `json:"retail_quota"`
	SelectedChannel int               `json:"selected_channel,omitempty"`
	Outcome         string            `json:"outcome"`
	Candidates      []DrillAssessment `json:"candidates"`
}
type DrillAssessment struct {
	ChannelID int              `json:"channel_id"`
	Estimate  SupplierEstimate `json:"estimate"`
	Margin    *decimal.Decimal `json:"estimated_margin,omitempty"`
	Blocker   string           `json:"blocker,omitempty"`
}

func PreviewFailoverDrill(input ModelFailoverDrill) (DrillResult, error) {
	out := DrillResult{Model: input.PublicModel, Outcome: "no_qualified_channel"}
	if input.PublicModel == "" || input.ModelVersion == "" || input.SalesGroup == "" || input.UserGroup == "" || len(input.Candidates) == 0 || len(input.Candidates) > 32 || len(input.RequiredCapabilities) == 0 || (input.Funding != "wallet" && input.Funding != "subscription") {
		return out, errors.New("model version, sales group, user group, funding, required capabilities and ordered candidates are required")
	}
	var policy model.ModelPricePolicy
	if err := model.DB.Where("public_model = ? AND service_tier = ? AND enabled = ?", input.PublicModel, "default", true).First(&policy).Error; err != nil {
		return out, err
	}
	global, err := model.GlobalPricePolicy()
	if err != nil {
		return out, err
	}
	policy.ApplyGlobalDefaults(global)
	if input.Candidates[0].ChannelID != policy.PrimaryChannelID {
		return out, errors.New("first candidate must be this model's primary")
	}
	groups, err := ModelSalesInventory(input.PublicModel)
	if err != nil {
		return out, err
	}
	var group *ModelSalesGroup
	for i := range groups {
		if groups[i].Group == input.SalesGroup {
			group = &groups[i]
			break
		}
	}
	if group == nil || group.Multiplier == nil {
		return out, errors.New("sales group or billing multiplier unavailable")
	}
	if !IsUserSelectableGroup(input.UserGroup, input.SalesGroup) {
		return out, errors.New("sales group unavailable to this user group")
	}
	if input.Funding == "subscription" {
		if input.PlanID <= 0 {
			return out, errors.New("subscription scenario requires a plan")
		}
		plan, err := model.GetSubscriptionPlanById(input.PlanID)
		if err != nil {
			return out, err
		}
		// This preview evaluates the selected plan as sold to the given user group.
		// A fixed upgrade group determines pricing and rights after purchase.
		if !plan.Enabled || (plan.UpgradeGroup != "" && plan.UpgradeGroup != input.UserGroup) {
			return out, errors.New("plan unavailable for this effective user group")
		}
	}
	ratio := *group.Multiplier
	if override, ok := group.UserOverrides[input.UserGroup]; ok {
		ratio = override
	}
	retail, err := model.GetModelPricingSnapshot([]string{input.PublicModel})
	if err != nil {
		return out, err
	}
	expr, _ := retail.Entries[0].Effective["billing_setting.billing_expr"].(string)
	if expr == "" || retail.Entries[0].Effective["billing_setting.billing_mode"] != "tiered_expr" {
		return out, errors.New("scenario requires a comparable effective token pricing rule")
	}
	req, err := common.Marshal(input.RequestParams)
	if err != nil {
		return out, err
	}
	facts := billingexpr.RequestInput{Body: req, EvaluatedAt: input.EvaluatedAt}
	claude := input.Usage.UsageSemantic == "anthropic"
	amount, _, err := billingexpr.RunExprWithRequest(expr, BuildTieredTokenParams(&input.Usage, claude, billingexpr.UsedVars(expr)), facts)
	if err != nil || !validPriceNumber(amount) {
		return out, errors.New("retail rule evaluation failed")
	}
	quota, err := billingexpr.QuotaRoundStrict(amount / 1e6 * common.QuotaPerUnit * ratio)
	if err != nil {
		return out, err
	}
	out.Quota = quota
	out.RetailVersion = retail.Entries[0].Version
	if input.Usage.PromptTokensDetails.CachedTokens > 0 && !slices.Contains(input.RequiredCapabilities, "cache_read") {
		input.RequiredCapabilities = append(slices.Clone(input.RequiredCapabilities), "cache_read")
	}
	if input.Usage.PromptTokensDetails.CacheCreationTokensTotal() > 0 || input.Usage.ClaudeCacheCreation5mTokens > 0 || input.Usage.ClaudeCacheCreation1hTokens > 0 {
		if !slices.Contains(input.RequiredCapabilities, "cache_write") {
			input.RequiredCapabilities = append(slices.Clone(input.RequiredCapabilities), "cache_write")
		}
	}
	seen := map[int]bool{}
	for _, c := range input.Candidates {
		if seen[c.ChannelID] {
			return out, errors.New("duplicate channel candidate")
		}
		seen[c.ChannelID] = true
		a := DrillAssessment{ChannelID: c.ChannelID}
		switch {
		case slices.Contains(input.RequiredCapabilities, "cache_write"):
			// SupplierCharge does not retain cache-write counters for both sides yet.
			a.Blocker = "invoice_cache_write_unverified"
		case !slices.Contains(group.ChannelIDs, c.ChannelID):
			a.Blocker = "outside_group"
		case c.InvoiceLineID <= 0:
			a.Blocker = "invoice_unconfirmed"
		case c.ModelVersion != input.ModelVersion || strings.TrimSpace(c.CapabilityEvidence) == "":
			a.Blocker = "model_or_capabilities_unverified"
		default:
			for _, cap := range input.RequiredCapabilities {
				if !slices.Contains(c.Capabilities, cap) {
					a.Blocker = "capability_missing"
					break
				}
			}
		}
		if a.Blocker == "" {
			channel, err := model.GetChannelById(c.ChannelID, true)
			if err != nil {
				return out, err
			}
			name, _, mappingErr := model.ResolveChannelModel(input.PublicModel, channel.GetModelMapping())
			if mappingErr != nil || name != c.UpstreamModel || channel.ChannelInfo.IsMultiKey || supplierKeyRef(channel.Key) != c.KeyRef {
				a.Blocker = "mapping_or_key_unverified"
			}
		}
		if a.Blocker == "" {
			lines, err := ReconcileSupplierCharges(c.ChannelID, c.KeyRef, c.InvoiceLineID)
			if err != nil {
				return out, err
			}
			if len(lines) != 1 || lines[0].Match != "request_id" || lines[0].Line.UpstreamModel != c.UpstreamModel || lines[0].OBModel != input.PublicModel || lines[0].OBLogType != model.LogTypeConsume {
				a.Blocker = "invoice_unconfirmed"
			} else if lines[0].Line.PromptTokens == nil || lines[0].Line.CompletionTokens == nil || lines[0].UsageCheck == "mismatch" || (slices.Contains(input.RequiredCapabilities, "cache_read") && (lines[0].UsageCheck != "matched" || *lines[0].Line.CacheReadTokens <= 0)) {
				a.Blocker = "invoice_usage_unverified"
			} else {
				view, err := ReadSupplierCatalog(c.ChannelID, c.KeyRef, c.UpstreamModel)
				if err != nil {
					return out, fmt.Errorf("channel %d catalog: %w", c.ChannelID, err)
				}
				included := slices.ContainsFunc(view.VerifiedGroups, func(term SupplierGroupTerm) bool { return term.Group == lines[0].Line.SettlementGroup })
				if !included {
					a.Blocker = "settlement_group_unverified"
				} else {
					a.Estimate = EstimateSupplierText(view, &input.Usage, claude, &facts)
					if a.Estimate.USD == nil {
						a.Blocker = "cost_unverified"
					} else if input.NetRevenueUSD == nil || !boundedQuoteNumber(*input.NetRevenueUSD) || !input.NetRevenueUSD.IsPositive() || strings.TrimSpace(input.RevenueEvidence) == "" {
						a.Blocker = "net_revenue_unverified"
					} else {
						gross := input.NetRevenueUSD.Sub(*a.Estimate.USD)
						margin := gross.Div(*input.NetRevenueUSD)
						a.Margin = &margin
						if gross.Mul(decimal.NewFromInt(10000)).LessThan(input.NetRevenueUSD.Mul(decimal.NewFromInt(int64(policy.MinimumMarginBPS)))) {
							a.Blocker = "below_margin_floor"
						}
					}
				}
			}
		}
		if slices.Contains(input.FailedChannels, c.ChannelID) {
			a.Blocker = "simulated_failure"
		}
		out.Candidates = append(out.Candidates, a)
		if out.SelectedChannel == 0 && a.Blocker == "" && !input.OutputStarted {
			out.SelectedChannel = c.ChannelID
			out.Outcome = "scenario_eligible"
		}
	}
	if input.OutputStarted {
		out.Outcome = "response_committed"
	}
	return out, nil
}

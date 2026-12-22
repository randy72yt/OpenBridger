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
	"gorm.io/gorm"
)

// A drill is read-only. The order is supplied by the operator and belongs to
// this public model. It never changes the gateway's active routing decisions.
type ModelFailoverDrill struct {
	profileOutputLimit   int
	liveFacts            *billingexpr.RequestInput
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
	NetRevenueUSD    *decimal.Decimal `json:"net_revenue_usd"`
	RevenueEvidence  string           `json:"revenue_evidence"`
	Candidates       []DrillCandidate `json:"candidates"`
	FailedChannels   []int            `json:"failed_channels"`
	Selection        string           `json:"selection,omitempty"`
	UpstreamAccepted bool             `json:"upstream_accepted,omitempty"`
	OutcomeUnknown   bool             `json:"outcome_unknown,omitempty"`
	OutputStarted    bool             `json:"output_started"`
}

// PurchaseScenario binds a route-specific usage projection and realized purchasing
// power to its evidence. The ceiling is the approved maximum for this profile.
type PurchaseScenario struct {
	MaxOutstandingUSD   decimal.Decimal `json:"max_outstanding_usd"`
	USDPerSupplierQuota decimal.Decimal `json:"usd_per_supplier_quota"`
	// Documented bounds must include upstream-added input, caches and billable
	// output (including reasoning) across the entire approved request class.
	MaxBilledInputTokens  int              `json:"max_billed_input_tokens,omitempty"`
	MaxBilledOutputTokens int              `json:"max_billed_output_tokens,omitempty"`
	UsageLimitEvidence    string           `json:"usage_limit_evidence,omitempty"`
	Rounding              string           `json:"charge_rounding"`
	IncrementUSD          *decimal.Decimal `json:"charge_increment_usd,omitempty"`
	MinimumUSD            *decimal.Decimal `json:"minimum_charge_usd"`
	RejectionEvidence     string           `json:"uncharged_429_evidence,omitempty"`
	Usage                 dto.Usage        `json:"usage"`
	USDPerQuoteUSD        decimal.Decimal  `json:"usd_per_quote_usd"`
	CeilingUSD            decimal.Decimal  `json:"ceiling_usd"`
	Evidence              string           `json:"evidence"`
	CatalogDigest         string           `json:"catalog_digest"`
}

// Apply the supplier's verified per-request rounding in cash-equivalent USD.
func (v *PurchaseScenario) cashCost(quoted decimal.Decimal) (decimal.Decimal, bool) {
	if v.MinimumUSD == nil || !boundedQuoteNumber(*v.MinimumUSD) {
		return decimal.Zero, false
	}
	cost := quoted.Mul(v.USDPerQuoteUSD)
	switch v.Rounding {
	case "exact":
		if v.IncrementUSD != nil {
			return decimal.Zero, false
		}
	case "up", "nearest", "down":
		if v.IncrementUSD == nil || !v.IncrementUSD.IsPositive() || !boundedQuoteNumber(*v.IncrementUSD) {
			return decimal.Zero, false
		}
		n, r := cost.QuoRem(*v.IncrementUSD, 0)
		if (v.Rounding == "up" && r.IsPositive()) || (v.Rounding == "nearest" && r.Mul(decimal.NewFromInt(2)).GreaterThanOrEqual(*v.IncrementUSD)) {
			n = n.Add(decimal.NewFromInt(1))
		}
		cost = n.Mul(*v.IncrementUSD)
	default:
		return decimal.Zero, false
	}
	return decimal.Max(cost, *v.MinimumUSD), true
}

const CheapestVerified = "cheapest_verified"

type DrillCandidate struct {
	ObservationOnly    bool              `json:"observation_only,omitempty"`
	IdentityEvidence   string            `json:"identity_evidence,omitempty"`
	RouteDigest        string            `json:"route_digest,omitempty"`
	Purchase           *PurchaseScenario `json:"purchase,omitempty"`
	ChannelID          int               `json:"channel_id"`
	KeyRef             string            `json:"key_ref"`
	UpstreamModel      string            `json:"upstream_model"`
	ModelVersion       string            `json:"model_version"`
	CapabilityEvidence string            `json:"capability_evidence"`
	Capabilities       []string          `json:"capabilities"`
	InvoiceLineID      int64             `json:"invoice_line_id"`
}
type DrillResult struct {
	PrimaryChannelID int               `json:"primary_channel_id,omitempty"`
	RetailExprHash   string            `json:"retail_expr_hash"`
	GroupRatio       float64           `json:"group_ratio"`
	Model            string            `json:"model"`
	RetailVersion    string            `json:"retail_version"`
	Quota            int               `json:"retail_quota"`
	SelectedChannel  int               `json:"selected_channel,omitempty"`
	Outcome          string            `json:"outcome"`
	Candidates       []DrillAssessment `json:"candidates"`
}
type DrillAssessment struct {
	ApprovedCeilingUSD *decimal.Decimal `json:"approved_ceiling_usd,omitempty"`
	BoundUSD           *decimal.Decimal `json:"calculated_cost_bound_usd,omitempty"`
	ProjectedProfitUSD *decimal.Decimal `json:"projected_profit_usd,omitempty"`
	UserQuota          *int             `json:"estimated_user_quota,omitempty"`
	QuotaDelta         *int             `json:"user_quota_delta_from_primary,omitempty"`
	RetryRejected429   bool             `json:"-"`
	RouteDigest        string           `json:"route_digest,omitempty"`
	TransportDigest    string           `json:"-"`
	KeyRef             string           `json:"-"`
	ChannelID          int              `json:"channel_id"`
	UpstreamModel      string           `json:"upstream_model"`
	CashCostUSD        *decimal.Decimal `json:"cash_cost_usd,omitempty"`
	Estimate           SupplierEstimate `json:"estimate"`
	Margin             *decimal.Decimal `json:"estimated_margin,omitempty"`
	Blocker            string           `json:"blocker,omitempty"`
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
	if input.Selection != "" && input.Selection != CheapestVerified {
		return out, errors.New("unknown channel selection policy")
	}
	if input.Selection == "" && input.Candidates[0].ChannelID != policy.PrimaryChannelID {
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
	if len(retail.Entries) != 1 {
		return out, errors.New("retail price unavailable")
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
	if input.liveFacts != nil {
		facts = *input.liveFacts
	}
	retailVars := billingexpr.UsedVars(expr)
	claude := input.Usage.UsageSemantic == "anthropic"
	amount, _, err := billingexpr.RunExprWithRequest(expr, BuildTieredTokenParams(&input.Usage, claude, retailVars), facts)
	if err != nil || !validPriceNumber(amount) {
		return out, errors.New("retail rule evaluation failed")
	}
	quota, err := billingexpr.QuotaRoundStrict(amount / 1e6 * common.QuotaPerUnit * ratio)
	if err != nil {
		return out, err
	}
	out.GroupRatio = ratio
	out.RetailExprHash = billingexpr.ExprHashString(expr)
	out.Quota = quota
	out.RetailVersion = retail.Entries[0].Version
	snap := billingexpr.BillingSnapshot{ExprString: expr, ExprHash: out.RetailExprHash, ExprVersion: billingexpr.ExprVersion(expr), QuotaPerUnit: common.QuotaPerUnit, GroupRatio: ratio}
	var primaryQuota *int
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
		a := DrillAssessment{ChannelID: c.ChannelID, UpstreamModel: c.UpstreamModel, KeyRef: c.KeyRef}
		var verifiedChannel *model.Channel
		caps := input.RequiredCapabilities
		usage := &input.Usage
		if input.Selection == CheapestVerified {
			v := c.Purchase
			if v == nil || !boundedQuoteNumber(v.USDPerQuoteUSD) || !v.USDPerQuoteUSD.IsPositive() || !boundedQuoteNumber(v.CeilingUSD) || !v.CeilingUSD.IsPositive() || strings.TrimSpace(v.Evidence) == "" || v.CatalogDigest == "" {
				a.Blocker = "purchase_terms_unverified"
			} else {
				a.ApprovedCeilingUSD = &v.CeilingUSD
				a.RetryRejected429 = strings.TrimSpace(v.RejectionEvidence) != ""
				usage = &v.Usage
				if usage.PromptTokensDetails.CachedTokens > 0 {
					caps = append(slices.Clone(caps), "cache_read")
				}
				if usage.PromptTokensDetails.CacheCreationTokensTotal() > 0 || usage.ClaudeCacheCreation5mTokens > 0 || usage.ClaudeCacheCreation1hTokens > 0 {
					caps = append(slices.Clone(caps), "cache_write")
				}
			}
		}
		switch {
		case a.Blocker != "":
		case slices.Contains(caps, "cache_write"):
			// SupplierCharge does not retain cache-write counters for both sides yet.
			a.Blocker = "invoice_cache_write_unverified"
		// Isolated quotes use configured model/group membership below. Only enabled
		// abilities establish eligibility for actual dispatch.
		case !c.ObservationOnly && !slices.Contains(group.ChannelIDs, c.ChannelID):
			a.Blocker = "outside_group"
		case input.Selection == CheapestVerified && c.UpstreamModel != input.PublicModel && strings.TrimSpace(c.IdentityEvidence) == "":
			a.Blocker = "alias_version_unverified"
		case c.InvoiceLineID <= 0:
			a.Blocker = "invoice_unconfirmed"
		case c.ModelVersion != input.ModelVersion || strings.TrimSpace(c.CapabilityEvidence) == "":
			a.Blocker = "model_or_capabilities_unverified"
		default:
			for _, cap := range caps {
				if !slices.Contains(c.Capabilities, cap) {
					a.Blocker = "capability_missing"
					break
				}
			}
		}
		if a.Blocker == "" {
			channel, err := model.GetChannelById(c.ChannelID, true)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				a.Blocker = "channel_unavailable"
				out.Candidates = append(out.Candidates, a)
				continue
			}
			if err != nil {
				return out, err
			}
			verifiedChannel = channel
			name, _, mappingErr := model.ResolveChannelModel(input.PublicModel, channel.GetModelMapping())
			if channel.GetSetting().SupplierLedgerSource == "krill_web" {
				a.Blocker = "statement_only_evidence"
			} else if channel.Status != common.ChannelStatusEnabled && !(c.ObservationOnly && channel.Status == common.ChannelStatusManuallyDisabled) {
				a.Blocker = "channel_disabled"
			} else if c.ObservationOnly && (!slices.Contains(channel.GetModels(), input.PublicModel) || !slices.Contains(channel.GetGroups(), input.SalesGroup)) {
				a.Blocker = "channel_unavailable"
			} else if mappingErr != nil || name != c.UpstreamModel || channel.ChannelInfo.IsMultiKey || supplierKeyRef(channel.Key) != c.KeyRef {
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
			} else if lines[0].Line.PromptTokens == nil || lines[0].Line.CompletionTokens == nil || lines[0].UsageCheck == "mismatch" || (slices.Contains(caps, "cache_read") && (lines[0].UsageCheck != "matched" || lines[0].Line.CacheReadTokens == nil || *lines[0].Line.CacheReadTokens <= 0)) {
				a.Blocker = "invoice_usage_unverified"
			} else {
				view, err := ReadSupplierCatalog(c.ChannelID, c.KeyRef, c.UpstreamModel)
				if errors.Is(err, gorm.ErrRecordNotFound) {
					a.Blocker = "catalog_unavailable"
					out.Candidates = append(out.Candidates, a)
					continue
				}
				if err != nil {
					return out, fmt.Errorf("channel %d catalog: %w", c.ChannelID, err)
				}
				a.RouteDigest, err = routeDigest(verifiedChannel, view.VerifiedGroups)
				if err != nil {
					return out, err
				}
				a.TransportDigest, err = routeDigest(verifiedChannel, nil)
				if err != nil {
					return out, err
				}
				included := slices.ContainsFunc(view.VerifiedGroups, func(term SupplierGroupTerm) bool { return term.Group == lines[0].Line.SettlementGroup })
				if c.RouteDigest != "" && c.RouteDigest != a.RouteDigest {
					a.Blocker = "route_terms_changed"
				} else if input.Selection == CheapestVerified && c.Purchase.CatalogDigest != view.Digest {
					a.Blocker = "catalog_changed"
				} else if !included {
					a.Blocker = "settlement_group_unverified"
				} else if input.Selection == CheapestVerified && usage.PromptTokensDetails.CachedTokens == 0 && !view.supportsZeroCacheProjection(lines[0], retailVars["cr"]) {
					a.Blocker = "invoice_usage_unverified"
				} else {
					a.Estimate = EstimateSupplierText(view, usage, usage.UsageSemantic == "anthropic", &facts)
					// If cache reads affect retail pricing, require comparable cache
					// evidence before displaying a per-route quota projection.
					if input.Selection == CheapestVerified && (!retailVars["cr"] || lines[0].UsageCheck == "matched") {
						a.UserQuota = projectedTextQuota(&snap, usage, facts)
						if c.ChannelID == policy.PrimaryChannelID {
							primaryQuota = a.UserQuota
						}
					}
					a.assessEconomics(input, c, view, lines[0].Line, int64(policy.MinimumMarginBPS))
				}
			}
		}
		if c.ObservationOnly && a.Blocker == "" {
			a.Blocker = "observation_only"
		}
		if slices.Contains(input.FailedChannels, c.ChannelID) {
			a.Blocker = "simulated_failure"
		}
		out.Candidates = append(out.Candidates, a)
	}
	if input.Selection == CheapestVerified {
		out.PrimaryChannelID = policy.PrimaryChannelID
		for i := range out.Candidates {
			c := &out.Candidates[i]
			if primaryQuota != nil && c.UserQuota != nil {
				c.QuotaDelta = common.GetPointer(*c.UserQuota - *primaryQuota)
			}
		}
		// Stable ordering makes approved candidate order the tie breaker.
		slices.SortStableFunc(out.Candidates, func(a, b DrillAssessment) int {
			if a.Blocker != "" && b.Blocker != "" {
				return 0
			}
			if a.Blocker != "" {
				return 1
			}
			if b.Blocker != "" {
				return -1
			}
			return a.CashCostUSD.Cmp(*b.CashCostUSD)
		})
	}
	switch {
	case input.OutputStarted:
		out.Outcome = "response_committed"
	case input.UpstreamAccepted:
		out.Outcome = "upstream_accepted"
	case input.OutcomeUnknown:
		out.Outcome = "upstream_outcome_unknown"
	default:
		for _, a := range out.Candidates {
			if a.Blocker == "" {
				out.SelectedChannel = a.ChannelID
				out.Outcome = "scenario_eligible"
				break
			}
		}
	}
	return out, nil
}

// Procurement can be measured before a customer's payment is attributable.
// Only the margin assessment can make a measured candidate executable.
func (a *DrillAssessment) assessEconomics(input ModelFailoverDrill, candidate DrillCandidate, view CatalogObservation, invoice model.SupplierCharge, floorBPS int64) {
	if a.Estimate.USD == nil {
		a.Blocker = "cost_unverified"
		return
	}
	cost := *a.Estimate.USD
	risk := cost
	if input.Selection == CheapestVerified {
		var ok bool
		cost, ok = candidate.Purchase.cashCost(cost)
		if !ok {
			a.Blocker = "charge_rounding_unverified"
			return
		}
		risk = candidate.Purchase.CeilingUSD
	}
	revenue := input.NetRevenueUSD
	validRevenue := revenue != nil && boundedQuoteNumber(*revenue) && revenue.IsPositive() && strings.TrimSpace(input.RevenueEvidence) != ""
	if input.Selection == CheapestVerified || validRevenue {
		a.CashCostUSD = &cost
	}
	if input.Selection == CheapestVerified && validRevenue {
		profit := revenue.Sub(cost)
		a.ProjectedProfitUSD = &profit
	}
	if cost.GreaterThan(risk) {
		a.Blocker = "purchase_ceiling_exceeded"
		return
	}
	if input.profileOutputLimit > 0 {
		a.BoundUSD = candidate.Purchase.textCostBound(view, invoice, input.profileOutputLimit)
		if a.BoundUSD == nil {
			a.Blocker = "usage_bound_unverified"
			return
		}
		if a.BoundUSD.GreaterThan(risk) {
			a.Blocker = "purchase_ceiling_exceeded"
			return
		}
	}
	if !validRevenue {
		a.Blocker = "net_revenue_unverified"
		return
	}
	gross := revenue.Sub(risk)
	margin := gross.Div(*revenue)
	a.Margin = &margin
	if gross.Mul(decimal.NewFromInt(10000)).LessThan(revenue.Mul(decimal.NewFromInt(floorBPS))) {
		a.Blocker = "below_margin_floor"
	}
}

// This is an admission bound, separate from the likely cost used for ranking.
func (v *PurchaseScenario) textCostBound(view CatalogObservation, invoice model.SupplierCharge, outputLimit int) *decimal.Decimal {
	claude := v.Usage.UsageSemantic == dto.BillingUsageSemanticAnthropic
	params := BuildTieredTokenParams(&v.Usage, claude, nil)
	maxInput := float64(v.MaxBilledInputTokens)
	if len(view.Prices) != 1 || strings.TrimSpace(v.UsageLimitEvidence) == "" ||
		maxInput <= 0 || max(params.Len, params.CR, params.CC, params.CC1h) > maxInput ||
		v.MaxBilledOutputTokens < max(outputLimit, v.Usage.CompletionTokens) {
		return nil
	}
	if invoice.PromptTokens == nil || invoice.CompletionTokens == nil || *invoice.CompletionTokens > float64(v.MaxBilledOutputTokens) {
		return nil
	}
	invoiceInput := *invoice.PromptTokens
	if invoice.CacheReadTokens != nil {
		if *invoice.CacheReadTokens > maxInput {
			return nil
		}
		if claude {
			invoiceInput += *invoice.CacheReadTokens
		}
	}
	if invoiceInput > maxInput {
		return nil
	}
	item := view.Prices[0]
	factor, _, ok := view.highestVerifiedMultiplier()
	if !ok || item.QuotaType != 0 {
		return nil
	}
	var raw float64
	switch item.BillingMode {
	case "tiered_expr":
		raw, ok = billingexpr.TextCostUpperBound(sanitizeUpstreamTokenExpr(item.BillingExpr), v.MaxBilledInputTokens, v.MaxBilledOutputTokens)
		if !ok {
			return nil
		}
	case "", "ratio":
		// Without an explicit price a dimension cannot be bounded.
		inputRate := 1.0
		for _, rate := range []*float64{item.CacheRatio, item.CacheCreationRatio, item.CacheCreation1hRatio} {
			if rate == nil || !validPriceNumber(*rate) {
				return nil
			}
			inputRate += *rate
		}
		raw = (float64(v.MaxBilledInputTokens)*inputRate + float64(v.MaxBilledOutputTokens)*item.CompletionRatio) * item.ModelRatio * 2
	default:
		return nil
	}
	if !validPriceNumber(raw) {
		return nil
	}
	cash, ok := v.cashCost(decimal.NewFromFloat(raw).Mul(decimal.NewFromFloat(factor)).Shift(-6))
	if !ok {
		return nil
	}
	return &cash
}

// projectedTextQuota evaluates a candidate's own usage with OB's retail terms.
// A verified zero charge differs from a missing or unusable usage projection.
func projectedTextQuota(snap *billingexpr.BillingSnapshot, raw *dto.Usage, facts billingexpr.RequestInput) *int {
	u := effectiveBillingUsage(raw)
	if u == nil {
		return nil
	}
	d := u.PromptTokensDetails
	claude := u.UsageSemantic == dto.BillingUsageSemanticAnthropic
	if u.PromptTokens < 0 || u.CompletionTokens < 0 || d.CachedTokens < 0 || d.CacheWriteTokens < 0 || d.CachedCreationTokens < 0 || u.ClaudeCacheCreation5mTokens < 0 || u.ClaudeCacheCreation1hTokens < 0 || (!claude && d.CachedTokens > u.PromptTokens) {
		return nil
	}
	// These approvals cover text only. Media and tools have additional
	// settlement paths, and a partial preview would understate the charge.
	if d.AudioTokens != 0 || d.ImageTokens != 0 || u.CompletionTokenDetails.AudioTokens != 0 || u.CompletionTokenDetails.ImageTokens != 0 {
		return nil
	}
	if u.PromptTokens == 0 && u.CompletionTokens == 0 && !(claude && (d.CachedTokens > 0 || u.ClaudeCacheCreation5mTokens > 0 || u.ClaudeCacheCreation1hTokens > 0)) {
		return nil
	}
	params := BuildTieredTokenParams(u, claude, billingexpr.UsedVars(snap.ExprString))
	result, err := billingexpr.ComputeTieredQuotaWithRequest(snap, params, facts)
	if err != nil || result.Clamp != nil || !validPriceNumber(result.ActualQuotaBeforeGroup) {
		return nil
	}
	return &result.ActualQuotaAfterGroup
}

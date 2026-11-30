package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
)

// An approval is scoped to one request class, one sales group and one funding
// source. NetRevenueUSD is the evidenced lower bound for the whole class,
// including the shortest response. Each candidate ceiling covers the full class.
type CostRouteProfile struct {
	ModelFailoverDrill
	PaidReceipt     *model.PaymentReceipt `json:"paid_plan_receipt,omitempty"`
	ScheduledQuota  int64                 `json:"scheduled_plan_quota,omitempty"`
	MinBodyBytes    int64                 `json:"min_body_bytes"`
	MaxBodyBytes    int64                 `json:"max_body_bytes"`
	MinOutputTokens int                   `json:"min_output_tokens,omitempty"`
	MaxOutputTokens int                   `json:"max_output_tokens"`
	Stream          bool                  `json:"stream"`
	RetailVersion   string                `json:"retail_version"`
	RetailExprHash  string                `json:"retail_expr_hash"`
	GroupRatio      *float64              `json:"group_ratio"`
}
type CostRoutePolicy struct {
	Version   string             `json:"version"`
	Mode      string             `json:"mode"`
	ExpiresAt int64              `json:"expires_at"`
	Profiles  []CostRouteProfile `json:"profiles"`
}

// Initialized once before the HTTP server starts.
var costRoutes CostRoutePolicy

func LoadCostRoutes(path string) error {
	if path == "" {
		costRoutes = CostRoutePolicy{}
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	const maxSize = 4 << 20
	b, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if err != nil {
		return err
	}
	var cfg CostRoutePolicy
	if len(b) > maxSize || common.Unmarshal(b, &cfg) != nil {
		return errors.New("invalid cost routing policy file")
	}
	if err := cfg.validate(); err != nil {
		return err
	}
	costRoutes = cfg
	return nil
}
func (cfg *CostRoutePolicy) validate() error {
	if cfg.Version == "" || (cfg.Mode != "active" && cfg.Mode != "shadow") || cfg.ExpiresAt <= 0 || len(cfg.Profiles) == 0 || len(cfg.Profiles) > 256 {
		return errors.New("missing cost routing version, mode, expiry or profiles")
	}
	limits := map[struct {
		model   string
		channel int
	}]int64{}
	for i, p := range cfg.Profiles {
		switch {
		case p.PublicModel == "" || p.ModelVersion == "" || p.UserGroup == "" || p.SalesGroup == "":
			return fmt.Errorf("model, version and groups required in profile %d", i)
		case (p.Funding != "wallet" && p.Funding != "subscription") || (p.Funding == "wallet" && p.PlanID != 0) || (p.Funding == "subscription" && p.PlanID <= 0):
			return fmt.Errorf("invalid funding source or plan in profile %d", i)
		case p.Funding == "subscription" && (p.PaidReceipt == nil || model.NewPaymentReceipt(p.PaidReceipt.Amount, p.PaidReceipt.Currency) == nil || p.ScheduledQuota <= 0):
			return fmt.Errorf("verified receipt cohort and term allowance required for profile %d", i)
		case p.RetailVersion == "" || p.RetailExprHash == "" || p.GroupRatio == nil || !validPriceNumber(*p.GroupRatio) || *p.GroupRatio <= 0:
			return fmt.Errorf("unverified retail terms in profile %d", i)
		case p.MinBodyBytes < 0 || p.MaxBodyBytes < max(1, p.MinBodyBytes) || p.MaxBodyBytes > 4<<20 || p.MinOutputTokens < 0 || p.MaxOutputTokens < max(1, p.MinOutputTokens):
			return fmt.Errorf("invalid request limits in profile %d", i)
		case len(p.Candidates) == 0 || len(p.Candidates) > 32 || len(p.RequiredCapabilities) == 0:
			return fmt.Errorf("model capabilities and candidates required in profile %d", i)
		case p.NetRevenueUSD == nil && (cfg.Mode != "shadow" || strings.TrimSpace(p.RevenueEvidence) != ""):
			return fmt.Errorf("missing attributable net revenue in profile %d", i)
		case p.NetRevenueUSD != nil && (!boundedQuoteNumber(*p.NetRevenueUSD) || !p.NetRevenueUSD.IsPositive() || strings.TrimSpace(p.RevenueEvidence) == ""):
			return fmt.Errorf("unverified net revenue in profile %d", i)
		}
		for _, prior := range cfg.Profiles[:i] {
			if prior.PublicModel == p.PublicModel && prior.UserGroup == p.UserGroup && prior.SalesGroup == p.SalesGroup && prior.Funding == p.Funding && prior.PlanID == p.PlanID && prior.Stream == p.Stream && prior.MinBodyBytes <= p.MaxBodyBytes && p.MinBodyBytes <= prior.MaxBodyBytes && prior.MinOutputTokens <= p.MaxOutputTokens && p.MinOutputTokens <= prior.MaxOutputTokens {
				return fmt.Errorf("overlapping approved request ranges for %s", p.PublicModel)
			}
		}
		seen := map[int]bool{}
		for _, v := range p.Candidates {
			if cfg.Mode == "active" && v.ObservationOnly {
				return errors.New("observation-only channel requires a new routing approval")
			}
			if v.ChannelID <= 0 || seen[v.ChannelID] || len(v.KeyRef) != 64 || v.InvoiceLineID <= 0 || v.Purchase == nil || len(v.Purchase.CatalogDigest) != 64 || len(v.RouteDigest) != 64 || v.ModelVersion != p.ModelVersion || v.UpstreamModel == "" {
				return fmt.Errorf("invalid cost routing candidate for %q", p.PublicModel)
			}
			if cfg.Mode == "active" && !(v.Purchase.MaxOutstandingUSD.IsZero() && v.Purchase.USDPerSupplierQuota.IsZero()) {
				limit, ok := budgetNano(v.Purchase.MaxOutstandingUSD, false)
				if !ok || !boundedQuoteNumber(v.Purchase.USDPerSupplierQuota) || !v.Purchase.USDPerSupplierQuota.IsPositive() {
					return fmt.Errorf("missing outstanding budget or supplier quota conversion in profile %d", i)
				}
				key := struct {
					model   string
					channel int
				}{p.PublicModel, v.ChannelID}
				if old, found := limits[key]; found && old != limit {
					return fmt.Errorf("inconsistent model/channel outstanding budget in profile %d", i)
				}
				limits[key] = limit
			}
			seen[v.ChannelID] = true
		}
	}
	return nil
}

type CostRouteDecision struct {
	PrimaryChannelID int   `json:"primary_channel_id,omitempty"`
	Attempts         []int `json:"prior_attempts,omitempty"`
	healthKey        routeHealthKey
	startedAt        time.Time
	reservationID    string
	retryRejected429 bool
	Version          string            `json:"version"`
	Mode             string            `json:"mode"`
	Outcome          string            `json:"outcome"`
	RetailVersion    string            `json:"retail_version,omitempty"`
	SelectedChannel  int               `json:"selected_channel,omitempty"`
	Candidates       []DrillAssessment `json:"candidates,omitempty"`
}

func (cfg *CostRoutePolicy) manages(name string) bool {
	for _, p := range cfg.Profiles {
		if p.PublicModel == name {
			return true
		}
	}
	return false
}

// Reject extensions with unpriced capabilities. The initial live adapter only
// covers text chat. All other protocols keep their own relay paths.
func costRouteChat(body []byte) (int, bool, error) {
	var fields map[string]json.RawMessage
	if err := common.Unmarshal(body, &fields); err != nil {
		return 0, false, err
	}
	for k := range fields {
		switch k {
		case "model", "messages", "max_tokens", "max_completion_tokens", "stream":
		default:
			return 0, false, errors.New("request feature outside approved profile")
		}
	}
	var messages []map[string]json.RawMessage
	if common.Unmarshal(fields["messages"], &messages) != nil || len(messages) == 0 {
		return 0, false, errors.New("missing text messages")
	}
	for _, msg := range messages {
		var content, role string
		if len(msg) != 2 || common.Unmarshal(msg["content"], &content) != nil || string(msg["content"]) == "null" || common.Unmarshal(msg["role"], &role) != nil || (role != "user" && role != "assistant" && role != "system" && role != "developer") {
			return 0, false, errors.New("request requires an unverified capability")
		}
	}
	raw := fields["max_tokens"]
	if second := fields["max_completion_tokens"]; second != nil {
		if raw != nil {
			return 0, false, errors.New("ambiguous output limit")
		}
		raw = second
	}
	var n int
	var stream bool
	if common.Unmarshal(raw, &n) != nil || n <= 0 {
		return 0, false, errors.New("verified routing requires an explicit output limit")
	}
	if raw := fields["stream"]; raw != nil && (string(raw) == "null" || common.Unmarshal(raw, &stream) != nil) {
		return 0, false, errors.New("invalid stream flag")
	}
	return n, stream, nil
}

// Bind operational identity to the approved terms. Only the digest leaves the
// server; config, overrides and credentials are never written to decision logs.
func routeDigest(ch *model.Channel, scope []SupplierGroupTerm) (string, error) {
	b, err := common.Marshal([]any{ch.Type, ch.GetBaseURL(), ch.Other, ch.OtherSettings, ch.Setting, ch.GetModelMapping(), ch.ParamOverride, ch.HeaderOverride, ch.OpenAIOrganization, ch.StatusCodeMapping, scope})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func EvaluateCostRoute(ctx *gin.Context, info *relaycommon.RelayInfo) (*model.Channel, bool, error) {
	cfg := &costRoutes
	if !cfg.manages(info.OriginModelName) || ctx.Request.Method != http.MethodPost || ctx.Request.URL.Path != "/v1/chat/completions" {
		return nil, false, nil
	}
	active := cfg.Mode == "active"
	decision := &CostRouteDecision{Version: cfg.Version, Mode: cfg.Mode, Outcome: "no_qualified_channel"}
	for _, str := range ctx.GetStringSlice("use_channel") {
		if id, err := strconv.Atoi(str); err == nil {
			decision.Attempts = append(decision.Attempts, id)
		}
	}
	ctx.Set("cost_route_decision", decision)
	block := func(reason string) (*model.Channel, bool, error) {
		decision.Outcome = reason
		if !active {
			return nil, false, nil
		}
		return nil, true, errors.New("no verified purchase route: " + reason)
	}
	if time.Now().Unix() >= cfg.ExpiresAt {
		return block("policy_expired")
	}
	if ctx.Request.URL.RawQuery != "" || (info.BillingModelName != "" && info.BillingModelName != info.OriginModelName) {
		return block("request_outside_approved_profile")
	}
	if affinity, ok := getChannelAffinityMeta(ctx); ok && len(affinity.ParamTemplate) > 0 {
		return block("affinity_override_unverified")
	}
	storage, err := common.GetBodyStorage(ctx)
	if err != nil || storage.Size() > 4<<20 {
		return block("request_outside_approved_profile")
	}
	body, err := storage.Bytes()
	if err != nil {
		return block("request_unavailable")
	}
	limit, stream, err := costRouteChat(body)
	if err != nil {
		return block("request_outside_approved_profile")
	}
	var profile *CostRouteProfile
	for i := range cfg.Profiles {
		p := &cfg.Profiles[i]
		if p.PublicModel != info.OriginModelName || p.UserGroup != info.UserGroup || p.SalesGroup != info.UsingGroup || p.Funding != info.BillingSource || p.PlanID != info.SubscriptionPlanId || p.Stream != stream || limit < p.MinOutputTokens || limit > p.MaxOutputTokens || storage.Size() < p.MinBodyBytes || storage.Size() > p.MaxBodyBytes {
			continue
		}
		if profile != nil {
			return block("ambiguous_approved_profile")
		}
		profile = p
	}
	if profile == nil {
		return block("no_approved_profile")
	}
	if profile.Funding == "subscription" {
		order, err := subscriptionOrderForInstance(info.SubscriptionId, info.UserId)
		if err != nil || order == nil || order.PlanId != profile.PlanID || order.ScheduledTermQuota == nil || *order.ScheduledTermQuota != profile.ScheduledQuota || order.PaymentProvider == model.PaymentProviderBalance || order.PaymentMethod == model.PaymentMethodBalance {
			return block("plan_receipt_unverified")
		}
		receipt := subscriptionOrderReceipt(order)
		if receipt == nil || profile.PaidReceipt == nil || *receipt != *profile.PaidReceipt {
			return block("plan_receipt_unverified")
		}
	}
	snap := info.TieredBillingSnapshot
	if snap == nil || snap.ExprHash != profile.RetailExprHash || snap.GroupRatio != *profile.GroupRatio {
		return block("retail_terms_changed")
	}
	input := profile.costDrill(time.Now())
	input.OutputStarted = ctx.Writer.Written()
	input.liveFacts = info.BillingRequestInput
	if input.liveFacts == nil {
		return block("request_facts_missing")
	}
	result, err := PreviewFailoverDrill(input)
	if err != nil {
		return block("evaluation_unavailable")
	}
	decision.RetailVersion = result.RetailVersion
	decision.PrimaryChannelID = result.PrimaryChannelID
	decision.Candidates = result.Candidates
	if result.RetailVersion != profile.RetailVersion || result.GroupRatio != *profile.GroupRatio || result.RetailExprHash != profile.RetailExprHash {
		return block("retail_version_changed")
	}
	if result.SelectedChannel == 0 {
		return block(result.Outcome)
	}
	pin, pinned, _ := GetChannelConstraints(ctx).ResolvedPin()
	for i := range result.Candidates {
		a := &result.Candidates[i]
		if a.Blocker != "" {
			continue
		}
		if slices.Contains(decision.Attempts, a.ChannelID) {
			a.Blocker = "previous_attempt"
			continue
		}
		if pinned && pin.ChannelId != a.ChannelID {
			a.Blocker = "channel_pinned"
			continue
		}
		ch, err := model.CacheGetChannel(a.ChannelID)
		if err != nil || ch == nil || ch.Status != common.ChannelStatusEnabled || ch.ChannelInfo.IsMultiKey || !model.IsChannelEnabledForGroupModel(info.UsingGroup, info.OriginModelName, ch.Id) {
			a.Blocker = "channel_unavailable"
			continue
		}
		ok, _ := model.ChannelSatisfiesFilters(ch, info.OriginModelName, GetChannelConstraints(ctx).Filters)
		if !ok {
			a.Blocker = "request_filter_mismatch"
			continue
		}
		// The relay uses the cached channel. Require the same transport, mapping and
		// key that were verified against the database, including during cache lag.
		digest, err := routeDigest(ch, nil)
		if err != nil || digest != a.TransportDigest || supplierKeyRef(ch.Key) != a.KeyRef {
			a.Blocker = "channel_cache_changed"
			continue
		}
		key := routeHealthKey{info.OriginModelName, ch.Id, a.RouteDigest}
		startedAt := time.Now()
		if !purchaseHealth.available(key, startedAt, active) {
			a.Blocker = "route_cooling_down"
			continue
		}
		if active {
			candidate := slices.IndexFunc(profile.Candidates, func(v DrillCandidate) bool { return v.ChannelID == ch.Id })
			if candidate < 0 || a.BoundUSD == nil {
				return block("usage_bound_unverified")
			}
			if profile.Candidates[candidate].Purchase.MaxOutstandingUSD.IsZero() {
				a.Blocker = "outstanding_terms_unverified"
				continue
			}
			hold, err := reserveCostAttempt(info, ch.Id, profile.Candidates[candidate], *a.BoundUSD)
			if errors.Is(err, model.ErrSupplierBudget) {
				a.Blocker = "outstanding_budget_exhausted"
				continue
			}
			if err != nil {
				return block("outstanding_budget_unavailable")
			}
			decision.reservationID = hold
		}
		decision.healthKey = key
		decision.startedAt = startedAt
		decision.retryRejected429 = a.RetryRejected429
		decision.SelectedChannel = ch.Id
		decision.Outcome = "scenario_eligible"
		return ch, active, nil
	}
	return block("no_qualified_channel")
}

func ActiveCostRoute(ctx *gin.Context) bool {
	v, _ := ctx.Get("cost_route_decision")
	d, _ := v.(*CostRouteDecision)
	return d != nil && d.Mode == "active"
}

// ApprovedCostRoutePreviews evaluates the same stored scenarios the relay uses.
// Only aggregate economic data and route identifiers are exposed to the admin UI.
type CostProfilePreview struct {
	SalesGroup      string `json:"sales_group"`
	UserGroup       string `json:"user_group"`
	Funding         string `json:"funding"`
	PlanID          int    `json:"plan_id,omitempty"`
	Stream          bool   `json:"stream"`
	MinBytes        int64  `json:"min_bytes"`
	MaxBytes        int64  `json:"max_bytes"`
	MinOutputTokens int    `json:"min_output_tokens,omitempty"`
	MaxOutputTokens int    `json:"max_output_tokens"`
	ExpiresAt       int64  `json:"expires_at"`
	CostRouteDecision
}

func ApprovedCostRoutePreviews(name string) []CostProfilePreview {
	var rows []CostProfilePreview
	for _, p := range costRoutes.Profiles {
		if p.PublicModel != name {
			continue
		}
		row := CostProfilePreview{SalesGroup: p.SalesGroup, UserGroup: p.UserGroup, Funding: p.Funding, PlanID: p.PlanID, Stream: p.Stream, MinBytes: p.MinBodyBytes, MaxBytes: p.MaxBodyBytes, MinOutputTokens: p.MinOutputTokens, MaxOutputTokens: p.MaxOutputTokens, ExpiresAt: costRoutes.ExpiresAt, CostRouteDecision: CostRouteDecision{Version: costRoutes.Version, Mode: costRoutes.Mode}}
		input := p.costDrill(time.Now())
		if input.EvaluatedAt.Unix() >= costRoutes.ExpiresAt {
			row.Outcome = "policy_expired"
		} else {
			result, err := PreviewFailoverDrill(input)
			switch {
			case err != nil:
				row.Outcome = "evaluation_unavailable"
			case result.RetailVersion != p.RetailVersion || result.GroupRatio != *p.GroupRatio || result.RetailExprHash != p.RetailExprHash:
				row.Outcome = "retail_terms_changed"
			default:
				row.Outcome = result.Outcome
				row.PrimaryChannelID = result.PrimaryChannelID
				row.Candidates = result.Candidates
				row.SelectedChannel = result.SelectedChannel
				row.RetailVersion = result.RetailVersion
			}
		}
		rows = append(rows, row)
	}
	return rows
}
func (p *CostRouteProfile) costDrill(now time.Time) ModelFailoverDrill {
	input := p.ModelFailoverDrill
	input.profileOutputLimit = p.MaxOutputTokens
	input.Selection = CheapestVerified
	input.OutputStarted = false
	input.UpstreamAccepted = false
	input.OutcomeUnknown = false
	input.FailedChannels = nil
	input.EvaluatedAt = now
	input.RequiredCapabilities = append([]string{"text"}, input.RequiredCapabilities...)
	if p.Stream {
		input.RequiredCapabilities = append(input.RequiredCapabilities, "stream")
	}
	return input
}

type routeHealthKey struct {
	model       string
	channel     int
	routeDigest string
}
type routeFailure struct {
	failedAt  time.Time
	nextProbe time.Time
	delay     time.Duration
}
type routeHealth struct {
	sync.Mutex
	failed map[routeHealthKey]routeFailure
}

var purchaseHealth = routeHealth{failed: make(map[routeHealthKey]routeFailure)}

func (h *routeHealth) available(key routeHealthKey, now time.Time, claim bool) bool {
	h.Lock()
	defer h.Unlock()
	f, ok := h.failed[key]
	if !ok {
		return true
	}
	if now.Before(f.nextProbe) {
		return false
	}
	if claim {
		f.nextProbe = now.Add(f.delay)
		h.failed[key] = f
	}
	return true
}
func (h *routeHealth) record(key routeHealthKey, success bool, startedAt, now time.Time) {
	h.Lock()
	defer h.Unlock()
	prior := h.failed[key]
	// An in-flight request predating the incident cannot establish recovery.
	if startedAt.Before(prior.failedAt) {
		return
	}
	if success {
		delete(h.failed, key)
		return
	}
	d := 2 * prior.delay
	if d == 0 {
		d = 15 * time.Second
	}
	if d > 2*time.Minute {
		d = 2 * time.Minute
	}
	h.failed[key] = routeFailure{failedAt: now, nextProbe: now.Add(d), delay: d}
}

// Called only on the managed relay path, after an actual transport outcome.
// Ambiguous failures may cool the route for new requests, but cannot authorize
// replaying the request that encountered that failure.
func RecordCostRouteOutcome(c *gin.Context, success bool, status int) {
	v, _ := c.Get("cost_route_decision")
	d, _ := v.(*CostRouteDecision)
	if d == nil || d.Mode != "active" || d.SelectedChannel == 0 {
		return
	}
	if !success && CostRouteRetrySafe(c) {
		ReleaseUndispatchedCostRoute(c)
	}
	if success || status == 429 || status >= 500 || c.GetBool("cost_route_dial_failed") {
		purchaseHealth.record(d.healthKey, success, d.startedAt, time.Now())
	}
}
func CostRouteRetrySafe(c *gin.Context) bool {
	v, _ := c.Get("cost_route_decision")
	d, _ := v.(*CostRouteDecision)
	return d != nil && (c.GetBool("cost_route_dial_failed") || (d.retryRejected429 && c.GetInt("cost_route_upstream_status") == 429))
}

// PrepareCostRouteProposal fills volatile bindings from current OB records.
// A mismatched existing binding requires review before replacing that approval.
type CostRouteProposal struct {
	PreviousVersion string          `json:"previous_version"`
	Policy          CostRoutePolicy `json:"policy"`
	Reviews         []DrillResult   `json:"reviews"`
}

func PrepareCostRouteProposal(cfg CostRoutePolicy) (CostRouteProposal, error) {
	out := CostRouteProposal{PreviousVersion: costRoutes.Version}
	if len(cfg.Profiles) == 0 || len(cfg.Profiles) > 256 || cfg.ExpiresAt <= time.Now().Unix() {
		return out, errors.New("unexpired proposal with 1–256 scenarios required")
	}
	cfg.Mode = "shadow"
	for i := range cfg.Profiles {
		p := &cfg.Profiles[i]
		if len(p.Candidates) == 0 || len(p.Candidates) > 32 {
			return out, errors.New("1–32 candidates per scenario required")
		}
		for j := range p.Candidates {
			c := &p.Candidates[j]
			if c.Purchase == nil {
				return out, errors.New("purchase evidence required for each candidate")
			}
			ch, err := model.GetChannelById(c.ChannelID, true)
			if err != nil {
				return out, err
			}
			if ch.Status == common.ChannelStatusManuallyDisabled {
				c.ObservationOnly = true
			}
			mapped, _, err := model.ResolveChannelModel(p.PublicModel, ch.GetModelMapping())
			if err != nil || ch.ChannelInfo.IsMultiKey || (c.UpstreamModel != "" && c.UpstreamModel != mapped) {
				return out, fmt.Errorf("verify channel %d mapping and single key", c.ChannelID)
			}
			key := supplierKeyRef(ch.Key)
			if c.KeyRef != "" && c.KeyRef != key {
				return out, fmt.Errorf("channel %d key changed", c.ChannelID)
			}
			c.KeyRef = key
			c.UpstreamModel = mapped
			view, err := ReadSupplierCatalog(ch.Id, key, mapped)
			if err != nil {
				return out, err
			}
			if c.Purchase.CatalogDigest != "" && c.Purchase.CatalogDigest != view.Digest {
				return out, fmt.Errorf("channel %d catalog changed", ch.Id)
			}
			c.Purchase.CatalogDigest = view.Digest
		}
		result, err := PreviewFailoverDrill(p.costDrill(time.Now()))
		if err != nil {
			return out, err
		}
		out.Reviews = append(out.Reviews, result)
		p.RetailVersion = result.RetailVersion
		p.RetailExprHash = result.RetailExprHash
		p.GroupRatio = common.GetPointer(result.GroupRatio)
		for _, row := range result.Candidates {
			// A shadow policy can collect verified purchase estimates while awaiting payment evidence.
			if row.Blocker != "" && row.Blocker != "usage_bound_unverified" && row.Blocker != "observation_only" && !(row.Blocker == "net_revenue_unverified" && p.NetRevenueUSD == nil) {
				return out, fmt.Errorf("model %s channel %d: %s", p.PublicModel, row.ChannelID, row.Blocker)
			}
			for j := range p.Candidates {
				if p.Candidates[j].ChannelID == row.ChannelID {
					p.Candidates[j].RouteDigest = row.RouteDigest
				}
			}
		}
	}
	if err := cfg.validate(); err != nil {
		return out, err
	}
	out.Policy = cfg
	return out, nil
}

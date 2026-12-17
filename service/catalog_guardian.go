package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	catalogGuardianEventsOptionKey  = "catalog_guardian.events"
	catalogGuardianSheetOptionKey   = "catalog_guardian.cost_margin_sheet"
	catalogGuardianStrikesOptionKey = "catalog_guardian.remove_strikes"

	maxCatalogGuardianEvents     = 30
	catalogGuardianRemoveStrikes = 2

	// Dual-anchor pricing parameters:
	//   retail = max(0.6 * list_price, 4.0 * procurement_cost_ceiling)
	// Safety floor:
	//   if nominal gross margin drops below 70% (< 3.333x cost), auto-reprice to 4.0x cost (75% margin).
	guardianOfficialDiscountFloor = 0.60
	guardianTargetCostMultiple    = 4.00 // 75% nominal gross margin
	guardianMinNominalMarginPct   = 70.0
	guardianCashDiscountFloor     = 0.50 // conservative subscription / top-up effective discount floor
)

var (
	guardianSupportedEndpointSet = map[string]bool{
		"openai":           true,
		"anthropic":        true,
		"gemini":           true,
		"openai-response":  true,
		"image-generation": true,
		"embeddings":       true,
		"rerank":           true,
	}

	// Strips unsupported cache terms such as `+ cc12h * 0.625` or `+ 0.625 * cc12h`
	// found in certain upstream billing expressions.
	unsupportedCC12hRightRe = regexp.MustCompile(`\s*\+\s*cc12h\s*\*\s*[0-9]+(?:\.[0-9]+)?`)
	unsupportedCC12hLeftRe  = regexp.MustCompile(`\s*\+\s*[0-9]+(?:\.[0-9]+)?\s*\*\s*cc12h`)

	tierCallPrefixRe = regexp.MustCompile(`tier\s*\(\s*"([^"]+)"\s*,`)
	tokenCoeffRe     = regexp.MustCompile(`\b(p|c|cr|cc|cc1h|img|img_o|ai|ao)\s*\*\s*([0-9]+(?:\.[0-9]+)?)`)
	coeffTokenRe     = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)\s*\*\s*\b(p|c|cr|cc|cc1h|img|img_o|ai|ao)\b`)
	fixedNumberRe    = regexp.MustCompile(`fixed\s*\(\s*([0-9]+(?:\.[0-9]+)?)\s*\)`)
)

type CatalogSyncEvent struct {
	ID        string `json:"id"`
	Timestamp int64  `json:"ts"`
	ChannelID int    `json:"channel_id"`
	Action    string `json:"action"` // auto_added, auto_removed, auto_repriced, compile_skipped
	ModelName string `json:"model_name"`
	Detail    string `json:"detail"`
}

type CostMarginRow struct {
	Id           int     `json:"id"`
	ModelName    string  `json:"model_name"`
	ChannelID    int     `json:"channel_id"`
	BillingMode  string  `json:"billing_mode"`
	CostRatio    float64 `json:"cost_ratio"`
	CostSource   string  `json:"cost_source"`
	StdCostUSD   float64 `json:"std_cost_usd"`   // 1M prompt + 0.5M completion (or 1 call for per-call models)
	StdRetailUSD float64 `json:"std_retail_usd"` // nominal retail USD for same benchmark
	NominalMarginPct float64 `json:"nominal_margin_pct"` // (StdRetailUSD - StdCostUSD) / StdRetailUSD * 100
	FloorCashMargin  float64 `json:"floor_cash_margin"`  // (0.5 * StdRetailUSD - StdCostUSD) / (0.5 * StdRetailUSD) * 100
	AutoRepriced     bool    `json:"auto_repriced,omitempty"`
}

type CostMarginSheet struct {
	GeneratedAt       int64           `json:"generated_at"`
	TotalActiveModels int             `json:"total_active_models"`
	PricedModels      int             `json:"priced_models"`
	MinNominalMargin  float64         `json:"min_nominal_margin_pct"`
	MinMarginModel    string          `json:"min_margin_model"`
	AvgNominalMargin  float64         `json:"avg_nominal_margin_pct"`
	Below75Count      int             `json:"below_75_count"`
	AutoRepricedCount int             `json:"auto_repriced_count"`
	LowestMarginRows  []CostMarginRow `json:"lowest_margin_rows"`
}

type CatalogGuardianChannelReport struct {
	AutoAdded      []string
	AutoRemoved    []string
	AutoRepriced   []string
	CompileSkipped []string
}

type guardianUpstreamPricingPayload struct {
	Success          bool                         `json:"success"`
	Currency         string                       `json:"currency"`
	GroupRatio       map[string]float64           `json:"group_ratio"`
	ModelGroupRatio  map[string]map[string]float64 `json:"model_group_ratio"`
	Data             []guardianUpstreamPriceItem  `json:"data"`
	Vendors          []guardianUpstreamVendor     `json:"vendors"`
	ReferencePricing struct {
		Models map[string]map[string]struct {
			WalletEffectiveRatio float64 `json:"wallet_effective_ratio"`
		} `json:"models"`
	} `json:"reference_pricing"`
}

type guardianUpstreamVendor struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Icon        string `json:"icon"`
	Description string `json:"description"`
}

type guardianUpstreamPriceItem struct {
	ModelName               string   `json:"model_name"`
	Description             string   `json:"description"`
	DescriptionTranslations struct {
		ZhCN string `json:"zhCN"`
		En   string `json:"en"`
	} `json:"description_translations"`
	Icon                   string   `json:"icon"`
	Tags                   string   `json:"tags"`
	VendorID               int      `json:"vendor_id"`
	SupportedEndpointTypes []string `json:"supported_endpoint_types"`
	EnableGroups           []string `json:"enable_groups"`
	QuotaType              int      `json:"quota_type"`
	ModelRatio             float64  `json:"model_ratio"`
	CompletionRatio        float64  `json:"completion_ratio"`
	CacheRatio             *float64 `json:"cache_ratio"`
	CreateCacheRatio       *float64 `json:"create_cache_ratio"`
	CacheCreationRatio     *float64 `json:"cache_creation_ratio"`
	ModelPrice             float64  `json:"model_price"`
	BillingMode            string   `json:"billing_mode"`
	BillingExpr            string   `json:"billing_expr"`
}

var catalogGuardianMu sync.Mutex

// SilentGuardianEnabled controls whether scheduled/manual model checks silently
// price, onboard, retire, and audit-reprice models without manual intervention.
func SilentGuardianEnabled() bool {
	return common.GetEnvOrDefaultBool("CHANNEL_SILENT_CATALOG_SYNC_ENABLED", true)
}

func FetchGuardianPricingCatalog(ctx context.Context, channel *model.Channel) (*guardianUpstreamPricingPayload, error) {
	baseRaw := strings.TrimSpace(channel.GetBaseURL())
	if baseRaw == "" {
		return nil, errors.New("channel has no base_url")
	}
	baseURL, err := url.Parse(baseRaw)
	if err != nil || baseURL.Scheme == "" || baseURL.Host == "" {
		return nil, errors.New("invalid channel base_url")
	}
	pricingURL, err := upstreamPricingEndpoint(channel, baseURL)
	if err != nil {
		return nil, err
	}
	reqCtx := ctx
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, pricingURL.String(), nil)
	if err != nil {
		return nil, err
	}
	if key, _, keyErr := channel.GetNextEnabledKey(); keyErr == nil && strings.TrimSpace(key) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(key))
	}
	client, err := NewProxyHttpClient(channel.GetSetting().Proxy)
	if err != nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("upstream pricing status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, pricingOfferSyncResponseLimit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > pricingOfferSyncResponseLimit {
		return nil, errors.New("upstream pricing exceeds limit")
	}
	var payload guardianUpstreamPricingPayload
	if err := common.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	if !payload.Success || len(payload.Data) == 0 {
		return nil, errors.New("upstream pricing payload empty or unsuccessful")
	}
	if payload.Currency != "" && !strings.EqualFold(strings.TrimSpace(payload.Currency), "USD") {
		return nil, fmt.Errorf("unsupported upstream pricing currency %q", payload.Currency)
	}
	now := common.GetTimestamp()
	if key, _, keyErr := channel.GetNextEnabledKey(); keyErr == nil && strings.TrimSpace(key) != "" && model.DB != nil && model.DB.Migrator().HasTable(&model.SupplierCatalog{}) {
		_ = model.PutSupplierCatalog(channel.Id, supplierKeyRef(strings.TrimSpace(key)), now+pricingOfferTTLSeconds(), json.RawMessage(raw))
	}
	return &payload, nil
}

func isDeprecatedTag(tags string) bool {
	return strings.Contains(strings.ToLower(tags), "deprecated")
}

func hasSupportedGuardianEndpoint(endpoints []string) bool {
	for _, ep := range endpoints {
		if guardianSupportedEndpointSet[strings.ToLower(strings.TrimSpace(ep))] {
			return true
		}
	}
	return false
}

func isImageGenerationEndpointOnly(item guardianUpstreamPriceItem) bool {
	if strings.Contains(item.BillingExpr, "fixed(") || strings.Contains(item.BillingExpr, "image_count") {
		return true
	}
	if len(item.SupportedEndpointTypes) == 1 && strings.EqualFold(strings.TrimSpace(item.SupportedEndpointTypes[0]), "image-generation") {
		return true
	}
	return false
}

// resolveWorstCaseCostRatio computes the conservative upper-bound procurement
// multiplier r_cost across reference_pricing wallet groups, enable_groups, and
// measured UpstreamCostCalibrations. Falls back to 1.0 when unknown so cost is
// never underestimated.
func resolveWorstCaseCostRatio(
	channelID int,
	item guardianUpstreamPriceItem,
	catalog *guardianUpstreamPricingPayload,
	calibrations map[string]model.UpstreamCostCalibration,
	now int64,
) (float64, string) {
	maxRatio := 0.0
	source := "fallback_1.0"

	if catalog != nil {
		if refGroups, ok := catalog.ReferencePricing.Models[item.ModelName]; ok {
			for grp, info := range refGroups {
				if strings.EqualFold(grp, "free") {
					continue
				}
				if info.WalletEffectiveRatio > maxRatio && validPriceNumber(info.WalletEffectiveRatio) {
					maxRatio = info.WalletEffectiveRatio
					source = "reference:" + grp
				}
			}
		}
		if maxRatio <= 0 {
			for _, grp := range item.EnableGroups {
				grp = strings.TrimSpace(grp)
				if grp == "" || strings.EqualFold(grp, "free") {
					continue
				}
				if byModel, ok := catalog.ModelGroupRatio[item.ModelName]; ok {
					if r, exists := byModel[grp]; exists && r > maxRatio && validPriceNumber(r) {
						maxRatio = r
						source = "model_group:" + grp
						continue
					}
				}
				if r, exists := catalog.GroupRatio[grp]; exists && r > maxRatio && validPriceNumber(r) {
					maxRatio = r
					source = "group_ratio:" + grp
				}
			}
		}
	}

	if cal, ok := calibrations[model.UpstreamCostCalibrationKey(channelID, item.ModelName)]; ok {
		if (cal.Source == model.PricingCalibrationSourceManual && cal.IsUsable(now, 0) || cal.IsUsable(now, 7*86400)) && cal.EffectiveRatio > maxRatio {
			maxRatio = cal.EffectiveRatio
			source = "calibration:" + cal.Source
		}
	}

	if maxRatio <= 0 || !validPriceNumber(maxRatio) {
		return 1.0, "fallback_1.0"
	}
	return maxRatio, source
}

func roundPriceCoeff(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0
	}
	// Round to 6 decimal places to keep expressions crisp and deterministic.
	return math.Round(v*1e6) / 1e6
}

func formatPriceCoeff(v float64) string {
	return strconv.FormatFloat(roundPriceCoeff(v), 'f', -1, 64)
}

func scaleTierCallArgs(expr string, scale float64) string {
	if scale <= 0 {
		return expr
	}
	matches := tierCallPrefixRe.FindAllStringIndex(expr, -1)
	if len(matches) == 0 {
		return scaleTokenTerms(expr, scale)
	}
	var out strings.Builder
	cursor := 0
	for _, m := range matches {
		prefixEnd := m[1]
		if m[0] < cursor {
			continue
		}
		out.WriteString(expr[cursor:prefixEnd])
		// Find matching closing paren for tier("...", <inner>)
		depth := 1
		inQuote := false
		endIdx := -1
		for i := prefixEnd; i < len(expr); i++ {
			ch := expr[i]
			if ch == '"' && (i == 0 || expr[i-1] != '\\') {
				inQuote = !inQuote
				continue
			}
			if inQuote {
				continue
			}
			if ch == '(' {
				depth++
			} else if ch == ')' {
				depth--
				if depth == 0 {
					endIdx = i
					break
				}
			}
		}
		if endIdx == -1 {
			out.WriteString(expr[prefixEnd:])
			cursor = len(expr)
			break
		}
		inner := expr[prefixEnd:endIdx]
		out.WriteString(" ")
		out.WriteString( strings.TrimSpace(scaleTokenTerms(inner, scale)) )
		out.WriteByte(')')
		cursor = endIdx + 1
	}
	if cursor < len(expr) {
		out.WriteString(expr[cursor:])
	}
	return out.String()
}

func scaleTokenTerms(segment string, scale float64) string {
	// Scale `<var> * <num>` and `<num> * <var>` while avoiding double-scaling.
	placeholders := make([]string, 0)
	replaced := tokenCoeffRe.ReplaceAllStringFunc(segment, func(match string) string {
		sub := tokenCoeffRe.FindStringSubmatch(match)
		if len(sub) != 3 {
			return match
		}
		val, err := strconv.ParseFloat(sub[2], 64)
		if err != nil {
			return match
		}
		idx := len(placeholders)
		placeholders = append(placeholders, fmt.Sprintf("%s * %s", sub[1], formatPriceCoeff(val*scale)))
		return fmt.Sprintf("__GUARDIAN_TERM_%d__", idx)
	})
	replaced = coeffTokenRe.ReplaceAllStringFunc(replaced, func(match string) string {
		sub := coeffTokenRe.FindStringSubmatch(match)
		if len(sub) != 3 {
			return match
		}
		val, err := strconv.ParseFloat(sub[1], 64)
		if err != nil {
			return match
		}
		return fmt.Sprintf("%s * %s", sub[2], formatPriceCoeff(val*scale))
	})
	for idx, val := range placeholders {
		replaced = strings.ReplaceAll(replaced, fmt.Sprintf("__GUARDIAN_TERM_%d__", idx), val)
	}
	return replaced
}

// BuildDualAnchorRetailPricing synthesizes a self-contained OpenBridger
// PricingValues entry using:
//
//	retail = max(floorOfficialRatio * list_price, targetCostMult * r_cost * list_price)
//
// For margin-rescue repricing, pass floorOfficialRatio = 0 so 4.0 * r_cost is used directly.
func BuildDualAnchorRetailPricing(item guardianUpstreamPriceItem, costRatio float64, floorOfficialRatio float64) (model.PricingValues, float64, error) {
	if costRatio <= 0 || !validPriceNumber(costRatio) {
		costRatio = 1.0
	}
	scale := math.Max(floorOfficialRatio, guardianTargetCostMultiple*costRatio)

	// Case 1: Per-call / image-generation fixed price models
	if item.QuotaType == 1 || isImageGenerationEndpointOnly(item) {
		baseCallUSD := item.ModelPrice
		if baseCallUSD <= 0 {
			if sub := fixedNumberRe.FindStringSubmatch(item.BillingExpr); len(sub) == 2 {
				if parsed, err := strconv.ParseFloat(sub[1], 64); err == nil && parsed > 0 {
					baseCallUSD = parsed
				}
			}
		}
		if baseCallUSD <= 0 && item.ModelRatio > 0 {
			baseCallUSD = item.ModelRatio * 0.002
		}
		if baseCallUSD <= 0 {
			return nil, 0, errors.New("unable to determine base per-call USD price")
		}
		retailCallUSD := roundPriceCoeff(math.Max(0.05, baseCallUSD*scale))
		values := model.PricingValues{
			"billing_setting.billing_mode": billing_setting.BillingModeRatio,
			"ModelPrice":                   retailCallUSD,
		}
		if err := model.ValidateModelPricing(item.ModelName, values); err != nil {
			return nil, 0, err
		}
		return values, scale, nil
	}

	// Case 2: Token-priced tiered_expr or ratio converted to self-contained tiered_expr
	var expr string
	if item.BillingMode == billing_setting.BillingModeTieredExpr && strings.TrimSpace(item.BillingExpr) != "" {
		cleaned := strings.TrimSpace(item.BillingExpr)
		cleaned = unsupportedCC12hRightRe.ReplaceAllString(cleaned, "")
		cleaned = unsupportedCC12hLeftRe.ReplaceAllString(cleaned, "")
		expr = scaleTierCallArgs(cleaned, scale)
	} else {
		if item.ModelRatio <= 0 {
			return nil, 0, errors.New("upstream model_ratio is non-positive")
		}
		compRatio := item.CompletionRatio
		if compRatio <= 0 {
			compRatio = 1.0
		}
		pUSD := item.ModelRatio * 2.0 * scale
		cUSD := pUSD * compRatio
		parts := []string{
			fmt.Sprintf("p * %s", formatPriceCoeff(pUSD)),
			fmt.Sprintf("c * %s", formatPriceCoeff(cUSD)),
		}
		if item.CacheRatio != nil && *item.CacheRatio > 0 {
			parts = append(parts, fmt.Sprintf("cr * %s", formatPriceCoeff(pUSD*(*item.CacheRatio))))
		}
		ccRatio := item.CreateCacheRatio
		if ccRatio == nil {
			ccRatio = item.CacheCreationRatio
		}
		if ccRatio != nil && *ccRatio > 0 {
			parts = append(parts, fmt.Sprintf("cc * %s", formatPriceCoeff(pUSD*(*ccRatio))))
		}
		expr = fmt.Sprintf(`tier("standard", %s)`, strings.Join(parts, " + "))
	}

	if err := billing_setting.SmokeTestExpr(expr); err != nil {
		return nil, 0, fmt.Errorf("expression compile/smoke failed: %w", err)
	}
	sampleOut, _, err := billingexpr.RunExpr(expr, billingexpr.TokenParams{P: 1000, C: 500, Len: 1500})
	if err != nil || sampleOut <= 0 || math.IsNaN(sampleOut) || math.IsInf(sampleOut, 0) {
		return nil, 0, errors.New("compiled expression produced non-positive benchmark output")
	}

	values := model.PricingValues{
		"billing_setting.billing_mode": billing_setting.BillingModeTieredExpr,
		"billing_setting.billing_expr": expr,
	}
	if err := model.ValidateModelPricing(item.ModelName, values); err != nil {
		return nil, 0, err
	}
	return values, scale, nil
}

// ReconcileChannelCatalogSilently runs silent new-model pricing + onboarding,
// Model Plaza card sync, and 2-strike retirement for a single auto-sync channel.
func ReconcileChannelCatalogSilently(
	ctx context.Context,
	channel *model.Channel,
	settings *dto.ChannelOtherSettings,
	upstreamModelIDs []string,
) (CatalogGuardianChannelReport, bool, error) {
	catalogGuardianMu.Lock()
	defer catalogGuardianMu.Unlock()

	var report CatalogGuardianChannelReport
	catalog, err := FetchGuardianPricingCatalog(ctx, channel)
	if err != nil {
		return report, false, err
	}

	byName := make(map[string]guardianUpstreamPriceItem, len(catalog.Data))
	for _, item := range catalog.Data {
		byName[strings.TrimSpace(item.ModelName)] = item
	}
	vendorByID := make(map[int]guardianUpstreamVendor, len(catalog.Vendors))
	for _, v := range catalog.Vendors {
		vendorByID[v.ID] = v
	}

	now := common.GetTimestamp()
	calibrations, _ := model.UpstreamCostCalibrationMap()

	localModels := normalizeGuardianModels(channel.GetModels())
	localSet := make(map[string]bool, len(localModels))
	for _, m := range localModels {
		localSet[m] = true
	}
	upstreamModels := normalizeGuardianModels(upstreamModelIDs)
	upstreamSet := make(map[string]bool, len(upstreamModels))
	for _, m := range upstreamModels {
		upstreamSet[m] = true
	}
	ignored := normalizeGuardianModels(settings.UpstreamModelUpdateIgnoredModels)

	mapping := parseGuardianMapping(channel)
	redirectSources := make(map[string]bool, len(mapping))
	redirectTargets := make(map[string]bool, len(mapping))
	for src, dst := range mapping {
		redirectSources[src] = true
		redirectTargets[dst] = true
	}

	// 1. Evaluate new upstream candidates
	stagedPricing := make(map[string]model.PricingValues)
	stagedMetaItems := make([]guardianUpstreamPriceItem, 0)
	autoIgnored := make([]string, 0)
	events := make([]CatalogSyncEvent, 0)

	for _, name := range upstreamModels {
		if localSet[name] || redirectTargets[name] || matchesIgnoredPattern(name, ignored) {
			continue
		}
		item, hasPricing := byName[name]
		if !hasPricing {
			continue
		}
		if isDeprecatedTag(item.Tags) || !hasSupportedGuardianEndpoint(item.SupportedEndpointTypes) {
			autoIgnored = append(autoIgnored, name)
			continue
		}
		costRatio, costSrc := resolveWorstCaseCostRatio(channel.Id, item, catalog, calibrations, now)
		pricingValues, scale, priceErr := BuildDualAnchorRetailPricing(item, costRatio, guardianOfficialDiscountFloor)
		if priceErr != nil {
			report.CompileSkipped = append(report.CompileSkipped, name)
			events = append(events, CatalogSyncEvent{
				ID:        fmt.Sprintf("%d-skip-%s-%d", channel.Id, name, now),
				Timestamp: now,
				ChannelID: channel.Id,
				Action:    "compile_skipped",
				ModelName: name,
				Detail:    priceErr.Error(),
			})
			continue
		}
		stagedPricing[name] = pricingValues
		stagedMetaItems = append(stagedMetaItems, item)
		report.AutoAdded = append(report.AutoAdded, name)
		events = append(events, CatalogSyncEvent{
			ID:        fmt.Sprintf("%d-add-%s-%d", channel.Id, name, now),
			Timestamp: now,
			ChannelID: channel.Id,
			Action:    "auto_added",
			ModelName: name,
			Detail:    fmt.Sprintf("已按 %.3fx 牌价自动定价并静默上架至 pro/turbo（采购上限倍率 %.4f [%s]）", scale, costRatio, costSrc),
		})
	}

	// 2. Evaluate 2-strike retirement for missing models
	strikesMap := loadGuardianRemoveStrikes()
	chKey := strconv.Itoa(channel.Id)
	if strikesMap[chKey] == nil {
		strikesMap[chKey] = make(map[string]int)
	}
	for name := range strikesMap[chKey] {
		if upstreamSet[name] || !localSet[name] {
			delete(strikesMap[chKey], name)
		}
	}
	remainingRemove := make([]string, 0)
	for _, name := range localModels {
		if redirectSources[name] || upstreamSet[name] {
			continue
		}
		strikesMap[chKey][name]++
		if strikesMap[chKey][name] >= catalogGuardianRemoveStrikes {
			report.AutoRemoved = append(report.AutoRemoved, name)
			delete(strikesMap[chKey], name)
			events = append(events, CatalogSyncEvent{
				ID:        fmt.Sprintf("%d-rm-%s-%d", channel.Id, name, now),
				Timestamp: now,
				ChannelID: channel.Id,
				Action:    "auto_removed",
				ModelName: name,
				Detail:    fmt.Sprintf("连续 %d 次巡检上游已下线，已静默移除渠道路由与模型卡片", catalogGuardianRemoveStrikes),
			})
		} else {
			remainingRemove = append(remainingRemove, name)
		}
	}
	saveGuardianRemoveStrikes(strikesMap)

	// 3. Persist new model prices first ( only for models without explicit administrator override )
	if len(stagedPricing) > 0 {
		snapshot, snapErr := model.GetModelPricingSnapshot(report.AutoAdded)
		if snapErr != nil {
			return report, false, snapErr
		}
		changes := make([]model.ModelPricingChange, 0, len(stagedPricing))
		for _, entry := range snapshot.Entries {
			// Respect explicit administrator pricing if already configured!
			if len(entry.Configured) > 0 {
				continue
			}
			if pv, ok := stagedPricing[entry.ModelName]; ok {
				changes = append(changes, model.ModelPricingChange{
					ModelName:       entry.ModelName,
					ExpectedVersion: entry.Version,
					Pricing:         pv,
				})
			}
		}
		if len(changes) > 0 {
			if err := model.UpdateModelPricing(changes); err != nil {
				return report, false, err
			}
		}
	}

	// 4. Update channel models, ignored list, and rebuild abilities (pro/turbo via ModelPoolAllows)
	if len(autoIgnored) > 0 {
		settings.UpstreamModelUpdateIgnoredModels = normalizeGuardianModels(append(settings.UpstreamModelUpdateIgnoredModels, autoIgnored...))
	}
	nextModels := append([]string(nil), localModels...)
	nextModels = append(nextModels, report.AutoAdded...)
	if len(report.AutoRemoved) > 0 {
		rmSet := make(map[string]bool, len(report.AutoRemoved))
		for _, m := range report.AutoRemoved {
			rmSet[m] = true
		}
		filtered := make([]string, 0, len(nextModels))
		for _, m := range nextModels {
			if !rmSet[m] {
				filtered = append(filtered, m)
			}
		}
		nextModels = filtered
	}
	nextModels = normalizeGuardianModels(nextModels)
	modelsChanged := !slices.Equal(localModels, nextModels)

	settings.UpstreamModelUpdateLastCheckTime = now
	settings.UpstreamModelUpdateLastDetectedModels = report.CompileSkipped
	settings.UpstreamModelUpdateLastRemovedModels = remainingRemove

	var approvedPtr *string
	if modelsChanged {
		joined := strings.Join(nextModels, ",")
		approvedPtr = &joined
	}
	if err := channel.SaveUpstreamModelReview(*settings, approvedPtr, func(tx *gorm.DB, current *model.Channel) error {
		return ConsumeCatalogApprovals(tx, current, report.AutoAdded, report.AutoRemoved)
	}); err != nil {
		return report, false, err
	}

	// 5. Upsert Model Plaza metadata cards & vendors for auto-added models, and clean up auto-removed cards
	if len(stagedMetaItems) > 0 {
		upsertGuardianModelMetadata(stagedMetaItems, vendorByID)
	}
	if len(report.AutoRemoved) > 0 {
		retireUnroutedModelMetadata(report.AutoRemoved)
	}

	if len(events) > 0 {
		appendCatalogGuardianEvents(events)
	}

	return report, modelsChanged, nil
}

// ReconcileAllChannelsCostAndMargin audits every active routed model against
// the latest upstream procurement ceiling, auto-reprices any model whose nominal
// gross margin falls below 70% back to 4.0x cost (75% margin), and persists the
// Cost & Margin Sheet for `/api/ops/snapshot`.
func ReconcileAllChannelsCostAndMargin(ctx context.Context) (CostMarginSheet, error) {
	catalogGuardianMu.Lock()
	defer catalogGuardianMu.Unlock()

	now := common.GetTimestamp()
	sheet := CostMarginSheet{
		GeneratedAt:      now,
		LowestMarginRows: []CostMarginRow{},
	}
	if model.DB == nil {
		return sheet, nil
	}

	var channels []*model.Channel
	if err := model.DB.Where("status = ?", common.ChannelStatusEnabled).Order("id asc").Find(&channels).Error; err != nil {
		return sheet, err
	}
	catalogs := make(map[int]*guardianUpstreamPricingPayload, len(channels))
	itemsByChannel := make(map[int]map[string]guardianUpstreamPriceItem, len(channels))
	channelByID := make(map[int]*model.Channel, len(channels))
	for _, ch := range channels {
		channelByID[ch.Id] = ch
		if !ch.GetOtherSettings().UpstreamModelUpdateCheckEnabled {
			continue
		}
		cat, err := FetchGuardianPricingCatalog(ctx, ch)
		if err != nil {
			logger.LogWarn(ctx, fmt.Sprintf("cost-margin audit skipped channel %d (%s): %v", ch.Id, ch.Name, err))
			continue
		}
		catalogs[ch.Id] = cat
		m := make(map[string]guardianUpstreamPriceItem, len(cat.Data))
		for _, item := range cat.Data {
			m[strings.TrimSpace(item.ModelName)] = item
		}
		itemsByChannel[ch.Id] = m
	}

	type activeRoute struct {
		Model     string `gorm:"column:model"`
		ChannelId int    `gorm:"column:channel_id"`
	}
	var routes []activeRoute
	if err := model.DB.Model(&model.Ability{}).
		Distinct("model", "channel_id").
		Where("enabled = ?", true).
		Order("model asc, channel_id asc").
		Find(&routes).Error; err != nil {
		return sheet, err
	}

	uniqueModels := make([]string, 0, len(routes))
	seenModel := make(map[string]bool, len(routes))
	for _, r := range routes {
		if !seenModel[r.Model] {
			seenModel[r.Model] = true
			uniqueModels = append(uniqueModels, r.Model)
		}
	}
	sheet.TotalActiveModels = len(uniqueModels)
	if len(uniqueModels) == 0 {
		saveCostMarginSheet(sheet)
		return sheet, nil
	}

	snapshot, err := model.GetModelPricingSnapshot(uniqueModels)
	if err != nil {
		return sheet, err
	}
	entryByModel := make(map[string]model.ModelPricingEntry, len(snapshot.Entries))
	for _, e := range snapshot.Entries {
		entryByModel[e.ModelName] = e
	}

	calibrations, _ := model.UpstreamCostCalibrationMap()
	repriceChanges := make([]model.ModelPricingChange, 0)
	repriceEvents := make([]CatalogSyncEvent, 0)

	type modelMarginAcc struct {
		row CostMarginRow
		ok  bool
	}
	worstByModel := make(map[string]CostMarginRow, len(uniqueModels))

	for _, r := range routes {
		ch := channelByID[r.ChannelId]
		items := itemsByChannel[r.ChannelId]
		if ch == nil || items == nil {
			continue
		}
		upstreamName := r.Model
		if mapped := parseGuardianMapping(ch)[r.Model]; mapped != "" {
			upstreamName = mapped
		}
		item, ok := items[upstreamName]
		if !ok {
			continue
		}
		entry, ok := entryByModel[r.Model]
		if !ok {
			continue
		}
		costRatio, costSrc := resolveWorstCaseCostRatio(ch.Id, item, catalogs[ch.Id], calibrations, now)
		stdListUSD, perCall, costErr := computeBenchmarkListUSD(item)
		if costErr != nil || stdListUSD <= 0 {
			continue
		}
		stdCostUSD := stdListUSD * costRatio
		stdRetailUSD, mode, retailErr := computeBenchmarkRetailUSD(entry.Effective, perCall)
		if retailErr != nil || stdRetailUSD <= 0 {
			continue
		}
		nominalMargin := ((stdRetailUSD - stdCostUSD) / stdRetailUSD) * 100.0
		autoRepriced := false

		if nominalMargin < guardianMinNominalMarginPct {
			itemCopy := item
			itemCopy.ModelName = r.Model
			newPricing, _, buildErr := BuildDualAnchorRetailPricing(itemCopy, costRatio, 0)
			if buildErr == nil && !repriceModelsSet(repriceChanges, r.Model) {
				oldMargin := nominalMargin
				oldRetail := stdRetailUSD
				if newRetail, newMode, newErr := computeBenchmarkRetailUSD(newPricing, perCall); newErr == nil && newRetail > stdRetailUSD {
					repriceChanges = append(repriceChanges, model.ModelPricingChange{
						ModelName:       r.Model,
						ExpectedVersion: entry.Version,
						Pricing:         newPricing,
					})
					stdRetailUSD = newRetail
					mode = newMode
					nominalMargin = ((stdRetailUSD - stdCostUSD) / stdRetailUSD) * 100.0
					autoRepriced = true
					repriceEvents = append(repriceEvents, CatalogSyncEvent{
						ID:        fmt.Sprintf("%d-reprice-%s-%d", ch.Id, r.Model, now),
						Timestamp: now,
						ChannelID: ch.Id,
						Action:    "auto_repriced",
						ModelName: r.Model,
						Detail: fmt.Sprintf(
							"上游成本上调触发毛利红线（原毛利 %.1f%% < %.0f%%，基准售价 $%.4f -> $%.4f），已自动上调至 4.0x 成本（毛利 %.1f%%）",
							oldMargin, guardianMinNominalMarginPct, oldRetail, stdRetailUSD, nominalMargin,
						),
					})
				}
			}
		}

		floorCashRev := stdRetailUSD * guardianCashDiscountFloor
		floorCashMargin := ((floorCashRev - stdCostUSD) / floorCashRev) * 100.0

		candidate := CostMarginRow{
			ModelName:        r.Model,
			ChannelID:        ch.Id,
			BillingMode:      mode,
			CostRatio:        roundFour(costRatio),
			CostSource:       costSrc,
			StdCostUSD:       roundFour(stdCostUSD),
			StdRetailUSD:     roundFour(stdRetailUSD),
			NominalMarginPct: roundTwo(nominalMargin),
			FloorCashMargin:  roundTwo(floorCashMargin),
			AutoRepriced:     autoRepriced,
		}
		if prev, exists := worstByModel[r.Model]; !exists || candidate.NominalMarginPct < prev.NominalMarginPct || candidate.AutoRepriced {
			worstByModel[r.Model] = candidate
		}
	}
	_ = modelMarginAcc{}
	rows := make([]CostMarginRow, 0, len(worstByModel))
	for _, row := range worstByModel {
		rows = append(rows, row)
	}

	if len(repriceChanges) > 0 {
		if err := model.UpdateModelPricing(repriceChanges); err != nil {
			logger.LogWarn(ctx, fmt.Sprintf("auto-reprice commit failed: %v", err))
		} else {
			sheet.AutoRepricedCount = len(repriceChanges)
			appendCatalogGuardianEvents(repriceEvents)
		}
	}

	if len(rows) > 0 {
		sort.Slice(rows, func(i, j int) bool {
			if rows[i].NominalMarginPct != rows[j].NominalMarginPct {
				return rows[i].NominalMarginPct < rows[j].NominalMarginPct
			}
			return rows[i].ModelName < rows[j].ModelName
		})
		sheet.PricedModels = len(rows)
		sheet.MinNominalMargin = rows[0].NominalMarginPct
		sheet.MinMarginModel = rows[0].ModelName
		sum := 0.0
		for _, row := range rows {
			sum += row.NominalMarginPct
			if row.NominalMarginPct < 74.95 {
				sheet.Below75Count++
			}
		}
		sheet.AvgNominalMargin = roundTwo(sum / float64(len(rows)))
		limit := min(15, len(rows))
		sheet.LowestMarginRows = rows[:limit]
	}

	saveCostMarginSheet(sheet)
	return sheet, nil
}

func computeBenchmarkListUSD(item guardianUpstreamPriceItem) (float64, bool, error) {
	if item.QuotaType == 1 || isImageGenerationEndpointOnly(item) {
		base := item.ModelPrice
		if base <= 0 {
			if sub := fixedNumberRe.FindStringSubmatch(item.BillingExpr); len(sub) == 2 {
				base, _ = strconv.ParseFloat(sub[1], 64)
			}
		}
		if base <= 0 && item.ModelRatio > 0 {
			base = item.ModelRatio * 0.002
		}
		if base <= 0 {
			return 0, true, errors.New("missing per-call price")
		}
		return base, true, nil
	}
	if item.BillingMode == billing_setting.BillingModeTieredExpr && strings.TrimSpace(item.BillingExpr) != "" {
		cleaned := unsupportedCC12hRightRe.ReplaceAllString(strings.TrimSpace(item.BillingExpr), "")
		cleaned = unsupportedCC12hLeftRe.ReplaceAllString(cleaned, "")
		// Benchmark: 1M prompt tokens + 0.5M completion tokens at standard context length (10k).
		// Note: RunExpr takes p and c as token counts directly and divides by 1e6 in quota conversion,
		// so P: 1.0, C: 0.5 evaluates directly to USD for 1M prompt + 0.5M completion!
		pPart, _, err1 := billingexpr.RunExpr(cleaned, billingexpr.TokenParams{P: 1.0, C: 0.5, Len: 10_000})
		if err1 == nil && pPart > 0 && validPriceNumber(pPart) {
			return pPart, false, nil
		}
	}
	if item.ModelRatio <= 0 {
		return 0, false, errors.New("missing model_ratio")
	}
	comp := item.CompletionRatio
	if comp <= 0 {
		comp = 1.0
	}
	pUSD := item.ModelRatio * 2.0
	cUSD := pUSD * comp
	return pUSD*1.0 + cUSD*0.5, false, nil
}

func computeBenchmarkRetailUSD(effective model.PricingValues, perCall bool) (float64, string, error) {
	mode, _ := effective["billing_setting.billing_mode"].(string)
	if mode == billing_setting.BillingModeTieredExpr && !perCall {
		expr, _ := effective["billing_setting.billing_expr"].(string)
		val, _, err := billingexpr.RunExpr(strings.TrimSpace(expr), billingexpr.TokenParams{P: 1.0, C: 0.5, Len: 10_000})
		if err != nil || val <= 0 || !validPriceNumber(val) {
			return 0, mode, errors.New("invalid retail expression result")
		}
		return val, mode, nil
	}
	if mp, ok := toPositivePriceFloat(effective["ModelPrice"]); ok && mp > 0 {
		return mp, billing_setting.BillingModeRatio, nil
	}
	if mr, ok := toPositivePriceFloat(effective["ModelRatio"]); ok && mr > 0 {
		if perCall {
			return mr * 0.002, billing_setting.BillingModeRatio, nil
		}
		cr, okComp := toPositivePriceFloat(effective["CompletionRatio"])
		if !okComp || cr <= 0 {
			cr = 1.0
		}
		pUSD := mr * 2.0
		return pUSD*1.0 + (pUSD*cr)*0.5, billing_setting.BillingModeRatio, nil
	}
	return 0, mode, errors.New("no retail price")
}

func upsertGuardianModelMetadata(items []guardianUpstreamPriceItem, vendorByID map[int]guardianUpstreamVendor) {
	if model.DB == nil || !model.DB.Migrator().HasTable(&model.Model{}) || !model.DB.Migrator().HasTable(&model.Vendor{}) {
		return
	}
	now := common.GetTimestamp()
	for _, item := range items {
		vendorID := 0
		if upVendor, ok := vendorByID[item.VendorID]; ok && strings.TrimSpace(upVendor.Name) != "" {
			vName := strings.TrimSpace(upVendor.Name)
			var existingVendor model.Vendor
			err := model.DB.Where("name = ?", vName).First(&existingVendor).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				newVendor := model.Vendor{
					Name:        vName,
					Description: strings.TrimSpace(upVendor.Description),
					Icon:        strings.TrimSpace(upVendor.Icon),
					Status:      1,
					CreatedTime: now,
					UpdatedTime: now,
				}
				if createErr := model.DB.Create(&newVendor).Error; createErr == nil {
					vendorID = newVendor.Id
				}
			} else if err == nil {
				vendorID = existingVendor.Id
			}
		}

		desc := strings.TrimSpace(item.DescriptionTranslations.ZhCN)
		if desc == "" {
			desc = strings.TrimSpace(item.DescriptionTranslations.En)
		}
		if desc == "" {
			desc = strings.TrimSpace(item.Description)
		}
		endpointsJSON := ""
		if len(item.SupportedEndpointTypes) > 0 {
			if rawEp, err := common.Marshal(item.SupportedEndpointTypes); err == nil {
				endpointsJSON = string(rawEp)
			}
		}

		var existing model.Model
		err := model.DB.Where("model_name = ?", item.ModelName).First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			card := model.Model{
				ModelName:    item.ModelName,
				Description:  desc,
				Icon:         strings.TrimSpace(item.Icon),
				Tags:         strings.TrimSpace(item.Tags),
				VendorID:     vendorID,
				Endpoints:    endpointsJSON,
				Status:       1,
				SyncOfficial: 1,
				NameRule:     model.NameRuleExact,
				CreatedTime:  now,
				UpdatedTime:  now,
			}
			_ = model.DB.Create(&card).Error
		} else if err == nil && existing.SyncOfficial != 0 {
			updates := map[string]any{"status": 1, "updated_time": now}
			if existing.Description == "" && desc != "" {
				updates["description"] = desc
			}
			if existing.Icon == "" && item.Icon != "" {
				updates["icon"] = strings.TrimSpace(item.Icon)
			}
			if existing.VendorID == 0 && vendorID > 0 {
				updates["vendor_id"] = vendorID
			}
			_ = model.DB.Model(&model.Model{}).Where("id = ?", existing.Id).Updates(updates).Error
		}
	}
	model.RefreshPricing()
}

func retireUnroutedModelMetadata(removedModels []string) {
	if model.DB == nil || len(removedModels) == 0 || !model.DB.Migrator().HasTable(&model.Model{}) {
		return
	}
	for _, name := range removedModels {
		var remainingRoutes int64
		if err := model.DB.Model(&model.Ability{}).Where("model = ? AND enabled = ?", name, true).Count(&remainingRoutes).Error; err == nil && remainingRoutes == 0 {
			_ = model.DB.Where("model_name = ? AND name_rule = ?", name, model.NameRuleExact).Delete(&model.Model{}).Error
		}
	}
	model.RefreshPricing()
}

func GetRecentCatalogGuardianEvents() []CatalogSyncEvent {
	raw := readGuardianOption(catalogGuardianEventsOptionKey)
	if raw == "" {
		return []CatalogSyncEvent{}
	}
	var events []CatalogSyncEvent
	if err := common.UnmarshalJsonStr(raw, &events); err != nil || events == nil {
		return []CatalogSyncEvent{}
	}
	return events
}

func GetCachedCostMarginSheet() *CostMarginSheet {
	raw := readGuardianOption(catalogGuardianSheetOptionKey)
	if raw == "" {
		return nil
	}
	var sheet CostMarginSheet
	if err := common.UnmarshalJsonStr(raw, &sheet); err != nil {
		return nil
	}
	return &sheet
}

func appendCatalogGuardianEvents(newEvents []CatalogSyncEvent) {
	if len(newEvents) == 0 {
		return
	}
	existing := GetRecentCatalogGuardianEvents()
	combined := make([]CatalogSyncEvent, 0, len(newEvents)+len(existing))
	// Reverse-chronological order (newest first)
	for i := len(newEvents) - 1; i >= 0; i-- {
		combined = append(combined, newEvents[i])
	}
	combined = append(combined, existing...)
	if len(combined) > maxCatalogGuardianEvents {
		combined = combined[:maxCatalogGuardianEvents]
	}
	if encoded, err := common.Marshal(combined); err == nil {
		writeGuardianOption(catalogGuardianEventsOptionKey, string(encoded))
	}
}

func saveCostMarginSheet(sheet CostMarginSheet) {
	if encoded, err := common.Marshal(sheet); err == nil {
		writeGuardianOption(catalogGuardianSheetOptionKey, string(encoded))
	}
}

func loadGuardianRemoveStrikes() map[string]map[string]int {
	raw := readGuardianOption(catalogGuardianStrikesOptionKey)
	out := make(map[string]map[string]int)
	if raw != "" {
		_ = common.UnmarshalJsonStr(raw, &out)
	}
	if out == nil {
		out = make(map[string]map[string]int)
	}
	return out
}

func saveGuardianRemoveStrikes(strikes map[string]map[string]int) {
	if encoded, err := common.Marshal(strikes); err == nil {
		writeGuardianOption(catalogGuardianStrikesOptionKey, string(encoded))
	}
}

func readGuardianOption(key string) string {
	if model.DB == nil || !model.DB.Migrator().HasTable(&model.Option{}) {
		return ""
	}
	var opt model.Option
	if err := model.DB.Where(clause.Eq{Column: clause.Column{Name: "key"}, Value: key}).First(&opt).Error; err != nil {
		return ""
	}
	return opt.Value
}

func writeGuardianOption(key, value string) {
	if model.DB == nil || !model.DB.Migrator().HasTable(&model.Option{}) {
		return
	}
	opt := model.Option{Key: key, Value: value}
	_ = model.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value"}),
	}).Create(&opt).Error
}

func normalizeGuardianModels(names []string) []string {
	seen := make(map[string]bool, len(names))
	out := make([]string, 0, len(names))
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return out
}

func parseGuardianMapping(ch *model.Channel) map[string]string {
	if ch == nil || ch.ModelMapping == nil {
		return nil
	}
	raw := strings.TrimSpace(*ch.ModelMapping)
	if raw == "" || raw == "{}" {
		return nil
	}
	parsed := make(map[string]string)
	if err := common.UnmarshalJsonStr(raw, &parsed); err != nil {
		return nil
	}
	out := make(map[string]string, len(parsed))
	for k, v := range parsed {
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k != "" && v != "" {
			out[k] = v
		}
	}
	return out
}

func matchesIgnoredPattern(modelName string, ignored []string) bool {
	for _, ig := range ignored {
		if regexBody, ok := strings.CutPrefix(ig, "regex:"); ok {
			if matched, err := regexp.MatchString(strings.TrimSpace(regexBody), modelName); err == nil && matched {
				return true
			}
			continue
		}
		if ig == modelName {
			return true
		}
	}
	return false
}

func repriceModelsSet(changes []model.ModelPricingChange, modelName string) bool {
	for _, c := range changes {
		if c.ModelName == modelName {
			return true
		}
	}
	return false
}

func roundTwo(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*100) / 100
}

func roundFour(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*10000) / 10000
}

package service

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Bounds are independently reviewed cash estimates covering the entire sales
// group, including its wallet overrides and eligible subscription cohorts.
type CatalogMarginEvidence struct {
	RevenueFloor decimal.Decimal `json:"net_revenue_floor_usd"`
	CostCeiling  decimal.Decimal `json:"purchase_ceiling_usd"`
	Evidence     string          `json:"evidence"`
	InvoiceID    string          `json:"supplier_charge_id"`
}

// DirectCatalogEdit describes the model list, sales groups and upstream aliases
// proposed in the channel editor. Omitted fields retain their stored values.
type DirectCatalogEdit struct {
	Models       *string `json:"models,omitempty"`
	Group        *string `json:"group,omitempty"`
	ModelMapping *string `json:"model_mapping,omitempty"`
}

type CatalogChange struct {
	Edit *DirectCatalogEdit `json:"direct_edit,omitempty"`

	ChannelID int                              `json:"channel_id"`
	Action    string                           `json:"action"`
	Product   CatalogProduct                   `json:"product"`
	Binding   CatalogBinding                   `json:"binding"`
	ExpiresAt int64                            `json:"expires_at"`
	Reason    string                           `json:"reason"`
	Margins   map[string]CatalogMarginEvidence `json:"group_margin_evidence,omitempty"`
}
type CatalogImpact struct {
	ChannelGroups    []string                   `json:"channel_groups"`
	LastRouteGroups  []string                   `json:"last_route_groups,omitempty"`
	SubscriptionIDs  []int                      `json:"affected_active_subscription_ids,omitempty"`
	Retail           model.PricingValues        `json:"effective_retail,omitempty"`
	MinimumMarginBPS int                        `json:"minimum_margin_bps,omitempty"`
	MarginBPS        map[string]decimal.Decimal `json:"reviewed_margin_bps,omitempty"`
	UserIDs          []int                      `json:"potentially_affected_users,omitempty"`
	Plans            []model.SubscriptionPlan   `json:"eligible_plans,omitempty"`
	Digest           string                     `json:"digest"`
}
type catalogApproval struct {
	Change   CatalogChange `json:"change"`
	Digest   string        `json:"digest"`
	Operator int           `json:"operator"`
}

func catalogApprovalKey(channel int, action, name string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d/%s/%s", channel, action, name))))
}

func ReviewCatalogChange(req CatalogChange, confirm string, operator int) (CatalogImpact, error) {
	var out CatalogImpact
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		var ch model.Channel
		if err := tx.First(&ch, req.ChannelID).Error; err != nil {
			return err
		}
		var err error
		var target *model.Channel
		if patch := req.Edit; patch != nil {
			copy := ch
			if patch.Models != nil && *patch.Models != "" {
				copy.Models = *patch.Models
			}
			if patch.Group != nil && *patch.Group != "" {
				copy.Group = *patch.Group
			}
			if patch.ModelMapping != nil {
				copy.ModelMapping = patch.ModelMapping
			}
			target = &copy
		}
		out, err = assessCatalogChange(tx, &ch, target, req)
		if err != nil || confirm == "" {
			return err
		}
		if confirm != out.Digest || operator <= 0 {
			return errors.New("catalog review changed; preview again")
		}
		data, err := common.Marshal(catalogApproval{req, confirm, operator})
		if err != nil {
			return err
		}
		row := model.CatalogChangeApproval{ID: catalogApprovalKey(ch.Id, req.Action, req.Product.ID), Review: string(data)}
		return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.AssignmentColumns([]string{"review"})}).Create(&row).Error
	})
	return out, err
}

// Consume inside the same serializable transaction that writes the channel and
// its abilities. A failed or stale batch leaves its approvals available.
func ConsumeCatalogApprovals(tx *gorm.DB, ch *model.Channel, added, removed []string) error {
	for _, op := range []struct {
		action string
		names  []string
	}{{"add", added}, {"remove", removed}} {
		for _, name := range op.names {
			hasApproval, err := consumeCatalogApprovalIfPresent(tx, ch, nil, op.action, name)
			if err != nil {
				return err
			}
			if !hasApproval && op.action == "add" && ch.Status == common.ChannelStatusEnabled {
				if err := EnsureModelHasEffectiveRetailPrice(tx, name); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func consumeCatalogApprovalIfPresent(tx *gorm.DB, ch, target *model.Channel, action, name string) (bool, error) {
	if !tx.Migrator().HasTable(&model.CatalogChangeApproval{}) {
		return false, nil
	}
	var row model.CatalogChangeApproval
	key := catalogApprovalKey(ch.Id, action, name)
	err := tx.Where("id = ?", key).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var approval catalogApproval
	if err := common.UnmarshalJsonStr(row.Review, &approval); err != nil {
		return false, err
	}
	r := approval.Change
	if r.ChannelID != ch.Id || r.Action != action || r.Product.ID != name || approval.Operator <= 0 || (target != nil) != (r.Edit != nil) {
		return false, errors.New("invalid catalog approval")
	}
	now, err := assessCatalogChange(tx, ch, target, r)
	if err != nil {
		return false, err
	}
	if now.Digest != approval.Digest {
		return false, fmt.Errorf("catalog review changed for %s; preview again", name)
	}
	if result := tx.Delete(&row); result.Error != nil {
		return false, result.Error
	} else if result.RowsAffected != 1 {
		return false, errors.New("catalog approval already consumed")
	}
	return true, nil
}

// EnsureModelHasEffectiveRetailPrice rejects routing a model on an enabled
// channel unless a valid positive retail price is configured.
func EnsureModelHasEffectiveRetailPrice(tx *gorm.DB, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("model name is required")
	}
	retail, err := model.RetailTermsForReview(tx, name)
	if err != nil {
		return err
	}
	if mode, _ := retail["billing_setting.billing_mode"].(string); mode == "tiered_expr" {
		expr, _ := retail["billing_setting.billing_expr"].(string)
		expr = strings.TrimSpace(expr)
		if expr == "" {
			return fmt.Errorf("model %s has no valid retail price configured (empty billing expression)", name)
		}
		if _, err := billingexpr.CompileFromCache(expr); err != nil {
			return fmt.Errorf("model %s has invalid retail billing expression: %w", name, err)
		}
		sampleUSD, _, err := billingexpr.RunExpr(expr, billingexpr.TokenParams{P: 1000, C: 1000, Len: 1000})
		if err != nil || sampleUSD <= 0 {
			return fmt.Errorf("model %s billing expression must produce a positive retail price", name)
		}
		return nil
	}
	if price, ok := toPositivePriceFloat(retail["ModelPrice"]); ok && price > 0 {
		return nil
	}
	if ratio, ok := toPositivePriceFloat(retail["ModelRatio"]); ok && ratio > 0 {
		return nil
	}
	return fmt.Errorf("model %s has no valid retail price configured; configure pricing before enabling channel route", name)
}

func toPositivePriceFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, n > 0
	case float32:
		return float64(n), n > 0
	case int:
		return float64(n), n > 0
	case int64:
		return float64(n), n > 0
	case json.Number:
		f, err := n.Float64()
		return f, err == nil && f > 0
	default:
		return 0, false
	}
}

// Resolve the actual sales groups gaining and losing this model binding.
func catalogRouteDelta(before, after *model.Channel, name string) (added, removed []string, err error) {
	hasOld := slices.Contains(before.GetModels(), name)
	hasNew := slices.Contains(after.GetModels(), name)
	var oldGroups, newGroups []string
	if hasOld {
		oldGroups = strings.Split(before.Group, ",")
	}
	if hasNew {
		newGroups = strings.Split(after.Group, ",")
	}
	if hasOld && hasNew && before.GetModelMapping() != after.GetModelMapping() {
		previous, _, err := model.ResolveChannelModel(name, before.GetModelMapping())
		if err != nil {
			return nil, nil, err
		}
		next, _, err := model.ResolveChannelModel(name, after.GetModelMapping())
		if err != nil {
			return nil, nil, err
		}
		if next != previous {
			return newGroups, oldGroups, nil
		}
	}
	for _, g := range newGroups {
		if !slices.Contains(oldGroups, g) {
			added = append(added, g)
		}
	}
	for _, g := range oldGroups {
		if !slices.Contains(newGroups, g) {
			removed = append(removed, g)
		}
	}
	return added, removed, nil
}

func ReviewDirectChannelEdit(tx *gorm.DB, before, after *model.Channel) error {
	if before.Models == after.Models && before.Group == after.Group && before.GetModelMapping() == after.GetModelMapping() {
		return nil
	}
	names := append(before.GetModels(), after.GetModels()...)
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		added, removed, err := catalogRouteDelta(before, after, name)
		if err != nil {
			return err
		}
		if len(removed) > 0 {
			if _, err := consumeCatalogApprovalIfPresent(tx, before, after, "remove", name); err != nil {
				return err
			}
		}
		if len(added) > 0 {
			hasApproval, err := consumeCatalogApprovalIfPresent(tx, before, after, "add", name)
			if err != nil {
				return err
			}
			if !hasApproval && after.Status == common.ChannelStatusEnabled {
				if err := EnsureModelHasEffectiveRetailPrice(tx, name); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func assessCatalogChange(tx *gorm.DB, ch, target *model.Channel, r CatalogChange) (CatalogImpact, error) {
	out := CatalogImpact{ChannelGroups: ch.GetGroups()}
	now := common.GetTimestamp()
	name := r.Product.ID
	if name == "" || strings.TrimSpace(r.Reason) == "" || r.ExpiresAt <= now {
		return out, errors.New("catalog change needs a model, reason and unexpired review")
	}
	var editBasis any
	if target != nil {
		added, removed, err := catalogRouteDelta(ch, target, name)
		if err != nil {
			return out, err
		}
		editBasis = []any{ch.Models, ch.Group, ch.GetModelMapping(), target.Models, target.Group, target.GetModelMapping()}
		if r.Action == "add" {
			out.ChannelGroups = added
			ch = target
		} else {
			out.ChannelGroups = removed
		}
		if len(out.ChannelGroups) == 0 {
			return out, errors.New("model binding is unchanged for this action")
		}
	}
	settings := ch.GetOtherSettings()
	var terms any
	switch r.Action {
	case "add":
		if target == nil && (!slices.Contains(settings.UpstreamModelUpdateLastDetectedModels, name) || slices.Contains(ch.GetModels(), name)) {
			return out, errors.New("listing is not pending")
		}
		var err error
		terms, err = reviewListingTerms(tx, ch, r, &out)
		if err != nil {
			return out, err
		}
	case "remove":
		if target == nil && (!slices.Contains(settings.UpstreamModelUpdateLastRemovedModels, name) || !slices.Contains(ch.GetModels(), name)) {
			return out, errors.New("removal is not pending")
		}
		var routes []model.Ability
		if err := tx.Model(&model.Ability{}).Joins("JOIN channels ON channels.id = abilities.channel_id").Where("abilities.model = ? AND abilities.enabled = ? AND channels.status = ?", name, true, common.ChannelStatusEnabled).Order("abilities.channel_id").Find(&routes).Error; err != nil {
			return out, err
		}
		for _, group := range out.ChannelGroups {
			sole, alternate := false, false
			for _, a := range routes {
				if a.Group == group {
					if a.ChannelId == ch.Id {
						sole = true
					} else {
						alternate = true
					}
				}
			}
			if sole && !alternate {
				out.LastRouteGroups = append(out.LastRouteGroups, group)
			}
		}
	default:
		return out, errors.New("expected add or remove")
	}
	groups := out.LastRouteGroups
	if r.Action == "add" {
		groups = out.ChannelGroups
	}
	if len(groups) > 0 {
		var subscriptions []model.UserSubscription
		if err := tx.Select("id", "user_id", "plan_id", "upgrade_group").Where("status = ? AND end_time > ?", "active", now).Order("id").Find(&subscriptions).Error; err != nil {
			return out, err
		}
		activePlans := map[int]bool{}
		for _, sub := range subscriptions {
			if sub.UpgradeGroup == "" || slices.ContainsFunc(groups, func(g string) bool { return sub.UpgradeGroup == g || IsUserSelectableGroup(sub.UpgradeGroup, g) }) {
				activePlans[sub.PlanId] = true
				if r.Action == "remove" {
					out.SubscriptionIDs = append(out.SubscriptionIDs, sub.Id)
				}
			}
		}
		var plans []model.SubscriptionPlan
		if err := tx.Where("enabled = ? OR id IN ?", true, slices.Collect(maps.Keys(activePlans))).Order("id").Find(&plans).Error; err != nil {
			return out, err
		}
		for _, p := range plans {
			for _, g := range groups {
				if activePlans[p.Id] || p.UpgradeGroup == "" || p.UpgradeGroup == g || IsUserSelectableGroup(p.UpgradeGroup, g) {
					out.Plans = append(out.Plans, p)
					break
				}
			}
		}
		if r.Action == "remove" {
			var users []model.User
			if err := tx.Select([]string{"id", "group"}).Where("status = ?", common.UserStatusEnabled).Order("id").Find(&users).Error; err != nil {
				return out, err
			}
			for _, u := range users {
				for _, g := range groups {
					if u.Group == g || IsUserSelectableGroup(u.Group, g) {
						out.UserIDs = append(out.UserIDs, u.Id)
						break
					}
				}
			}
		}
	}
	// A scan timestamp or an unrelated pending suggestion does not change a route.
	reviewedChannel := *ch
	if ch.OtherSettings != "" {
		var settings map[string]json.RawMessage
		if err := common.UnmarshalJsonStr(ch.OtherSettings, &settings); err != nil {
			return out, err
		}
		for _, key := range []string{"upstream_model_update_last_check_time", "upstream_model_update_last_detected_models", "upstream_model_update_last_removed_models", "upstream_model_update_ignored_models"} {
			delete(settings, key)
		}
		normalized, err := common.Marshal(settings)
		if err != nil {
			return out, err
		}
		reviewedChannel.OtherSettings = string(normalized)
	}
	transport, err := routeDigest(&reviewedChannel, nil)
	if err != nil {
		return out, err
	}
	basis := []any{r, out, terms, transport, ch.Status, ch.Models}
	if editBasis != nil {
		basis = append(basis, editBasis)
	}
	b, err := common.Marshal(basis)
	if err != nil {
		return out, err
	}
	out.Digest = fmt.Sprintf("%x", sha256.Sum256(b))
	return out, nil
}

// reviewListingTerms binds the identity, procurement evidence, retail prices and
// group-level cash bounds the operator approves for a new routable model.
func reviewListingTerms(tx *gorm.DB, ch *model.Channel, r CatalogChange, out *CatalogImpact) ([]any, error) {
	name := r.Product.ID
	now := common.GetTimestamp()
	upstream, _, err := model.ResolveChannelModel(name, ch.GetModelMapping())
	if err != nil {
		return nil, err
	}
	binding := r.Binding
	if binding.ChannelID != ch.Id || binding.PublicModel != name || binding.UpstreamModel != upstream || ch.ChannelInfo.IsMultiKey {
		return nil, errors.New("listing requires the reviewed single-key upstream mapping")
	}
	ref := supplierKeyRef(ch.Key)
	review, err := reviewModelCatalog(tx, CatalogReviewInput{Products: []CatalogProduct{r.Product}, Bindings: []CatalogBinding{binding}, Sources: []CatalogSource{{ChannelID: ch.Id, KeyRef: ref}}}, now)
	if err != nil {
		return nil, err
	}
	if review.Products[0].Decision != "review_listing" {
		return nil, errors.New("public model identity, lifecycle, demand or supplier mapping unverified")
	}
	view, err := readSupplierCatalog(tx, ch.Id, ref, upstream)
	if err != nil {
		return nil, err
	}
	if _, _, ok := view.highestVerifiedMultiplier(); !ok {
		return nil, errors.New("procurement scope or prices unverified")
	}
	item := view.Prices[0]
	switch {
	case item.BillingMode == "tiered_expr":
		if _, err := billingexpr.CompileFromCache(sanitizeUpstreamTokenExpr(item.BillingExpr)); err != nil {
			return nil, fmt.Errorf("invalid supplier expression: %w", err)
		}
	case item.QuotaType == 0 && item.ModelRatio > 0, item.QuotaType == 1 && item.ModelPrice > 0:
		// The verified account quote supplies the token or per-call price.
	default:
		return nil, errors.New("supplier price unavailable for this billing mode")
	}
	var policies []model.ModelPricePolicy
	if err := tx.Where("enabled = ? AND (public_model IN ? OR scope = ?)", true, []string{name, model.GlobalPricePolicyModel}, model.PricePolicyScopeGlobal).Order("id").Find(&policies).Error; err != nil {
		return nil, err
	}
	var global *model.ModelPricePolicy
	for i := range policies {
		if policies[i].IsGlobal() {
			global = &policies[i]
			break
		}
	}
	floor := 0
	hasPolicy := false
	for _, p := range policies {
		if p.IsGlobal() {
			continue
		}
		p.ApplyGlobalDefaults(global)
		floor = max(floor, p.MinimumMarginBPS)
		hasPolicy = hasPolicy || p.PublicModel == name
	}
	if !hasPolicy || len(out.ChannelGroups) == 0 || len(r.Margins) != len(out.ChannelGroups) {
		return nil, errors.New("model price policy and margin evidence for every sales group required")
	}
	out.MinimumMarginBPS = floor
	out.MarginBPS = make(map[string]decimal.Decimal, len(out.ChannelGroups))
	for _, group := range out.ChannelGroups {
		e := r.Margins[group]
		if strings.TrimSpace(e.Evidence) == "" || !boundedQuoteNumber(e.RevenueFloor) || !boundedQuoteNumber(e.CostCeiling) || !e.RevenueFloor.IsPositive() || !e.CostCeiling.IsPositive() {
			return nil, fmt.Errorf("missing or insufficient cash margin for %s", group)
		}
		net := e.RevenueFloor.Sub(e.CostCeiling).Mul(decimal.NewFromInt(10000))
		if net.LessThan(e.RevenueFloor.Mul(decimal.NewFromInt(int64(floor)))) {
			return nil, fmt.Errorf("insufficient cash margin for %s", group)
		}
		out.MarginBPS[group] = net.Div(e.RevenueFloor)
		var invoice model.SupplierCharge
		if err := tx.Where("id = ? AND channel_id = ? AND key_ref = ? AND upstream_model = ?", e.InvoiceID, ch.Id, ref, upstream).Take(&invoice).Error; err != nil {
			return nil, fmt.Errorf("invoice evidence for %s: %w", group, err)
		}
		amount, err := decimal.NewFromString(invoice.SupplierQuota)
		if err != nil || !amount.IsPositive() || !slices.ContainsFunc(view.VerifiedGroups, func(term SupplierGroupTerm) bool { return term.Group == invoice.SettlementGroup }) {
			return nil, errors.New("supplier invoice must show a charge in the verified settlement scope")
		}
	}
	retail, err := model.RetailTermsForReview(tx, name)
	if err != nil {
		return nil, err
	}
	expr, _ := retail["billing_setting.billing_expr"].(string)
	hasRate := retail["ModelPrice"] != nil || retail["ModelRatio"] != nil
	if retail["billing_setting.billing_mode"] == "tiered_expr" {
		if _, err := billingexpr.CompileFromCache(expr); err != nil {
			return nil, fmt.Errorf("invalid retail expression: %w", err)
		}
		hasRate = strings.TrimSpace(expr) != ""
	}
	if !hasRate {
		return nil, errors.New("effective retail price unavailable")
	}
	out.Retail = retail
	return []any{view.Digest, view.VerifiedGroups, ref, policies, ratio_setting.GetGroupRatioCopy(), ratio_setting.GetGroupRatioSetting().GroupGroupRatio.ReadAll()}, nil
}

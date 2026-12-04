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
type CatalogChange struct {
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
		out, err = assessCatalogChange(tx, &ch, req)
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
			var row model.CatalogChangeApproval
			key := catalogApprovalKey(ch.Id, op.action, name)
			err := tx.Where("id = ?", key).Take(&row).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("catalog approval required for %s %s", op.action, name)
			}
			if err != nil {
				return err
			}
			var approval catalogApproval
			if err := common.UnmarshalJsonStr(row.Review, &approval); err != nil {
				return err
			}
			r := approval.Change
			if r.ChannelID != ch.Id || r.Action != op.action || r.Product.ID != name || approval.Operator <= 0 {
				return errors.New("invalid catalog approval")
			}
			now, err := assessCatalogChange(tx, ch, r)
			if err != nil {
				return err
			}
			if now.Digest != approval.Digest {
				return fmt.Errorf("catalog review changed for %s; preview again", name)
			}
			if result := tx.Delete(&row); result.Error != nil {
				return result.Error
			} else if result.RowsAffected != 1 {
				return errors.New("catalog approval already consumed")
			}
		}
	}
	return nil
}

func assessCatalogChange(tx *gorm.DB, ch *model.Channel, r CatalogChange) (CatalogImpact, error) {
	out := CatalogImpact{ChannelGroups: ch.GetGroups()}
	now := common.GetTimestamp()
	name := r.Product.ID
	if name == "" || strings.TrimSpace(r.Reason) == "" || r.ExpiresAt <= now {
		return out, errors.New("catalog change needs a model, reason and unexpired review")
	}
	settings := ch.GetOtherSettings()
	var terms any
	switch r.Action {
	case "add":
		if !slices.Contains(settings.UpstreamModelUpdateLastDetectedModels, name) || slices.Contains(ch.GetModels(), name) {
			return out, errors.New("listing is not pending")
		}
		var err error
		terms, err = reviewListingTerms(tx, ch, r, &out)
		if err != nil {
			return out, err
		}
	case "remove":
		if !slices.Contains(settings.UpstreamModelUpdateLastRemovedModels, name) || !slices.Contains(ch.GetModels(), name) {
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
	b, err := common.Marshal([]any{r, out, terms, transport, ch.Status, ch.Models})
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
		if _, err := billingexpr.CompileFromCache(item.BillingExpr); err != nil {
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

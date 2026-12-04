package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// SupplierAudit lists immutable supplier evidence. Account-level prices and
// provider request IDs are visible only through the root pricing console.
func GetSupplierCatalog(c *gin.Context) {
	channel, err := strconv.Atoi(c.Query("channel_id"))
	if err != nil || channel < 1 {
		c.JSON(400, gin.H{"success": false, "message": "invalid channel_id"})
		return
	}
	key := c.Query("key_ref")
	if key == "" {
		var rows []model.SupplierCatalog
		if err := model.DB.Select("id, channel_id, key_ref, observed_at, expires_at").Where("channel_id = ?", channel).Order("observed_at desc, id desc").Limit(100).Find(&rows).Error; err != nil {
			common.ApiError(c, err)
			return
		}
		common.ApiSuccess(c, rows)
		return
	}
	view, err := service.ReadSupplierCatalog(channel, key, c.Query("upstream_model"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, view)
}

func ReviewSupplierScope(c *gin.Context) {
	var input service.SupplierScopeReview
	if err := common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10), &input); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := service.ReviewSupplierScope(input, c.GetInt("id")); err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "pricing.supplier_scope.review", map[string]any{"channel_id": input.ChannelID, "model": input.UpstreamModel, "catalog_digest": input.CatalogDigest, "groups": len(input.Groups)})
	common.ApiSuccess(c, true)
}

func GetModelSalesInventory(c *gin.Context) {
	name := strings.TrimSpace(c.Query("model"))
	if name == "" {
		var names []string
		err := model.DB.Model(&model.Ability{}).Distinct("abilities.model").Joins("JOIN channels ON channels.id = abilities.channel_id").Where("abilities.enabled = ? AND channels.status = ?", true, common.ChannelStatusEnabled).Order("abilities.model").Pluck("abilities.model", &names).Error
		if err != nil {
			common.ApiError(c, err)
			return
		}
		common.ApiSuccess(c, names)
		return
	}
	rows, err := service.ModelSalesInventory(name)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	prices, err := model.GetModelPricingSnapshot([]string{name})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var plans []struct {
		ID                      int      `json:"id"`
		Title                   string   `json:"title"`
		UpgradeGroup            string   `json:"upgrade_group"`
		PriceAmount             float64  `json:"price_amount"`
		Currency                string   `json:"currency"`
		QuotaResetPeriod        string   `json:"quota_reset_period"`
		QuotaResetCustomSeconds int64    `json:"quota_reset_custom_seconds"`
		TotalAmount             int64    `json:"total_amount"`
		Access                  string   `gorm:"-" json:"access"`
		EligibleGroups          []string `gorm:"-" json:"eligible_groups,omitempty"`
	}
	err = model.DB.Model(&model.SubscriptionPlan{}).Select("id, title, upgrade_group, price_amount, currency, quota_reset_period, quota_reset_custom_seconds, total_amount").Where("enabled = ?", true).Order("id").Find(&plans).Error
	if err != nil {
		common.ApiError(c, err)
		return
	}
	for i := range plans {
		plans[i].Access, plans[i].EligibleGroups = service.PlanModelAccess(plans[i].UpgradeGroup, rows)
	}
	common.ApiSuccess(c, gin.H{"groups": rows, "pricing": prices.Entries, "plans": plans, "cost_routes": service.ApprovedCostRoutePreviews(name)})
}

func GetSupplierCharges(c *gin.Context) {
	channel, err := strconv.Atoi(c.Query("channel_id"))
	if err != nil || channel < 1 {
		c.JSON(400, gin.H{"success": false, "message": "invalid channel_id"})
		return
	}
	if raw := c.Query("line_id"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		rows, err := service.ReconcileSupplierCharges(channel, c.Query("key_ref"), id)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		common.ApiSuccess(c, rows)
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	offset, _ := strconv.Atoi(c.Query("offset"))
	if limit < 1 || limit > 100 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	query := model.DB.Where("channel_id = ?", channel)
	if ref := c.Query("key_ref"); ref != "" {
		query = query.Where("key_ref = ?", ref)
	}
	if name := c.Query("upstream_model"); name != "" {
		query = query.Where("upstream_model = ?", name)
	}
	var rows []model.SupplierCharge
	if err := query.Order("occurred_at desc, id desc").Offset(offset).Limit(limit).Find(&rows).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, rows)
}

func ReconcileWalletStatement(c *gin.Context) {
	var input service.WalletStatement
	if err := common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20), &input); err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := service.ReconcileWalletStatement(input)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}

func ReconcileSubscriptionStatement(c *gin.Context) {
	var input service.SubscriptionCashStatement
	if err := common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20), &input); err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := service.ReconcileSubscriptionStatement(input)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}

func PreviewModelCatalog(c *gin.Context) {
	var input service.CatalogReviewInput
	if err := common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20), &input); err != nil {
		common.ApiError(c, err)
		return
	}
	review, err := service.ReviewModelCatalog(input, time.Now())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, review)
}

func PreviewCostRouteProposal(c *gin.Context) {
	var cfg service.CostRoutePolicy
	if err := common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20), &cfg); err != nil {
		common.ApiError(c, err)
		return
	}
	draft, err := service.PrepareCostRouteProposal(cfg)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error(), "data": draft.Reviews})
		return
	}
	common.ApiSuccess(c, draft)
}

func PreviewFailoverDrill(c *gin.Context) {
	var input service.ModelFailoverDrill
	if err := common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20), &input); err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := service.PreviewFailoverDrill(input)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}

func PreviewSupplierCosts(c *gin.Context) {
	var input service.ChannelPricingInput
	if err := common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20), &input); err != nil {
		common.ApiError(c, err)
		return
	}
	view, err := service.PreviewChannelPricing(input)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, view)
}

func ImportPricingOffers(c *gin.Context) {
	var request struct {
		Offers []model.UpstreamModelOffer `json:"offers"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err := service.ValidateAndImportPricingOffers(request.Offers); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	recordManageAudit(c, "pricing.offers.import", map[string]interface{}{"count": len(request.Offers)})
	common.ApiSuccess(c, gin.H{"imported": len(request.Offers)})
}

func SyncPricingOffers(c *gin.Context) {
	var request struct {
		ChannelIDs []int `json:"channel_ids"`
	}
	if c.Request.ContentLength > 0 {
		if err := common.DecodeJson(c.Request.Body, &request); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
			return
		}
	}
	result, err := service.RunPricingOfferSync(c.Request.Context(), request.ChannelIDs, "manual")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error(), "data": result})
		return
	}
	recordManageAudit(c, "pricing.offers.sync", map[string]interface{}{"channel_ids": request.ChannelIDs, "imported": result.Imported})
	common.ApiSuccess(c, result)
}

func GetPricingOffers(c *gin.Context) {
	limit, _ := strconv.Atoi(c.Query("limit"))
	offset, _ := strconv.Atoi(c.Query("offset"))
	channelID, _ := strconv.Atoi(c.Query("channel_id"))
	page, err := model.ListUpstreamModelOffersPage(model.UpstreamModelOfferQuery{
		PublicModel:    c.Query("model"),
		Keyword:        c.Query("q"),
		SourceType:     c.Query("source_type"),
		ChannelID:      channelID,
		IncludeExpired: c.Query("include_expired") == "true",
		Limit:          limit,
		Offset:         offset,
	})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, page)
}

func GetModelFallbackPreview(c *gin.Context) {
	name := strings.TrimSpace(c.Query("model"))
	if name == "" || len(name) > 191 || name == model.GlobalPricePolicyModel {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "a public model is required"})
		return
	}
	preview, err := service.GetModelFallbackPreview(name)
	if errors.Is(err, service.ErrFallbackPolicyMissing) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, preview)
}

func UpsertPricingPolicy(c *gin.Context) {
	var policy model.ModelPricePolicy
	if err := common.DecodeJson(c.Request.Body, &policy); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err := service.ValidateAndUpsertPricePolicy(&policy); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	recordManageAudit(c, "pricing.policy.update", map[string]interface{}{"model": policy.PublicModel, "tier": policy.ServiceTier})
	common.ApiSuccess(c, policy)
}

func GetPricingPolicies(c *gin.Context) {
	policies, err := model.ListModelPricePolicies()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, policies)
}

func RecalculatePricing(c *gin.Context) {
	task, created, err := service.EnqueueSystemTask(model.SystemTaskTypePricingRecalculate, map[string]any{"manual": true})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "pricing.recalculate", map[string]interface{}{"task_id": task.TaskID, "created": created})
	common.ApiSuccess(c, gin.H{"task": task.ToResponse(), "created": created})
}

func GetPricingProposals(c *gin.Context) {
	limit, _ := strconv.Atoi(c.Query("limit"))
	offset, _ := strconv.Atoi(c.Query("offset"))
	reviews, total, err := service.ListPricingProposalReviewsPage(c.Query("status"), limit, offset)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": reviews, "total": total, "limit": limit, "offset": offset})
}

func ApprovePricingProposal(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		common.ApiErrorMsg(c, "invalid proposal id")
		return
	}
	if err := service.ApprovePricingProposal(id, c.GetInt("id")); err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "pricing.proposal.approve", map[string]interface{}{"id": id})
	common.ApiSuccess(c, nil)
}

func RejectPricingProposal(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		common.ApiErrorMsg(c, "invalid proposal id")
		return
	}
	if err := service.RejectPricingProposal(id); err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "pricing.proposal.reject", map[string]interface{}{"id": id})
	common.ApiSuccess(c, nil)
}

func PublishPricingProposal(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		common.ApiErrorMsg(c, "invalid proposal id")
		return
	}
	if err := service.PublishPricingProposal(id); err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "pricing.proposal.publish", map[string]interface{}{"id": id})
	common.ApiSuccess(c, nil)
}

func BatchUpdatePricingProposals(c *gin.Context) {
	var request struct {
		Action string  `json:"action"`
		IDs    []int64 `json:"ids"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if len(request.IDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "ids is required"})
		return
	}
	var result *service.PricingProposalBatchResult
	switch request.Action {
	case "approve":
		result = service.BatchApprovePricingProposals(request.IDs, c.GetInt("id"))
	case "reject":
		result = service.BatchRejectPricingProposals(request.IDs)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "action must be approve or reject"})
		return
	}
	recordManageAudit(c, "pricing.proposal.batch_"+request.Action, map[string]interface{}{"ids": request.IDs, "succeeded": len(result.Succeeded), "failed": len(result.Failed)})
	common.ApiSuccess(c, result)
}

func DisablePricingPolicy(c *gin.Context) {
	var request struct {
		PublicModel string `json:"public_model"`
		ServiceTier string `json:"service_tier"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if request.ServiceTier == "" {
		request.ServiceTier = "default"
	}
	disabled, err := service.DisablePricingPolicyByModel(request.PublicModel, request.ServiceTier)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	recordManageAudit(c, "pricing.policy.disable", map[string]interface{}{"model": request.PublicModel, "tier": request.ServiceTier})
	common.ApiSuccess(c, gin.H{"disabled": disabled})
}

func GetPricingRisks(c *gin.Context) {
	risks, err := service.PricingRisks()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, risks)
}

func GetPricingSyncRuns(c *gin.Context) {
	limit, _ := strconv.Atoi(c.Query("limit"))
	runs, err := model.ListPricingSyncRuns(limit)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	latest, err := model.LatestPricingSyncRun()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": runs, "latest": latest})
}

func GetPricingCalibrations(c *gin.Context) {
	limit, _ := strconv.Atoi(c.Query("limit"))
	offset, _ := strconv.Atoi(c.Query("offset"))
	channelID, _ := strconv.Atoi(c.Query("channel_id"))
	rows, total, err := model.ListUpstreamCostCalibrationsPage(c.Query("q"), channelID, limit, offset)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	summary, err := service.PricingCalibrationSummary()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": rows, "total": total, "limit": limit, "offset": offset, "summary": summary})
}

func SyncPricingCalibrations(c *gin.Context) {
	var request struct {
		ChannelIDs []int `json:"channel_ids"`
	}
	if c.Request.ContentLength > 0 {
		if err := common.DecodeJson(c.Request.Body, &request); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
			return
		}
	}
	result, err := service.RunPricingCalibration(c.Request.Context(), request.ChannelIDs, "manual")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error(), "data": result})
		return
	}
	recordManageAudit(c, "pricing.calibration.sync", map[string]interface{}{
		"channel_ids": request.ChannelIDs, "applied": result.Applied, "skipped": result.Skipped,
	})
	common.ApiSuccess(c, result)
}

// PinPricingCalibration lets an operator store a ratio measured by hand, which
// is the only option for a model with too little traffic to calibrate.
func PinPricingCalibration(c *gin.Context) {
	var request struct {
		ChannelID   int     `json:"channel_id"`
		PublicModel string  `json:"public_model"`
		Ratio       float64 `json:"effective_ratio"`
		Reason      string  `json:"reason"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if request.Ratio <= 0 {
		if err := service.ClearPinnedUpstreamCostCalibration(request.ChannelID, request.PublicModel); err != nil {
			common.ApiError(c, err)
			return
		}
		recordManageAudit(c, "pricing.calibration.clear", map[string]interface{}{
			"channel_id": request.ChannelID, "model": request.PublicModel,
		})
		common.ApiSuccess(c, nil)
		return
	}
	if err := service.PinUpstreamCostCalibration(request.ChannelID, request.PublicModel, request.Ratio, request.Reason); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	recordManageAudit(c, "pricing.calibration.pin", map[string]interface{}{
		"channel_id": request.ChannelID, "model": request.PublicModel, "ratio": request.Ratio,
	})
	common.ApiSuccess(c, nil)
}

// ReviewCatalogChange previews one channel change. A second request with the
// reviewed digest authorizes the existing single and batch apply endpoints.
func ReviewCatalogChange(c *gin.Context) {
	var req struct {
		service.CatalogChange
		Confirm string `json:"confirm_digest"`
	}
	if err := common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20), &req); err != nil {
		common.ApiError(c, err)
		return
	}
	review, err := service.ReviewCatalogChange(req.CatalogChange, req.Confirm, c.GetInt("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if req.Confirm != "" {
		recordManageAudit(c, "pricing.catalog_change_approved", map[string]interface{}{"channel_id": req.ChannelID, "model": req.Product.ID, "action": req.Action, "digest": review.Digest})
	}
	common.ApiSuccess(c, review)
}

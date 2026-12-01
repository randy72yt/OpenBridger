package controller

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

type AgentPlanPublicView struct {
	Code          string  `json:"code"`
	PriceCNY      int     `json:"price_cny"`
	HostedMonths  int     `json:"hosted_months"`
	DiscountRatio float64 `json:"discount_ratio"`
	GroupName     string  `json:"group_name"`
}

type AgentProgramPublicSummary struct {
	Enabled            bool                  `json:"enabled"`
	SubdomainBase      string                `json:"subdomain_base"`
	RenewalMonthlyCNY  int                   `json:"renewal_monthly_cny"`
	RebateRatio        float64               `json:"rebate_ratio"`
	MinWithdrawalCNY   int                   `json:"min_withdrawal_cny"`
	PaymentInstruction string                `json:"payment_instruction,omitempty"`
	Plans              []AgentPlanPublicView `json:"plans"`
}

func BuildAgentProgramPublicSummary() AgentProgramPublicSummary {
	cfg := system_setting.GetAgentProgramSettings()
	if system_setting.IsAgentSiteMode() {
		return AgentProgramPublicSummary{Enabled: false}
	}
	return AgentProgramPublicSummary{
		Enabled:            cfg.Enabled,
		SubdomainBase:      cfg.SubdomainBase,
		RenewalMonthlyCNY:  cfg.RenewalMonthlyCNY,
		RebateRatio:        cfg.RebateRatio,
		MinWithdrawalCNY:   cfg.MinWithdrawalCNY,
		PaymentInstruction: cfg.PaymentInstruction,
		Plans: []AgentPlanPublicView{
			{
				Code:          model.AgentPlanPilot98,
				PriceCNY:      cfg.Pilot98PriceCNY,
				HostedMonths:  cfg.Pilot98Months,
				DiscountRatio: cfg.Pilot98DiscountRatio,
				GroupName:     cfg.Pilot98Group,
			},
			{
				Code:          model.AgentPlanPro198,
				PriceCNY:      cfg.Pro198PriceCNY,
				HostedMonths:  cfg.Pro198Months,
				DiscountRatio: cfg.Pro198DiscountRatio,
				GroupName:     cfg.Pro198Group,
			},
		},
	}
}

func GetAgentProgramInfo(c *gin.Context) {
	common.ApiSuccess(c, BuildAgentProgramPublicSummary())
}

func CheckAgentSubdomain(c *gin.Context) {
	rawSlug := c.Query("slug")
	normalized, err := system_setting.ValidateSubdomainSlug(rawSlug)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"data": gin.H{
				"valid":     false,
				"available": false,
				"slug":      strings.ToLower(strings.TrimSpace(rawSlug)),
				"reason":    err.Error(),
			},
		})
		return
	}

	excludeUserID := c.GetInt("id")
	available, dbErr := model.IsSubdomainSlugAvailable(normalized, excludeUserID)
	if dbErr != nil {
		common.ApiError(c, dbErr)
		return
	}
	cfg := system_setting.GetAgentProgramSettings()
	reason := ""
	if !available {
		reason = model.ErrSubdomainAlreadyTaken.Error()
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"valid":        true,
			"available":    available,
			"slug":         normalized,
			"full_domain":  normalized + "." + cfg.SubdomainBase,
			"reason":       reason,
		},
	})
}

func GetSelfAgentApplication(c *gin.Context) {
	userID := c.GetInt("id")
	app, err := model.GetLatestAgentApplicationByUserID(userID)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"application": app,
		"program":     BuildAgentProgramPublicSummary(),
	})
}

type submitAgentApplicationRequest struct {
	PlanCode         string `json:"plan_code"`
	SiteName         string `json:"site_name"`
	SubdomainSlug    string `json:"subdomain_slug"`
	LogoURL          string `json:"logo_url"`
	ContactWeChat    string `json:"contact_wechat"`
	ContactEmail     string `json:"contact_email"`
	PromotionChannel string `json:"promotion_channel"`
	AgreedTerms      bool   `json:"agreed_terms"`
}

func SubmitSelfAgentApplication(c *gin.Context) {
	cfg := system_setting.GetAgentProgramSettings()
	if !cfg.Enabled {
		common.ApiErrorMsg(c, "当前暂未开放新代理开站申请")
		return
	}
	var req submitAgentApplicationRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "无效的请求格式"})
		return
	}
	userID := c.GetInt("id")
	username := c.GetString("username")

	app, err := model.SubmitAgentApplication(userID, username, model.AgentApplication{
		PlanCode:         req.PlanCode,
		SiteName:         req.SiteName,
		SubdomainSlug:    req.SubdomainSlug,
		LogoURL:          req.LogoURL,
		ContactWeChat:    req.ContactWeChat,
		ContactEmail:     req.ContactEmail,
		PromotionChannel: req.PromotionChannel,
		AgreedTerms:      req.AgreedTerms,
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	logger.LogInfo(c.Request.Context(), "agent application submitted: user_id="+strconv.Itoa(userID)+" slug="+app.SubdomainSlug)
	common.ApiSuccess(c, app)
}

func AdminListAgentApplications(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("p", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	status := c.Query("status")
	keyword := c.Query("keyword")

	items, total, err := model.ListAgentApplications(status, keyword, page, pageSize)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"items":     items,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func AdminUpdateAgentApplication(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "无效的申请单 ID"})
		return
	}
	var req model.AdminUpdateAgentApplicationInput
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "无效的请求格式"})
		return
	}
	updated, err := model.AdminUpdateAgentApplication(id, c.GetInt("id"), req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	common.ApiSuccess(c, updated)
}

func GetSelfAffOverview(c *gin.Context) {
	userID := c.GetInt("id")
	user, err := model.GetUserById(userID, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	rebates, err := model.ListUserAffRebateLogs(userID, 20)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	withdrawals, err := model.ListUserAffWithdrawals(userID, 20)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	minQuota, _ := model.MinWithdrawalQuota()
	cfg := system_setting.GetAgentProgramSettings()

	common.ApiSuccess(c, gin.H{
		"aff_quota":               user.AffQuota,
		"aff_history_quota":       user.AffHistoryQuota,
		"aff_count":               user.AffCount,
		"estimated_cny_available": model.QuotaToEstimatedCNY(int64(user.AffQuota)),
		"rebate_ratio":            cfg.RebateRatio,
		"min_withdrawal_cny":      cfg.MinWithdrawalCNY,
		"min_withdrawal_quota":    minQuota,
		"rebate_logs":             rebates,
		"withdrawals":             withdrawals,
	})
}

func CreateSelfAffWithdrawal(c *gin.Context) {
	var req model.CreateAffWithdrawalInput
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "无效的请求格式"})
		return
	}
	row, err := model.CreateAffWithdrawal(c.GetInt("id"), req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	common.ApiSuccess(c, row)
}

func AdminListAffWithdrawals(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("p", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	status := c.Query("status")

	items, total, err := model.ListAdminAffWithdrawals(status, page, pageSize)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"items":     items,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func AdminReviewAffWithdrawal(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "无效的提现单 ID"})
		return
	}
	var req model.AdminReviewAffWithdrawalInput
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "无效的请求格式"})
		return
	}
	updated, err := model.AdminReviewAffWithdrawal(id, c.GetInt("id"), req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	common.ApiSuccess(c, updated)
}

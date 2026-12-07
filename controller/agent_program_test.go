package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/common/testdb"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupAgentProgramTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	previousEnabled := system_setting.GetAgentProgramSettings().Enabled
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"agent.enabled": "true"}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"agent.enabled": strconv.FormatBool(previousEnabled)}))
	})
	db := testdb.Open()
	model.DB = db
	model.LOG_DB = db
	// Run AutoMigrate twice to verify idempotency across SQLite, MySQL, and PostgreSQL.
	for pass := 0; pass < 2; pass++ {
		require.NoError(t, db.AutoMigrate(
			&model.User{},
			&model.Option{},
			&model.TopUp{},
			&model.Redemption{},
			&model.Log{},
			&model.AuditLog{},
			&model.AgentApplication{},
			&model.AgentSite{},
			&model.AgentSiteLedger{},
			&model.AffRebateLog{},
			&model.AffWithdrawal{},
			&model.SubscriptionPlan{},
			&model.UserSubscription{},
			&model.Checkin{},
		))
	}
	model.InitColumnNames()
	for _, tbl := range []any{
		&model.Checkin{},
		&model.UserSubscription{},
		&model.SubscriptionPlan{},
		&model.AgentSiteLedger{},
		&model.AgentSite{},
		&model.Redemption{},
		&model.AffWithdrawal{},
		&model.AffRebateLog{},
		&model.AgentApplication{},
		&model.TopUp{},
		&model.Log{},
		&model.User{},
	} {
		require.NoError(t, db.Unscoped().Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(tbl).Error)
	}
	model.InvalidateAgentSiteHostCache()

	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = map[string]string{}
	}
	common.OptionMap["payment_setting.compliance_confirmed"] = "true"
	common.OptionMap["payment_setting.compliance_terms_version"] = operation_setting.CurrentComplianceTermsVersion
	common.OptionMapRWMutex.Unlock()
	common.RedisEnabled = false
	ps := operation_setting.GetPaymentSetting()
	ps.ComplianceConfirmed = true
	ps.ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion
	operation_setting.Price = 7.2
	operation_setting.USDExchangeRate = 7.2
	common.QuotaPerUnit = 500000
	return db
}

func injectTestAuth(userID int, username string, role int) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set("id", userID)
		c.Set("username", username)
		c.Set("role", role)
		c.Next()
	}
}

func TestAgentApplicationLifecycleAndSecurityValidation(t *testing.T) {
	db := setupAgentProgramTestDB(t)
	gin.SetMode(gin.TestMode)

	student := &model.User{
		Username:    "campus_alice",
		Password:    "hashed-password-placeholder",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AffCode:     "alic01",
		AuthVersion: 1,
	}
	otherStudent := &model.User{
		Username:    "campus_bob",
		Password:    "hashed-password-placeholder",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AffCode:     "bobb02",
		AuthVersion: 1,
	}
	rootAdmin := &model.User{
		Username:    "platform_root",
		Password:    "hashed-password-placeholder",
		Role:        common.RoleRootUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AffCode:     "root99",
		AuthVersion: 1,
	}
	require.NoError(t, db.Create(student).Error)
	require.NoError(t, db.Create(otherStudent).Error)
	require.NoError(t, db.Create(rootAdmin).Error)

	// 1. Reject reserved subdomain, SVG XSS logo, loopback SSRF logo, and unchecked terms.
	invalidCases := []struct {
		name string
		body map[string]any
	}{
		{
			name: "reserved subdomain rejected",
			body: map[string]any{
				"plan_code":         model.AgentPlanPilot98,
				"site_name":         "星火校园 AI",
				"subdomain_slug":    "admin",
				"contact_wechat":    "spark_wx",
				"promotion_channel": "校园实验室与课程群推广",
				"agreed_terms":      true,
			},
		},
		{
			name: "svg logo rejected to prevent stored XSS",
			body: map[string]any{
				"plan_code":         model.AgentPlanPilot98,
				"site_name":         "星火校园 AI",
				"subdomain_slug":    "sparklab",
				"logo_url":          "https://cdn.example.com/brand.svg",
				"contact_wechat":    "spark_wx",
				"promotion_channel": "校园实验室与课程群推广",
				"agreed_terms":      true,
			},
		},
		{
			name: "localhost logo rejected",
			body: map[string]any{
				"plan_code":         model.AgentPlanPilot98,
				"site_name":         "星火校园 AI",
				"subdomain_slug":    "sparklab",
				"logo_url":          "https://localhost/logo.png",
				"contact_wechat":    "spark_wx",
				"promotion_channel": "校园实验室与课程群推广",
				"agreed_terms":      true,
			},
		},
		{
			name: "terms must be accepted",
			body: map[string]any{
				"plan_code":         model.AgentPlanPilot98,
				"site_name":         "星火校园 AI",
				"subdomain_slug":    "sparklab",
				"contact_wechat":    "spark_wx",
				"promotion_channel": "校园实验室与课程群推广",
				"agreed_terms":      false,
			},
		},
	}

	userRouter := gin.New()
	userRouter.Use(injectTestAuth(student.Id, student.Username, student.Role))
	userRouter.POST("/api/agent/applications", SubmitSelfAgentApplication)
	userRouter.GET("/api/agent/applications/self", GetSelfAgentApplication)
	userRouter.GET("/api/agent/check-subdomain", CheckAgentSubdomain)

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := common.Marshal(tc.body)
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPost, "/api/agent/applications", bytes.NewReader(raw))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			userRouter.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusBadRequest, rec.Code)
		})
	}

	// 2. Valid application submission succeeds.
	validPayload, err := common.Marshal(map[string]any{
		"plan_code":         model.AgentPlanPilot98,
		"site_name":         "星火科研 AI",
		"subdomain_slug":    "sparklab",
		"logo_url":          "https://cdn.example.com/spark.png",
		"contact_wechat":    "spark_campus",
		"promotion_channel": "本校计算机学院研究生实验室与闲鱼卡密店",
		"agreed_terms":      true,
	})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/agent/applications", bytes.NewReader(validPayload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	userRouter.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	// 3. Another user cannot claim the same subdomain slug, nor read Alice's application (IDOR check).
	bobRouter := gin.New()
	bobRouter.Use(injectTestAuth(otherStudent.Id, otherStudent.Username, otherStudent.Role))
	bobRouter.GET("/api/agent/check-subdomain", CheckAgentSubdomain)
	bobRouter.GET("/api/agent/applications/self", GetSelfAgentApplication)
	bobRouter.POST("/api/agent/applications", SubmitSelfAgentApplication)

	checkReq := httptest.NewRequest(http.MethodGet, "/api/agent/check-subdomain?slug=sparklab", nil)
	checkRec := httptest.NewRecorder()
	bobRouter.ServeHTTP(checkRec, checkReq)
	require.Equal(t, http.StatusOK, checkRec.Code)
	assert.Contains(t, checkRec.Body.String(), `"available":false`)

	selfReq := httptest.NewRequest(http.MethodGet, "/api/agent/applications/self", nil)
	selfRec := httptest.NewRecorder()
	bobRouter.ServeHTTP(selfRec, selfReq)
	require.Equal(t, http.StatusOK, selfRec.Code)
	assert.Contains(t, selfRec.Body.String(), `"application":null`)

	// 4. Root approves, assigns wholesale group, and marks active with HTTPS site URL.
	var createdApp model.AgentApplication
	require.NoError(t, db.Where("user_id = ?", student.Id).First(&createdApp).Error)

	adminUpdated, err := model.AdminUpdateAgentApplication(createdApp.ID, rootAdmin.Id, model.AdminUpdateAgentApplicationInput{
		Status:          model.AgentApplicationActive,
		AdminUsername:   "spark_admin",
		PaymentRef:      "WX-20261128-001",
		ReviewNote:      "已核实收款并秒级开通云端分站",
		AssignUserGroup: true,
	})
	require.NoError(t, err)
	assert.Equal(t, model.AgentApplicationActive, adminUpdated.Status)
	assert.Greater(t, adminUpdated.HostedExpireAt, int64(0))
	assert.Equal(t, "https://sparklab.partner.openbridger.com", adminUpdated.SiteURL)

	var reloadedStudent model.User
	require.NoError(t, db.First(&reloadedStudent, student.Id).Error)
	assert.Equal(t, system_setting.GetAgentProgramSettings().Pilot98Group, reloadedStudent.Group)

	provisionedSite, err := model.GetAgentSiteByOwnerUserID(student.Id)
	require.NoError(t, err)
	require.NotNil(t, provisionedSite)
	assert.Equal(t, model.AgentSiteStatusActive, provisionedSite.Status)
	assert.InDelta(t, 0.85, provisionedSite.WholesaleRatio, 0.0001)
	assert.Equal(t, 98, provisionedSite.OpeningFeeCNY)
	assert.Equal(t, 1000, provisionedSite.RebateTargetCNY)
}

func TestTopUpIdempotentRebateAndWithdrawalAccounting(t *testing.T) {
	db := setupAgentProgramTestDB(t)

	inviter := &model.User{
		Username:    "campus_promoter",
		Password:    "hashed-password-placeholder",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AffCode:     "prom88",
		AuthVersion: 1,
	}
	require.NoError(t, db.Create(inviter).Error)

	invitee := &model.User{
		Username:    "classmate_buyer",
		Password:    "hashed-password-placeholder",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AffCode:     "buyr01",
		InviterId:   inviter.Id,
		AuthVersion: 1,
	}
	require.NoError(t, db.Create(invitee).Error)

	// Recharge $100 USD equivalent (= 50,000,000 quota -> ~¥720 CNY).
	// At default 12% rebate, inviter gets 6,000,000 aff_quota (~¥86.40 CNY >= ¥50 min withdrawal).
	creditedQuota := int64(100 * 500000)
	order := &model.TopUp{
		UserId:          invitee.Id,
		Amount:          100,
		Money:           720,
		TradeNo:         "EPAY-REBATE-TEST-001",
		PaymentMethod:   "alipay",
		PaymentProvider: model.PaymentProviderEpay,
		CreditQuota:     creditedQuota,
		CreateTime:      common.GetTimestamp(),
		Status:          common.TopUpStatusPending,
	}
	// An explicitly closed program still credits the buyer on payment.
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"agent.enabled": "false"}))
	closedOrder := *order
	closedOrder.TradeNo = "EPAY-REBATE-CLOSED"
	require.NoError(t, closedOrder.Insert())
	_, err := model.RechargeEpay(closedOrder.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	var buyer model.User
	require.NoError(t, db.First(&buyer, invitee.Id).Error)
	assert.EqualValues(t, creditedQuota, buyer.Quota)
	var closedRebates int64
	require.NoError(t, db.Model(&model.AffRebateLog{}).Where("trade_no = ?", closedOrder.TradeNo).Count(&closedRebates).Error)
	assert.Zero(t, closedRebates)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"agent.enabled": "true"}))

	require.NoError(t, order.Insert())

	alreadyDone, err := model.RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)

	// Duplicate webhook callback MUST NOT double-credit rebate!
	alreadyDone2, err := model.RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone2)

	var reloadedInviter model.User
	require.NoError(t, db.First(&reloadedInviter, inviter.Id).Error)
	assert.Equal(t, 6000000, reloadedInviter.AffQuota)
	assert.Equal(t, 6000000, reloadedInviter.AffHistoryQuota)

	var rebateLogs []*model.AffRebateLog
	require.NoError(t, db.Where("inviter_id = ?", inviter.Id).Find(&rebateLogs).Error)
	require.Len(t, rebateLogs, 1)
	assert.Equal(t, "cl***", rebateLogs[0].InviteeMasked)

	// Below minimum withdrawal (¥10 < ¥50) is rejected.
	_, err = model.CreateAffWithdrawal(inviter.Id, model.CreateAffWithdrawalInput{
		QuotaAmount:   500000,
		PayoutChannel: model.AffPayoutChannelAlipay,
		PayeeName:     "张三",
		PayeeAccount:  "zhangsan@example.com",
	})
	assert.ErrorIs(t, err, model.ErrWithdrawalMinimumNotMet)

	// Valid withdrawal of full 6,000,000 aff_quota atomically deducts aff_quota to 0.
	withdrawal, err := model.CreateAffWithdrawal(inviter.Id, model.CreateAffWithdrawalInput{
		QuotaAmount:   6000000,
		PayoutChannel: model.AffPayoutChannelAlipay,
		PayeeName:     "张三",
		PayeeAccount:  "zhangsan@example.com",
	})
	require.NoError(t, err)
	assert.Equal(t, model.AffWithdrawalStatusPending, withdrawal.Status)
	assert.InDelta(t, 86.4, withdrawal.EstimatedCNY, 0.01)

	require.NoError(t, db.First(&reloadedInviter, inviter.Id).Error)
	assert.Equal(t, 0, reloadedInviter.AffQuota)

	// Second withdrawal while aff_quota == 0 fails (prevents double-spend).
	_, err = model.CreateAffWithdrawal(inviter.Id, model.CreateAffWithdrawalInput{
		QuotaAmount:   6000000,
		PayoutChannel: model.AffPayoutChannelAlipay,
		PayeeName:     "张三",
		PayeeAccount:  "zhangsan@example.com",
	})
	assert.ErrorIs(t, err, model.ErrInsufficientAffQuota)

	// Admin rejecting the withdrawal refunds exact aff_quota once; second reject fails.
	rejected, err := model.AdminReviewAffWithdrawal(withdrawal.ID, 1, model.AdminReviewAffWithdrawalInput{
		Status:    model.AffWithdrawalStatusRejected,
		AdminNote: "支付宝账号填写有误，已退回请重提",
	})
	require.NoError(t, err)
	assert.Equal(t, model.AffWithdrawalStatusRejected, rejected.Status)

	require.NoError(t, db.First(&reloadedInviter, inviter.Id).Error)
	assert.Equal(t, 6000000, reloadedInviter.AffQuota)

	_, err = model.AdminReviewAffWithdrawal(withdrawal.ID, 1, model.AdminReviewAffWithdrawalInput{
		Status: model.AffWithdrawalStatusRejected,
	})
	assert.ErrorIs(t, err, model.ErrWithdrawalAlreadyHandled)
}

func TestAgentSiteModeBoundaryIsolation(t *testing.T) {
	setupAgentProgramTestDB(t)
	t.Setenv("AGENT_SITE_MODE", "true")
	gin.SetMode(gin.TestMode)

	router := gin.New()
	subSiteAdminGroup := router.Group("/subadmin")
	subSiteAdminGroup.Use(injectTestAuth(2, "site_owner", common.RoleAdminUser))
	{
		subSiteAdminGroup.GET("/channel", middleware.BlockInAgentSiteModeForNonRoot(), func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"success": true})
		})
		subSiteAdminGroup.PUT("/option", UpdateOption)
		subSiteAdminGroup.GET("/agent-program", middleware.BlockInAgentSiteMode(), GetAgentProgramInfo)
	}

	// 1. Sub-site owner (RoleAdminUser) is blocked from /channel (403).
	chRec := httptest.NewRecorder()
	router.ServeHTTP(chRec, httptest.NewRequest(http.MethodGet, "/subadmin/channel", nil))
	assert.Equal(t, http.StatusForbidden, chRec.Code)
	assert.Contains(t, chRec.Body.String(), "AGENT_SITE_RESTRICTED")

	// 2. Sub-site owner is blocked from raw Footer HTML injection & ServerAddress mutation (403).
	for _, forbiddenKey := range []string{"Footer", "ServerAddress", "PayAddress"} {
		body, err := common.Marshal(map[string]any{"key": forbiddenKey, "value": "<script>alert(1)</script>"})
		require.NoError(t, err)
		optRec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/subadmin/option", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(optRec, req)
		assert.Equal(t, http.StatusForbidden, optRec.Code, "key %s must be forbidden for sub-site admin", forbiddenKey)
	}

	// 3. Sub-site owner CAN update SystemName, but SVG Logo is rejected.
	okBody, err := common.Marshal(map[string]any{"key": "SystemName", "value": "学长 AI 助手"})
	require.NoError(t, err)
	okRec := httptest.NewRecorder()
	okReq := httptest.NewRequest(http.MethodPut, "/subadmin/option", bytes.NewReader(okBody))
	okReq.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(okRec, okReq)
	assert.Equal(t, http.StatusOK, okRec.Code)

	svgBody, err := common.Marshal(map[string]any{"key": "Logo", "value": "https://evil.example.com/xss.svg"})
	require.NoError(t, err)
	svgRec := httptest.NewRecorder()
	svgReq := httptest.NewRequest(http.MethodPut, "/subadmin/option", bytes.NewReader(svgBody))
	svgReq.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(svgRec, svgReq)
	assert.Contains(t, svgRec.Body.String(), `"success":false`)
}

func TestAgentProgramSchemaUpgradePreservationAndIdempotency(t *testing.T) {
	db := testdb.Open()
	model.DB = db
	model.LOG_DB = db
	model.InitColumnNames()

	// Simulate pre-existing database state prior to agent program tables:
	for _, tbl := range []any{
		&model.AgentSiteLedger{},
		&model.AgentSite{},
		&model.AffWithdrawal{},
		&model.AffRebateLog{},
		&model.AgentApplication{},
	} {
		_ = db.Migrator().DropTable(tbl)
	}
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.TopUp{}, &model.Redemption{}))
	require.NoError(t, db.Unscoped().Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&model.Redemption{}).Error)
	require.NoError(t, db.Unscoped().Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&model.User{}).Error)
	require.NoError(t, db.Unscoped().Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&model.TopUp{}).Error)

	legacyUser := &model.User{
		Username:    "legacy_existing",
		Password:    "hashed-password-placeholder",
		Email:       "legacy@openbridger.com",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		Quota:       2500000,
		AffCode:     "lgcy01",
		AuthVersion: 1,
	}
	require.NoError(t, db.Create(legacyUser).Error)

	// Upgrade pass #1 + pass #2 (idempotency verification):
	for pass := 1; pass <= 2; pass++ {
		require.NoError(t, db.AutoMigrate(
			&model.User{},
			&model.TopUp{},
			&model.Redemption{},
			&model.AgentApplication{},
			&model.AgentSite{},
			&model.AgentSiteLedger{},
			&model.AffRebateLog{},
			&model.AffWithdrawal{},
		), "migration pass %d must succeed", pass)
	}

	// Verify existing user data & uniqueness constraints survived intact, and new unique indexes hold.
	var preserved model.User
	require.NoError(t, db.First(&preserved, legacyUser.Id).Error)
	assert.Equal(t, 2500000, preserved.Quota)
	assert.Equal(t, "lgcy01", preserved.AffCode)

	now := common.GetTimestamp()
	firstApp := &model.AgentApplication{
		UserID:           legacyUser.Id,
		Username:         legacyUser.Username,
		PlanCode:         model.AgentPlanPilot98,
		SiteName:         "升级验证站",
		SubdomainSlug:    "upgradecheck",
		ContactWeChat:    "wx_up",
		PromotionChannel: "校园社群测试",
		AgreedTerms:      true,
		Status:           model.AgentApplicationPendingReview,
		AmountCNY:        98,
		WholesaleGroup:   "agent_pilot",
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	require.NoError(t, db.Create(firstApp).Error)

	duplicateSlugApp := &model.AgentApplication{
		UserID:           legacyUser.Id + 1,
		Username:         "other",
		PlanCode:         model.AgentPlanPilot98,
		SiteName:         "冲突站",
		SubdomainSlug:    "upgradecheck",
		ContactWeChat:    "wx_dup",
		PromotionChannel: "冲突测试",
		AgreedTerms:      true,
		Status:           model.AgentApplicationPendingReview,
		AmountCNY:        98,
		WholesaleGroup:   "agent_pilot",
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	require.Error(t, db.Create(duplicateSlugApp).Error, "subdomain_slug unique index must hold across all 3 dialects")
}

func TestVirtualAgentSiteHostBrandingCardsRefundAndSplitLedger(t *testing.T) {
	db := setupAgentProgramTestDB(t)
	gin.SetMode(gin.TestMode)

	owner := &model.User{
		Username:    "subsite_founder",
		Password:    "hashed-password-placeholder",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "agent_campus",
		Quota:       10000000, // ~¥144 CNY wholesale pool
		AffCode:     "fndr01",
		AuthVersion: 1,
	}
	customer := &model.User{
		Username:    "lab_junior",
		Password:    "hashed-password-placeholder",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AffCode:     "junr01",
		AuthVersion: 1,
	}
	rootAdmin := &model.User{
		Username:    "root_reviewer",
		Password:    "hashed-password-placeholder",
		Role:        common.RoleRootUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AffCode:     "root88",
		AuthVersion: 1,
	}
	require.NoError(t, db.Create(owner).Error)
	require.NoError(t, db.Create(customer).Error)
	require.NoError(t, db.Create(rootAdmin).Error)

	app, err := model.SubmitAgentApplication(owner.Id, owner.Username, model.AgentApplication{
		PlanCode:         model.AgentPlanPilot98,
		SiteName:         "量子学长 AI",
		SubdomainSlug:    "quantumlab",
		LogoURL:          "https://cdn.example.com/quantum.png",
		ContactWeChat:    "quantum_wx",
		ContactEmail:     "help@quantum.edu.cn",
		PromotionChannel: "实验室师弟师妹与小红书经验帖",
		AgreedTerms:      true,
	})
	require.NoError(t, err)

	_, err = model.AdminUpdateAgentApplication(app.ID, rootAdmin.Id, model.AdminUpdateAgentApplicationInput{
		Status:          model.AgentApplicationActive,
		AssignUserGroup: true,
	})
	require.NoError(t, err)

	site, err := model.GetAgentSiteByOwnerUserID(owner.Id)
	require.NoError(t, err)
	require.NotNil(t, site)

	// 1. Campus plan blocks custom CNAME domain, allows updating retail markup to 1.25x.
	_, err = model.UpdateSelfAgentSite(owner.Id, model.UpdateSelfAgentSiteInput{
		SiteName:           "量子学长 AI 旗舰站",
		LogoURL:            "https://cdn.example.com/quantum.png",
		Notice:             "欢迎师弟师妹使用本站算力！",
		ContactWeChat:      "quantum_wx",
		ContactEmail:       "help@quantum.edu.cn",
		CustomDomain:       "ai.myownbrand.com",
		RetailMarkupRatio:  1.25,
		SupportOnlineTopup: true,
	})
	assert.ErrorIs(t, err, model.ErrCustomDomainNotAllowed)

	updatedSite, err := model.UpdateSelfAgentSite(owner.Id, model.UpdateSelfAgentSiteInput{
		SiteName:           "量子学长 AI 旗舰站",
		LogoURL:            "https://cdn.example.com/quantum.png",
		Notice:             "欢迎师弟师妹使用本站算力！",
		ContactWeChat:      "quantum_wx",
		ContactEmail:       "help@quantum.edu.cn",
		RetailMarkupRatio:  1.25,
		SupportOnlineTopup: true,
	})
	require.NoError(t, err)
	assert.InDelta(t, 1.25, updatedSite.RetailMarkupRatio, 0.001)

	// 2. Host-header routing dynamically serves sub-site branding, scaled price (7.2 * 1.25 = 9.0), and hides agent_program.
	pubRouter := gin.New()
	pubRouter.Use(middleware.ResolveVirtualAgentSite())
	pubRouter.GET("/api/status", GetStatus)
	pubRouter.GET("/api/notice", GetNotice)

	statusReq := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	statusReq.Host = "quantumlab.partner.openbridger.com"
	statusRec := httptest.NewRecorder()
	pubRouter.ServeHTTP(statusRec, statusReq)
	require.Equal(t, http.StatusOK, statusRec.Code)
	assert.Contains(t, statusRec.Body.String(), `"system_name":"量子学长 AI 旗舰站"`)
	assert.Contains(t, statusRec.Body.String(), `"virtual_subsite":true`)
	assert.Contains(t, statusRec.Body.String(), `"price":9`)

	noticeReq := httptest.NewRequest(http.MethodGet, "/api/notice", nil)
	noticeReq.Host = "quantumlab.partner.openbridger.com"
	noticeRec := httptest.NewRecorder()
	pubRouter.ServeHTTP(noticeRec, noticeReq)
	require.Equal(t, http.StatusOK, noticeRec.Code)
	assert.Contains(t, noticeRec.Body.String(), "欢迎师弟师妹使用本站算力")

	// 3. Wholesale trial-card minting, cross-site isolation, 1-per-user trial guard, and 100% unused-card refund.
	minted, err := model.MintAgentSiteCards(owner.Id, model.MintAgentSiteCardsInput{
		Name:       "新人体验卡",
		FaceCNY:    7.2, // 1 USD = 500,000 face quota; 8.5折 = 425,000 wholesale cost per card
		Count:      3,
		TrialOnce:  true,
		ExpireDays: 30,
	})
	require.NoError(t, err)
	require.Len(t, minted.Keys, 3)
	assert.Equal(t, 500000, minted.FaceQuotaPerCard)
	assert.Equal(t, 425000, minted.WholesaleCostPerCard)
	assert.Equal(t, 1275000, minted.TotalWholesaleDeducted)

	// Main-site redemption (siteID == 0) MUST reject sub-site-bound cards without crediting quota!
	_, err = model.RedeemForSite(minted.Keys[0], customer.Id, 0)
	require.Error(t, err)
	assert.Equal(t, "redeem.failed", err.Error())

	var custCheck model.User
	require.NoError(t, db.First(&custCheck, customer.Id).Error)
	assert.Equal(t, 0, custCheck.Quota)

	// Sub-site redemption succeeds and credits full 500,000 face quota to customer.
	redeemedQuota, err := model.RedeemForSite(minted.Keys[0], customer.Id, site.ID)
	require.NoError(t, err)
	assert.Equal(t, 500000, redeemedQuota)

	// Second trial-card redemption by the SAME customer is blocked (anti-farming) and leaves quota at 500,000!
	_, err = model.RedeemForSite(minted.Keys[1], customer.Id, site.ID)
	require.Error(t, err)
	assert.Equal(t, "redeem.failed", err.Error())
	require.NoError(t, db.First(&custCheck, customer.Id).Error)
	assert.Equal(t, 500000, custCheck.Quota)

	// Unused card #2 can be refunded for 100% of its 425,000 wholesale cost once; double-refund fails.
	cards, err := model.ListAgentSiteCards(site.ID, 10)
	require.NoError(t, err)
	var unusedCardID int
	for _, c := range cards {
		if c.Key == minted.Keys[1] {
			unusedCardID = c.Id
			break
		}
	}
	require.Greater(t, unusedCardID, 0)

	walletBeforeRefund := model.User{}
	require.NoError(t, db.First(&walletBeforeRefund, owner.Id).Error)

	refundedQuota, err := model.RefundUnusedAgentSiteCard(owner.Id, unusedCardID)
	require.NoError(t, err)
	assert.Equal(t, int64(425000), refundedQuota)

	walletAfterRefund := model.User{}
	require.NoError(t, db.First(&walletAfterRefund, owner.Id).Error)
	assert.Equal(t, walletBeforeRefund.Quota+425000, walletAfterRefund.Quota)

	_, err = model.RefundUnusedAgentSiteCard(owner.Id, unusedCardID)
	assert.ErrorIs(t, err, model.ErrCardNotRefundable)

	var refundLedger model.AgentSiteLedger
	require.NoError(t, db.Where("event_type = ?", model.AgentLedgerCardRefund).First(&refundLedger).Error)
	assert.InDelta(t, 6.12, refundLedger.GrossAmountCNY, 0.01, "card_refund ledger must record refunded CNY amount")

	// 4. Online sub-site TopUp splits retail margin into ProfitQuotaBalance, hits ¥1,000 90-day rebate target
	//    AND ¥3,000 Silver tier threshold -> auto-rebates ¥98 fee + upgrades WholesaleRatio from 0.85 to 0.80,
	//    while strictly preventing double-stacking of Track A 12% inviter rebate on the same sub-site order!
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", customer.Id).Update("inviter_id", rootAdmin.Id).Error)
	subOrder := &model.TopUp{
		UserId:          customer.Id,
		SiteId:          site.ID,
		Amount:          350,                 // 350 units * 500,000 = 175,000,000 face quota
		Money:           3150,                // 350 * 7.2 * 1.25x = ¥3,150 gross turnover (>= ¥1,000 rebate & >= ¥3,000 Silver)
		TradeNo:         "SUBSITE-ORDER-001", // unique ref
		PaymentMethod:   "alipay",
		PaymentProvider: model.PaymentProviderEpay,
		CreditQuota:     175000000,
		CreateTime:      common.GetTimestamp(),
		Status:          common.TopUpStatusPending,
	}
	require.NoError(t, subOrder.Insert())

	alreadyDone, err := model.RechargeEpay(subOrder.TradeNo, "alipay", "127.0.0.1", model.NewPaymentReceipt("3150", "CNY"))
	require.NoError(t, err)
	assert.False(t, alreadyDone)

	var stackedAffRebates int64
	require.NoError(t, db.Model(&model.AffRebateLog{}).Where("trade_no = ?", subOrder.TradeNo).Count(&stackedAffRebates).Error)
	assert.Zero(t, stackedAffRebates, "sub-site order must NOT double-pay 12% referral rebate")

	// Also verify unified virtual-site checkout helper enforces retail markup scaling and online-topup switch.
	chkRec := httptest.NewRecorder()
	chkCtx, _ := gin.CreateTestContext(chkRec)
	chkCtx.Request = httptest.NewRequest(http.MethodPost, "/api/user/waffo/pay", nil)
	chkCtx.Request.Host = "quantumlab.partner.openbridger.com"
	middleware.ResolveVirtualAgentSite()(chkCtx)
	payMoney, scaledQuota, resolvedSiteID, _, blockedMsg := resolveVirtualSiteCheckout(chkCtx, 100, 500000, false)
	assert.Empty(t, blockedMsg)
	assert.Equal(t, site.ID, resolvedSiteID)
	assert.InDelta(t, 100.0, payMoney, 0.001)
	assert.Equal(t, 400000, scaledQuota, "CNY/fixed-price checkout on 1.25x sub-site must scale base quota to 1/1.25")

	reloadedSite, err := model.GetAgentSiteByID(site.ID)
	require.NoError(t, err)
	assert.True(t, reloadedSite.FeeRebated, "90-day ¥1,000 turnover target must auto-rebate ¥98 fee")
	assert.InDelta(t, 0.80, reloadedSite.WholesaleRatio, 0.0001, "crossing ¥3,000 turnover must auto-upgrade to 8.0折 Silver")
	var split model.AgentSiteLedger
	require.NoError(t, db.Where("ref_no = ?", "topup:"+subOrder.TradeNo).First(&split).Error)
	assert.EqualValues(t, 17500000, split.GatewayFeeQuota)
	assert.EqualValues(t, 218750000-148750000-17500000, split.NetProfitQuota)

	// Owner received ¥98 (~6,805,556 quota) milestone rebate in main wholesale wallet!
	walletAfterMilestone := model.User{}
	require.NoError(t, db.First(&walletAfterMilestone, owner.Id).Error)
	assert.Greater(t, walletAfterMilestone.Quota, walletAfterRefund.Quota+6000000)

	// 5. Settling sub-site profit to "withdraw" moves ProfitQuotaBalance into owner.AffQuota.
	expectedMoved := reloadedSite.ProfitQuotaBalance
	movedQuota, err := model.SettleAgentSiteProfit(owner.Id, "withdraw")
	require.NoError(t, err)
	assert.Equal(t, expectedMoved, movedQuota)

	finalOwner := model.User{}
	require.NoError(t, db.First(&finalOwner, owner.Id).Error)
	assert.Equal(t, int(expectedMoved), finalOwner.AffQuota)

	finalSite, err := model.GetAgentSiteByID(site.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(0), finalSite.ProfitQuotaBalance)
}

func TestVirtualSiteOrderSnapshotAndSuspendedSettlement(t *testing.T) {
	db := setupAgentProgramTestDB(t)
	owner := model.User{Username: "snapshot-owner", AffCode: "snap01", Quota: 1000000}
	buyer := model.User{Username: "snapshot-buyer", AffCode: "snap02", Group: "default"}
	require.NoError(t, db.Create(&owner).Error)
	require.NoError(t, db.Create(&buyer).Error)
	site := model.AgentSite{
		OwnerUserID: owner.Id, SiteName: "Snapshot Site", SubdomainSlug: "snapshot",
		CustomDomain: "snapshot.example.test", Status: model.AgentSiteStatusActive,
		SupportOnlineTopup: true, RetailMarkupRatio: 1.25, WholesaleRatio: .85,
		TotalGrossTurnoverCNY: 2990,
	}
	require.NoError(t, db.Create(&site).Error)
	require.NoError(t, db.Model(&buyer).Update("site_id", site.ID).Error)
	card := model.Redemption{Name: "snapshot card", Key: "snapshot-card", UserId: owner.Id, SiteId: site.ID, Status: common.RedemptionCodeStatusEnabled, Quota: 500}
	require.NoError(t, card.Insert())
	address, merchant, key := operation_setting.PayAddress, operation_setting.EpayId, operation_setting.EpayKey
	setting := operation_setting.GetGeneralSetting()
	display := setting.QuotaDisplayType
	payMethods := operation_setting.PayMethods
	t.Cleanup(func() {
		operation_setting.PayAddress, operation_setting.EpayId, operation_setting.EpayKey = address, merchant, key
		setting.QuotaDisplayType = display
		operation_setting.PayMethods = payMethods
	})
	operation_setting.PayAddress, operation_setting.EpayId, operation_setting.EpayKey = "http://127.0.0.1:1", "fixture", "only-for-test"
	operation_setting.PayMethods = []map[string]string{{"type": "alipay"}}
	setting.QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD

	r := gin.New()
	currentUserID := buyer.Id
	r.Use(middleware.ResolveVirtualAgentSite(), func(c *gin.Context) {
		c.Set("id", currentUserID)
		c.Next()
	})
	r.POST("/pay", RequestEpay)
	r.POST("/callback", EpayNotify)
	r.POST("/redeem", middleware.RequireActiveAgentSite(), TopUp)
	r.POST("/subscription", middleware.RequireActiveAgentSite(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	const host = "snapshot.partner.openbridger.com"
	pay := func(host string) (string, map[string]string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/pay", strings.NewReader(`{"amount":10,"payment_method":"alipay"}`))
		req.Host = host
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		var body struct {
			Message string
			Data    any
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &body))
		if body.Message != "success" {
			msg, _ := body.Data.(string)
			return msg, nil
		}
		var success struct{ Data map[string]string }
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &success))
		return body.Message, success.Data
	}
	complete := func(params map[string]string) {
		t.Helper()
		form := url.Values{}
		for k, v := range epay.GenerateParams(map[string]string{
			"pid": "fixture", "out_trade_no": params["out_trade_no"], "trade_no": "mock-" + params["out_trade_no"],
			"type": "alipay", "trade_status": "TRADE_SUCCESS", "money": params["money"],
		}, "only-for-test") {
			form.Set(k, v)
		}
		req := httptest.NewRequest(http.MethodPost, "/callback", strings.NewReader(form.Encode()))
		req.Host = host
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		require.Equal(t, "success", rec.Body.String())
	}

	msg, pending := pay(host)
	require.Equal(t, "success", msg)
	msg, crossing := pay(host)
	require.Equal(t, "success", msg)
	var saved model.TopUp
	require.NoError(t, db.Where("trade_no = ?", pending["out_trade_no"]).First(&saved).Error)
	require.NotNil(t, saved.SiteWholesaleRatio)
	assert.InDelta(t, .85, *saved.SiteWholesaleRatio, .00001)
	assert.EqualValues(t, 5000000, saved.CreditQuota)
	assert.Equal(t, "90.00", pending["money"])

	complete(crossing)
	reloaded, err := model.GetAgentSiteByID(site.ID)
	require.NoError(t, err)
	require.InDelta(t, .80, reloaded.WholesaleRatio, .00001)
	profitBefore := reloaded.ProfitQuotaBalance
	msg, atSilver := pay(host)
	require.Equal(t, "success", msg)
	var silver model.TopUp
	require.NoError(t, db.Where("trade_no = ?", atSilver["out_trade_no"]).First(&silver).Error)
	require.NotNil(t, silver.SiteWholesaleRatio)
	assert.InDelta(t, .80, *silver.SiteWholesaleRatio, .00001, "new checkout must read current tier even with warmed branding cache")
	msg, boundMainParams := pay("openbridger.example.test")
	require.Equal(t, "success", msg)
	boundMainOrder := model.GetTopUpByTradeNo(boundMainParams["out_trade_no"])
	require.NotNil(t, boundMainOrder)
	require.NotNil(t, boundMainOrder.SiteWholesaleRatio)
	assert.Equal(t, site.ID, boundMainOrder.SiteId)
	assert.InDelta(t, .80, *boundMainOrder.SiteWholesaleRatio, .00001)
	assert.Equal(t, "72.00", boundMainParams["money"])

	require.NoError(t, db.Model(&site).Update("status", model.AgentSiteStatusSuspended).Error)
	for _, checkoutHost := range []string{host, site.CustomDomain, "openbridger.example.test"} {
		msg, data := pay(checkoutHost)
		assert.Equal(t, model.ErrAgentSiteSuspended.Error(), msg)
		assert.Nil(t, data)
	}
	for _, route := range []string{"/redeem", "/subscription"} {
		req := httptest.NewRequest(http.MethodPost, route, strings.NewReader(`{"key":"snapshot-card"}`))
		req.Host = host
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusForbidden, rec.Code)
	}
	_, err = model.RedeemForSite(card.Key, buyer.Id, site.ID)
	require.ErrorIs(t, err, model.ErrRedeemFailed)
	unchangedCard, err := model.GetRedemptionById(card.Id)
	require.NoError(t, err)
	assert.Equal(t, common.RedemptionCodeStatusEnabled, unchangedCard.Status)

	complete(pending)
	complete(pending)
	paid := model.GetTopUpByTradeNo(pending["out_trade_no"])
	require.NotNil(t, paid)
	assert.Equal(t, common.TopUpStatusSuccess, paid.Status)
	var entries []model.AgentSiteLedger
	require.NoError(t, db.Where("ref_no = ?", "topup:"+paid.TradeNo).Find(&entries).Error)
	require.Len(t, entries, 1)
	split := entries[0]
	assert.Equal(t, model.AgentLedgerOnlineSplit, split.EventType)
	assert.EqualValues(t, 4250000, split.WholesaleCostQuota)
	assert.EqualValues(t, 500000, split.GatewayFeeQuota)
	assert.EqualValues(t, 1500000, split.NetProfitQuota)
	assert.InDelta(t, 90, split.GrossAmountCNY, .001)
	require.NoError(t, db.First(&buyer, buyer.Id).Error)
	assert.EqualValues(t, 10000000, buyer.Quota)

	for _, target := range []string{"wallet", "withdraw"} {
		_, err := model.SettleAgentSiteProfit(owner.Id, target)
		assert.ErrorIs(t, err, model.ErrAgentSiteSuspended)
	}
	frozen, err := model.GetAgentSiteByID(site.ID)
	require.NoError(t, err)
	assert.Equal(t, profitBefore+split.NetProfitQuota, frozen.ProfitQuotaBalance)
	assert.InDelta(t, 3170, frozen.TotalGrossTurnoverCNY, .001)
	require.NoError(t, db.First(&owner, owner.Id).Error)
	assert.Equal(t, 1000000, owner.Quota)
	assert.Zero(t, owner.AffQuota)

	// A suspended custom host must not fall through to the main-site checkout,
	// and a separate main-site customer still gets an ordinary, unsnapshotted order.
	currentUserID = owner.Id
	msg, mainParams := pay("openbridger.example.test")
	require.Equal(t, "success", msg)
	mainOrder := model.GetTopUpByTradeNo(mainParams["out_trade_no"])
	require.NotNil(t, mainOrder)
	assert.Zero(t, mainOrder.SiteId)
	assert.Nil(t, mainOrder.SiteWholesaleRatio)

	require.NoError(t, db.Model(&site).Update("status", model.AgentSiteStatusActive).Error)
	moved, err := model.SettleAgentSiteProfit(owner.Id, "wallet")
	require.NoError(t, err)
	assert.Equal(t, frozen.ProfitQuotaBalance, moved)
}

func TestPaidUnlockCheckinAndSubsiteSubscriptionIsolation(t *testing.T) {
	db := setupAgentProgramTestDB(t)
	gin.SetMode(gin.TestMode)

	prevCheckin := *operation_setting.GetCheckinSetting()
	prevDiscounts := operation_setting.GetPaymentSetting().AmountDiscount
	prevOptions := operation_setting.GetPaymentSetting().AmountOptions
	prevCompliance := operation_setting.GetPaymentSetting().ComplianceConfirmed
	prevTerms := operation_setting.GetPaymentSetting().ComplianceTermsVersion
	t.Cleanup(func() {
		*operation_setting.GetCheckinSetting() = prevCheckin
		operation_setting.GetPaymentSetting().AmountDiscount = prevDiscounts
		operation_setting.GetPaymentSetting().AmountOptions = prevOptions
		operation_setting.GetPaymentSetting().ComplianceConfirmed = prevCompliance
		operation_setting.GetPaymentSetting().ComplianceTermsVersion = prevTerms
	})

	operation_setting.GetCheckinSetting().Enabled = true
	operation_setting.GetCheckinSetting().RequirePaid = true
	operation_setting.GetCheckinSetting().MinQuota = 5000
	operation_setting.GetCheckinSetting().MaxQuota = 5000
	operation_setting.GetPaymentSetting().ComplianceConfirmed = true
	operation_setting.GetPaymentSetting().ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion
	operation_setting.GetPaymentSetting().AmountOptions = []int{29, 105, 215, 500}
	operation_setting.GetPaymentSetting().AmountDiscount = map[int]float64{105: 0.942857}

	owner := &model.User{
		Username:    "iso_owner",
		Password:    "hashed-password-placeholder",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AffCode:     "isoo01",
		AuthVersion: 1,
	}
	freeUser := &model.User{
		Username:    "free_newbie",
		Password:    "hashed-password-placeholder",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AffCode:     "free01",
		AuthVersion: 1,
	}
	require.NoError(t, db.Create(owner).Error)
	require.NoError(t, db.Create(freeUser).Error)

	site := &model.AgentSite{
		OwnerUserID:        owner.Id,
		PlanCode:           model.AgentPlanPro198,
		Status:             model.AgentSiteStatusActive,
		SiteName:           "Partner Cloud",
		SubdomainSlug:      "partnercloud",
		WholesaleRatio:     0.80,
		RetailMarkupRatio:  1.20,
		SupportOnlineTopup: true,
	}
	require.NoError(t, db.Create(site).Error)
	model.InvalidateAgentSiteHostCache()

	plan := &model.SubscriptionPlan{
		Title:            "新人首充破冰包",
		PriceAmount:      9.9,
		Currency:         "CNY",
		DurationUnit:     model.SubscriptionDurationDay,
		DurationValue:    7,
		Enabled:          true,
		TotalAmount:      1388889,
		QuotaResetPeriod: model.SubscriptionResetNever,
	}
	require.NoError(t, db.Create(plan).Error)

	var currentUserID int
	r := gin.New()
	r.Use(middleware.ResolveVirtualAgentSite())
	r.Use(func(c *gin.Context) {
		c.Set("id", currentUserID)
		c.Next()
	})
	r.GET("/api/subscription/plans", GetSubscriptionPlans)
	r.GET("/api/subscription/self", GetSubscriptionSelf)
	r.PUT("/api/subscription/self/preference", UpdateSubscriptionPreference)
	r.GET("/api/status", GetStatus)
	r.GET("/api/user/topup/info", GetTopUpInfo)
	r.GET("/api/user/checkin", GetCheckinStatus)
	r.POST("/api/user/checkin", DoCheckin)

	// 1. Main site shows active subscription plans and platform discounted presets; virtual sub-site hides plans and strips platform discounts.
	currentUserID = freeUser.Id
	mainPlanReq := httptest.NewRequest(http.MethodGet, "/api/subscription/plans", nil)
	mainPlanReq.Host = "openbridger.com"
	mainPlanRec := httptest.NewRecorder()
	r.ServeHTTP(mainPlanRec, mainPlanReq)
	assert.Contains(t, mainPlanRec.Body.String(), "新人首充破冰包")

	subPlanReq := httptest.NewRequest(http.MethodGet, "/api/subscription/plans", nil)
	subPlanReq.Host = "partnercloud.partner.openbridger.com"
	subPlanRec := httptest.NewRecorder()
	r.ServeHTTP(subPlanRec, subPlanReq)
	assert.NotContains(t, subPlanRec.Body.String(), "新人首充破冰包")
	assert.Contains(t, subPlanRec.Body.String(), `"data":[]`)

	subTopupReq := httptest.NewRequest(http.MethodGet, "/api/user/topup/info", nil)
	subTopupReq.Host = "partnercloud.partner.openbridger.com"
	subTopupRec := httptest.NewRecorder()
	r.ServeHTTP(subTopupRec, subTopupReq)
	assert.NotContains(t, subTopupRec.Body.String(), "0.942857")

	// Partner site owner checking out on the main site also settles 1:1 without stacking retail top-up discounts.
	currentUserID = owner.Id
	ownerTopupReq := httptest.NewRequest(http.MethodGet, "/api/user/topup/info", nil)
	ownerTopupReq.Host = "openbridger.com"
	ownerTopupRec := httptest.NewRecorder()
	r.ServeHTTP(ownerTopupRec, ownerTopupReq)
	assert.NotContains(t, ownerTopupRec.Body.String(), "0.942857")
	require.NoError(t, db.Create(&model.UserSubscription{UserId: owner.Id, PlanId: plan.Id, Status: "expired"}).Error)
	request := func(method, path, host, body string) map[string]any {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = host
		req.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		r.ServeHTTP(recorder, req)
		require.Equal(t, http.StatusOK, recorder.Code)
		var response map[string]any
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
		return response
	}
	const mainHost = "openbridger.com"
	const self = "/api/subscription/self"
	t.Setenv("AGENT_SITE_MODE", "false")
	require.Equal(t, true, request(http.MethodPut, self+"/preference", mainHost, `{"billing_preference":"wallet_first"}`)["success"])
	for _, tc := range []struct{ name, host, agentMode string }{
		{"virtual", "partnercloud.partner.openbridger.com", "false"},
		{"independent", mainHost, "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AGENT_SITE_MODE", tc.agentMode)
			result := request(http.MethodGet, self, tc.host, "")
			require.Equal(t, true, result["success"])
			assert.Equal(t, map[string]any{"billing_preference": "subscription_first", "subscriptions": []any{}, "all_subscriptions": []any{}}, result["data"])
			denied := request(http.MethodPut, self+"/preference", tc.host, `{"billing_preference":"wallet_only"}`)
			assert.Equal(t, false, denied["success"])
			assert.Equal(t, "当前站点未开启订阅套餐", denied["message"])
			flags := request(http.MethodGet, "/api/status", tc.host, "")["data"].(map[string]any)
			assert.Equal(t, false, flags["checkin_enabled"])
		})
	}
	mainSelf := request(http.MethodGet, self, mainHost, "")["data"].(map[string]any)
	assert.Len(t, mainSelf["all_subscriptions"], 1)
	assert.Equal(t, "wallet_first", mainSelf["billing_preference"])
	assert.Equal(t, true, request(http.MethodGet, "/api/status", mainHost, "")["data"].(map[string]any)["checkin_enabled"])

	for _, price := range []func(float64, string, bool) float64{getStripePayMoney, getWaffoPayMoney,
		func(amount float64, group string, allowed bool) float64 {
			return getWaffoPancakePayMoney(int64(amount), group, allowed)
		},
	} {
		full := price(105, "default", false)
		require.Positive(t, full)
		assert.InDelta(t, full*0.942857, price(105, "default", true), 0.000001)
	}

	currentUserID = freeUser.Id

	// 2. Unpaid user sees unlocked=false and is blocked with CHECKIN_REQUIRES_PAID.
	statusReq := httptest.NewRequest(http.MethodGet, "/api/user/checkin", nil)
	statusReq.Host = "openbridger.com"
	statusRec := httptest.NewRecorder()
	r.ServeHTTP(statusRec, statusReq)
	assert.Contains(t, statusRec.Body.String(), `"unlocked":false`)

	checkinReq := httptest.NewRequest(http.MethodPost, "/api/user/checkin", nil)
	checkinReq.Host = "openbridger.com"
	checkinRec := httptest.NewRecorder()
	r.ServeHTTP(checkinRec, checkinReq)
	assert.Contains(t, checkinRec.Body.String(), `"CHECKIN_REQUIRES_PAID"`)

	// 3. Completing a first top-up unlocks daily blind-box check-in permanently.
	require.NoError(t, db.Create(&model.TopUp{
		UserId:        freeUser.Id,
		Amount:        10,
		Money:         9.9,
		TradeNo:       "STARTER_001",
		PaymentMethod: "alipay",
		Status:        common.TopUpStatusSuccess,
	}).Error)

	checkinReq2 := httptest.NewRequest(http.MethodPost, "/api/user/checkin", nil)
	checkinReq2.Host = "openbridger.com"
	checkinRec2 := httptest.NewRecorder()
	r.ServeHTTP(checkinRec2, checkinReq2)
	assert.Contains(t, checkinRec2.Body.String(), `"quota_awarded":5000`)
	require.NoError(t, db.First(freeUser, freeUser.Id).Error)
	assert.Equal(t, 5000, freeUser.Quota)
}

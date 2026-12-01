package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/common/testdb"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupAgentProgramTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := testdb.Open()
	model.DB = db
	model.LOG_DB = db
	// Run AutoMigrate twice to verify idempotency across SQLite, MySQL, and PostgreSQL.
	for pass := 0; pass < 2; pass++ {
		require.NoError(t, db.AutoMigrate(
			&model.User{},
			&model.Option{},
			&model.TopUp{},
			&model.Log{},
			&model.AgentApplication{},
			&model.AffRebateLog{},
			&model.AffWithdrawal{},
		))
	}
	model.InitColumnNames()
	for _, tbl := range []any{
		&model.AffWithdrawal{},
		&model.AffRebateLog{},
		&model.AgentApplication{},
		&model.TopUp{},
		&model.Log{},
		&model.User{},
	} {
		require.NoError(t, db.Unscoped().Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(tbl).Error)
	}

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
		SiteURL:         "https://sparklab.partner.openbridger.com",
		AdminUsername:   "spark_admin",
		PaymentRef:      "WX-20261128-001",
		ReviewNote:      "已核实收款并完成独立容器交付",
		AssignUserGroup: true,
	})
	require.NoError(t, err)
	assert.Equal(t, model.AgentApplicationActive, adminUpdated.Status)
	assert.Greater(t, adminUpdated.HostedExpireAt, int64(0))

	var reloadedStudent model.User
	require.NoError(t, db.First(&reloadedStudent, student.Id).Error)
	assert.Equal(t, system_setting.DefaultPilot98Group, reloadedStudent.Group)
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
	for _, tbl := range []any{&model.AffWithdrawal{}, &model.AffRebateLog{}, &model.AgentApplication{}} {
		_ = db.Migrator().DropTable(tbl)
	}
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.TopUp{}))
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
			&model.AgentApplication{},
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


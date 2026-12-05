package model

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	AgentPlanPilot98     = "pilot_98"
	AgentPlanPro198      = "pro_198"
	AgentPlanPrivate1280 = "private_1280"

	AgentApplicationPendingReview    = "pending_review"
	AgentApplicationApprovedUnpaid   = "approved_unpaid"
	AgentApplicationPaidProvisioning = "paid_provisioning"
	AgentApplicationActive           = "active"
	AgentApplicationRejected         = "rejected"
	AgentApplicationSuspended        = "suspended"

	AffWithdrawalStatusPending  = "pending"
	AffWithdrawalStatusPaid     = "paid"
	AffWithdrawalStatusRejected = "rejected"

	AffPayoutChannelAlipay = "alipay"
	AffPayoutChannelWeChat = "wechat"

	maxPendingWithdrawalsPerUser = 3
)

var (
	ErrSubdomainAlreadyTaken       = errors.New("该子域名前缀已被申请或占用，请更换其他名称")
	ErrApplicationLocked           = errors.New("当前申请状态不允许重复修改")
	ErrApplicationNotFound         = errors.New("未找到代理申请记录")
	ErrWithdrawalNotFound          = errors.New("未找到提现申请记录")
	ErrWithdrawalAlreadyHandled    = errors.New("该提现申请已处理，请勿重复操作")
	ErrWithdrawalMinimumNotMet     = errors.New("未达到最低提现金额门槛")
	ErrWithdrawalTooManyPending    = errors.New("待处理提现单过多，请等待管理员核销后再提交")
	ErrInsufficientAffQuota        = errors.New("可提现返佣额度不足")
	ErrInvalidPayoutChannel        = errors.New("仅支持支付宝或微信收款方式")
	ErrInvalidApplicationPlan      = errors.New("无效的开站方案")
	ErrApplicationTermsNotAccepted = errors.New("请先阅读并勾选同意合作边界与合规承诺")
)

type AgentApplication struct {
	ID               int64  `json:"id" gorm:"primaryKey"`
	UserID           int    `json:"user_id" gorm:"index;not null"`
	Username         string `json:"username" gorm:"type:varchar(64);not null;default:''"`
	PlanCode         string `json:"plan_code" gorm:"type:varchar(32);not null"`
	SiteName         string `json:"site_name" gorm:"type:varchar(64);not null"`
	SubdomainSlug    string `json:"subdomain_slug" gorm:"type:varchar(64);uniqueIndex;not null"`
	LogoURL          string `json:"logo_url" gorm:"type:varchar(512);column:logo_url;not null;default:''"`
	ContactWeChat    string `json:"contact_wechat" gorm:"type:varchar(128);column:contact_wechat;not null;default:''"`
	ContactEmail     string `json:"contact_email" gorm:"type:varchar(191);column:contact_email;not null;default:''"`
	PromotionChannel string `json:"promotion_channel" gorm:"type:varchar(512);not null;default:''"`
	AgreedTerms      bool   `json:"agreed_terms" gorm:"not null"`
	Status           string `json:"status" gorm:"type:varchar(32);index;not null"`
	AmountCNY        int    `json:"amount_cny" gorm:"not null;default:0"`
	WholesaleGroup   string `json:"wholesale_group" gorm:"type:varchar(64);not null;default:''"`
	ReviewNote       string `json:"review_note" gorm:"type:varchar(512);not null;default:''"`
	PaymentRef       string `json:"payment_ref" gorm:"type:varchar(128);not null;default:''"`
	SiteURL          string `json:"site_url" gorm:"type:varchar(255);not null;default:''"`
	AdminUsername    string `json:"admin_username" gorm:"type:varchar(64);not null;default:''"`
	HostedExpireAt   int64  `json:"hosted_expire_at" gorm:"type:bigint;not null;default:0"`
	ReviewedBy       int    `json:"reviewed_by" gorm:"not null;default:0"`
	ReviewedAt       int64  `json:"reviewed_at" gorm:"type:bigint;not null;default:0"`
	CreatedAt        int64  `json:"created_at" gorm:"type:bigint;index;not null"`
	UpdatedAt        int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (AgentApplication) TableName() string {
	return "agent_applications"
}

type AffRebateLog struct {
	ID              int64   `json:"id" gorm:"primaryKey"`
	TradeNo         string  `json:"trade_no" gorm:"type:varchar(191);uniqueIndex;not null"`
	InviterID       int     `json:"inviter_id" gorm:"index;not null"`
	InviteeID       int     `json:"invitee_id" gorm:"index;not null"`
	InviteeMasked   string  `json:"invitee_masked" gorm:"type:varchar(64);not null;default:''"`
	PaymentProvider string  `json:"payment_provider" gorm:"type:varchar(50);not null;default:''"`
	SourceQuota     int64   `json:"source_quota" gorm:"type:bigint;not null"`
	RebateRatio     float64 `json:"rebate_ratio" gorm:"type:decimal(10,4);not null"`
	RebateQuota     int64   `json:"rebate_quota" gorm:"type:bigint;not null"`
	CreatedAt       int64   `json:"created_at" gorm:"type:bigint;index;not null"`
}

func (AffRebateLog) TableName() string {
	return "aff_rebate_logs"
}

type AffWithdrawal struct {
	ID            int64   `json:"id" gorm:"primaryKey"`
	UserID        int     `json:"user_id" gorm:"index;not null"`
	Username      string  `json:"username" gorm:"type:varchar(64);not null;default:''"`
	QuotaAmount   int64   `json:"quota_amount" gorm:"type:bigint;not null"`
	EstimatedCNY  float64 `json:"estimated_cny" gorm:"type:decimal(12,2);not null"`
	PayoutChannel string  `json:"payout_channel" gorm:"type:varchar(32);not null"`
	PayeeName     string  `json:"payee_name" gorm:"type:varchar(64);not null"`
	PayeeAccount  string  `json:"payee_account" gorm:"type:varchar(128);not null"`
	UserNote      string  `json:"user_note" gorm:"type:varchar(255);not null;default:''"`
	Status        string  `json:"status" gorm:"type:varchar(32);index;not null"`
	AdminNote     string  `json:"admin_note" gorm:"type:varchar(255);not null;default:''"`
	TransferRef   string  `json:"transfer_ref" gorm:"type:varchar(128);not null;default:''"`
	HandledBy     int     `json:"handled_by" gorm:"not null;default:0"`
	HandledAt     int64   `json:"handled_at" gorm:"type:bigint;not null;default:0"`
	CreatedAt     int64   `json:"created_at" gorm:"type:bigint;index;not null"`
	UpdatedAt     int64   `json:"updated_at" gorm:"type:bigint;not null"`
}

func (AffWithdrawal) TableName() string {
	return "aff_withdrawals"
}

func EffectiveCNYPerUnit() float64 {
	if operation_setting.Price > 0 {
		return operation_setting.Price
	}
	if operation_setting.USDExchangeRate > 0 {
		return operation_setting.USDExchangeRate
	}
	return 7.2
}

func QuotaToEstimatedCNY(quota int64) float64 {
	if quota <= 0 || common.QuotaPerUnit <= 0 {
		return 0
	}
	cny := decimal.NewFromInt(quota).
		Div(decimal.NewFromFloat(common.QuotaPerUnit)).
		Mul(decimal.NewFromFloat(EffectiveCNYPerUnit())).
		Round(2).
		InexactFloat64()
	if math.IsNaN(cny) || math.IsInf(cny, 0) || cny < 0 {
		return 0
	}
	return cny
}

func MinWithdrawalQuota() (int, error) {
	cfg := system_setting.GetAgentProgramSettings()
	cnyPerUnit := EffectiveCNYPerUnit()
	if cnyPerUnit <= 0 || common.QuotaPerUnit <= 0 {
		return 0, errors.New("汇率配置异常")
	}
	minQuotaDec := decimal.NewFromInt(int64(cfg.MinWithdrawalCNY)).
		Div(decimal.NewFromFloat(cnyPerUnit)).
		Mul(decimal.NewFromFloat(common.QuotaPerUnit)).
		Ceil()
	return common.WalletQuotaFromDecimalStrict(minQuotaDec)
}

func maskUsernameForInviter(username string) string {
	trimmed := strings.TrimSpace(username)
	runes := []rune(trimmed)
	if len(runes) == 0 {
		return "***"
	}
	if len(runes) <= 2 {
		return string(runes[:1]) + "***"
	}
	return string(runes[:2]) + "***"
}

func IsSubdomainSlugAvailable(slug string, excludeUserID int) (bool, error) {
	normalized, err := system_setting.ValidateSubdomainSlug(slug)
	if err != nil {
		return false, err
	}
	query := DB.Model(&AgentApplication{}).Where("subdomain_slug = ?", normalized)
	if excludeUserID > 0 {
		query = query.Where("user_id <> ?", excludeUserID)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return false, err
	}
	return count == 0, nil
}

func resolvePlanPricing(planCode string) (amountCNY int, wholesaleGroup string, err error) {
	cfg := system_setting.GetAgentProgramSettings()
	switch strings.TrimSpace(planCode) {
	case AgentPlanPilot98:
		return cfg.Pilot98PriceCNY, cfg.Pilot98Group, nil
	case AgentPlanPro198:
		return cfg.Pro198PriceCNY, cfg.Pro198Group, nil
	case AgentPlanPrivate1280:
		return cfg.PrivateEarlyBirdCNY, cfg.PrivateGroup, nil
	default:
		return 0, "", ErrInvalidApplicationPlan
	}
}

func GetLatestAgentApplicationByUserID(userID int) (*AgentApplication, error) {
	if userID <= 0 {
		return nil, ErrApplicationNotFound
	}
	var app AgentApplication
	err := DB.Where("user_id = ?", userID).Order("id desc").First(&app).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &app, nil
}

func SubmitAgentApplication(userID int, username string, input AgentApplication) (*AgentApplication, error) {
	if !input.AgreedTerms {
		return nil, ErrApplicationTermsNotAccepted
	}
	amountCNY, wholesaleGroup, err := resolvePlanPricing(input.PlanCode)
	if err != nil {
		return nil, err
	}
	slug, err := system_setting.ValidateSubdomainSlug(input.SubdomainSlug)
	if err != nil {
		return nil, err
	}
	siteName := strings.TrimSpace(input.SiteName)
	if len([]rune(siteName)) < 2 || len([]rune(siteName)) > 24 {
		return nil, errors.New("站点名称长度需在 2 到 24 个字符之间")
	}
	if err := system_setting.ValidateSafeImageLogoURL(input.LogoURL); err != nil {
		return nil, err
	}
	wechat := strings.TrimSpace(input.ContactWeChat)
	email := strings.TrimSpace(input.ContactEmail)
	if wechat == "" && email == "" {
		return nil, errors.New("请至少填写一项微信号或联系邮箱，以便开站对接与展示客服方式")
	}
	if len(wechat) > 128 || len(email) > 191 {
		return nil, errors.New("联系方式长度超出限制")
	}
	if email != "" && !strings.Contains(email, "@") {
		return nil, errors.New("请输入有效的联系邮箱")
	}
	channelDesc := strings.TrimSpace(input.PromotionChannel)
	if len([]rune(channelDesc)) < 4 || len([]rune(channelDesc)) > 300 {
		return nil, errors.New("请简要说明目标受众或推广场景（4 到 300 字）")
	}

	now := common.GetTimestamp()
	var saved *AgentApplication
	err = DB.Transaction(func(tx *gorm.DB) error {
		var slugConflict int64
		if err := tx.Model(&AgentApplication{}).
			Where("subdomain_slug = ? AND user_id <> ?", slug, userID).
			Count(&slugConflict).Error; err != nil {
			return err
		}
		if slugConflict > 0 {
			return ErrSubdomainAlreadyTaken
		}

		var existing AgentApplication
		findErr := lockForUpdate(tx).Where("user_id = ?", userID).Order("id desc").First(&existing).Error
		if findErr == nil {
			switch existing.Status {
			case AgentApplicationPendingReview, AgentApplicationRejected:
				existing.PlanCode = input.PlanCode
				existing.SiteName = siteName
				existing.SubdomainSlug = slug
				existing.LogoURL = strings.TrimSpace(input.LogoURL)
				existing.ContactWeChat = wechat
				existing.ContactEmail = email
				existing.PromotionChannel = channelDesc
				existing.AgreedTerms = true
				existing.Status = AgentApplicationPendingReview
				existing.AmountCNY = amountCNY
				existing.WholesaleGroup = wholesaleGroup
				existing.UpdatedAt = now
				if err := tx.Save(&existing).Error; err != nil {
					return ErrSubdomainAlreadyTaken
				}
				saved = &existing
				return nil
			default:
				return ErrApplicationLocked
			}
		}
		if !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return findErr
		}

		created := &AgentApplication{
			UserID:           userID,
			Username:         strings.TrimSpace(username),
			PlanCode:         input.PlanCode,
			SiteName:         siteName,
			SubdomainSlug:    slug,
			LogoURL:          strings.TrimSpace(input.LogoURL),
			ContactWeChat:    wechat,
			ContactEmail:     email,
			PromotionChannel: channelDesc,
			AgreedTerms:      true,
			Status:           AgentApplicationPendingReview,
			AmountCNY:        amountCNY,
			WholesaleGroup:   wholesaleGroup,
			CreatedAt:        now,
			UpdatedAt:        now,
		}
		if err := tx.Create(created).Error; err != nil {
			return ErrSubdomainAlreadyTaken
		}
		saved = created
		return nil
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

func ListAgentApplications(status string, keyword string, page int, pageSize int) ([]*AgentApplication, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	query := DB.Model(&AgentApplication{})
	if trimmedStatus := strings.TrimSpace(status); trimmedStatus != "" {
		query = query.Where("status = ?", trimmedStatus)
	}
	if trimmedKw := strings.TrimSpace(keyword); trimmedKw != "" {
		like := "%" + trimmedKw + "%"
		query = query.Where("subdomain_slug LIKE ? OR site_name LIKE ? OR username LIKE ?", like, like, like)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []*AgentApplication
	if err := query.Order("id desc").Limit(pageSize).Offset((page - 1) * pageSize).Find(&list).Error; err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

type AdminUpdateAgentApplicationInput struct {
	Status           string `json:"status"`
	ReviewNote       string `json:"review_note"`
	PaymentRef       string `json:"payment_ref"`
	SiteURL          string `json:"site_url"`
	AdminUsername    string `json:"admin_username"`
	HostedExpireAt   int64  `json:"hosted_expire_at"`
	AssignUserGroup  bool   `json:"assign_user_group"`
	WholesaleGroup   string `json:"wholesale_group"`
}

func AdminUpdateAgentApplication(id int64, reviewerID int, input AdminUpdateAgentApplicationInput) (*AgentApplication, error) {
	validStatuses := map[string]bool{
		AgentApplicationPendingReview:    true,
		AgentApplicationApprovedUnpaid:   true,
		AgentApplicationPaidProvisioning: true,
		AgentApplicationActive:           true,
		AgentApplicationRejected:         true,
		AgentApplicationSuspended:        true,
	}
	if !validStatuses[input.Status] {
		return nil, errors.New("无效的审核状态")
	}
	siteURL := strings.TrimSpace(input.SiteURL)
	if siteURL != "" && !strings.HasPrefix(strings.ToLower(siteURL), "https://") {
		return nil, errors.New("已交付子站地址必须以 https:// 开头")
	}

	now := common.GetTimestamp()
	var updated *AgentApplication
	var targetUserID int
	var assignedGroup string
	var activatedVirtualSite bool

	err := DB.Transaction(func(tx *gorm.DB) error {
		var app AgentApplication
		if err := lockForUpdate(tx).Where("id = ?", id).First(&app).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrApplicationNotFound
			}
			return err
		}

		isCloudSubsite := app.PlanCode == AgentPlanPilot98 || app.PlanCode == AgentPlanPro198
		if input.Status == AgentApplicationActive && !isCloudSubsite && siteURL == "" && app.SiteURL == "" {
			return errors.New("独立部署方案置为已交付时请填写客户的独立站点地址（https://...）")
		}

		app.Status = input.Status
		app.ReviewNote = strings.TrimSpace(input.ReviewNote)
		if strings.TrimSpace(input.PaymentRef) != "" {
			app.PaymentRef = strings.TrimSpace(input.PaymentRef)
		}
		if siteURL != "" {
			app.SiteURL = siteURL
		}
		if strings.TrimSpace(input.AdminUsername) != "" {
			app.AdminUsername = strings.TrimSpace(input.AdminUsername)
		}
		if strings.TrimSpace(input.WholesaleGroup) != "" {
			app.WholesaleGroup = strings.TrimSpace(input.WholesaleGroup)
		}
		if input.HostedExpireAt > 0 {
			app.HostedExpireAt = input.HostedExpireAt
		} else if input.Status == AgentApplicationActive && app.HostedExpireAt == 0 {
			cfg := system_setting.GetAgentProgramSettings()
			months := cfg.Pilot98Months
			if app.PlanCode == AgentPlanPro198 {
				months = cfg.Pro198Months
			} else if app.PlanCode == AgentPlanPrivate1280 {
				months = 1
			}
			app.HostedExpireAt = now + int64(months)*30*86400
		}

		// Cloud virtual sub-site (¥98/yr & ¥198/yr): zero-server instant activation inside the same system!
		if isCloudSubsite && input.Status == AgentApplicationActive {
			cfg := system_setting.GetAgentProgramSettings()
			if app.SiteURL == "" {
				app.SiteURL = "https://" + app.SubdomainSlug + "." + cfg.SubdomainBase
			}
			if _, err := ActivateVirtualAgentSiteFromApplicationWithTx(tx, &app, now); err != nil {
				return err
			}
			activatedVirtualSite = true
		} else if isCloudSubsite && input.Status == AgentApplicationSuspended {
			_ = tx.Model(&AgentSite{}).Where("owner_user_id = ?", app.UserID).Update("status", AgentSiteStatusSuspended).Error
			activatedVirtualSite = true
		}

		app.ReviewedBy = reviewerID
		app.ReviewedAt = now
		app.UpdatedAt = now

		if err := tx.Save(&app).Error; err != nil {
			return err
		}

		if input.AssignUserGroup && app.WholesaleGroup != "" && app.UserID > 0 {
			if err := tx.Model(&User{}).Where("id = ?", app.UserID).Update("group", app.WholesaleGroup).Error; err != nil {
				return err
			}
			targetUserID = app.UserID
			assignedGroup = app.WholesaleGroup
		}
		updated = &app
		return nil
	})
	if err != nil {
		return nil, err
	}
	if activatedVirtualSite {
		InvalidateAgentSiteHostCache()
	}
	if targetUserID > 0 && assignedGroup != "" && common.RedisEnabled && common.RDB != nil {
		_ = invalidateUserCache(targetUserID)
	}
	return updated, nil
}

// creditInviterTopUpRebateWithTx settles ongoing recharge commission inside the
// same DB transaction as the invitee's paid TopUp. It is fault-isolated: if the
// inviter was deleted, disabled, or reached the wallet ceiling, the invitee's
// own recharge still commits cleanly.
func creditInviterTopUpRebateWithTx(tx *gorm.DB, topUp *TopUp, creditedQuota int) (int, int) {
	if tx == nil || topUp == nil || topUp.TradeNo == "" || topUp.UserId <= 0 || creditedQuota <= 0 {
		return 0, 0
	}
	if !operation_setting.IsPaymentComplianceConfirmed() {
		return 0, 0
	}
	cfg := system_setting.GetAgentProgramSettings()
	if !cfg.Enabled || cfg.RebateRatio <= 0 || cfg.RebateRatio > system_setting.MaxAffRebateRatio {
		return 0, 0
	}

	var invitee User
	if err := tx.Select("id", "username", "inviter_id", "site_id").Where("id = ?", topUp.UserId).First(&invitee).Error; err != nil {
		return 0, 0
	}
	// Track A (12% referral rebate) and Track B (virtual sub-site wholesale split-ledger)
	// are mutually exclusive so a single recharge can never stack both payouts.
	if topUp.SiteId > 0 || invitee.SiteId > 0 {
		return 0, 0
	}
	if invitee.InviterId <= 0 || invitee.InviterId == invitee.Id {
		return 0, 0
	}

	var existingCount int64
	if err := tx.Model(&AffRebateLog{}).Where("trade_no = ?", topUp.TradeNo).Count(&existingCount).Error; err != nil || existingCount > 0 {
		return 0, 0
	}

	rebateDec := decimal.NewFromInt(int64(creditedQuota)).Mul(decimal.NewFromFloat(cfg.RebateRatio)).Round(0)
	rebateQuota, err := common.WalletQuotaFromDecimalStrict(rebateDec)
	if err != nil || rebateQuota <= 0 {
		return 0, 0
	}

	var inviter User
	if err := lockForUpdate(tx).Select("id", "status", "aff_quota", "aff_history").Where("id = ?", invitee.InviterId).First(&inviter).Error; err != nil {
		return 0, 0
	}
	if inviter.Status != common.UserStatusEnabled {
		return 0, 0
	}
	maxCurrent := common.MaxWalletQuota - rebateQuota
	if inviter.AffQuota > maxCurrent || inviter.AffHistoryQuota > maxCurrent {
		common.SysError(fmt.Sprintf("aff rebate skipped: wallet ceiling reached for inviter=%d trade_no=%s", inviter.Id, topUp.TradeNo))
		return 0, 0
	}

	entry := &AffRebateLog{
		TradeNo:         topUp.TradeNo,
		InviterID:       inviter.Id,
		InviteeID:       invitee.Id,
		InviteeMasked:   maskUsernameForInviter(invitee.Username),
		PaymentProvider: topUp.PaymentProvider,
		SourceQuota:     int64(creditedQuota),
		RebateRatio:     cfg.RebateRatio,
		RebateQuota:     int64(rebateQuota),
		CreatedAt:       common.GetTimestamp(),
	}
	if err := tx.Create(entry).Error; err != nil {
		return 0, 0
	}

	res := tx.Model(&User{}).
		Where("id = ? AND aff_quota <= ?", inviter.Id, maxCurrent).
		Updates(map[string]any{
			"aff_quota":   gorm.Expr("aff_quota + ?", rebateQuota),
			"aff_history": gorm.Expr("aff_history + ?", rebateQuota),
		})
	if res.Error != nil || res.RowsAffected != 1 {
		return 0, 0
	}
	return inviter.Id, rebateQuota
}

type CreateAffWithdrawalInput struct {
	QuotaAmount   int64  `json:"quota_amount"`
	PayoutChannel string `json:"payout_channel"`
	PayeeName     string `json:"payee_name"`
	PayeeAccount  string `json:"payee_account"`
	UserNote      string `json:"user_note"`
}

func CreateAffWithdrawal(userID int, input CreateAffWithdrawalInput) (*AffWithdrawal, error) {
	if !operation_setting.IsPaymentComplianceConfirmed() {
		return nil, errors.New("管理员尚未完成支付合规确认，暂不可提交提现")
	}
	channel := strings.ToLower(strings.TrimSpace(input.PayoutChannel))
	if channel != AffPayoutChannelAlipay && channel != AffPayoutChannelWeChat {
		return nil, ErrInvalidPayoutChannel
	}
	payeeName := strings.TrimSpace(input.PayeeName)
	payeeAccount := strings.TrimSpace(input.PayeeAccount)
	if len([]rune(payeeName)) < 2 || len([]rune(payeeName)) > 32 {
		return nil, errors.New("请填写真实收款人姓名（2 到 32 个字符）")
	}
	if len(payeeAccount) < 3 || len(payeeAccount) > 128 {
		return nil, errors.New("请填写有效的支付宝账号或微信号")
	}
	if input.QuotaAmount <= 0 || input.QuotaAmount > int64(common.MaxWalletQuota) {
		return nil, ErrInsufficientAffQuota
	}
	minQuota, err := MinWithdrawalQuota()
	if err != nil {
		return nil, err
	}
	if input.QuotaAmount < int64(minQuota) {
		return nil, ErrWithdrawalMinimumNotMet
	}

	estimatedCNY := QuotaToEstimatedCNY(input.QuotaAmount)
	if estimatedCNY <= 0 {
		return nil, ErrWithdrawalMinimumNotMet
	}

	now := common.GetTimestamp()
	var created *AffWithdrawal
	err = DB.Transaction(func(tx *gorm.DB) error {
		var pendingCount int64
		if err := tx.Model(&AffWithdrawal{}).
			Where("user_id = ? AND status = ?", userID, AffWithdrawalStatusPending).
			Count(&pendingCount).Error; err != nil {
			return err
		}
		if pendingCount >= maxPendingWithdrawalsPerUser {
			return ErrWithdrawalTooManyPending
		}

		var user User
		if err := lockForUpdate(tx).Select("id", "username", "aff_quota").Where("id = ?", userID).First(&user).Error; err != nil {
			return err
		}
		if int64(user.AffQuota) < input.QuotaAmount {
			return ErrInsufficientAffQuota
		}

		res := tx.Model(&User{}).
			Where("id = ? AND aff_quota >= ?", userID, input.QuotaAmount).
			Update("aff_quota", gorm.Expr("aff_quota - ?", input.QuotaAmount))
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrInsufficientAffQuota
		}

		row := &AffWithdrawal{
			UserID:        userID,
			Username:      user.Username,
			QuotaAmount:   input.QuotaAmount,
			EstimatedCNY:  estimatedCNY,
			PayoutChannel: channel,
			PayeeName:     payeeName,
			PayeeAccount:  payeeAccount,
			UserNote:      strings.TrimSpace(input.UserNote),
			Status:        AffWithdrawalStatusPending,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		created = row
		return nil
	})
	if err != nil {
		return nil, err
	}
	return created, nil
}

func ListUserAffRebateLogs(userID int, limit int) ([]*AffRebateLog, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	var list []*AffRebateLog
	if err := DB.Where("inviter_id = ?", userID).Order("id desc").Limit(limit).Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

func ListUserAffWithdrawals(userID int, limit int) ([]*AffWithdrawal, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	var list []*AffWithdrawal
	if err := DB.Where("user_id = ?", userID).Order("id desc").Limit(limit).Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

func ListAdminAffWithdrawals(status string, page int, pageSize int) ([]*AffWithdrawal, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	query := DB.Model(&AffWithdrawal{})
	if trimmed := strings.TrimSpace(status); trimmed != "" {
		query = query.Where("status = ?", trimmed)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []*AffWithdrawal
	if err := query.Order("id desc").Limit(pageSize).Offset((page - 1) * pageSize).Find(&list).Error; err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

type AdminReviewAffWithdrawalInput struct {
	Status      string `json:"status"`
	TransferRef string `json:"transfer_ref"`
	AdminNote   string `json:"admin_note"`
}

func AdminReviewAffWithdrawal(id int64, adminID int, input AdminReviewAffWithdrawalInput) (*AffWithdrawal, error) {
	if input.Status != AffWithdrawalStatusPaid && input.Status != AffWithdrawalStatusRejected {
		return nil, errors.New("提现审核状态仅支持 paid（已打款）或 rejected（驳回退回）")
	}

	now := common.GetTimestamp()
	var updated *AffWithdrawal
	err := DB.Transaction(func(tx *gorm.DB) error {
		var w AffWithdrawal
		if err := lockForUpdate(tx).Where("id = ?", id).First(&w).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrWithdrawalNotFound
			}
			return err
		}
		if w.Status != AffWithdrawalStatusPending {
			return ErrWithdrawalAlreadyHandled
		}

		if input.Status == AffWithdrawalStatusRejected {
			var user User
			if err := lockForUpdate(tx).Select("id", "aff_quota").Where("id = ?", w.UserID).First(&user).Error; err != nil {
				return err
			}
			maxCurrent := int64(common.MaxWalletQuota) - w.QuotaAmount
			if int64(user.AffQuota) > maxCurrent {
				return ErrWalletQuotaLimitExceeded
			}
			res := tx.Model(&User{}).
				Where("id = ? AND aff_quota <= ?", w.UserID, maxCurrent).
				Update("aff_quota", gorm.Expr("aff_quota + ?", w.QuotaAmount))
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return ErrWalletQuotaLimitExceeded
			}
		}

		w.Status = input.Status
		w.TransferRef = strings.TrimSpace(input.TransferRef)
		w.AdminNote = strings.TrimSpace(input.AdminNote)
		w.HandledBy = adminID
		w.HandledAt = now
		w.UpdatedAt = now
		if err := tx.Save(&w).Error; err != nil {
			return err
		}
		updated = &w
		return nil
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

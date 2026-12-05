package model

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	AgentSiteStatusActive    = "active"
	AgentSiteStatusSuspended = "suspended"

	AgentLedgerOnlineSplit      = "online_split"
	AgentLedgerCardMint         = "card_mint"
	AgentLedgerCardRefund       = "card_refund"
	AgentLedgerCardRedeem       = "card_redeem"
	AgentLedgerMilestoneRebate  = "milestone_rebate"
	AgentLedgerProfitToBalance  = "profit_to_balance"
	AgentLedgerProfitToWithdraw = "profit_to_withdraw"

	maxMintCardCountPerBatch = 50
)

var (
	ErrAgentSiteNotFound         = errors.New("您尚未开通云端分站")
	ErrAgentSiteSuspended        = errors.New("该分站当前处于暂停或到期状态")
	ErrCustomDomainNotAllowed    = errors.New("当前套餐不支持绑定自定义域名，升级 ¥198/年 专业白标版即可解锁")
	ErrCustomDomainAlreadyTaken  = errors.New("该自定义域名已被其他站点绑定")
	ErrCardNotRefundable         = errors.New("仅未核销且有效的分站卡密可撤回退回算力")
	ErrInsufficientWholesalePool = errors.New("主站钱包余额不足以支付本次批发制卡成本，请先充值算力")
	ErrInsufficientSiteProfit    = errors.New("可结转的分站利润余额不足")
)

type AgentSite struct {
	ID                    int64   `json:"id" gorm:"primaryKey"`
	OwnerUserID           int     `json:"owner_user_id" gorm:"uniqueIndex;not null"`
	OwnerUsername         string  `json:"owner_username" gorm:"type:varchar(64);not null;default:''"`
	ApplicationID         int64   `json:"application_id" gorm:"type:bigint;index;not null;default:0"`
	PlanCode              string  `json:"plan_code" gorm:"type:varchar(32);not null"`
	SubdomainSlug         string  `json:"subdomain_slug" gorm:"type:varchar(64);uniqueIndex;not null"`
	CustomDomain          string  `json:"custom_domain" gorm:"type:varchar(191);index;not null;default:''"`
	SiteName              string  `json:"site_name" gorm:"type:varchar(64);not null"`
	LogoURL               string  `json:"logo_url" gorm:"type:varchar(512);column:logo_url;not null;default:''"`
	Notice                string  `json:"notice" gorm:"type:text"`
	ContactWeChat         string  `json:"contact_wechat" gorm:"type:varchar(128);column:contact_wechat;not null;default:''"`
	ContactEmail          string  `json:"contact_email" gorm:"type:varchar(191);column:contact_email;not null;default:''"`
	WhiteLabel            bool    `json:"white_label" gorm:"not null"`
	AllowCustomDomain     bool    `json:"allow_custom_domain" gorm:"not null"`
	SupportOnlineTopup    bool    `json:"support_online_topup" gorm:"not null"`
	WholesaleRatio        float64 `json:"wholesale_ratio" gorm:"type:decimal(10,4);not null"`
	RetailMarkupRatio     float64 `json:"retail_markup_ratio" gorm:"type:decimal(10,4);not null"`
	OpeningFeeCNY         int     `json:"opening_fee_cny" gorm:"not null;default:0"`
	RebateTargetCNY       int     `json:"rebate_target_cny" gorm:"not null;default:0"`
	FeeRebated            bool    `json:"fee_rebated" gorm:"not null"`
	TotalGrossTurnoverCNY float64 `json:"total_gross_turnover_cny" gorm:"type:decimal(14,2);not null;default:0"`
	ProfitQuotaBalance    int64   `json:"profit_quota_balance" gorm:"type:bigint;not null;default:0"`
	TotalProfitQuota      int64   `json:"total_profit_quota" gorm:"type:bigint;not null;default:0"`
	Status                string  `json:"status" gorm:"type:varchar(32);index;not null"`
	ExpireAt              int64   `json:"expire_at" gorm:"type:bigint;not null;default:0"`
	CreatedAt             int64   `json:"created_at" gorm:"type:bigint;index;not null"`
	UpdatedAt             int64   `json:"updated_at" gorm:"type:bigint;not null"`
}

func (AgentSite) TableName() string {
	return "agent_sites"
}

type AgentSiteLedger struct {
	ID                 int64   `json:"id" gorm:"primaryKey"`
	SiteID             int64   `json:"site_id" gorm:"type:bigint;index;not null"`
	OwnerUserID        int     `json:"owner_user_id" gorm:"index;not null"`
	EventType          string  `json:"event_type" gorm:"type:varchar(32);index;not null"`
	RefNo              string  `json:"ref_no" gorm:"type:varchar(191);uniqueIndex;not null"`
	EndUserMasked      string  `json:"end_user_masked" gorm:"type:varchar(64);not null;default:''"`
	GrossAmountCNY     float64 `json:"gross_amount_cny" gorm:"type:decimal(12,2);not null;default:0"`
	FaceQuota          int64   `json:"face_quota" gorm:"type:bigint;not null;default:0"`
	WholesaleCostQuota int64   `json:"wholesale_cost_quota" gorm:"type:bigint;not null;default:0"`
	GatewayFeeQuota    int64   `json:"gateway_fee_quota" gorm:"type:bigint;not null;default:0"`
	NetProfitQuota     int64   `json:"net_profit_quota" gorm:"type:bigint;not null;default:0"`
	Note               string  `json:"note" gorm:"type:varchar(255);not null;default:''"`
	CreatedAt          int64   `json:"created_at" gorm:"type:bigint;index;not null"`
}

func (AgentSiteLedger) TableName() string {
	return "agent_site_ledgers"
}

type cachedHostSiteEntry struct {
	site     *AgentSite
	expireAt time.Time
}

var (
	agentSiteHostCacheMu sync.RWMutex
	agentSiteHostCache   = map[string]cachedHostSiteEntry{}
)

func InvalidateAgentSiteHostCache() {
	agentSiteHostCacheMu.Lock()
	defer agentSiteHostCacheMu.Unlock()
	agentSiteHostCache = map[string]cachedHostSiteEntry{}
}

// normalizeAgentSiteHost matches the host conventions used by virtual site routing.
func normalizeAgentSiteHost(rawHost string) string {
	host := strings.ToLower(strings.TrimSpace(rawHost))
	if idx := strings.IndexByte(host, ':'); idx > 0 {
		host = host[:idx]
	}
	return host
}

// FindAgentSiteByHost reads the current site, including suspended sites. Use
// this for financial entry points rather than the active-only branding cache.
func FindAgentSiteByHost(rawHost string) (*AgentSite, error) {
	host := normalizeAgentSiteHost(rawHost)
	if DB == nil || host == "" || host == "localhost" || host == "127.0.0.1" {
		return nil, nil
	}
	baseSuffix := "." + strings.ToLower(strings.TrimSpace(system_setting.GetAgentProgramSettings().SubdomainBase))
	query := DB.Where("custom_domain = ?", host)
	if strings.HasSuffix(host, baseSuffix) {
		slug := strings.TrimSuffix(host, baseSuffix)
		if slug == "" || strings.Contains(slug, ".") {
			return nil, nil
		}
		query = DB.Where("subdomain_slug = ?", slug)
	}
	var site AgentSite
	if err := query.First(&site).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &site, nil
}

func (site *AgentSite) IsActiveAt(now int64) bool {
	return site.Status == AgentSiteStatusActive && (site.ExpireAt == 0 || site.ExpireAt >= now)
}

func ResolveActiveAgentSiteByHost(rawHost string) *AgentSite {
	host := normalizeAgentSiteHost(rawHost)
	if DB == nil || host == "" || host == "localhost" || host == "127.0.0.1" {
		return nil
	}

	now := time.Now()
	agentSiteHostCacheMu.RLock()
	if cached, ok := agentSiteHostCache[host]; ok && now.Before(cached.expireAt) {
		agentSiteHostCacheMu.RUnlock()
		return cached.site
	}
	agentSiteHostCacheMu.RUnlock()

	site, err := FindAgentSiteByHost(host)
	if err != nil || (site != nil && !site.IsActiveAt(now.Unix())) {
		site = nil
	}
	agentSiteHostCacheMu.Lock()
	if len(agentSiteHostCache) > 2048 {
		agentSiteHostCache = map[string]cachedHostSiteEntry{}
	}
	agentSiteHostCache[host] = cachedHostSiteEntry{
		site:     site,
		expireAt: now.Add(45 * time.Second),
	}
	agentSiteHostCacheMu.Unlock()
	return site
}

func GetAgentSiteByID(siteID int64) (*AgentSite, error) {
	if siteID <= 0 {
		return nil, ErrAgentSiteNotFound
	}
	var site AgentSite
	if err := DB.First(&site, siteID).Error; err != nil {
		return nil, err
	}
	return &site, nil
}

func GetAgentSiteByOwnerUserID(userID int) (*AgentSite, error) {
	if userID <= 0 {
		return nil, ErrAgentSiteNotFound
	}
	var site AgentSite
	err := DB.Where("owner_user_id = ?", userID).First(&site).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &site, nil
}

func DefaultStarterSiteNotice(siteName string, wechat string) string {
	contactLine := ""
	if strings.TrimSpace(wechat) != "" {
		contactLine = fmt.Sprintf("\n- 专属客服与体验卡领取微信：`%s`", strings.TrimSpace(wechat))
	}
	return fmt.Sprintf("### 欢迎来到 %s\n- 一站式直连 Claude、GPT、Gemini、DeepSeek 等主流大模型，支持 Cherry Studio、Claude Code、Cursor、Zotero 论文翻译无缝接入。\n- 新用户可在「钱包 -> 兑换码」输入体验卡或充值卡密秒级到账。%s", siteName, contactLine)
}

func ActivateVirtualAgentSiteFromApplicationWithTx(tx *gorm.DB, app *AgentApplication, now int64) (*AgentSite, error) {
	cfg := system_setting.GetAgentProgramSettings()
	isPro := app.PlanCode == AgentPlanPro198
	wholesaleRatio := cfg.Pilot98DiscountRatio
	openingFee := cfg.Pilot98PriceCNY
	rebateTarget := cfg.Pilot98RebateTargetCNY
	months := cfg.Pilot98Months
	if isPro {
		wholesaleRatio = cfg.Pro198DiscountRatio
		openingFee = cfg.Pro198PriceCNY
		rebateTarget = cfg.Pro198RebateTargetCNY
		months = cfg.Pro198Months
	}
	expireAt := app.HostedExpireAt
	if expireAt <= 0 {
		expireAt = now + int64(months)*30*86400
	}

	var existing AgentSite
	err := lockForUpdate(tx).Where("owner_user_id = ?", app.UserID).First(&existing).Error
	if err == nil {
		existing.ApplicationID = app.ID
		existing.PlanCode = app.PlanCode
		existing.SubdomainSlug = app.SubdomainSlug
		existing.SiteName = app.SiteName
		if app.LogoURL != "" {
			existing.LogoURL = app.LogoURL
		}
		if app.ContactWeChat != "" {
			existing.ContactWeChat = app.ContactWeChat
		}
		if app.ContactEmail != "" {
			existing.ContactEmail = app.ContactEmail
		}
		existing.WhiteLabel = isPro
		existing.AllowCustomDomain = isPro
		if wholesaleRatio < existing.WholesaleRatio || existing.WholesaleRatio <= 0 {
			existing.WholesaleRatio = wholesaleRatio
		}
		existing.OpeningFeeCNY = openingFee
		existing.RebateTargetCNY = rebateTarget
		existing.Status = AgentSiteStatusActive
		existing.ExpireAt = expireAt
		existing.UpdatedAt = now
		if saveErr := tx.Save(&existing).Error; saveErr != nil {
			return nil, saveErr
		}
		return &existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	created := &AgentSite{
		OwnerUserID:        app.UserID,
		OwnerUsername:      app.Username,
		ApplicationID:      app.ID,
		PlanCode:           app.PlanCode,
		SubdomainSlug:      app.SubdomainSlug,
		SiteName:           app.SiteName,
		LogoURL:            app.LogoURL,
		Notice:             DefaultStarterSiteNotice(app.SiteName, app.ContactWeChat),
		ContactWeChat:      app.ContactWeChat,
		ContactEmail:       app.ContactEmail,
		WhiteLabel:         isPro,
		AllowCustomDomain:  isPro,
		SupportOnlineTopup: true,
		WholesaleRatio:     wholesaleRatio,
		RetailMarkupRatio:  system_setting.DefaultRetailMarkupRatio,
		OpeningFeeCNY:      openingFee,
		RebateTargetCNY:    rebateTarget,
		Status:             AgentSiteStatusActive,
		ExpireAt:           expireAt,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	if err := tx.Create(created).Error; err != nil {
		return nil, err
	}
	return created, nil
}

type UpdateSelfAgentSiteInput struct {
	SiteName           string  `json:"site_name"`
	LogoURL            string  `json:"logo_url"`
	Notice             string  `json:"notice"`
	ContactWeChat      string  `json:"contact_wechat"`
	ContactEmail       string  `json:"contact_email"`
	CustomDomain       string  `json:"custom_domain"`
	RetailMarkupRatio  float64 `json:"retail_markup_ratio"`
	SupportOnlineTopup bool    `json:"support_online_topup"`
}

func UpdateSelfAgentSite(ownerUserID int, input UpdateSelfAgentSiteInput) (*AgentSite, error) {
	siteName := strings.TrimSpace(input.SiteName)
	if utf8.RuneCountInString(siteName) < 2 || utf8.RuneCountInString(siteName) > 24 {
		return nil, errors.New("站点名称长度需在 2 到 24 个字符之间")
	}
	if err := system_setting.ValidateSafeImageLogoURL(input.LogoURL); err != nil {
		return nil, err
	}
	if utf8.RuneCountInString(input.Notice) > 2000 {
		return nil, errors.New("站点公告不能超过 2000 个字符")
	}
	if input.RetailMarkupRatio < system_setting.MinRetailMarkupRatio || input.RetailMarkupRatio > system_setting.MaxRetailMarkupRatio {
		return nil, fmt.Errorf("零售加价倍率需在 %.2fx 到 %.2fx 之间（最低不可低于 1.00x 官价，防止价格倒挂亏损）", system_setting.MinRetailMarkupRatio, system_setting.MaxRetailMarkupRatio)
	}
	customDomain, err := system_setting.ValidateCustomDomainHostname(input.CustomDomain)
	if err != nil {
		return nil, err
	}
	email := strings.TrimSpace(input.ContactEmail)
	if email != "" && (!strings.Contains(email, "@") || len(email) > 191) {
		return nil, errors.New("请输入有效的客服邮箱")
	}
	wechat := strings.TrimSpace(input.ContactWeChat)
	if len(wechat) > 128 {
		return nil, errors.New("客服微信号长度超出限制")
	}

	var updated *AgentSite
	err = DB.Transaction(func(tx *gorm.DB) error {
		var site AgentSite
		if err := lockForUpdate(tx).Where("owner_user_id = ?", ownerUserID).First(&site).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAgentSiteNotFound
			}
			return err
		}
		if customDomain != "" && !site.AllowCustomDomain {
			return ErrCustomDomainNotAllowed
		}
		if customDomain != "" {
			var conflict int64
			if err := tx.Model(&AgentSite{}).
				Where("custom_domain = ? AND id <> ?", customDomain, site.ID).
				Count(&conflict).Error; err != nil {
				return err
			}
			if conflict > 0 {
				return ErrCustomDomainAlreadyTaken
			}
		}

		site.SiteName = siteName
		site.LogoURL = strings.TrimSpace(input.LogoURL)
		site.Notice = strings.TrimSpace(input.Notice)
		site.ContactWeChat = wechat
		site.ContactEmail = email
		site.CustomDomain = customDomain
		site.RetailMarkupRatio = decimal.NewFromFloat(input.RetailMarkupRatio).Round(2).InexactFloat64()
		site.SupportOnlineTopup = input.SupportOnlineTopup
		site.UpdatedAt = common.GetTimestamp()

		if err := tx.Save(&site).Error; err != nil {
			return err
		}
		updated = &site
		return nil
	})
	if err != nil {
		return nil, err
	}
	InvalidateAgentSiteHostCache()
	return updated, nil
}

type MintAgentSiteCardsInput struct {
	Name       string  `json:"name"`
	FaceCNY    float64 `json:"face_cny"`
	Count      int     `json:"count"`
	TrialOnce  bool    `json:"trial_once"`
	ExpireDays int     `json:"expire_days"`
}

type MintAgentSiteCardsResult struct {
	Keys                   []string `json:"keys"`
	FaceQuotaPerCard       int      `json:"face_quota_per_card"`
	WholesaleCostPerCard   int      `json:"wholesale_cost_per_card"`
	TotalWholesaleDeducted int      `json:"total_wholesale_deducted"`
}

func MintAgentSiteCards(ownerUserID int, input MintAgentSiteCardsInput) (*MintAgentSiteCardsResult, error) {
	if !operation_setting.IsPaymentComplianceConfirmed() {
		return nil, errors.New("系统尚未启用充值与卡密合规开关")
	}
	cardName := strings.TrimSpace(input.Name)
	if utf8.RuneCountInString(cardName) < 1 || utf8.RuneCountInString(cardName) > 20 {
		return nil, errors.New("卡密批次名称需在 1 到 20 个字符之间")
	}
	if input.Count < 1 || input.Count > maxMintCardCountPerBatch {
		return nil, fmt.Errorf("单次生成张数需在 1 到 %d 张之间", maxMintCardCountPerBatch)
	}
	if input.FaceCNY < 0.5 || input.FaceCNY > 5000 {
		return nil, errors.New("单张卡密面值需在 ¥0.50 到 ¥5000 之间")
	}

	cnyPerUnit := EffectiveCNYPerUnit()
	faceQuotaDec := decimal.NewFromFloat(input.FaceCNY).
		Div(decimal.NewFromFloat(cnyPerUnit)).
		Mul(decimal.NewFromFloat(common.QuotaPerUnit)).
		Round(0)
	faceQuota, err := common.WalletQuotaFromDecimalStrict(faceQuotaDec)
	if err != nil || faceQuota <= 0 {
		return nil, errors.New("无效的卡密面值额度")
	}

	now := common.GetTimestamp()
	expiredTime := int64(0)
	if input.ExpireDays > 0 && input.ExpireDays <= 3650 {
		expiredTime = now + int64(input.ExpireDays)*86400
	}

	var out *MintAgentSiteCardsResult
	err = DB.Transaction(func(tx *gorm.DB) error {
		var site AgentSite
		if err := lockForUpdate(tx).Where("owner_user_id = ?", ownerUserID).First(&site).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAgentSiteNotFound
			}
			return err
		}
		if site.Status != AgentSiteStatusActive {
			return ErrAgentSiteSuspended
		}

		costPerCardDec := decimal.NewFromInt(int64(faceQuota)).
			Mul(decimal.NewFromFloat(site.WholesaleRatio)).
			Ceil()
		costPerCard, qErr := common.WalletQuotaFromDecimalStrict(costPerCardDec)
		if qErr != nil || costPerCard <= 0 {
			return errors.New("批发成本换算异常")
		}
		totalCostDec := decimal.NewFromInt(int64(costPerCard)).Mul(decimal.NewFromInt(int64(input.Count)))
		totalCost, tErr := common.WalletQuotaFromDecimalStrict(totalCostDec)
		if tErr != nil || totalCost <= 0 {
			return errors.New("批发总成本超出上限")
		}

		var owner User
		if err := lockForUpdate(tx).Select("id", "quota").Where("id = ?", ownerUserID).First(&owner).Error; err != nil {
			return err
		}
		if owner.Quota < totalCost {
			return ErrInsufficientWholesalePool
		}

		deductRes := tx.Model(&User{}).
			Where("id = ? AND quota >= ?", ownerUserID, totalCost).
			Update("quota", gorm.Expr("quota - ?", totalCost))
		if deductRes.Error != nil {
			return deductRes.Error
		}
		if deductRes.RowsAffected != 1 {
			return ErrInsufficientWholesalePool
		}

		trialFlag := 0
		if input.TrialOnce {
			trialFlag = 1
		}

		keys := make([]string, 0, input.Count)
		for i := 0; i < input.Count; i++ {
			k := common.GetUUID()
			row := &Redemption{
				UserId:             ownerUserID,
				Name:               cardName,
				Key:                k,
				Status:             common.RedemptionCodeStatusEnabled,
				Quota:              faceQuota,
				SiteId:             site.ID,
				WholesaleCostQuota: int64(costPerCard),
				TrialOnce:          trialFlag,
				CreatedTime:        now,
				ExpiredTime:        expiredTime,
			}
			if err := tx.Create(row).Error; err != nil {
				return err
			}
			keys = append(keys, k)
		}

		batchRef := fmt.Sprintf("mint:%d:%d:%s", site.ID, now, common.GetRandomString(6))
		ledger := &AgentSiteLedger{
			SiteID:             site.ID,
			OwnerUserID:        ownerUserID,
			EventType:          AgentLedgerCardMint,
			RefNo:              batchRef,
			GrossAmountCNY:     decimal.NewFromFloat(input.FaceCNY).Mul(decimal.NewFromInt(int64(input.Count))).Round(2).InexactFloat64(),
			FaceQuota:          int64(faceQuota) * int64(input.Count),
			WholesaleCostQuota: int64(totalCost),
			Note:               fmt.Sprintf("批发制卡 %d 张 [%s]", input.Count, cardName),
			CreatedAt:          now,
		}
		if err := tx.Create(ledger).Error; err != nil {
			return err
		}

		out = &MintAgentSiteCardsResult{
			Keys:                   keys,
			FaceQuotaPerCard:       faceQuota,
			WholesaleCostPerCard:   costPerCard,
			TotalWholesaleDeducted: totalCost,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if common.RedisEnabled && common.RDB != nil {
		_ = invalidateUserCache(ownerUserID)
	}
	return out, nil
}

// RefundUnusedAgentSiteCard cancels an unredeemed card belonging to the owner's
// sub-site and refunds 100% of its WholesaleCostQuota back to the owner's wallet.
func RefundUnusedAgentSiteCard(ownerUserID int, cardID int) (int64, error) {
	now := common.GetTimestamp()
	var refundedQuota int64

	err := DB.Transaction(func(tx *gorm.DB) error {
		var site AgentSite
		if err := tx.Where("owner_user_id = ?", ownerUserID).First(&site).Error; err != nil {
			return ErrAgentSiteNotFound
		}

		var card Redemption
		if err := lockForUpdate(tx).Where("id = ? AND site_id = ?", cardID, site.ID).First(&card).Error; err != nil {
			return ErrCardNotRefundable
		}
		if card.Status != common.RedemptionCodeStatusEnabled || card.WholesaleCostQuota <= 0 {
			return ErrCardNotRefundable
		}

		casRes := tx.Model(&Redemption{}).
			Where("id = ? AND site_id = ? AND status = ?", card.Id, site.ID, common.RedemptionCodeStatusEnabled).
			Update("status", common.RedemptionCodeStatusDisabled)
		if casRes.Error != nil {
			return casRes.Error
		}
		if casRes.RowsAffected != 1 {
			return ErrCardNotRefundable
		}

		refundInt, qErr := common.WalletQuotaFromDecimalStrict(decimal.NewFromInt(card.WholesaleCostQuota))
		if qErr != nil || refundInt <= 0 {
			return ErrCardNotRefundable
		}
		if err := creditTopUpQuota(tx, ownerUserID, refundInt, nil); err != nil {
			return err
		}

		ledger := &AgentSiteLedger{
			SiteID:             site.ID,
			OwnerUserID:        ownerUserID,
			EventType:          AgentLedgerCardRefund,
			RefNo:              fmt.Sprintf("card_refund:%d", card.Id),
			GrossAmountCNY:     QuotaToEstimatedCNY(card.WholesaleCostQuota),
			FaceQuota:          int64(card.Quota),
			WholesaleCostQuota: -card.WholesaleCostQuota,
			Note:               fmt.Sprintf("未用卡密撤回全额退还成本 [%s #%d]", card.Name, card.Id),
			CreatedAt:          now,
		}
		if err := tx.Create(ledger).Error; err != nil {
			return err
		}
		refundedQuota = card.WholesaleCostQuota
		return nil
	})
	if err != nil {
		return 0, err
	}
	syncCreditUserQuotaCache(ownerUserID, int(refundedQuota), "agent card refund")
	RecordLog(ownerUserID, LogTypeSystem, fmt.Sprintf("撤回未用分站卡密 #%d，退回批发算力 %s", cardID, logger.LogQuota(int(refundedQuota))))
	return refundedQuota, nil
}

// applyTurnoverMilestonesWithTx updates cumulative turnover, auto-upgrades
// wholesale tier discounts (Bronze 0.85 -> Silver 0.80 -> Gold 0.75), and
// grants the 90-day opening-fee rebate bonus once RebateTargetCNY is met.
func applyTurnoverMilestonesWithTx(tx *gorm.DB, site *AgentSite, addedTurnoverCNY float64, now int64) (rebatedQuota int, err error) {
	if addedTurnoverCNY <= 0 {
		return 0, nil
	}
	cfg := system_setting.GetAgentProgramSettings()
	newTurnover := decimal.NewFromFloat(site.TotalGrossTurnoverCNY).
		Add(decimal.NewFromFloat(addedTurnoverCNY)).
		Round(2).
		InexactFloat64()
	site.TotalGrossTurnoverCNY = newTurnover

	if newTurnover >= float64(cfg.GoldTierThresholdCNY) && cfg.GoldTierDiscountRatio < site.WholesaleRatio {
		site.WholesaleRatio = cfg.GoldTierDiscountRatio
	} else if newTurnover >= float64(cfg.SilverTierThresholdCNY) && cfg.Pro198DiscountRatio < site.WholesaleRatio {
		site.WholesaleRatio = cfg.Pro198DiscountRatio
	}

	withinWindow := now-site.CreatedAt <= int64(system_setting.FeeRebateWindowDays)*86400
	if !site.FeeRebated && site.OpeningFeeCNY > 0 && site.RebateTargetCNY > 0 && withinWindow && newTurnover >= float64(site.RebateTargetCNY) {
		bonusDec := decimal.NewFromInt(int64(site.OpeningFeeCNY)).
			Div(decimal.NewFromFloat(EffectiveCNYPerUnit())).
			Mul(decimal.NewFromFloat(common.QuotaPerUnit)).
			Round(0)
		bonusQuota, err := common.WalletQuotaFromDecimalStrict(bonusDec)
		if err == nil && bonusQuota > 0 {
			if creditErr := creditTopUpQuota(tx, site.OwnerUserID, bonusQuota, nil); creditErr == nil {
				site.FeeRebated = true
				rebatedQuota = bonusQuota
				if err := tx.Create(&AgentSiteLedger{
					SiteID:         site.ID,
					OwnerUserID:    site.OwnerUserID,
					EventType:      AgentLedgerMilestoneRebate,
					RefNo:          fmt.Sprintf("milestone_rebate:%d", site.ID),
					GrossAmountCNY: float64(site.OpeningFeeCNY),
					NetProfitQuota: int64(bonusQuota),
					Note:           fmt.Sprintf("达成 90 天流水满 ¥%d 对赌目标，全额返还 ¥%d 开站年费算力金", site.RebateTargetCNY, site.OpeningFeeCNY),
					CreatedAt:      now,
				}).Error; err != nil {
					return 0, err
				}
			}
		}
	}
	return rebatedQuota, nil
}

func recordAgentSiteCardRedeemWithTx(tx *gorm.DB, card *Redemption, redeemerUserID int) (ownerID int, milestoneBonus int, err error) {
	if tx == nil || card == nil || card.SiteId <= 0 {
		return 0, 0, nil
	}
	var site AgentSite
	if err := lockForUpdate(tx).Where("id = ?", card.SiteId).First(&site).Error; err != nil {
		return 0, 0, err
	}
	if !site.IsActiveAt(common.GetTimestamp()) {
		return 0, 0, ErrAgentSiteSuspended
	}
	if redeemerUserID == site.OwnerUserID {
		return 0, 0, nil
	}
	now := common.GetTimestamp()
	faceCNY := QuotaToEstimatedCNY(int64(card.Quota))
	bonus, err := applyTurnoverMilestonesWithTx(tx, &site, faceCNY, now)
	if err != nil {
		return 0, 0, err
	}
	site.UpdatedAt = now
	if err := tx.Save(&site).Error; err != nil {
		return 0, 0, err
	}
	var buyer User
	_ = tx.Select("username").Where("id = ?", redeemerUserID).First(&buyer).Error
	if err := tx.Create(&AgentSiteLedger{
		SiteID:             site.ID,
		OwnerUserID:        site.OwnerUserID,
		EventType:          AgentLedgerCardRedeem,
		RefNo:              fmt.Sprintf("card_redeem:%d", card.Id),
		EndUserMasked:      maskUsernameForInviter(buyer.Username),
		GrossAmountCNY:     faceCNY,
		FaceQuota:          int64(card.Quota),
		WholesaleCostQuota: card.WholesaleCostQuota,
		Note:               fmt.Sprintf("客户核销分站卡密 [%s]", card.Name),
		CreatedAt:          now,
	}).Error; err != nil {
		return 0, 0, err
	}
	return site.OwnerUserID, bonus, nil
}

// settleAgentSiteOnlineOrderWithTx settles sub-site online recharge margin into
// the sub-site owner's ledger atomically within the TopUp payment transaction.
func settleAgentSiteOnlineOrderWithTx(tx *gorm.DB, topUp *TopUp, creditedQuota int) (ownerID int, netProfit int, milestoneBonus int, err error) {
	if tx == nil || topUp == nil || creditedQuota <= 0 {
		return 0, 0, 0, nil
	}
	siteID := topUp.SiteId
	var buyer User
	if err := tx.Select("id", "username", "site_id").Where("id = ?", topUp.UserId).First(&buyer).Error; err != nil {
		return 0, 0, 0, err
	}
	if siteID <= 0 {
		siteID = buyer.SiteId
	}
	if siteID <= 0 {
		return 0, 0, 0, nil
	}

	refNo := "topup:" + topUp.TradeNo
	var existing int64
	if err := tx.Model(&AgentSiteLedger{}).Where("ref_no = ?", refNo).Count(&existing).Error; err != nil {
		return 0, 0, 0, err
	}
	if existing > 0 {
		return 0, 0, 0, nil
	}

	var site AgentSite
	if err := lockForUpdate(tx).Where("id = ?", siteID).First(&site).Error; err != nil {
		return 0, 0, 0, err
	}
	// Suspension stops new business and profit transfers, not settlement of paid orders.
	if buyer.Id == site.OwnerUserID {
		return 0, 0, 0, nil
	}

	// Promotional quota and the site's current markup are not cash receipts.
	if topUp.PaidReceipt == nil || common.QuotaPerUnit <= 0 {
		return 0, 0, 0, nil
	}
	receipt := topUp.PaidReceipt
	if _, known := receipt.AfterGatewayFee(); !known {
		return 0, 0, 0, nil
	}
	grossMoney, _ := decimal.NewFromString(receipt.Amount)
	grossCNYDec := grossMoney
	switch receipt.Currency {
	case "CNY":
	case "USD":
		grossCNYDec = grossMoney.Mul(decimal.NewFromFloat(EffectiveCNYPerUnit()))
	default:
		return 0, 0, 0, nil
	}
	grossQuotaDec := grossCNYDec.Mul(decimal.NewFromFloat(common.QuotaPerUnit)).DivRound(decimal.NewFromFloat(EffectiveCNYPerUnit()), 0)
	grossQuota, err := common.WalletQuotaFromDecimalStrict(grossQuotaDec)
	if err != nil {
		return 0, 0, 0, err
	}
	if grossQuota <= 0 {
		return 0, 0, 0, nil
	}
	// Orders created before the snapshot was introduced retain the legacy
	// settlement-time rate; an order-time rate cannot be reconstructed.
	wholesaleRatio := site.WholesaleRatio
	if topUp.SiteWholesaleRatio != nil {
		wholesaleRatio = *topUp.SiteWholesaleRatio
	}
	wholesaleQuotaDec := decimal.NewFromInt(int64(creditedQuota)).Mul(decimal.NewFromFloat(wholesaleRatio)).Ceil()
	wholesaleQuota, err := common.WalletQuotaFromDecimalStrict(wholesaleQuotaDec)
	if err != nil {
		return 0, 0, 0, err
	}
	gatewayFeeDec := decimal.NewFromInt(int64(grossQuota)).Mul(decimal.NewFromInt(int64(receipt.GatewayFeeBPS)).Shift(-4)).Ceil()
	gatewayFeeQuota, err := common.WalletQuotaFromDecimalStrict(gatewayFeeDec)
	if err != nil {
		return 0, 0, 0, err
	}

	netProfitQuota := grossQuota - wholesaleQuota - gatewayFeeQuota
	if netProfitQuota < 0 {
		netProfitQuota = 0
	}

	maxProfitCurrent := int64(common.MaxWalletQuota) - int64(netProfitQuota)
	if site.ProfitQuotaBalance > maxProfitCurrent || site.TotalProfitQuota > maxProfitCurrent {
		return 0, 0, 0, ErrWalletQuotaLimitExceeded
	}

	now := common.GetTimestamp()
	grossCNY := grossCNYDec.Round(2).InexactFloat64()
	site.ProfitQuotaBalance += int64(netProfitQuota)
	site.TotalProfitQuota += int64(netProfitQuota)
	bonus, err := applyTurnoverMilestonesWithTx(tx, &site, grossCNY, now)
	if err != nil {
		return 0, 0, 0, err
	}
	site.UpdatedAt = now
	if err := tx.Save(&site).Error; err != nil {
		return 0, 0, 0, err
	}

	if err := tx.Create(&AgentSiteLedger{
		SiteID:             site.ID,
		OwnerUserID:        site.OwnerUserID,
		EventType:          AgentLedgerOnlineSplit,
		RefNo:              refNo,
		EndUserMasked:      maskUsernameForInviter(buyer.Username),
		GrossAmountCNY:     grossCNY,
		FaceQuota:          int64(creditedQuota),
		WholesaleCostQuota: int64(wholesaleQuota),
		GatewayFeeQuota:    int64(gatewayFeeQuota),
		NetProfitQuota:     int64(netProfitQuota),
		Note:               "子站客户在线充值自动差价分账",
		CreatedAt:          now,
	}).Error; err != nil {
		return 0, 0, 0, err
	}

	return site.OwnerUserID, netProfitQuota, bonus, nil
}

// SettleAgentSiteProfit transfers accumulated sub-site profit either into the
// owner's API compute wallet ("wallet") or into their withdrawable cash-rebate
// pool ("withdraw", which feeds the Alipay/WeChat cash payout pipeline).
func SettleAgentSiteProfit(ownerUserID int, target string) (int64, error) {
	if target != "wallet" && target != "withdraw" {
		return 0, errors.New("结转目标仅支持 wallet（转算力余额）或 withdraw（转可提现账户）")
	}
	now := common.GetTimestamp()
	var moved int64

	err := DB.Transaction(func(tx *gorm.DB) error {
		var site AgentSite
		if err := lockForUpdate(tx).Where("owner_user_id = ?", ownerUserID).First(&site).Error; err != nil {
			return ErrAgentSiteNotFound
		}
		if !site.IsActiveAt(now) {
			return ErrAgentSiteSuspended
		}
		if site.ProfitQuotaBalance <= 0 {
			return ErrInsufficientSiteProfit
		}
		amountInt, qErr := common.WalletQuotaFromDecimalStrict(decimal.NewFromInt(site.ProfitQuotaBalance))
		if qErr != nil || amountInt <= 0 {
			return ErrInsufficientSiteProfit
		}

		if target == "wallet" {
			if err := creditTopUpQuota(tx, ownerUserID, amountInt, nil); err != nil {
				return err
			}
		} else {
			var owner User
			if err := lockForUpdate(tx).Select("id", "aff_quota", "aff_history").Where("id = ?", ownerUserID).First(&owner).Error; err != nil {
				return err
			}
			maxCurrent := common.MaxWalletQuota - amountInt
			if owner.AffQuota > maxCurrent || owner.AffHistoryQuota > maxCurrent {
				return ErrWalletQuotaLimitExceeded
			}
			res := tx.Model(&User{}).
				Where("id = ? AND aff_quota <= ?", ownerUserID, maxCurrent).
				Updates(map[string]any{
					"aff_quota":   gorm.Expr("aff_quota + ?", amountInt),
					"aff_history": gorm.Expr("aff_history + ?", amountInt),
				})
			if res.Error != nil || res.RowsAffected != 1 {
				return ErrWalletQuotaLimitExceeded
			}
		}

		moved = site.ProfitQuotaBalance
		site.ProfitQuotaBalance = 0
		site.UpdatedAt = now
		if err := tx.Save(&site).Error; err != nil {
			return err
		}

		evType := AgentLedgerProfitToBalance
		note := "分站利润结转至主站算力钱包"
		if target == "withdraw" {
			evType = AgentLedgerProfitToWithdraw
			note = "分站利润转入支付宝/微信可提现账户"
		}
		return tx.Create(&AgentSiteLedger{
			SiteID:         site.ID,
			OwnerUserID:    ownerUserID,
			EventType:      evType,
			RefNo:          fmt.Sprintf("profit_settle:%d:%d:%s", site.ID, now, common.GetRandomString(6)),
			GrossAmountCNY: QuotaToEstimatedCNY(moved),
			NetProfitQuota: -moved,
			Note:           note,
			CreatedAt:      now,
		}).Error
	})
	if err != nil {
		return 0, err
	}
	if target == "wallet" {
		syncCreditUserQuotaCache(ownerUserID, int(moved), "agent profit to wallet")
	} else if common.RedisEnabled && common.RDB != nil {
		_ = invalidateUserCache(ownerUserID)
	}
	return moved, nil
}

func ListAgentSiteLedgers(siteID int64, limit int) ([]*AgentSiteLedger, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	var list []*AgentSiteLedger
	if err := DB.Where("site_id = ?", siteID).Order("id desc").Limit(limit).Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

func ListAgentSiteCards(siteID int64, limit int) ([]*Redemption, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	var list []*Redemption
	if err := DB.Where("site_id = ?", siteID).Order("id desc").Limit(limit).Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

func CountAgentSiteUsers(siteID int64) (int64, error) {
	var total int64
	if err := DB.Model(&User{}).Where("site_id = ?", siteID).Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

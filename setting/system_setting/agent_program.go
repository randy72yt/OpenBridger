package system_setting

import (
	"errors"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	DefaultAgentSubdomainBase      = "partner.openbridger.com"
	DefaultCampus98PriceCNY        = 98
	DefaultCampus98Months          = 12
	DefaultCampus98DiscountRatio   = 0.85
	DefaultCampus98RebateTargetCNY = 1000
	DefaultPro198PriceCNY          = 198
	DefaultPro198Months            = 12
	DefaultPro198DiscountRatio     = 0.80
	DefaultPro198RebateTargetCNY   = 2000
	DefaultPrivateDeployPriceCNY   = 1280
	DefaultPrivateEarlyBirdCNY     = 980
	DefaultPrivateFlagshipCNY      = 2980
	DefaultPrivateMaintYearlyCNY   = 599
	DefaultPrivateDiscountRatio    = 0.75
	DefaultSilverTierThresholdCNY  = 3000
	DefaultGoldTierThresholdCNY    = 15000
	DefaultGoldTierDiscountRatio   = 0.75
	GatewayFeeBPS                  = 800
	DefaultGatewayFeeRatio         = float64(GatewayFeeBPS) / 10_000
	DefaultAffRebateRatio          = 0.12
	DefaultMinWithdrawalCNY        = 50
	MaxAffRebateRatio              = 0.50
	MinRetailMarkupRatio           = 1.00
	MaxRetailMarkupRatio           = 2.50
	DefaultRetailMarkupRatio       = 1.15
	FeeRebateWindowDays            = 90
	maxLogoURLLen                  = 512
	maxSubdomainBaseLen            = 128
	maxPaymentInstructionLen       = 512
)

var (
	subdomainSlugRegex  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{1,18}[a-z0-9])?$`)
	domainHostnameRegex = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

	reservedSubdomainSlugs = map[string]bool{
		"admin":       true,
		"agent":       true,
		"agents":      true,
		"api":         true,
		"app":         true,
		"assets":      true,
		"auth":        true,
		"beta":        true,
		"billing":     true,
		"blog":        true,
		"cdn":         true,
		"chat":        true,
		"console":     true,
		"dashboard":   true,
		"demo":        true,
		"dev":         true,
		"docs":        true,
		"ftp":         true,
		"gateway":     true,
		"git":         true,
		"help":        true,
		"hub":         true,
		"internal":    true,
		"login":       true,
		"m":           true,
		"mail":        true,
		"manage":      true,
		"metrics":     true,
		"monitor":     true,
		"ns1":         true,
		"ns2":         true,
		"oauth":       true,
		"official":    true,
		"openbridger": true,
		"ops":         true,
		"panel":       true,
		"partner":     true,
		"partners":    true,
		"pay":         true,
		"payment":     true,
		"portal":      true,
		"prod":        true,
		"relay":       true,
		"root":        true,
		"security":    true,
		"shop":        true,
		"smtp":        true,
		"sso":         true,
		"staging":     true,
		"static":      true,
		"status":      true,
		"store":       true,
		"support":     true,
		"system":      true,
		"test":        true,
		"vip":         true,
		"wallet":      true,
		"web":         true,
		"webhook":     true,
		"www":         true,
	}
)

type AgentProgramSettings struct {
	Enabled                 bool    `json:"enabled"`
	SubdomainBase           string  `json:"subdomain_base"`
	Pilot98PriceCNY         int     `json:"pilot_98_price_cny"`
	Pilot98Months           int     `json:"pilot_98_months"`
	Pilot98DiscountRatio    float64 `json:"pilot_98_discount_ratio"`
	Pilot98RebateTargetCNY  int     `json:"pilot_98_rebate_target_cny"`
	Pilot98Group            string  `json:"pilot_98_group"`
	Pro198PriceCNY          int     `json:"pro_198_price_cny"`
	Pro198Months            int     `json:"pro_198_months"`
	Pro198DiscountRatio     float64 `json:"pro_198_discount_ratio"`
	Pro198RebateTargetCNY   int     `json:"pro_198_rebate_target_cny"`
	Pro198Group             string  `json:"pro_198_group"`
	PrivateDeployPriceCNY   int     `json:"private_deploy_price_cny"`
	PrivateEarlyBirdCNY     int     `json:"private_early_bird_cny"`
	PrivateFlagshipCNY      int     `json:"private_flagship_cny"`
	PrivateMaintYearlyCNY   int     `json:"private_maint_yearly_cny"`
	PrivateDiscountRatio    float64 `json:"private_discount_ratio"`
	PrivateGroup            string  `json:"private_group"`
	SilverTierThresholdCNY  int     `json:"silver_tier_threshold_cny"`
	GoldTierThresholdCNY    int     `json:"gold_tier_threshold_cny"`
	GoldTierDiscountRatio   float64 `json:"gold_tier_discount_ratio"`
	RebateRatio             float64 `json:"rebate_ratio"`
	MinWithdrawalCNY        int     `json:"min_withdrawal_cny"`
	PaymentInstruction      string  `json:"payment_instruction"`
}

var defaultAgentProgramSettings = AgentProgramSettings{
	Enabled:                false,
	SubdomainBase:          DefaultAgentSubdomainBase,
	Pilot98PriceCNY:        DefaultCampus98PriceCNY,
	Pilot98Months:          DefaultCampus98Months,
	Pilot98DiscountRatio:   DefaultCampus98DiscountRatio,
	Pilot98RebateTargetCNY: DefaultCampus98RebateTargetCNY,
	Pilot98Group:           "agent_campus",
	Pro198PriceCNY:         DefaultPro198PriceCNY,
	Pro198Months:           DefaultPro198Months,
	Pro198DiscountRatio:    DefaultPro198DiscountRatio,
	Pro198RebateTargetCNY:  DefaultPro198RebateTargetCNY,
	Pro198Group:            "agent_pro",
	PrivateDeployPriceCNY:  DefaultPrivateDeployPriceCNY,
	PrivateEarlyBirdCNY:    DefaultPrivateEarlyBirdCNY,
	PrivateFlagshipCNY:     DefaultPrivateFlagshipCNY,
	PrivateMaintYearlyCNY:  DefaultPrivateMaintYearlyCNY,
	PrivateDiscountRatio:   DefaultPrivateDiscountRatio,
	PrivateGroup:           "agent_private",
	SilverTierThresholdCNY: DefaultSilverTierThresholdCNY,
	GoldTierThresholdCNY:   DefaultGoldTierThresholdCNY,
	GoldTierDiscountRatio:  DefaultGoldTierDiscountRatio,
	RebateRatio:            DefaultAffRebateRatio,
	MinWithdrawalCNY:       DefaultMinWithdrawalCNY,
	PaymentInstruction:     "",
}

func init() {
	config.GlobalConfig.Register("agent", &defaultAgentProgramSettings)
}

func GetAgentProgramSettings() AgentProgramSettings {
	cfg := defaultAgentProgramSettings
	if strings.TrimSpace(cfg.SubdomainBase) == "" {
		cfg.SubdomainBase = DefaultAgentSubdomainBase
	}
	if cfg.Pilot98PriceCNY <= 0 {
		cfg.Pilot98PriceCNY = DefaultCampus98PriceCNY
	}
	if cfg.Pilot98Months <= 0 {
		cfg.Pilot98Months = DefaultCampus98Months
	}
	if cfg.Pilot98DiscountRatio <= 0 || cfg.Pilot98DiscountRatio > 1 {
		cfg.Pilot98DiscountRatio = DefaultCampus98DiscountRatio
	}
	if cfg.Pilot98RebateTargetCNY <= 0 {
		cfg.Pilot98RebateTargetCNY = DefaultCampus98RebateTargetCNY
	}
	if strings.TrimSpace(cfg.Pilot98Group) == "" {
		cfg.Pilot98Group = "agent_campus"
	}
	if cfg.Pro198PriceCNY <= 0 {
		cfg.Pro198PriceCNY = DefaultPro198PriceCNY
	}
	if cfg.Pro198Months <= 0 {
		cfg.Pro198Months = DefaultPro198Months
	}
	if cfg.Pro198DiscountRatio <= 0 || cfg.Pro198DiscountRatio > 1 {
		cfg.Pro198DiscountRatio = DefaultPro198DiscountRatio
	}
	if cfg.Pro198RebateTargetCNY <= 0 {
		cfg.Pro198RebateTargetCNY = DefaultPro198RebateTargetCNY
	}
	if strings.TrimSpace(cfg.Pro198Group) == "" {
		cfg.Pro198Group = "agent_pro"
	}
	if cfg.PrivateDeployPriceCNY <= 0 {
		cfg.PrivateDeployPriceCNY = DefaultPrivateDeployPriceCNY
	}
	if cfg.PrivateEarlyBirdCNY <= 0 {
		cfg.PrivateEarlyBirdCNY = DefaultPrivateEarlyBirdCNY
	}
	if cfg.PrivateFlagshipCNY <= 0 {
		cfg.PrivateFlagshipCNY = DefaultPrivateFlagshipCNY
	}
	if cfg.PrivateMaintYearlyCNY <= 0 {
		cfg.PrivateMaintYearlyCNY = DefaultPrivateMaintYearlyCNY
	}
	if cfg.PrivateDiscountRatio <= 0 || cfg.PrivateDiscountRatio > 1 {
		cfg.PrivateDiscountRatio = DefaultPrivateDiscountRatio
	}
	if strings.TrimSpace(cfg.PrivateGroup) == "" {
		cfg.PrivateGroup = "agent_private"
	}
	if cfg.SilverTierThresholdCNY <= 0 {
		cfg.SilverTierThresholdCNY = DefaultSilverTierThresholdCNY
	}
	if cfg.GoldTierThresholdCNY <= 0 {
		cfg.GoldTierThresholdCNY = DefaultGoldTierThresholdCNY
	}
	if cfg.GoldTierDiscountRatio <= 0 || cfg.GoldTierDiscountRatio > 1 {
		cfg.GoldTierDiscountRatio = DefaultGoldTierDiscountRatio
	}
	if cfg.RebateRatio < 0 || cfg.RebateRatio > MaxAffRebateRatio {
		cfg.RebateRatio = DefaultAffRebateRatio
	}
	if cfg.MinWithdrawalCNY <= 0 {
		cfg.MinWithdrawalCNY = DefaultMinWithdrawalCNY
	}
	return cfg
}

func IsAgentSiteMode() bool {
	return common.GetEnvOrDefaultBool("AGENT_SITE_MODE", false)
}

func ValidateSubdomainSlug(raw string) (string, error) {
	slug := strings.ToLower(strings.TrimSpace(raw))
	if len(slug) < 3 || len(slug) > 20 {
		return "", errors.New("子域名前缀长度需在 3 到 20 个字符之间")
	}
	if !subdomainSlugRegex.MatchString(slug) || strings.Contains(slug, "--") {
		return "", errors.New("子域名前缀仅允许小写字母、数字和单个连字符，且不能以连字符开头或结尾")
	}
	if reservedSubdomainSlugs[slug] {
		return "", errors.New("该子域名前缀为系统保留词，请更换其他名称")
	}
	return slug, nil
}

func ValidateCustomDomainHostname(raw string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > 190 || !domainHostnameRegex.MatchString(trimmed) {
		return "", errors.New("请输入有效的自定义域名（例如 ai.yourdomain.com，不含 https://）")
	}
	if strings.HasSuffix(trimmed, ".openbridger.com") || trimmed == "openbridger.com" {
		return "", errors.New("自定义域名不能使用平台官方主域名")
	}
	return trimmed, nil
}

func ValidateSafeImageLogoURL(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if len(trimmed) > maxLogoURLLen {
		return errors.New("Logo 链接长度不能超过 512 个字符")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return errors.New("Logo 仅支持 https:// 开头的安全图片链接")
	}
	if parsed.User != nil {
		return errors.New("Logo 链接格式无效")
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return errors.New("Logo 链接不允许使用内网或本地地址")
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
			return errors.New("Logo 链接不允许使用内网 IP 地址")
		}
	}
	lowerPath := strings.ToLower(parsed.Path)
	allowed := strings.HasSuffix(lowerPath, ".png") ||
		strings.HasSuffix(lowerPath, ".jpg") ||
		strings.HasSuffix(lowerPath, ".jpeg") ||
		strings.HasSuffix(lowerPath, ".webp")
	if !allowed {
		return errors.New("为保障站点安全，Logo 仅支持 .png / .jpg / .jpeg / .webp 图片链接（不支持 SVG）")
	}
	return nil
}

func ValidateAgentProgramOption(key string, value string) error {
	trimmed := strings.TrimSpace(value)
	switch key {
	case "agent.subdomain_base":
		lower := strings.ToLower(strings.TrimPrefix(trimmed, "*."))
		if lower == "" || len(lower) > maxSubdomainBaseLen || !domainHostnameRegex.MatchString(lower) {
			return errors.New("请输入有效的子域名根后缀（例如 obapi.cc 或 partner.openbridger.com）")
		}
	case "agent.rebate_ratio":
		ratio, err := strconv.ParseFloat(trimmed, 64)
		if err != nil || ratio < 0 || ratio > MaxAffRebateRatio {
			return errors.New("充值返佣比例需在 0 到 0.50 之间")
		}
	case "agent.pilot_98_discount_ratio", "agent.pro_198_discount_ratio", "agent.private_discount_ratio", "agent.gold_tier_discount_ratio":
		ratio, err := strconv.ParseFloat(trimmed, 64)
		if err != nil || ratio <= 0 || ratio > 1 {
			return errors.New("代理批发折扣倍率需在 (0, 1] 之间")
		}
	case "agent.pilot_98_price_cny", "agent.pro_198_price_cny", "agent.private_deploy_price_cny", "agent.private_early_bird_cny", "agent.private_flagship_cny", "agent.private_maint_yearly_cny", "agent.min_withdrawal_cny":
		v, err := strconv.Atoi(trimmed)
		if err != nil || v <= 0 || v > 100000 {
			return errors.New("金额配置需为 1 到 100000 之间的正整数")
		}
	case "agent.pilot_98_months", "agent.pro_198_months":
		v, err := strconv.Atoi(trimmed)
		if err != nil || v <= 0 || v > 60 {
			return errors.New("服务月数需在 1 到 60 之间")
		}
	case "agent.payment_instruction":
		if len(trimmed) > maxPaymentInstructionLen {
			return errors.New("收款说明不能超过 512 个字符")
		}
	}
	return nil
}

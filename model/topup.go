package model

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// PaymentReceipt is the gross amount reported by the payment provider.
type PaymentReceipt struct {
	Amount        string `json:"amount"`
	Currency      string `json:"currency"`
	GatewayFeeBPS int    `json:"gateway_fee_bps,omitempty"`
}

// AtPayment captures the fee policy once, when an external payment succeeds.
func (r PaymentReceipt) AtPayment() *PaymentReceipt {
	r.GatewayFeeBPS = system_setting.GatewayFeeBPS
	return &r
}

// AfterGatewayFee uses the receipt's rate in its original currency. Legacy
// receipts have no fee evidence. Provider refunds are reconciled separately.
func (r PaymentReceipt) AfterGatewayFee() (decimal.Decimal, bool) {
	if r.GatewayFeeBPS <= 0 || r.GatewayFeeBPS > 10_000 || NewPaymentReceipt(r.Amount, r.Currency) == nil {
		return decimal.Zero, false
	}
	gross, _ := decimal.NewFromString(r.Amount)
	return gross.Mul(decimal.NewFromInt(int64(10_000 - r.GatewayFeeBPS))).Shift(-4), true
}

var receiptDecimal = regexp.MustCompile(`^[0-9]{1,15}(\.[0-9]{1,8})?$`)

func NewPaymentReceipt(amount, currency string) *PaymentReceipt {
	amount = strings.TrimSpace(amount)
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if len(currency) != 3 || !receiptDecimal.MatchString(amount) {
		return nil
	}
	for _, c := range currency {
		if c < 'A' || c > 'Z' {
			return nil
		}
	}
	value, err := decimal.NewFromString(amount)
	if err != nil || !value.IsPositive() {
		return nil
	}
	return &PaymentReceipt{Amount: value.String(), Currency: currency}
}

// These gateways report USD and CNY in hundredths. An unverified currency
// exponent cannot be inferred from a quota amount.
func PaymentReceiptFromMinorUnits(raw, currency string) *PaymentReceipt {
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if currency != "USD" && currency != "CNY" {
		return nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value <= 0 {
		return nil
	}
	return NewPaymentReceipt(decimal.NewFromInt(value).Shift(-2).String(), currency)
}

type TopUp struct {
	PaidReceipt     *PaymentReceipt `json:"paid_receipt,omitempty" gorm:"serializer:json;type:text"`
	Id              int             `json:"id"`
	UserId          int             `json:"user_id" gorm:"index"`
	Amount          int64           `json:"amount"`
	Money           float64         `json:"money"`
	TradeNo         string          `json:"trade_no" gorm:"unique;type:varchar(255);index"`
	PaymentMethod   string          `json:"payment_method" gorm:"type:varchar(50)"`
	PaymentProvider string          `json:"payment_provider" gorm:"type:varchar(50);default:''"`
	// CreditQuota 是下单时按用户选定的面额定下来的钱包额度，避免在回调里由
	// 取整后的 Amount 反推导致少充（CNY 展示模式下 ¥10 曾被截成 1 美元=¥7.2）。
	// 0 表示历史订单，回落到 Amount/Money 换算。
	CreditQuota int64 `json:"credit_quota" gorm:"default:0"`
	SiteId      int64 `json:"site_id,omitempty" gorm:"type:bigint;default:0;column:site_id;index"`
	// Nil for main-site and pre-snapshot orders.
	SiteWholesaleRatio *float64 `json:"-" gorm:"type:decimal(10,4)"`
	CreateTime         int64    `json:"create_time"`
	CompleteTime       int64    `json:"complete_time"`
	Status             string   `json:"status"`
}

const (
	PaymentMethodStripe       = "stripe"
	PaymentMethodCreem        = "creem"
	PaymentMethodWaffo        = "waffo"
	PaymentMethodWaffoPancake = "waffo_pancake"
	PaymentMethodBalance      = "balance"
)

const (
	PaymentProviderEpay         = "epay"
	PaymentProviderStripe       = "stripe"
	PaymentProviderCreem        = "creem"
	PaymentProviderWaffo        = "waffo"
	PaymentProviderWaffoPancake = "waffo_pancake"
	PaymentProviderBalance      = "balance"
)

var (
	ErrPaymentMethodMismatch    = errors.New("payment method mismatch")
	ErrTopUpNotFound            = errors.New("topup not found")
	ErrTopUpStatusInvalid       = errors.New("topup status invalid")
	ErrInvalidTopUpQuota        = errors.New("invalid top-up quota")
	ErrTopUpQuotaLimitExceeded  = errors.New("top-up quota limit exceeded")
	ErrWalletQuotaLimitExceeded = errors.New("wallet quota limit exceeded")
)

func (topUp *TopUp) Insert() error {
	var err error
	err = DB.Create(topUp).Error
	return err
}

// EffectiveCreditQuota 返回该订单完成时应入账的钱包额度。
// 优先使用下单时记录的 CreditQuota（面额精确，不受 Amount 取整影响）；
// 历史订单回落到原有换算规则：
//   - stripe: Money 已是美元金额
//   - creem: Amount 本身就是额度
//   - 其余(epay/waffo/pancake): Amount 是美元金额
func (topUp *TopUp) EffectiveCreditQuota() (int, error) {
	if topUp.CreditQuota > 0 {
		quota, err := common.WalletQuotaFromDecimalStrict(decimal.NewFromInt(topUp.CreditQuota))
		if err != nil || quota <= 0 {
			return 0, ErrInvalidTopUpQuota
		}
		return quota, nil
	}

	var quota decimal.Decimal
	switch topUp.PaymentProvider {
	case PaymentProviderStripe:
		quota = decimal.NewFromFloat(topUp.Money)
	case PaymentProviderCreem:
		return common.WalletQuotaFromDecimalStrict(decimal.NewFromInt(topUp.Amount))
	default:
		quota = decimal.NewFromInt(topUp.Amount)
	}
	return common.WalletQuotaFromDecimalStrict(
		quota.Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
	)
}

func topUpQuotaMaxCurrent(creditedQuota int) (int, error) {
	if creditedQuota <= 0 || creditedQuota > common.MaxWalletQuota {
		return 0, ErrInvalidTopUpQuota
	}
	return common.MaxWalletQuota - creditedQuota, nil
}

// ValidateTopUpQuotaCapacity performs the user-facing pre-payment check. The
// settlement path repeats the same invariant with an atomic conditional
// update, because the wallet balance can change after checkout creation.
func ValidateTopUpQuotaCapacity(userId int, creditedQuota int) error {
	maxCurrentQuota, err := topUpQuotaMaxCurrent(creditedQuota)
	if err != nil {
		return err
	}

	var user User
	if err := DB.Select("quota").Where("id = ?", userId).First(&user).Error; err != nil {
		return err
	}
	if user.Quota > maxCurrentQuota {
		return ErrTopUpQuotaLimitExceeded
	}
	return nil
}

// creditTopUpQuota atomically enforces the wallet ceiling while adding quota.
// Keeping the predicate and increment in one UPDATE prevents two
// concurrent callbacks from both passing a separate read/check.
func creditTopUpQuota(tx *gorm.DB, userId int, creditedQuota int, updates map[string]interface{}) error {
	maxCurrentQuota, err := topUpQuotaMaxCurrent(creditedQuota)
	if err != nil {
		return err
	}

	updateFields := make(map[string]interface{}, len(updates)+1)
	for key, value := range updates {
		updateFields[key] = value
	}
	updateFields["quota"] = gorm.Expr("quota + ?", creditedQuota)

	result := tx.Model(&User{}).
		Where("id = ? AND quota <= ?", userId, maxCurrentQuota).
		Updates(updateFields)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}

	var count int64
	if err := tx.Model(&User{}).Where("id = ?", userId).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return gorm.ErrRecordNotFound
	}
	return ErrTopUpQuotaLimitExceeded
}

func (topUp *TopUp) Update() error {
	var err error
	err = DB.Save(topUp).Error
	return err
}

func GetTopUpById(id int) *TopUp {
	var topUp *TopUp
	var err error
	err = DB.Where("id = ?", id).First(&topUp).Error
	if err != nil {
		return nil
	}
	return topUp
}

func GetTopUpByTradeNo(tradeNo string) *TopUp {
	var topUp *TopUp
	var err error
	err = DB.Where("trade_no = ?", tradeNo).First(&topUp).Error
	if err != nil {
		return nil
	}
	return topUp
}

func UpdatePendingTopUpStatus(tradeNo string, expectedPaymentProvider string, targetStatus string) error {
	if tradeNo == "" {
		return errors.New("未提供支付单号")
	}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	return DB.Transaction(func(tx *gorm.DB) error {
		topUp := &TopUp{}
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		if expectedPaymentProvider != "" && topUp.PaymentProvider != expectedPaymentProvider {
			return ErrPaymentMethodMismatch
		}
		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}

		topUp.Status = targetStatus
		return tx.Save(topUp).Error
	})
}

// RechargeEpay 原子完成易支付订单：订单行锁、状态校验、成功更新与用户额度增加
// 在同一个事务内完成，因此同一订单的并发/重复回调（包括多实例部署下）最多充值一次。
// alreadyDone=true 表示订单此前已完成，本次为幂等重复回调。
// 进程内的 LockOrder 只是优化，正确性由本函数的数据库行锁保证。
func RechargeEpay(tradeNo string, actualPaymentMethod string, callerIp string, receipt ...*PaymentReceipt) (alreadyDone bool, err error) {
	if tradeNo == "" {
		return false, errors.New("未提供支付单号")
	}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	var quotaToAdd int
	var rebateInviterID, rebateQuota int
	var siteOwnerID, siteBonus int
	topUp := &TopUp{}
	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		if topUp.PaymentProvider != PaymentProviderEpay {
			return ErrPaymentMethodMismatch
		}
		if topUp.Status == common.TopUpStatusSuccess {
			alreadyDone = true
			return nil
		}
		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}
		if actualPaymentMethod != "" && topUp.PaymentMethod != actualPaymentMethod {
			topUp.PaymentMethod = actualPaymentMethod
		}
		var quotaErr error
		quotaToAdd, quotaErr = topUp.EffectiveCreditQuota()
		if quotaErr != nil || quotaToAdd <= 0 {
			return ErrInvalidTopUpQuota
		}
		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if len(receipt) == 1 && receipt[0] != nil {
			topUp.PaidReceipt = receipt[0].AtPayment()
		}
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}
		if err := creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil); err != nil {
			return err
		}
		rebateInviterID, rebateQuota = creditInviterTopUpRebateWithTx(tx, topUp, quotaToAdd)
		var splitErr error
		siteOwnerID, _, siteBonus, splitErr = settleAgentSiteOnlineOrderWithTx(tx, topUp, quotaToAdd)
		return splitErr
	})
	if err != nil {
		if !errors.Is(err, ErrTopUpNotFound) && !errors.Is(err, ErrPaymentMethodMismatch) && !errors.Is(err, ErrTopUpStatusInvalid) {
			common.SysError("epay topup failed: " + err.Error())
		}
		return false, err
	}
	if alreadyDone {
		return true, nil
	}
	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, "epay topup")
	if siteOwnerID > 0 && siteBonus > 0 {
		syncCreditUserQuotaCache(siteOwnerID, siteBonus, "agent site milestone")
	}
	if rebateInviterID > 0 && rebateQuota > 0 {
		RecordLog(rebateInviterID, LogTypeSystem, fmt.Sprintf("好友实付充值返佣到账 %s", logger.LogQuota(rebateQuota)))
	}

	common.SysLog(fmt.Sprintf("易支付充值成功 trade_no=%s user_id=%d quota_to_add=%d money=%.2f", topUp.TradeNo, topUp.UserId, quotaToAdd, topUp.Money))
	RecordTopupLog(topUp.UserId, fmt.Sprintf("使用在线充值成功，充值金额: %v，支付金额：%f", logger.LogQuota(quotaToAdd), topUp.Money), callerIp, topUp.PaymentMethod, PaymentProviderEpay)
	return false, nil
}

func Recharge(referenceId string, customerId string, callerIp string, receipt ...*PaymentReceipt) (err error) {
	if referenceId == "" {
		return errors.New("未提供支付单号")
	}

	var quota int
	var rebateInviterID, rebateQuota int
	var siteOwnerID, siteBonus int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := lockForUpdate(tx).Where(refCol+" = ?", referenceId).First(topUp).Error
		if err != nil {
			return errors.New("充值订单不存在")
		}

		if topUp.PaymentProvider != PaymentProviderStripe {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("充值订单状态错误")
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if len(receipt) == 1 && receipt[0] != nil {
			topUp.PaidReceipt = receipt[0].AtPayment()
		}
		err = tx.Save(topUp).Error
		if err != nil {
			return err
		}

		quota, err = topUp.EffectiveCreditQuota()
		if err != nil || quota <= 0 {
			return ErrInvalidTopUpQuota
		}
		if err := creditTopUpQuota(tx, topUp.UserId, quota, map[string]interface{}{
			"stripe_customer": customerId,
		}); err != nil {
			return err
		}
		rebateInviterID, rebateQuota = creditInviterTopUpRebateWithTx(tx, topUp, quota)
		var splitErr error
		siteOwnerID, _, siteBonus, splitErr = settleAgentSiteOnlineOrderWithTx(tx, topUp, quota)
		return splitErr
	})

	if err != nil {
		common.SysError("topup failed: " + err.Error())
		return errors.New("充值失败，请稍后重试")
	}
	syncCreditUserQuotaCache(topUp.UserId, quota, "stripe topup")
	if siteOwnerID > 0 && siteBonus > 0 {
		syncCreditUserQuotaCache(siteOwnerID, siteBonus, "agent site milestone")
	}
	if rebateInviterID > 0 && rebateQuota > 0 {
		RecordLog(rebateInviterID, LogTypeSystem, fmt.Sprintf("好友实付充值返佣到账 %s", logger.LogQuota(rebateQuota)))
	}

	RecordTopupLog(topUp.UserId, fmt.Sprintf("使用在线充值成功，充值金额: %v，支付金额：%d", logger.FormatQuota(quota), topUp.Amount), callerIp, topUp.PaymentMethod, PaymentMethodStripe)

	return nil
}

// topUpQueryWindowSeconds 限制充值记录查询的时间窗口（秒）。
const topUpQueryWindowSeconds int64 = 30 * 24 * 60 * 60

// topUpQueryCutoff 返回允许查询的最早 create_time（秒级 Unix 时间戳）。
func topUpQueryCutoff() int64 {
	return common.GetTimestamp() - topUpQueryWindowSeconds
}

func GetUserTopUps(userId int, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	// Start transaction
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	cutoff := topUpQueryCutoff()

	// Get total count within transaction
	err = tx.Model(&TopUp{}).Where("user_id = ? AND create_time >= ?", userId, cutoff).Count(&total).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Get paginated topups within same transaction
	err = tx.Where("user_id = ? AND create_time >= ?", userId, cutoff).Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Commit transaction
	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return topups, total, nil
}

// GetAllTopUps 获取全平台的充值记录（管理员使用，不限制时间窗口）
func GetAllTopUps(pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	if err = tx.Model(&TopUp{}).Count(&total).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = tx.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return topups, total, nil
}

// searchTopUpCountHardLimit 搜索充值记录时 COUNT 的安全上限，
// 防止对超大表执行无界 COUNT 触发 DoS。
const searchTopUpCountHardLimit = 10000

// SearchUserTopUps 按订单号搜索某用户的充值记录
func SearchUserTopUps(userId int, keyword string, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	query := tx.Model(&TopUp{}).Where("user_id = ? AND create_time >= ?", userId, topUpQueryCutoff())
	if keyword != "" {
		pattern, perr := sanitizeLikePattern(keyword)
		if perr != nil {
			tx.Rollback()
			return nil, 0, perr
		}
		query = query.Where("trade_no LIKE ? ESCAPE '!'", pattern)
	}

	if err = query.Limit(searchTopUpCountHardLimit).Count(&total).Error; err != nil {
		tx.Rollback()
		common.SysError("failed to count search topups: " + err.Error())
		return nil, 0, errors.New("搜索充值记录失败")
	}

	if err = query.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		common.SysError("failed to search topups: " + err.Error())
		return nil, 0, errors.New("搜索充值记录失败")
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}
	return topups, total, nil
}

// SearchAllTopUps 按订单号搜索全平台充值记录（管理员使用，不限制时间窗口）
func SearchAllTopUps(keyword string, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	query := tx.Model(&TopUp{})
	if keyword != "" {
		pattern, perr := sanitizeLikePattern(keyword)
		if perr != nil {
			tx.Rollback()
			return nil, 0, perr
		}
		query = query.Where("trade_no LIKE ? ESCAPE '!'", pattern)
	}

	if err = query.Limit(searchTopUpCountHardLimit).Count(&total).Error; err != nil {
		tx.Rollback()
		common.SysError("failed to count search topups: " + err.Error())
		return nil, 0, errors.New("搜索充值记录失败")
	}

	if err = query.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		common.SysError("failed to search topups: " + err.Error())
		return nil, 0, errors.New("搜索充值记录失败")
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}
	return topups, total, nil
}

// ManualCompleteTopUp 管理员手动完成订单并给用户充值
func ManualCompleteTopUp(tradeNo string, callerIp string) error {
	if tradeNo == "" {
		return errors.New("未提供订单号")
	}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	var userId int
	var quotaToAdd int
	var rebateInviterID, rebateQuota int
	var siteOwnerID, siteBonus int
	var payMoney float64
	var paymentMethod string

	err := DB.Transaction(func(tx *gorm.DB) error {
		topUp := &TopUp{}
		// 行级锁，避免并发补单
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return errors.New("充值订单不存在")
		}

		// 幂等处理：已成功直接返回
		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("订单状态不是待支付，无法补单")
		}

		// 计算应充值额度：优先用下单时定下的 CreditQuota，历史订单按
		// 各渠道原有规则回落（见 EffectiveCreditQuota）。
		var quotaErr error
		quotaToAdd, quotaErr = topUp.EffectiveCreditQuota()
		if quotaErr != nil || quotaToAdd <= 0 {
			return ErrInvalidTopUpQuota
		}

		// 标记完成
		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		// 增加用户额度（立即写库，保持一致性）
		if err := creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil); err != nil {
			return err
		}
		rebateInviterID, rebateQuota = creditInviterTopUpRebateWithTx(tx, topUp, quotaToAdd)
		var splitErr error
		siteOwnerID, _, siteBonus, splitErr = settleAgentSiteOnlineOrderWithTx(tx, topUp, quotaToAdd)
		if splitErr != nil {
			return splitErr
		}

		userId = topUp.UserId
		payMoney = topUp.Money
		paymentMethod = topUp.PaymentMethod
		return nil
	})

	if err != nil {
		return err
	}

	// 事务外记录日志，避免阻塞
	syncCreditUserQuotaCache(userId, quotaToAdd, "manual topup")
	if siteOwnerID > 0 && siteBonus > 0 {
		syncCreditUserQuotaCache(siteOwnerID, siteBonus, "agent site milestone")
	}
	if rebateInviterID > 0 && rebateQuota > 0 {
		RecordLog(rebateInviterID, LogTypeSystem, fmt.Sprintf("好友实付充值返佣到账 %s", logger.LogQuota(rebateQuota)))
	}
	RecordTopupLog(userId, fmt.Sprintf("管理员补单成功，充值金额: %v，支付金额：%f", logger.FormatQuota(quotaToAdd), payMoney), callerIp, paymentMethod, "admin")
	return nil
}
func RechargeCreem(referenceId string, customerEmail string, customerName string, callerIp string, receipt ...*PaymentReceipt) (err error) {
	if referenceId == "" {
		return errors.New("未提供支付单号")
	}

	var quota int
	var rebateInviterID, rebateQuota int
	var siteOwnerID, siteBonus int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := lockForUpdate(tx).Where(refCol+" = ?", referenceId).First(topUp).Error
		if err != nil {
			return errors.New("充值订单不存在")
		}

		if topUp.PaymentProvider != PaymentProviderCreem {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("充值订单状态错误")
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if len(receipt) == 1 && receipt[0] != nil {
			topUp.PaidReceipt = receipt[0].AtPayment()
		}
		err = tx.Save(topUp).Error
		if err != nil {
			return err
		}

		// Creem 订单的 Amount 本身就是额度（见 EffectiveCreditQuota）
		quota, err = topUp.EffectiveCreditQuota()
		if err != nil || quota <= 0 {
			return ErrInvalidTopUpQuota
		}

		// 构建更新字段，优先使用邮箱，如果邮箱为空则使用用户名
		updateFields := map[string]interface{}{}

		// 如果有客户邮箱，尝试更新用户邮箱（仅当用户邮箱为空时）
		if customerEmail != "" {
			// 先检查用户当前邮箱是否为空
			var user User
			err = tx.Where("id = ?", topUp.UserId).First(&user).Error
			if err != nil {
				return err
			}

			// 如果用户邮箱为空，则更新为支付时使用的邮箱
			if user.Email == "" {
				updateFields["email"] = customerEmail
			}
		}

		if err := creditTopUpQuota(tx, topUp.UserId, quota, updateFields); err != nil {
			return err
		}
		rebateInviterID, rebateQuota = creditInviterTopUpRebateWithTx(tx, topUp, quota)
		var splitErr error
		siteOwnerID, _, siteBonus, splitErr = settleAgentSiteOnlineOrderWithTx(tx, topUp, quota)
		return splitErr
	})

	if err != nil {
		common.SysError("creem topup failed: " + err.Error())
		return errors.New("充值失败，请稍后重试")
	}
	syncCreditUserQuotaCache(topUp.UserId, quota, "creem topup")
	if siteOwnerID > 0 && siteBonus > 0 {
		syncCreditUserQuotaCache(siteOwnerID, siteBonus, "agent site milestone")
	}
	if rebateInviterID > 0 && rebateQuota > 0 {
		RecordLog(rebateInviterID, LogTypeSystem, fmt.Sprintf("好友实付充值返佣到账 %s", logger.LogQuota(rebateQuota)))
	}

	RecordTopupLog(topUp.UserId, fmt.Sprintf("使用Creem充值成功，充值额度: %v，支付金额：%.2f", quota, topUp.Money), callerIp, topUp.PaymentMethod, PaymentMethodCreem)

	return nil
}

func RechargeWaffo(tradeNo string, callerIp string, receipt ...*PaymentReceipt) (err error) {
	if tradeNo == "" {
		return errors.New("未提供支付单号")
	}

	var quotaToAdd int
	var rebateInviterID, rebateQuota int
	var siteOwnerID, siteBonus int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error
		if err != nil {
			return errors.New("充值订单不存在")
		}

		if topUp.PaymentProvider != PaymentProviderWaffo {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			return nil // 幂等：已成功直接返回
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("充值订单状态错误")
		}

		quotaToAdd, err = topUp.EffectiveCreditQuota()
		if err != nil || quotaToAdd <= 0 {
			return ErrInvalidTopUpQuota
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if len(receipt) == 1 && receipt[0] != nil {
			topUp.PaidReceipt = receipt[0].AtPayment()
		}
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		if err := creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil); err != nil {
			return err
		}
		rebateInviterID, rebateQuota = creditInviterTopUpRebateWithTx(tx, topUp, quotaToAdd)
		var splitErr error
		siteOwnerID, _, siteBonus, splitErr = settleAgentSiteOnlineOrderWithTx(tx, topUp, quotaToAdd)
		return splitErr
	})

	if err != nil {
		common.SysError("waffo topup failed: " + err.Error())
		return errors.New("充值失败，请稍后重试")
	}
	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, "waffo topup")
	if siteOwnerID > 0 && siteBonus > 0 {
		syncCreditUserQuotaCache(siteOwnerID, siteBonus, "agent site milestone")
	}
	if rebateInviterID > 0 && rebateQuota > 0 {
		RecordLog(rebateInviterID, LogTypeSystem, fmt.Sprintf("好友实付充值返佣到账 %s", logger.LogQuota(rebateQuota)))
	}

	if quotaToAdd > 0 {
		RecordTopupLog(topUp.UserId, fmt.Sprintf("Waffo充值成功，充值额度: %v，支付金额: %.2f", logger.FormatQuota(quotaToAdd), topUp.Money), callerIp, topUp.PaymentMethod, PaymentMethodWaffo)
	}

	return nil
}

func RechargeWaffoPancake(tradeNo string, receipt ...*PaymentReceipt) (err error) {
	if tradeNo == "" {
		return errors.New("未提供支付单号")
	}

	var quotaToAdd int
	var rebateInviterID, rebateQuota int
	var siteOwnerID, siteBonus int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error
		if err != nil {
			return errors.New("充值订单不存在")
		}

		if topUp.PaymentProvider != PaymentProviderWaffoPancake {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("充值订单状态错误")
		}

		quotaToAdd, err = topUp.EffectiveCreditQuota()
		if err != nil || quotaToAdd <= 0 {
			return ErrInvalidTopUpQuota
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if len(receipt) == 1 && receipt[0] != nil {
			topUp.PaidReceipt = receipt[0].AtPayment()
		}
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		if err := creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil); err != nil {
			return err
		}
		rebateInviterID, rebateQuota = creditInviterTopUpRebateWithTx(tx, topUp, quotaToAdd)
		var splitErr error
		siteOwnerID, _, siteBonus, splitErr = settleAgentSiteOnlineOrderWithTx(tx, topUp, quotaToAdd)
		return splitErr
	})

	if err != nil {
		common.SysError("waffo pancake topup failed: " + err.Error())
		return errors.New("充值失败，请稍后重试")
	}
	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, "waffo pancake topup")
	if siteOwnerID > 0 && siteBonus > 0 {
		syncCreditUserQuotaCache(siteOwnerID, siteBonus, "agent site milestone")
	}
	if rebateInviterID > 0 && rebateQuota > 0 {
		RecordLog(rebateInviterID, LogTypeSystem, fmt.Sprintf("好友实付充值返佣到账 %s", logger.LogQuota(rebateQuota)))
	}

	if quotaToAdd > 0 {
		RecordLog(topUp.UserId, LogTypeTopup, fmt.Sprintf("Waffo Pancake充值成功，充值额度: %v，支付金额: %.2f", logger.FormatQuota(quotaToAdd), topUp.Money))
	}

	return nil
}

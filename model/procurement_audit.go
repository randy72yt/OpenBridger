package model

import (
	"context"
	"encoding/json"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// CatalogChangeApproval authorizes a specific reviewed addition or removal.
// Applying the change consumes the record atomically with the channel update.
type CatalogChangeApproval struct {
	ID     string `gorm:"primaryKey;type:char(64)"`
	Review string `gorm:"type:text;not null"`
}

// SupplierCatalog is a read-only observation of the published catalog for one
// credential. Seeing a group here does not establish settlement eligibility.
type SupplierCatalog struct {
	ID         int64  `gorm:"primaryKey" json:"id"`
	ChannelID  int    `gorm:"index:idx_supplier_catalog,priority:1" json:"channel_id"`
	KeyRef     string `gorm:"type:char(64);index:idx_supplier_catalog,priority:2" json:"key_ref"`
	ObservedAt int64  `gorm:"index:idx_supplier_catalog,priority:3" json:"observed_at"`
	ExpiresAt  int64  `json:"expires_at"`
	Payload    string `json:"-"`
}

// SupplierScope records the explicitly verified complete set of groups for a
// key and model, with the catalog terms used to verify them.
type SupplierScope struct {
	ID            int64  `gorm:"primaryKey" json:"id"`
	ChannelID     int    `gorm:"index:idx_supplier_scope,priority:1" json:"channel_id"`
	KeyRef        string `gorm:"type:char(64);index:idx_supplier_scope,priority:2" json:"key_ref"`
	UpstreamModel string `gorm:"type:varchar(191);index:idx_supplier_scope,priority:3" json:"upstream_model"`
	CatalogDigest string `gorm:"type:char(64)" json:"catalog_digest"`
	ExpiresAt     int64  `json:"expires_at"`
	Evidence      string `gorm:"type:text" json:"evidence"`
	GroupsJSON    string `gorm:"type:text" json:"-"`
	OperatorID    int    `json:"operator_id"`
}
type SupplierCharge struct {
	// Digest includes the supplier's line ID, credential scope and contents.
	// A reissued charge is a separate observation; never sum revisions.
	ID              string `gorm:"primaryKey;type:char(64)" json:"id"`
	ChannelID       int    `gorm:"index:idx_supplier_charge,priority:1" json:"channel_id"`
	KeyRef          string `gorm:"type:char(64);index:idx_supplier_charge,priority:2" json:"key_ref"`
	LineID          int64  `gorm:"index:idx_supplier_charge,priority:3" json:"line_id"`
	RequestID       string `gorm:"type:varchar(128);index" json:"upstream_request_id"`
	OccurredAt      int64  `gorm:"index" json:"occurred_at"`
	UpstreamModel   string `gorm:"type:varchar(191)" json:"upstream_model"`
	SettlementGroup string `gorm:"type:varchar(64)" json:"settlement_group"`
	SupplierQuota   string `gorm:"type:varchar(100)" json:"supplier_quota"`
	// Amount stays in supplier quota units, including explicit zero.
	PromptTokens     *float64 `json:"prompt_tokens"`
	CompletionTokens *float64 `json:"completion_tokens"`
	CacheReadTokens  *float64 `json:"cache_read_tokens"`
}

// Keep settlement observations separate from the identity of a charged line.
// Re-reading an old invoice with richer data must not create a second charge.
type SupplierSettlementTerms struct {
	BaseGroupRatio    json.Number `json:"base_group_ratio,omitempty"`
	GroupRatio        json.Number `json:"group_ratio,omitempty"`
	ConsumptionFactor json.Number `json:"quota_consumption_factor,omitempty"`
	QuotaPerUnit      json.Number `json:"quota_per_unit_snapshot,omitempty"`
	TimeFactor        json.Number `json:"time_factor,omitempty"`
	TierFactor        json.Number `json:"pricing_tier_factor,omitempty"`
	MatchedTier       string      `json:"matched_tier,omitempty"`
	BillingSource     string      `json:"billing_source,omitempty"`
	BillingMode       string      `json:"billing_mode,omitempty"`
	ExpressionBase64  string      `json:"expr_b64,omitempty"`
	EvaluatedAt       json.Number `json:"price_evaluated_at,omitempty"`
}

type SupplierChargeSettlement struct {
	ChargeID string                  `gorm:"type:char(64);primaryKey" json:"-"`
	Digest   string                  `gorm:"type:char(64);primaryKey" json:"-"`
	Terms    SupplierSettlementTerms `gorm:"serializer:json;type:text" json:"terms"`
}

func StoreSupplierCharges(rows []SupplierCharge, evidence []SupplierChargeSettlement) error {
	if len(rows) == 0 {
		return nil
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(rows, 50).Error; err != nil {
			return err
		}
		if len(evidence) == 0 {
			return nil
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(evidence, 50).Error
	})
}

func LatestSupplierCatalog(db *gorm.DB, channel int, key string) (*SupplierCatalog, error) {
	var row SupplierCatalog
	err := db.Where("channel_id = ? AND key_ref = ?", channel, key).Order("observed_at DESC, id DESC").First(&row).Error
	return &row, err
}

func SupplierChargeLogs(channel int, requestID string) ([]Log, error) {
	var rows []Log
	if requestID == "" {
		return rows, nil
	}
	err := LOG_DB.Select("id", "type", "user_id", "request_id", "quota", "token_id", "token_name", "content", "model_name", "created_at", "other", "prompt_tokens", "completion_tokens").
		Where("channel_id = ? AND upstream_request_id = ? AND type IN ?", channel, requestID, []int{LogTypeConsume, LogTypeError}).Limit(2).Find(&rows).Error
	return rows, err
}

func PutSupplierCatalog(channel int, key string, expires int64, payload any) error {
	data, err := common.Marshal(payload)
	if err != nil {
		return err
	}
	return DB.Create(&SupplierCatalog{ChannelID: channel, KeyRef: key, ObservedAt: common.GetTimestamp(), ExpiresAt: expires, Payload: string(data)}).Error
}

type SupplierLedgerCursor struct {
	ChannelID int    `gorm:"primaryKey;autoIncrement:false" json:"channel_id"`
	KeyRef    string `gorm:"primaryKey;type:char(64)" json:"key_ref"`
	Through   int64  `json:"through"`
}

func AdvanceSupplierLedgerCursor(ctx context.Context, channel int, key string, until int64) error {
	return DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "channel_id"}, {Name: "key_ref"}},
		DoUpdates: clause.Assignments(map[string]any{"through": gorm.Expr("CASE WHEN supplier_ledger_cursors.through < ? THEN ? ELSE supplier_ledger_cursors.through END", until, until)}),
	}).Create(&SupplierLedgerCursor{ChannelID: channel, KeyRef: key, Through: until}).Error
}

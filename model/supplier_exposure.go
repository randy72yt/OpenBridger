package model

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// The balance spans keys, policy versions and replicas of the same model/channel.
type SupplierExposure struct {
	ChannelID   int    `gorm:"primaryKey;autoIncrement:false" json:"channel_id"`
	ModelName   string `gorm:"primaryKey;type:varchar(191)" json:"model"`
	Frozen      bool   `gorm:"not null;default:false" json:"frozen"`
	HeldNanoUSD int64  `gorm:"not null" json:"held_nano_usd"`
}

type SupplierReservation struct {
	ID            string `gorm:"primaryKey;type:char(64)"`
	ChannelID     int    `gorm:"index:idx_pending_supplier,priority:1"`
	ModelName     string `gorm:"type:varchar(191)"`
	UpstreamModel string `gorm:"type:varchar(191)"`
	KeyRef        string `gorm:"type:char(64);index:idx_pending_supplier,priority:2"`
	RequestID     string `gorm:"type:varchar(128)"`
	HeldNanoUSD   int64
	USDPerQuota   string `gorm:"type:varchar(80)"`
	State         string `gorm:"type:varchar(24);index:idx_pending_supplier,priority:3"`
	ReviewNote    string `gorm:"type:text"`
	ReviewerID    int
	CreatedAt     int64
}

var ErrSupplierBudget = errors.New("unreconciled procurement budget exhausted")

// The counter update and unique attempt insert commit together. A replayed
// admission cannot create another dispatch with the same reservation.
func ReserveSupplierSpend(r SupplierReservation, limit int64) error {
	if r.HeldNanoUSD < 1 || limit < r.HeldNanoUSD {
		return ErrSupplierBudget
	}
	r.State = "pending"
	r.CreatedAt = common.GetTimestamp()
	scope := SupplierExposure{ChannelID: r.ChannelID, ModelName: r.ModelName}
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&scope).Error; err != nil {
			return err
		}
		up := tx.Model(&SupplierExposure{}).Where("channel_id = ? AND model_name = ? AND frozen = ? AND held_nano_usd <= ?", r.ChannelID, r.ModelName, false, limit-r.HeldNanoUSD).UpdateColumn("held_nano_usd", gorm.Expr("held_nano_usd + ?", r.HeldNanoUSD))
		if up.Error != nil {
			return up.Error
		}
		if up.RowsAffected != 1 {
			return ErrSupplierBudget
		}
		return tx.Create(&r).Error
	})
}

// Keep an audit trail. Unknown outcomes remain reserved across restarts.
func ReleaseSupplierSpend(id, state string) error {
	return finishSupplierReservation(id, state, 0, "", false)
}

// Manual recovery is limited to an identified hold, with a persistent reviewer and receipt reference.
func ReviewSupplierSpend(id string, reviewer int, note string, resume bool) error {
	if reviewer <= 0 || len(id) != 64 || len(strings.TrimSpace(note)) < 1 || len(note) > 1024 {
		return errors.New("reservation and review evidence required")
	}
	return finishSupplierReservation(id, "reviewed", reviewer, note, resume)
}

func finishSupplierReservation(id, state string, reviewer int, note string, resume bool) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var r SupplierReservation
		if err := lockForUpdate(tx).Where("id = ?", id).First(&r).Error; err != nil {
			return err
		}
		if reviewer != 0 && common.GetTimestamp()-r.CreatedAt < 2*3600 {
			return errors.New("wait for the invoice posting window before manual review")
		}
		if r.State == "reviewed" && reviewer != 0 && resume {
			return resumeReviewedScope(tx, r)
		}
		if r.State != "pending" {
			if reviewer != 0 {
				return errors.New("reservation already resolved")
			}
			return nil
		}
		change := tx.Model(&SupplierReservation{}).Where("id = ? AND state = ?", id, "pending").Updates(map[string]any{"state": state, "reviewer_id": reviewer, "review_note": note})
		if change.Error != nil || change.RowsAffected == 0 {
			return change.Error
		}
		up := tx.Model(&SupplierExposure{}).Where("channel_id = ? AND model_name = ? AND held_nano_usd >= ?", r.ChannelID, r.ModelName, r.HeldNanoUSD).UpdateColumn("held_nano_usd", gorm.Expr("held_nano_usd - ?", r.HeldNanoUSD))
		if up.Error != nil {
			return up.Error
		}
		if up.RowsAffected != 1 {
			return errors.New("inconsistent supplier exposure balance")
		}
		if resume {
			return resumeReviewedScope(tx, r)
		}
		return nil
	})
}

func resumeReviewedScope(tx *gorm.DB, r SupplierReservation) error {
	change := tx.Model(&SupplierExposure{}).Where("channel_id = ? AND model_name = ? AND held_nano_usd = 0 AND frozen = ?", r.ChannelID, r.ModelName, true).UpdateColumn("frozen", false)
	if change.Error != nil {
		return change.Error
	}
	if change.RowsAffected != 1 {
		return errors.New("resume requires a frozen route with no other unsettled holds")
	}
	return nil
}

// Do not freeze a scope based on a stale read racing a completed human review.
func FreezeSupplierSpend(id string) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var r SupplierReservation
		if err := lockForUpdate(tx).Where("id = ?", id).First(&r).Error; err != nil {
			return err
		}
		if r.State != "pending" {
			return nil
		}
		return tx.Model(&SupplierExposure{}).Where("channel_id = ? AND model_name = ?", r.ChannelID, r.ModelName).UpdateColumn("frozen", true).Error
	})
}

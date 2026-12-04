package controller

import (
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func SupplierLedgerStatus(c *gin.Context) {
	task, err := model.GetLatestSystemTask(model.SystemTaskTypeSupplierLedger)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var latest *model.SystemTaskResponse
	if task != nil {
		r := task.ToResponse()
		latest = &r
	}
	var scopes []model.SupplierLedgerCursor
	var pending []model.SupplierReservation
	type scope struct {
		model.SupplierExposure
		ReviewID string `gorm:"-" json:"review_id,omitempty"`
	}
	var holds []scope
	var statements []model.SupplierStatement
	db := model.DB.WithContext(c.Request.Context())
	for _, err := range []error{
		db.Order("channel_id, key_ref").Find(&scopes).Error,
		db.Model(&model.SupplierExposure{}).Where("held_nano_usd > 0 OR frozen = ?", true).Order("channel_id,model_name").Find(&holds).Error,
		db.Select("id", "channel_id", "model_name", "request_id", "held_nano_usd", "created_at").Where("state = ?", "pending").Order("created_at,id").Limit(100).Find(&pending).Error,
		db.Omit("details").Order("observed_at desc,id desc").Limit(30).Find(&statements).Error,
	} {
		if err != nil {
			common.ApiError(c, err)
			return
		}
	}
	for i, h := range holds {
		if h.Frozen && h.HeldNanoUSD == 0 {
			var ids []string
			if err := db.Model(&model.SupplierReservation{}).Where("channel_id = ? AND model_name = ? AND state = ?", h.ChannelID, h.ModelName, "reviewed").Order("created_at desc,id desc").Limit(1).Pluck("id", &ids).Error; err != nil {
				common.ApiError(c, err)
				return
			}
			if len(ids) > 0 {
				holds[i].ReviewID = ids[0]
			}
		}
	}
	common.ApiSuccess(c, gin.H{"last_task": latest, "scopes": scopes, "exposures": holds, "pending": pending, "statements": statements})
}

func ImportSupplierStatement(c *gin.Context) {
	channel, err := strconv.Atoi(c.Query("channel_id"))
	if err != nil || channel <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid channel"})
		return
	}
	ch, err := model.GetChannelById(channel, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if ch.GetSetting().SupplierLedgerSource != "krill_web" {
		c.JSON(400, gin.H{"success": false, "message": "configure this channel for Krill browser statements before import"})
		return
	}
	row, err := service.ReadBrowserStatement(c.Request.Body, channel)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "pricing.supplier_statement.import", map[string]any{"channel_id": channel, "statement_id": row.ID, "status": row.Status})
	common.ApiSuccess(c, row)
}

func ReviewSupplierHold(c *gin.Context) {
	var input struct {
		ID       string `json:"id"`
		Evidence string `json:"evidence"`
		Resume   bool   `json:"resume"`
	}
	if err := common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10), &input); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.ReviewSupplierSpend(input.ID, c.GetInt("id"), input.Evidence, input.Resume); err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "pricing.supplier_reservation.review", map[string]any{"id": input.ID, "resume": input.Resume, "evidence": input.Evidence})
	common.ApiSuccess(c, true)
}

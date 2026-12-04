package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type StatementRow struct {
	Time     string `json:"time"`
	Model    string `json:"model"`
	Group    string `json:"group"`
	Endpoint string `json:"endpoint"`
	Usage    string `json:"usage"`
	Amount   string `json:"amount"`
	Status   string `json:"status"`
}
type BrowserStatement struct {
	Source     string         `json:"source"`
	KeyLabel   string         `json:"key_label"`
	Window     string         `json:"window"`
	ObservedAt int64          `json:"observed_at"`
	Count      *int           `json:"reported_count"`
	Total      string         `json:"reported_total"`
	Rows       []StatementRow `json:"rows"`
}

var statementNumber = regexp.MustCompile(`^[0-9]{1,18}(\.[0-9]{1,12})?$`)

func ReadBrowserStatement(reader io.Reader, channel int) (*model.SupplierStatement, error) {
	if channel < 1 {
		return nil, errors.New("invalid statement channel")
	}
	raw, err := io.ReadAll(io.LimitReader(reader, (4<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > 4<<20 {
		return nil, errors.New("statement exceeds size limit")
	}
	var in BrowserStatement
	if err := common.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	if in.Source != "krill_web" || strings.TrimSpace(in.KeyLabel) == "" || len(in.KeyLabel) > 160 || in.Window == "" || len(in.Window) > 128 || in.ObservedAt <= 0 || in.ObservedAt > time.Now().Add(time.Minute).Unix() || in.Count == nil || *in.Count < 0 || in.Rows == nil || len(in.Rows) > 10000 || !statementNumber.MatchString(in.Total) {
		return nil, errors.New("invalid statement header")
	}
	total, _ := decimal.NewFromString(in.Total)
	sum := decimal.Zero
	for _, r := range in.Rows {
		if r.Time == "" || r.Model == "" || !statementNumber.MatchString(r.Amount) {
			return nil, errors.New("missing statement row identity or amount")
		}
		value, _ := decimal.NewFromString(r.Amount)
		sum = sum.Add(value)
	}
	result := &model.SupplierStatement{ChannelID: channel, KeyLabel: in.KeyLabel, Window: in.Window, ObservedAt: in.ObservedAt, Count: *in.Count, Rows: len(in.Rows), Reported: in.Total, Sum: sum.String(), Status: "display_only"}
	if result.Count != result.Rows {
		result.Status = "incomplete"
	} else if !sum.Round(-total.Exponent()).Equal(total) {
		result.Status = "total_mismatch"
	}
	lines, err := common.Marshal(in.Rows)
	if err != nil {
		return nil, err
	}
	result.Details = string(lines)
	b, err := common.Marshal([]any{channel, in.Source, in.KeyLabel, in.Window, in.Count, in.Total, in.Rows})
	if err != nil {
		return nil, err
	}
	result.ID = fmt.Sprintf("%x", sha256.Sum256(b))
	err = model.DB.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.Assignments(map[string]any{"observed_at": gorm.Expr("CASE WHEN supplier_statements.observed_at < ? THEN ? ELSE supplier_statements.observed_at END", in.ObservedAt, in.ObservedAt)})}).Create(result).Error
	return result, err
}

// Operator mount contains only atomic snapshots produced by the isolated collector.
func collectBrowserStatement(ctx context.Context, channel int) error {
	dir := os.Getenv("OB_SUPPLIER_STATEMENTS_DIR")
	if dir == "" {
		return errors.New("browser statement directory is not configured")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := os.Open(filepath.Join(dir, fmt.Sprintf("%d.json", channel)))
	if err != nil {
		return fmt.Errorf("channel %d browser statement unavailable", channel)
	}
	defer f.Close()
	s, err := ReadBrowserStatement(f, channel)
	if err != nil {
		return err
	}
	if s.ObservedAt < time.Now().Add(-26*time.Hour).Unix() {
		return fmt.Errorf("channel %d browser statement expired", channel)
	}
	if s.Status != "display_only" {
		return fmt.Errorf("channel %d browser statement %s", channel, s.Status)
	}
	return nil
}

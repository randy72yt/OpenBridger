package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/QuantumNous/new-api/model"
)

// The isolated collector paginates the account ledger. Independently bind its
// numeric supplier token ID to the relay credential before accepting any rows.
func importDDDaiStatement(ctx context.Context, client *upstreamUsageLogClient, channel int, since, previous, now int64) (int64, error) {
	dir := os.Getenv("OB_SUPPLIER_STATEMENTS_DIR")
	u := client.endpoint
	if dir == "" || u.Scheme != "https" || (u.Host != "dddai.dev" && u.Host != "api.dddai.dev") || u.Path != defaultUpstreamUsageLogPath || u.User != nil {
		return 0, errors.New("dddai billing requires the configured statement directory and official key log endpoint")
	}
	key := supplierKeyRef(client.key)
	f, err := os.Open(filepath.Join(dir, fmt.Sprintf("%d-%s.dddai.json", channel, key)))
	if err != nil {
		return 0, errors.New("dddai billing snapshot unavailable")
	}
	defer f.Close()
	const limit = 32 << 20
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(raw) > limit {
		return 0, errors.New("invalid dddai billing snapshot size")
	}
	var s struct {
		Source         string
		Channel        int    `json:"channel_id"`
		Key            string `json:"key_ref"`
		Token          int    `json:"token_id"`
		Account        int    `json:"account_id"`
		Since, Through int64
		Observed       int64 `json:"observed_at"`
		AccountRows    *int  `json:"account_rows"`
		Count          *int  `json:"charge_count"`
		Rows           []upstreamUsageLogRecord
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return 0, errors.New("invalid dddai billing snapshot")
	}
	validScope := s.Source == "dddai_web" && s.Channel == channel && s.Key == key && s.Token > 0
	validWindow := s.Since > 0 && s.Since <= since && s.Through > since && s.Through >= previous && s.Through <= now-7200 && s.Observed >= s.Through && s.Observed <= now+60 && now-s.Through <= 28*3600
	validCount := s.AccountRows != nil && s.Count != nil && s.Rows != nil && *s.Count == len(s.Rows) && *s.AccountRows >= len(s.Rows) && *s.AccountRows <= 10000
	if !validScope || !validWindow || !validCount {
		return 0, errors.New("dddai billing snapshot has incomplete coverage, stale dates or incorrect scope")
	}
	anchors, err := client.fetchPage(1, 0, 0, "")
	if err != nil {
		return 0, err
	}
	if len(anchors) == 0 {
		return 0, errors.New("no independent token identity in dddai key log")
	}
	confirmed := false
	for _, r := range anchors {
		if r.UserID > 0 && s.Account > 0 && r.UserID != s.Account {
			return 0, errors.New("dddai snapshot belongs to another supplier account")
		}
		if r.TokenID == s.Token && r.UserID > 0 && r.UserID == s.Account {
			confirmed = true
		}
		if r.TokenID != 0 && r.TokenID != s.Token {
			return 0, errors.New("dddai supplier token identity not confirmed by key log")
		}
	}
	ids := map[int64]bool{}
	data := make([]upstreamUsageLogRecord, 0, len(s.Rows))
	for _, r := range s.Rows {
		r.ID = supplierRequestLineID(r.RequestID)
		if r.ID == 0 || ids[r.ID] || r.TokenID != s.Token || r.Type != model.LogTypeConsume || r.OriginalQuota == "" || strings.TrimSpace(r.ModelName) == "" || r.CreatedAt < s.Since || r.CreatedAt > s.Through {
			return 0, errors.New("invalid or duplicate scoped dddai charge")
		}
		ids[r.ID] = true
		if r.CreatedAt >= since {
			r.KeyRef = key
			data = append(data, r)
		}
	}
	// Also reject an omission or changed charge independently visible in the key feed.
	byRequest := make(map[string]upstreamUsageLogRecord, len(data))
	for _, r := range data {
		byRequest[r.RequestID] = r
	}
	for _, r := range anchors {
		if r.Type != model.LogTypeConsume || r.CreatedAt < since || r.CreatedAt > s.Through {
			continue
		}
		other, ok := byRequest[r.RequestID]
		sameCharge := ok && other.OriginalQuota == r.OriginalQuota && other.CreatedAt == r.CreatedAt && other.ModelName == r.ModelName && other.Group == r.Group
		knownIO := other.TokenFields.Prompt != nil && other.TokenFields.Completion != nil && r.TokenFields.Prompt != nil && r.TokenFields.Completion != nil
		sameUsage := knownIO && other.PromptTokens == r.PromptTokens && other.CompletionTokens == r.CompletionTokens && other.CacheReadTokens == r.CacheReadTokens && (other.TokenFields.Cache == nil) == (r.TokenFields.Cache == nil)
		if !sameCharge || !sameUsage {
			return 0, errors.New("dddai key log disagrees with paginated billing snapshot")
		}
		confirmed = true // A shared exact request also binds sources that mask token_id.
	}
	if !confirmed {
		return 0, errors.New("no shared request or numeric token identity in dddai key log")
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return s.Through, storeSupplierUsage(channel, data)
}

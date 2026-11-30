package controller

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Real relay handler and local HTTP suppliers. The first supplier rejects the
// request before acceptance; the second replies and must be settled exactly once.
func TestCostRoutedChatFailsOverWithoutDoubleCharging(t *testing.T) {
	for _, engine := range []struct {
		name, dsnEnv string
		kind         common.DatabaseType
	}{{"sqlite", "", common.DatabaseTypeSQLite}, {"mysql", "AUDIT_MYSQL_DSN", common.DatabaseTypeMySQL}, {"postgres", "AUDIT_POSTGRES_DSN", common.DatabaseTypePostgreSQL}} {
		t.Run(engine.name, func(t *testing.T) {
			var db *gorm.DB
			if engine.dsnEnv != "" {
				dsn := os.Getenv(engine.dsnEnv)
				if dsn == "" {
					t.Skip("isolated database DSN not configured")
				}
				db, _ = newAuditTestDatabase(t, engine.name, dsn)
			}
			db, _ = useTextRelayDatabase(t, db, engine.kind)
			versionQuery := "SELECT version()"
			if engine.name == "sqlite" {
				versionQuery = "SELECT sqlite_version()"
			}
			var version string
			require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
			t.Logf("relay verified on %s", version)
			verifyCostRoutedChat(t, db)
		})
	}
}
func verifyCostRoutedChat(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.Ability{}, &model.ModelPricePolicy{}, &model.SupplierCatalog{}, &model.SupplierScope{}, &model.SupplierCharge{}, &model.SupplierChargeSettlement{}))
	retries := common.RetryTimes
	common.RetryTimes = 1
	t.Cleanup(func() { common.RetryTimes = retries; _ = service.LoadCostRoutes("") })
	user, token := insertTextRelayAccount(t)
	const name = "gpt-6-astra"
	var rejected, served atomic.Int32
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rejected.Add(1)
		w.Header().Set(common.RequestIdKey, "rejected-supplier-attempt")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(429)
		fmt.Fprint(w, `{"error":{"message":"rejected"}}`)
	}))
	t.Cleanup(slow.Close)
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := served.Add(1)
		w.Header().Set(common.RequestIdKey, fmt.Sprintf("supplier-bill-%d", call))
		w.Header().Set("X-Request-Id", "upstream-inference-trace")
		cached := 0
		if call == 2 {
			cached = 16
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"chatcmpl-test","object":"chat.completion","model":"gpt-6-astra","choices":[{"index":0,"message":{"role":"assistant","content":"4"},"finish_reason":"stop"}],"usage":{"prompt_tokens":18,"completion_tokens":5,"total_tokens":23,"prompt_tokens_details":{"cached_tokens":%d}}}`, cached)
	}))
	t.Cleanup(good.Close)
	drill := service.ModelFailoverDrill{PublicModel: name, ModelVersion: "fixed", SalesGroup: "default", UserGroup: "default", Funding: "wallet", RevenueEvidence: "fixture minimum cash revenue", NetRevenueUSD: common.GetPointer(decimal.NewFromInt(1)), Usage: dto.Usage{PromptTokens: 18, CompletionTokens: 5}, RequiredCapabilities: []string{"text"}}
	expiry := common.GetTimestamp() + 3600
	for i, url := range []string{slow.URL, good.URL} {
		key := fmt.Sprintf("fixture-%d", i)
		ch := model.Channel{Key: key, Type: constant.ChannelTypeOpenAI, BaseURL: &url, Status: common.ChannelStatusEnabled, Group: "default", Models: name}
		require.NoError(t, db.Create(&ch).Error)
		require.NoError(t, db.Create(&model.Ability{ChannelId: ch.Id, Group: "default", Model: name, Enabled: true}).Error)
		ref := fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
		require.NoError(t, db.Create(&model.SupplierCatalog{ChannelID: ch.Id, KeyRef: ref, ObservedAt: common.GetTimestamp(), ExpiresAt: expiry, Payload: `{"success":true,"group_ratio":{"default":1},"data":[{"model_name":"gpt-6-astra","quota_type":0,"billing_mode":"tiered_expr","billing_expr":"tier(\"base\", p+c)","enable_groups":["default"]}]}`}).Error)
		obs, err := service.ReadSupplierCatalog(ch.Id, ref, name)
		require.NoError(t, err)
		require.NoError(t, service.ReviewSupplierScope(service.SupplierScopeReview{ChannelID: ch.Id, KeyRef: ref, UpstreamModel: name, CatalogDigest: obs.Digest, ExpiresAt: expiry, Evidence: "fixture key groups", Groups: []service.SupplierGroupTerm{{Group: "default", Basis: "group_ratio"}}}, 1))
		id := fmt.Sprintf("audit-%d", i)
		require.NoError(t, db.Create(&model.SupplierCharge{ID: id, ChannelID: ch.Id, KeyRef: ref, LineID: 1, RequestID: id, UpstreamModel: name, SettlementGroup: "default", SupplierQuota: "12", OccurredAt: common.GetTimestamp(), PromptTokens: common.GetPointer(18.0), CompletionTokens: common.GetPointer(5.0), CacheReadTokens: common.GetPointer(0.0)}).Error)
		other := model.NewLogOther()
		other.SetPublic("cache_tokens", 0)
		other.SetAdmin("supplier_key_ref", ref)
		require.NoError(t, db.Create(&model.Log{ChannelId: ch.Id, Type: model.LogTypeConsume, ModelName: name, UpstreamRequestId: id, RequestId: id, PromptTokens: 18, CompletionTokens: 5, Quota: 20, Other: other.JSONString()}).Error)
		drill.Candidates = append(drill.Candidates, service.DrillCandidate{ChannelID: ch.Id, InvoiceLineID: 1, ModelVersion: "fixed", CapabilityEvidence: "fixture version and text", Capabilities: []string{"text"}, Purchase: &service.PurchaseScenario{MaxBilledInputTokens: 200, MaxBilledOutputTokens: 200, UsageLimitEvidence: "fixture supplier usage limits", Rounding: "exact", MinimumUSD: common.GetPointer(decimal.Zero), Usage: drill.Usage, USDPerQuoteUSD: decimal.NewFromInt(int64(i + 1)), CeilingUSD: decimal.RequireFromString("0.001"), Evidence: "fixture funded batch", RejectionEvidence: "fixture 429 before acceptance"}})
	}
	require.NoError(t, db.Create(&model.ModelPricePolicy{PublicModel: name, ServiceTier: "default", Enabled: true, PrimaryChannelID: drill.Candidates[0].ChannelID, BackupChannelID: drill.Candidates[1].ChannelID, MinimumMarginBPS: 1000}).Error)
	proposal, err := service.PrepareCostRouteProposal(service.CostRoutePolicy{Version: "fixture", ExpiresAt: expiry, Profiles: []service.CostRouteProfile{{ModelFailoverDrill: drill, MaxBodyBytes: 512, MaxOutputTokens: 200}}})
	require.NoError(t, err)
	require.Equal(t, "shadow", proposal.Policy.Mode)
	proposal.Policy.Mode = "active"
	b, err := common.Marshal(proposal.Policy)
	require.NoError(t, err)
	file := filepath.Join(t.TempDir(), "routes.json")
	require.NoError(t, os.WriteFile(file, b, 0600))
	require.NoError(t, service.LoadCostRoutes(file))
	response := callTextRelayForModel(t, user, token, good.URL, false, name)
	require.Equal(t, 200, response.Code, response.Body.String())
	require.EqualValues(t, 1, rejected.Load())
	require.EqualValues(t, 1, served.Load())
	require.EqualValues(t, 1, countTextRelayConsumeLogs(t, user.Id))
	var log model.Log
	require.NoError(t, db.Where("user_id = ? AND type = ?", user.Id, model.LogTypeConsume).First(&log).Error)
	require.Equal(t, drill.Candidates[1].ChannelID, log.ChannelId)
	require.Equal(t, "supplier-bill-1", log.UpstreamRequestId)
	require.Equal(t, 215, log.Quota)
	require.Equal(t, textRelayBillingStartQuota-log.Quota, reloadTextRelayQuota(t, user.Id))
	require.Equal(t, textRelayBillingStartQuota-log.Quota, reloadTextRelayTokenQuota(t, token.Id))
	require.Contains(t, log.Other, "cost_route_decision")
	// A fresh request during cooldown stays on the eligible route; the cold
	// and cache-hit bills use the same client-facing price schedule.
	cached := callTextRelayForModel(t, user, token, good.URL, false, name)
	require.Equal(t, 200, cached.Code, cached.Body.String())
	require.EqualValues(t, 1, rejected.Load())
	require.EqualValues(t, 2, served.Load())
	require.EqualValues(t, 2, countTextRelayConsumeLogs(t, user.Id))
	var hit model.Log
	require.NoError(t, db.Where("user_id = ? AND type = ?", user.Id, model.LogTypeConsume).Last(&hit).Error)
	require.Equal(t, "supplier-bill-2", hit.UpstreamRequestId)
	require.Equal(t, 143, hit.Quota)
	// Reconcile on the supplier billing ID retained by the live relay. Both
	// the inference trace header and the JSON completion ID differ from it.
	keyRef := proposal.Policy.Profiles[0].Candidates[1].KeyRef
	line := model.SupplierCharge{ID: "cached-invoice", ChannelID: hit.ChannelId, KeyRef: keyRef, LineID: 2, RequestID: "supplier-bill-2", UpstreamModel: name, SettlementGroup: "default", SupplierQuota: "12", PromptTokens: common.GetPointer(18.0), CompletionTokens: common.GetPointer(5.0), CacheReadTokens: common.GetPointer(16.0)}
	require.NoError(t, db.Create(&line).Error)
	matched, err := service.ReconcileSupplierCharges(hit.ChannelId, keyRef, line.LineID)
	require.NoError(t, err)
	require.Len(t, matched, 1)
	require.Equal(t, "request_id", matched[0].Match)
	require.Equal(t, "matched", matched[0].UsageCheck)
	require.Equal(t, &hit.Quota, matched[0].OBQuota)
	require.Equal(t, drill.Candidates[1].ChannelID, hit.ChannelId)
	require.Equal(t, textRelayBillingStartQuota-215-143, reloadTextRelayQuota(t, user.Id))
	require.Equal(t, textRelayBillingStartQuota-215-143, reloadTextRelayTokenQuota(t, token.Id))

	// Historical traffic may have no attributable cash receipt. Shadow still
	// observes purchase costs and leaves the real dispatch and debit untouched.
	drill.NetRevenueUSD = nil
	drill.RevenueEvidence = ""
	observed, err := service.PrepareCostRouteProposal(service.CostRoutePolicy{Version: "observation", ExpiresAt: expiry, Profiles: []service.CostRouteProfile{{ModelFailoverDrill: drill, MaxBodyBytes: 512, MaxOutputTokens: 200}}})
	require.NoError(t, err)
	policyJSON, err := common.Marshal(observed.Policy)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, policyJSON, 0600))
	require.NoError(t, service.LoadCostRoutes(file))
	observedResponse := callTextRelayForModel(t, user, token, good.URL, false, name)
	require.Equal(t, http.StatusOK, observedResponse.Code)
	require.EqualValues(t, 1, rejected.Load())
	require.EqualValues(t, 3, served.Load())
	require.EqualValues(t, 3, countTextRelayConsumeLogs(t, user.Id))
	var observedLog model.Log
	require.NoError(t, db.Where("user_id = ? AND type = ?", user.Id, model.LogTypeConsume).Last(&observedLog).Error)
	require.NotContains(t, []int{drill.Candidates[0].ChannelID, drill.Candidates[1].ChannelID}, observedLog.ChannelId)
	require.Equal(t, 215, observedLog.Quota)
	require.Equal(t, textRelayBillingStartQuota-215-143-215, reloadTextRelayQuota(t, user.Id))
	var logged struct {
		Admin struct {
			Decision service.CostRouteDecision `json:"cost_route_decision"`
		} `json:"admin_info"`
	}
	require.NoError(t, common.UnmarshalJsonStr(observedLog.Other, &logged))
	require.Equal(t, "shadow", logged.Admin.Decision.Mode)
	require.Zero(t, logged.Admin.Decision.SelectedChannel)
	require.Len(t, logged.Admin.Decision.Candidates, 2)
	for _, c := range logged.Admin.Decision.Candidates {
		require.Equal(t, "net_revenue_unverified", c.Blocker)
		require.NotNil(t, c.CashCostUSD)
		require.Nil(t, c.Margin)
	}
	observed.Policy.Mode = "active"
	policyJSON, err = common.Marshal(observed.Policy)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, policyJSON, 0600))
	require.ErrorContains(t, service.LoadCostRoutes(file), "missing attributable net revenue")

}

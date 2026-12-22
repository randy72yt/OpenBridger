package service

import (
	"context"
	"encoding/json"
	"fmt"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSupplierScopeAndInvoiceReplay(t *testing.T) {
	const channelID = 91031
	const modelName = "audit-luna"
	const key = "synthetic-test-key"
	catalog := `{"success":true,"group_ratio":{"low":0.23,"expensive":1.1,"unavailable":9},"data":[{"model_name":"audit-luna","quota_type":0,"billing_mode":"tiered_expr","billing_expr":"len<=10000?tier(\"standard\",p*0.2+c*1.2+cr*0.02):tier(\"long\",p*0.4+c*1.8+cr*0.04)","enable_groups":["low","expensive","unavailable"]}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "GET", r.Method)
		switch r.URL.Path {
		case "/api/pricing":
			_, _ = w.Write([]byte(catalog))
		case "/api/log/token":
			_, _ = w.Write([]byte(`{"success":true,"data":[{"id":1,"request_id":"ob-provider-test","created_at":100,"group":"low","model_name":"audit-luna","prompt_tokens":4389,"completion_tokens":7,"cache_read_tokens":4224,"quota":12.123456789123456789},{"id":2,"model_name":"audit-luna"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	base := server.URL
	channel := &model.Channel{Id: channelID, Key: key, BaseURL: &base, Models: modelName, Status: common.ChannelStatusEnabled}
	require.NoError(t, model.DB.Create(channel).Error)
	offers, _, err := fetchPricingOffersForChannel(context.Background(), channel)
	require.NoError(t, err)
	require.NoError(t, ValidateAndImportPricingOffers(offers))
	_, err = currentOffer(modelName, channelID, common.GetTimestamp())
	require.ErrorIs(t, err, ErrPricingCostInvalid)
	keyRef := supplierKeyRef(key)
	view, err := ReadSupplierCatalog(channelID, keyRef, modelName)
	require.NoError(t, err)
	assert.Equal(t, "settlement_groups_unverified", view.Status)
	scope := SupplierScopeReview{ChannelID: channelID, KeyRef: keyRef, UpstreamModel: modelName, CatalogDigest: view.Digest, Evidence: "test account group list", ExpiresAt: common.GetTimestamp() + 3600,
		Groups: []SupplierGroupTerm{{Group: "low", Basis: "group_ratio"}, {Group: "expensive", Basis: "group_ratio"}}}
	require.NoError(t, ReviewSupplierScope(scope, 1))
	view, err = ReadSupplierCatalog(channelID, keyRef, modelName)
	require.NoError(t, err)
	for _, tc := range []struct {
		p, c, cr int
		want     string
	}{{18, 5, 0, "0.00001056"}, {4389, 7, 4224, "0.000138468"}, {10001, 0, 0, "0.00440044"}} {
		usage := &dto.Usage{PromptTokens: tc.p, CompletionTokens: tc.c}
		usage.PromptTokensDetails.CachedTokens = tc.cr
		est := EstimateSupplierText(view, usage, false, &billingexpr.RequestInput{})
		require.NotNil(t, est.USD)
		assert.Equal(t, tc.want, est.USD.String())
		assert.Equal(t, "expensive", est.CostGroup)
	}
	t.Run("catalog aliases and official sale status", func(t *testing.T) {
		now := time.Now()
		input := CatalogReviewInput{Products: []CatalogProduct{{ID: "verified-public", Version: "release", Status: "on_sale", OfficialEvidence: "verified manufacturer reference", DemandEvidence: "observed requests", ValidUntil: now.Unix() + 600}, {ID: "retired", Version: "v1", Status: "retired", OfficialEvidence: "retirement notice", ValidUntil: now.Unix() + 600}}, Sources: []CatalogSource{{ChannelID: channelID, KeyRef: keyRef}}, Bindings: []CatalogBinding{{ChannelID: channelID, UpstreamModel: modelName, PublicModel: "verified-public", Version: "release", Evidence: "supplier version confirmation", ValidUntil: now.Unix() + 600}}}
		reviewed, err := ReviewModelCatalog(input, now)
		require.NoError(t, err)
		require.Equal(t, "review_listing", reviewed.Products[0].Decision)
		require.Len(t, reviewed.Products[0].Offers, 1)
		require.Equal(t, "review_retirement", reviewed.Products[1].Decision)
		input.Bindings[0].Version = "unconfirmed"
		reviewed, err = ReviewModelCatalog(input, now)
		require.NoError(t, err)
		require.Empty(t, reviewed.Products[0].Offers)
		require.Len(t, reviewed.Excluded, 1)
		input.Bindings = append(input.Bindings, input.Bindings[0])
		_, err = ReviewModelCatalog(input, now)
		require.ErrorContains(t, err, "ambiguous")
	})
	effective, err := currentOffer(modelName, channelID, common.GetTimestamp())
	require.NoError(t, err)
	assert.Equal(t, 1.1, *effective.UpstreamGroupRatio)
	aliasChannel := *channel
	aliasChannel.Models = "audit-public"
	aliases := `{"audit-public":"intermediate","intermediate":"audit-luna"}`
	aliasChannel.ModelMapping = &aliases
	synced, _, err := fetchPricingOffersForChannel(context.Background(), &aliasChannel)
	require.NoError(t, err)
	require.Len(t, synced, 1)
	assert.Equal(t, "audit-public", synced[0].PublicModel)
	assert.Equal(t, modelName, synced[0].UpstreamModel)
	require.NoError(t, ValidateAndImportPricingOffers(synced))
	require.NoError(t, model.DB.Model(channel).Update("model_mapping", aliases).Error)
	syncedOffer, err := currentOffer("audit-public", channelID, common.GetTimestamp())
	require.NoError(t, err)
	assert.Equal(t, modelName, syncedOffer.UpstreamModel)
	cycle := `{"audit-public":"intermediate","intermediate":"audit-public"}`
	require.NoError(t, model.DB.Model(channel).Update("model_mapping", cycle).Error)
	_, err = currentOffer("audit-public", channelID, common.GetTimestamp())
	require.ErrorIs(t, err, ErrPricingCostInvalid)
	require.NoError(t, model.DB.Model(channel).Update("model_mapping", "").Error)
	client, err := newUpstreamUsageLogClient(context.Background(), channel)
	require.NoError(t, err)
	raw, _, err := client.fetchPageOnce(1, 0, 0, "")
	require.NoError(t, err)
	require.NoError(t, storeSupplierUsage(channelID, raw))
	require.NoError(t, storeSupplierUsage(channelID, raw))
	logs, err := ReconcileSupplierCharges(channelID, keyRef, 1)
	require.NoError(t, err)
	require.Len(t, logs, 1)
	assert.Equal(t, "unmatched", logs[0].Match)
	assert.Equal(t, "12.123456789123456789", logs[0].Line.SupplierQuota)
	missing, err := unmatchedSupplierLines(context.Background(), channelID, keyRef, 1, 200)
	require.NoError(t, err)
	assert.EqualValues(t, 1, missing)
	other := model.NewLogOther()
	other.SetPublic("cache_tokens", 4224)
	other.SetAdmin("supplier_key_ref", keyRef)
	require.NoError(t, model.LOG_DB.Create(&model.Log{ChannelId: channelID, ModelName: modelName, Type: model.LogTypeConsume, Other: other.JSONString(), UpstreamRequestId: "ob-provider-test", RequestId: "ob-id", PromptTokens: 4389, CompletionTokens: 7, Quota: 38}).Error)
	logs, err = ReconcileSupplierCharges(channelID, keyRef, 1)
	require.NoError(t, err)
	require.Len(t, logs, 1)
	assert.Equal(t, "request_id", logs[0].Match)
	require.NotNil(t, logs[0].OBQuota)
	assert.Equal(t, 38, *logs[0].OBQuota)
	require.NotNil(t, logs[0].OBFunding)
	assert.Equal(t, "funding_unrecorded", logs[0].OBFunding.Status)
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionOrder{}))
	const userID = 912004
	subID := 910033
	termQuota := int64(12000)
	order := model.SubscriptionOrder{UserId: userID, UserSubscriptionID: &subID, ScheduledTermQuota: &termQuota, TradeNo: "funding-evidence-regression", Money: 29, ProviderPayload: `{"event_type":"checkout.session.completed","amount_total":"1200","currency":"usd"}`, Status: common.TopUpStatusSuccess, PaymentProvider: model.PaymentProviderStripe}
	require.NoError(t, model.DB.Create(&order).Error)
	other.SetPublic("billing_source", "subscription")
	other.SetPublic("subscription_id", subID)
	other.SetPublic("subscription_consumed", 38)
	logRow := model.LOG_DB.Model(&model.Log{}).Where("channel_id = ? AND request_id = ?", channelID, "ob-id")
	require.NoError(t, logRow.Updates(map[string]any{"user_id": userID, "other": other.JSONString()}).Error)
	linked, err := ReconcileSupplierCharges(channelID, keyRef, 1)
	require.NoError(t, err)
	require.Len(t, linked, 1)
	require.NotNil(t, linked[0].OBFunding)
	assert.Equal(t, order.TradeNo, linked[0].OBFunding.TradeNo)
	assert.Equal(t, "subscription_order_linked", linked[0].OBFunding.Status)
	require.NotNil(t, linked[0].OBFunding.OrderReceipt)
	assert.Equal(t, model.PaymentReceipt{Amount: "12", Currency: "USD"}, *linked[0].OBFunding.OrderReceipt)
	require.NotNil(t, linked[0].OBFunding.FullUseEstimate)
	assert.Equal(t, "0.038", linked[0].OBFunding.FullUseEstimate.Amount.String())
	assert.Equal(t, "USD", linked[0].OBFunding.FullUseEstimate.Currency)
	require.NoError(t, model.DB.Model(&order).Update("scheduled_term_quota", nil).Error)
	historical, err := ReconcileSupplierCharges(channelID, keyRef, 1)
	require.NoError(t, err)
	require.Len(t, historical, 1)
	require.NotNil(t, historical[0].OBFunding.OrderReceipt)
	assert.Nil(t, historical[0].OBFunding.FullUseEstimate)
	require.NoError(t, logRow.Update("user_id", userID+1).Error)
	linked, err = ReconcileSupplierCharges(channelID, keyRef, 1)
	require.NoError(t, err)
	require.Len(t, linked, 1)
	require.NotNil(t, linked[0].OBFunding)
	assert.Empty(t, linked[0].OBFunding.TradeNo)
	assert.Equal(t, "subscription_order_unconfirmed", linked[0].OBFunding.Status)
	missing, err = unmatchedSupplierLines(context.Background(), channelID, keyRef, 1, 200)
	require.NoError(t, err)
	assert.Zero(t, missing)
	logs, err = ReconcileSupplierCharges(channelID, keyRef, 2)
	require.NoError(t, err)
	assert.Empty(t, logs)
	// Repeat the proven path against an isolated second supplier with the same
	// model. Only the drill changes which candidate is selected.
	second := *channel
	second.Id++
	second.Key = "second-test-key"
	require.NoError(t, model.DB.Create(&second).Error)
	_, _, err = fetchPricingOffersForChannel(context.Background(), &second)
	require.NoError(t, err)
	secondRef := supplierKeyRef(second.Key)
	secondView, err := ReadSupplierCatalog(second.Id, secondRef, modelName)
	require.NoError(t, err)
	proof := scope
	proof.ChannelID = second.Id
	proof.KeyRef = secondRef
	proof.CatalogDigest = secondView.Digest
	require.NoError(t, ReviewSupplierScope(proof, 1))
	rows2 := append([]upstreamUsageLogRecord(nil), raw...)
	rows2[0].KeyRef = secondRef
	require.NoError(t, storeSupplierUsage(second.Id, rows2[:1]))
	other.SetAdmin("supplier_key_ref", secondRef)
	require.NoError(t, model.LOG_DB.Create(&model.Log{ChannelId: second.Id, Type: model.LogTypeConsume, ModelName: modelName, Other: other.JSONString(), UpstreamRequestId: "ob-provider-test", RequestId: "ob-second", PromptTokens: 4389, CompletionTokens: 7, Quota: 38}).Error)
	require.NoError(t, model.DB.AutoMigrate(&model.Ability{}))
	for _, id := range []int{channelID, second.Id} {
		require.NoError(t, model.DB.Create(&model.Ability{ChannelId: id, Model: modelName, Group: "default", Enabled: true}).Error)
	}
	require.NoError(t, ValidateAndUpsertPricePolicy(qaPolicy(modelName, "default", channelID, second.Id, 3500, 2000, 0, 0)))
	retail, err := model.GetModelPricingSnapshot([]string{modelName})
	require.NoError(t, err)
	require.NoError(t, model.UpdateModelPricing([]model.ModelPricingChange{{ModelName: modelName, ExpectedVersion: retail.Entries[0].Version, Pricing: model.PricingValues{"billing_setting.billing_mode": "tiered_expr", "billing_setting.billing_expr": `tier("standard", p * 1.2 + c * 7.2 + cr * 0.12)`}}}))
	candidate := DrillCandidate{ChannelID: channelID, KeyRef: keyRef, UpstreamModel: modelName, ModelVersion: "same-test-version", CapabilityEvidence: "fixture stream test", Capabilities: []string{"stream", "cache_read"}, InvoiceLineID: 1}
	backup := candidate
	backup.ChannelID = second.Id
	backup.KeyRef = secondRef
	revenue := decimal.RequireFromString("0.0005")
	drill := ModelFailoverDrill{PublicModel: modelName, ModelVersion: candidate.ModelVersion, SalesGroup: "default", UserGroup: "default", Funding: "wallet", RequiredCapabilities: candidate.Capabilities, Usage: dto.Usage{PromptTokens: 4389, CompletionTokens: 7}, NetRevenueUSD: &revenue, RevenueEvidence: "fixture net receipt", Candidates: []DrillCandidate{candidate, backup}, FailedChannels: []int{channelID}}
	drill.Usage.PromptTokensDetails.CachedTokens = 4224
	drilled, err := PreviewFailoverDrill(drill)
	require.NoError(t, err)
	assert.Equal(t, second.Id, drilled.SelectedChannel)
	assert.NotEmpty(t, drilled.RetailVersion)
	t.Run("approved cost ranking and relay eligibility", func(t *testing.T) {
		model.InitColumnNames()
		ranked := drill
		ranked.Candidates = append([]DrillCandidate(nil), drill.Candidates...)
		ranked.Selection = CheapestVerified
		ranked.FailedChannels = nil
		for i := range ranked.Candidates {
			c := &ranked.Candidates[i]
			c.Capabilities = append(append([]string(nil), c.Capabilities...), "text")
			c.Purchase = &PurchaseScenario{Rounding: "exact", MinimumUSD: common.GetPointer(decimal.Zero), Usage: drill.Usage, USDPerQuoteUSD: decimal.NewFromInt(1), CeilingUSD: decimal.RequireFromString("0.00025"), Evidence: "fixture paid batch", CatalogDigest: view.Digest}
		}
		ranked.Candidates[1].Purchase.USDPerQuoteUSD = decimal.RequireFromString("0.4")
		decision, err := PreviewFailoverDrill(ranked)
		require.NoError(t, err)
		require.Equal(t, second.Id, decision.SelectedChannel)
		require.Equal(t, drilled.Quota, decision.Quota)
		require.Equal(t, "0.0000553872", decision.Candidates[0].CashCostUSD.String())
		require.Equal(t, channelID, decision.PrimaryChannelID)
		require.Equal(t, &decision.Quota, decision.Candidates[0].UserQuota)
		require.Equal(t, common.GetPointer(0), decision.Candidates[0].QuotaDelta)
		require.True(t, revenue.Sub(*decision.Candidates[0].CashCostUSD).Equal(*decision.Candidates[0].ProjectedProfitUSD))
		t.Run("zero-cache forecast requires comparable invoices", func(t *testing.T) {
			cold := ranked
			cold.Candidates = append([]DrillCandidate(nil), ranked.Candidates...)
			purchase := *cold.Candidates[1].Purchase
			purchase.Usage.PromptTokensDetails.CachedTokens = 0
			purchase.Usage.PromptTokens = 18
			cold.Candidates[1].Purchase = &purchase
			cold.Usage = purchase.Usage
			cold.RequiredCapabilities = []string{"text"}

			line := model.DB.Model(&model.SupplierCharge{}).Where("channel_id = ? AND line_id = ?", second.Id, 1)
			obLog := model.LOG_DB.Model(&model.Log{}).Where("request_id = ?", "ob-second")
			original := other.JSONString()
			t.Cleanup(func() {
				require.NoError(t, line.Update("cache_read_tokens", 4224).Error)
				require.NoError(t, obLog.Update("other", original).Error)
			})
			proof := model.NewLogOther()
			proof.SetAdmin("supplier_key_ref", secondRef)
			for _, tc := range []struct {
				name     string
				cached   *int
				eligible bool
			}{{"cache hit", common.GetPointer(4224), false}, {"no cache counter", nil, false}, {"explicit zero", common.GetPointer(0), true}} {
				t.Run(tc.name, func(t *testing.T) {
					require.NoError(t, line.Update("cache_read_tokens", tc.cached).Error)
					proof.SetPublic("cache_tokens", tc.cached)
					require.NoError(t, obLog.Update("other", proof.JSONString()).Error)
					review, err := PreviewFailoverDrill(cold)
					require.NoError(t, err)
					if tc.eligible {
						require.Equal(t, second.Id, review.SelectedChannel)
						require.NotNil(t, review.Candidates[0].UserQuota)
					} else {
						require.Equal(t, channelID, review.SelectedChannel)
						require.Equal(t, second.Id, review.Candidates[1].ChannelID)
						require.Equal(t, "invoice_usage_unverified", review.Candidates[1].Blocker)
						require.Nil(t, review.Candidates[1].UserQuota)
					}
				})
			}
		})
		// A supplier can be cheaper for OB yet cost the user more.
		ranked.Candidates[1].Purchase.Usage.CompletionTokens++
		changed, err := PreviewFailoverDrill(ranked)
		require.NoError(t, err)
		require.Equal(t, second.Id, changed.SelectedChannel)
		require.Positive(t, *changed.Candidates[0].QuotaDelta)
		require.Equal(t, *changed.Candidates[0].UserQuota-*changed.Candidates[1].UserQuota, *changed.Candidates[0].QuotaDelta)
		noPrimary := ranked
		noPrimary.Candidates = ranked.Candidates[1:]
		noPrimary.NetRevenueUSD = nil
		unreferenced, err := PreviewFailoverDrill(noPrimary)
		require.NoError(t, err)
		require.NotNil(t, unreferenced.Candidates[0].UserQuota)
		require.Nil(t, unreferenced.Candidates[0].QuotaDelta)
		require.Nil(t, unreferenced.Candidates[0].ProjectedProfitUSD)
		ranked.Candidates[1].Purchase.Usage.CompletionTokens--
		for _, a := range decision.Candidates {
			for i := range ranked.Candidates {
				if ranked.Candidates[i].ChannelID == a.ChannelID {
					ranked.Candidates[i].RouteDigest = a.RouteDigest
				}
			}
		}
		ranked.Candidates[1].Purchase.CeilingUSD = decimal.NewFromInt(1)
		guarded, err := PreviewFailoverDrill(ranked)
		require.NoError(t, err)
		require.Equal(t, channelID, guarded.SelectedChannel)
		ranked.Candidates[1].Purchase.CeilingUSD = decimal.RequireFromString("0.00025")
		ranked.OutcomeUnknown = true
		unknown, err := PreviewFailoverDrill(ranked)
		require.NoError(t, err)
		require.Zero(t, unknown.SelectedChannel)
		ranked.OutcomeUnknown = false
		ranked.UpstreamAccepted = true
		accepted, err := PreviewFailoverDrill(ranked)
		require.NoError(t, err)
		require.Zero(t, accepted.SelectedChannel)
		ranked.UpstreamAccepted = false
		expr := "tier(\"standard\", p * 1.2 + c * 7.2 + cr * 0.12)"
		for _, c := range ranked.Candidates {
			c.Purchase.MaxOutstandingUSD = decimal.NewFromInt(1)
			c.Purchase.USDPerSupplierQuota = decimal.RequireFromString("0.000001")
			c.Purchase.MaxBilledInputTokens = 5000
			c.Purchase.MaxBilledOutputTokens = 32
			c.Purchase.UsageLimitEvidence = "fixture supplier limits including added input"
			c.Purchase.CeilingUSD = decimal.RequireFromString("0.002")
		}
		ranked.NetRevenueUSD = common.GetPointer(decimal.RequireFromString("0.005"))
		profile := CostRouteProfile{ModelFailoverDrill: ranked, MaxBodyBytes: 5000, MaxOutputTokens: 32, RetailVersion: decision.RetailVersion, RetailExprHash: billingexpr.ExprHashString(expr), GroupRatio: common.GetPointer(1.0)}
		// A cache-hit invoice is still valid evidence for average cost, but it
		// cannot justify a ceiling that is only affordable with that cache hit.
		backupPurchase := ranked.Candidates[1].Purchase
		backupPurchase.CeilingUSD = decimal.RequireFromString("0.00025")
		bounded, err := PreviewFailoverDrill(profile.costDrill(time.Now()))
		require.NoError(t, err)
		require.Equal(t, channelID, bounded.SelectedChannel)
		require.Equal(t, "purchase_ceiling_exceeded", bounded.Candidates[1].Blocker)
		require.NotNil(t, bounded.Candidates[1].BoundUSD)
		require.True(t, bounded.Candidates[1].CashCostUSD.LessThan(backupPurchase.CeilingUSD))
		require.True(t, bounded.Candidates[1].BoundUSD.GreaterThan(backupPurchase.CeilingUSD))
		backupPurchase.CeilingUSD = decimal.RequireFromString("0.002")
		backupPurchase.UsageLimitEvidence = ""
		unbounded, err := PreviewFailoverDrill(profile.costDrill(time.Now()))
		require.NoError(t, err)
		require.Equal(t, channelID, unbounded.SelectedChannel)
		require.Equal(t, "usage_bound_unverified", unbounded.Candidates[1].Blocker)
		require.Nil(t, unbounded.Candidates[1].BoundUSD)
		backupPurchase.UsageLimitEvidence = "fixture supplier limits including added input"
		// Anthropic input excludes cache reads. Together the counters must fit
		// the documented total, including when only the invoice exceeds it.
		anthropic := *backupPurchase
		anthropic.Usage.UsageSemantic = dto.BillingUsageSemanticAnthropic
		anthropic.MaxBilledInputTokens = 5000
		prompt, cached, completion := 4000.0, 2000.0, 1.0
		invoice := model.SupplierCharge{PromptTokens: &prompt, CacheReadTokens: &cached, CompletionTokens: &completion}
		anthropic.Usage.PromptTokens = 1
		anthropic.Usage.PromptTokensDetails.CachedTokens = 1
		catalog, err := ReadSupplierCatalog(second.Id, ranked.Candidates[1].KeyRef, ranked.Candidates[1].UpstreamModel)
		require.NoError(t, err)
		require.Nil(t, anthropic.textCostBound(catalog, invoice, 32))
		prompt = 1000
		require.NotNil(t, anthropic.textCostBound(catalog, invoice, 32))
		anthropic.Usage.PromptTokens = 4000
		anthropic.Usage.PromptTokensDetails.CachedTokens = 2000
		require.Nil(t, anthropic.textCostBound(catalog, invoice, 32))

		cfg := CostRoutePolicy{Version: "test", Mode: "active", ExpiresAt: common.GetTimestamp() + 1000, Profiles: []CostRouteProfile{profile}}
		f := filepath.Join(t.TempDir(), "cost.json")
		b, err := common.Marshal(cfg)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(f, b, 0600))
		saved := costRoutes
		t.Cleanup(func() { costRoutes = saved })
		require.NoError(t, LoadCostRoutes(f))
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"audit-luna","messages":[{"role":"user","content":"four"}],"max_tokens":32}`))
		info := &relaycommon.RelayInfo{RequestId: "budget-fixture", OriginModelName: modelName, UsingGroup: "default", UserGroup: "default", BillingSource: "wallet", BillingRequestInput: &billingexpr.RequestInput{}, TieredBillingSnapshot: &billingexpr.BillingSnapshot{ExprHash: profile.RetailExprHash, GroupRatio: 1}}
		ch, on, err := EvaluateCostRoute(ctx, info)
		require.NoError(t, err)
		require.True(t, on)
		require.NotNil(t, ch)
		require.Equal(t, second.Id, ch.Id)
		ctx.Set("use_channel", []string{strconv.Itoa(second.Id)})
		ch, on, err = EvaluateCostRoute(ctx, info)
		require.NoError(t, err)
		require.True(t, on)
		require.Equal(t, channelID, ch.Id)
		ctx.Set("use_channel", []string{strconv.Itoa(second.Id), strconv.Itoa(channelID)})
		_, _, err = EvaluateCostRoute(ctx, info)
		require.ErrorContains(t, err, "no_qualified_channel")
		info.UsingGroup = "other"
		_, _, err = EvaluateCostRoute(ctx, info)
		require.ErrorContains(t, err, "no_approved_profile")
		info.UsingGroup = "default"
		info.TieredBillingSnapshot.ExprHash = "changed"
		_, _, err = EvaluateCostRoute(ctx, info)
		require.ErrorContains(t, err, "retail_terms_changed")
		costRoutes.Mode = "shadow"
		_, on, err = EvaluateCostRoute(ctx, info)
		require.False(t, on)
		require.NoError(t, err)
	})
	chained := `{"audit-luna":"middle","middle":"other-model"}`
	require.NoError(t, model.DB.Model(&second).Update("model_mapping", chained).Error)
	wrong, err := PreviewFailoverDrill(drill)
	require.NoError(t, err)
	assert.Zero(t, wrong.SelectedChannel)
	assert.Equal(t, "mapping_or_key_unverified", wrong.Candidates[1].Blocker)
	require.NoError(t, model.DB.Model(&second).Update("model_mapping", "").Error)
	noHits := 0
	other.SetPublic("cache_tokens", noHits)
	require.NoError(t, model.LOG_DB.Model(&model.Log{}).Where("request_id = ?", "ob-second").Update("other", other.JSONString()).Error)
	require.NoError(t, model.DB.Model(&model.SupplierCharge{}).Where("channel_id = ? AND line_id = ?", second.Id, 1).Update("cache_read_tokens", noHits).Error)
	ordinary, err := PreviewFailoverDrill(drill)
	require.NoError(t, err)
	assert.Zero(t, ordinary.SelectedChannel)
	assert.Equal(t, "invoice_usage_unverified", ordinary.Candidates[1].Blocker)
	other.SetPublic("cache_tokens", 4224)
	require.NoError(t, model.LOG_DB.Model(&model.Log{}).Where("request_id = ?", "ob-second").Update("other", other.JSONString()).Error)
	require.NoError(t, model.DB.Model(&model.SupplierCharge{}).Where("channel_id = ? AND line_id = ?", second.Id, 1).Update("cache_read_tokens", 4224).Error)
	subDrill := drill
	subDrill.Funding = "subscription"
	_, err = PreviewFailoverDrill(subDrill)
	require.ErrorContains(t, err, "requires a plan")
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionPlan{}))
	plan := model.SubscriptionPlan{Id: 910039, Title: "fixed group", Enabled: true, UpgradeGroup: "other"}
	require.NoError(t, model.DB.Create(&plan).Error)
	subDrill.PlanID = plan.Id
	_, err = PreviewFailoverDrill(subDrill)
	require.ErrorContains(t, err, "effective user group")
	drill.OutputStarted = true
	stopped, err := PreviewFailoverDrill(drill)
	require.NoError(t, err)
	assert.Zero(t, stopped.SelectedChannel)
	assert.Equal(t, drilled.Quota, stopped.Quota)
	drill.OutputStarted = false
	small := decimal.RequireFromString("0.00001")
	drill.NetRevenueUSD = &small
	noRoute, err := PreviewFailoverDrill(drill)
	require.NoError(t, err)
	assert.Zero(t, noRoute.SelectedChannel)
	assert.Equal(t, "below_margin_floor", noRoute.Candidates[1].Blocker)
	// A historical channel test still matches its supplier invoice and usage.
	// Its logged quote was never settled against a user.
	require.NoError(t, model.LOG_DB.Model(&model.Log{}).Where("channel_id = ? AND request_id = ?", channelID, "ob-id").
		Updates(map[string]any{"token_name": model.ChannelTestLogLabel, "content": model.ChannelTestLogLabel}).Error)
	testRows, err := ReconcileSupplierCharges(channelID, keyRef, 1)
	require.NoError(t, err)
	require.Len(t, testRows, 1)
	assert.Equal(t, "request_id", testRows[0].Match)
	require.NotNil(t, testRows[0].OBQuota)
	assert.Zero(t, *testRows[0].OBQuota)
	require.NotNil(t, testRows[0].OBChannelTestQuote)
	assert.Equal(t, 38, *testRows[0].OBChannelTestQuote)
	scope.Groups = nil
	require.NoError(t, ReviewSupplierScope(scope, 1))
	_, err = currentOffer(modelName, channelID, common.GetTimestamp())
	require.ErrorIs(t, err, ErrPricingCostInvalid)
}

func TestSubscriptionOrderReceiptEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, provider, payload string
		want                    *model.PaymentReceipt
	}{
		{"epay", "epay", `{"VerifyStatus":true,"ServiceTradeNo":"trade","TradeStatus":"TRADE_SUCCESS","Money":"9.90"}`, &model.PaymentReceipt{Amount: "9.9", Currency: "CNY"}},
		{"different order", "epay", `{"VerifyStatus":true,"ServiceTradeNo":"another","TradeStatus":"TRADE_SUCCESS","Money":"9.90"}`, nil},
		{"unknown minor units", "stripe", `{"event_type":"checkout.session.completed","amount_total":"1200","currency":"JPY"}`, nil},
		{"creem", "creem", `{"eventType":"checkout.completed","object":{"request_id":"trade","order":{"status":"paid","currency":"usd","amount_paid":330}}}`, &model.PaymentReceipt{Amount: "3.3", Currency: "USD"}},
		{"missing callback", "stripe", "", nil},
		{"wallet", "balance", "charged_quota=100", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := subscriptionOrderReceipt(&model.SubscriptionOrder{TradeNo: "trade", Status: common.TopUpStatusSuccess, Money: 99, PaymentProvider: tc.provider, ProviderPayload: tc.payload})
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestWholeRequestUsesOneEligibleGroup(t *testing.T) {
	d := decimal.NewFromInt
	q := ChannelModelQuote{PublicModel: "m", UpstreamModel: "up", GroupsVerified: true, Dimensions: []ChannelQuoteDimension{{ID: "i", Metric: "input", Unit: "per_million_tokens"}, {ID: "o", Metric: "output", Unit: "per_million_tokens"}},
		Units: map[string]decimal.Decimal{"i": d(2), "o": d(1)}, SettlementGroups: []ChannelSettlementQuote{
			{Group: "a", MultiplierIncluded: true, Costs: map[string]decimal.Decimal{"i": d(9), "o": d(1)}},
			{Group: "b", MultiplierIncluded: true, Costs: map[string]decimal.Decimal{"i": d(1), "o": d(10)}}}}
	input := ChannelPricingInput{ChannelID: 1, Currency: "USD", Models: []ChannelModelQuote{q}}
	result, err := PreviewChannelPricing(input)
	require.NoError(t, err)
	require.NotNil(t, result.Models[0].RequestCost)
	assert.Equal(t, "19", result.Models[0].RequestCost.String())
	assert.Equal(t, "a", result.Models[0].RequestCostGroup)
	delete(q.Units, "o")
	result, err = PreviewChannelPricing(input)
	require.NoError(t, err)
	assert.Nil(t, result.Models[0].RequestCost)
	assert.NotEmpty(t, result.Models[0].BlockedReason)
}

func TestChangedProcurementTermsBlockApprovedPublish(t *testing.T) {
	truncate(t)
	const name = "approved-price-stale-upstream"
	p := approvedManualFixture(t, name)
	require.NoError(t, model.DB.Model(&model.UpstreamModelOffer{}).Where("public_model = ?", name).Update("input_cost", 500).Error)
	require.ErrorIs(t, PublishPricingProposal(p.ID), ErrPricingProposalStale)
	var persisted model.ModelPriceProposal
	require.NoError(t, model.DB.First(&persisted, p.ID).Error)
	assert.Equal(t, model.PricingProposalApproved, persisted.Status)
}

func TestSupplierLedgerReplayAndIncompletePages(t *testing.T) {
	const chID = 93341
	now := common.GetTimestamp()
	var mode atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/api/log/token", r.URL.Path)
		page, _ := strconv.Atoi(r.URL.Query().Get("p"))
		switch {
		case mode.Load() == 1:
			fmt.Fprint(w, `{"success":false}`)
		case mode.Load() == 2:
			fmt.Fprint(w, `{"success":true,"data":{}}`)
		case page == 1 || mode.Load() == 3:
			fmt.Fprintf(w, `{"success":true,"data":{"items":[{"id":77,"created_at":%d,"model_name":"ledger-model","quota":0.000000123456789123}]}}`, now-5)
		default:
			fmt.Fprint(w, `{"success":true,"data":{"items":[]}}`)
		}
	}))
	defer server.Close()
	ch := model.Channel{Id: chID, Key: "ledger-fixture", BaseURL: &server.URL}
	key := supplierKeyRef(ch.Key)
	for _, m := range []int32{1, 2, 3} {
		mode.Store(m)
		pass, err := collectSupplierLedger(context.Background(), &ch, now)
		require.Error(t, err)
		require.False(t, pass.Completed)
		var n int64
		require.NoError(t, model.DB.Model(&model.SupplierLedgerCursor{}).Where("channel_id = ?", chID).Count(&n).Error)
		require.Zero(t, n)
	}
	mode.Store(0)
	// The initial fetch covers a week. A six-day-old OB-only request still
	// belongs to this reconciliation even though the next pass overlaps one day.
	proof := model.NewLogOther()
	proof.SetAdmin("supplier_key_ref", key)
	require.NoError(t, model.LOG_DB.Create(&model.Log{Type: model.LogTypeConsume, CreatedAt: now - 6*86400, ChannelId: chID, RequestId: "backfill-ob", UpstreamRequestId: "backfill-supplier", Other: proof.JSONString()}).Error)
	pass, err := collectSupplierLedger(context.Background(), &ch, now)
	require.NoError(t, err)
	require.True(t, pass.Completed)
	require.EqualValues(t, 1, pass.Unbilled)
	pass, err = collectSupplierLedger(context.Background(), &ch, now+300)
	require.NoError(t, err)
	require.False(t, pass.Completed)
	require.NoError(t, model.AdvanceSupplierLedgerCursor(context.Background(), chID, key, now-100))
	var cursor model.SupplierLedgerCursor
	require.NoError(t, model.DB.Where("channel_id = ? AND key_ref = ?", chID, key).First(&cursor).Error)
	require.Equal(t, now, cursor.Through)
	lines, err := ReconcileSupplierCharges(chID, key, 77)
	require.NoError(t, err)
	require.Len(t, lines, 1)
	assert.Equal(t, "0.000000123456789123", lines[0].Line.SupplierQuota)
	assert.Nil(t, lines[0].Line.CacheReadTokens)
}

func TestPricingRefreshRetainsOnlyFreshBaselines(t *testing.T) {
	truncate(t)
	t.Setenv("PRICING_OFFER_SYNC_INTERVAL_MINUTES", "480")
	t.Setenv("PRICING_OFFER_TTL_MINUTES", "")
	const name = "cycle-test"
	const first, second = 91061, 91062
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/pricing", r.URL.Path)
		_, _ = w.Write([]byte(`{"success":true,"group_ratio":{"default":1},"data":[{"model_name":"cycle-test","model_ratio":1,"completion_ratio":1,"enable_groups":["default"]}]}`))
	}))
	defer good.Close()
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer bad.Close()
	now := common.GetTimestamp()
	for id, url := range map[int]string{first: good.URL, second: bad.URL} {
		channel := model.Channel{Id: id, Key: "test", BaseURL: common.GetPointer(url), Models: name, Status: common.ChannelStatusEnabled}
		require.NoError(t, model.DB.Create(&channel).Error)
	}
	stale := model.SupplierCatalog{ChannelID: second, KeyRef: supplierKeyRef("test"), ObservedAt: now - 10*3600, ExpiresAt: now + 16*3600, Payload: `{"success":true,"data":[{"model_name":"cycle-test"}]}`}
	require.NoError(t, model.DB.Create(&stale).Error)
	saved := costRoutes
	t.Cleanup(func() { costRoutes = saved })
	costRoutes = CostRoutePolicy{ExpiresAt: now + 3600, Profiles: []CostRouteProfile{{ModelFailoverDrill: ModelFailoverDrill{Candidates: []DrillCandidate{{ChannelID: first}, {ChannelID: second}, {ChannelID: first}}}}}}
	result, err := RunPricingOfferSync(context.Background(), nil, "scheduled")
	require.ErrorContains(t, err, strconv.Itoa(second))
	require.Len(t, result.Channels, 2)
	require.Equal(t, 1, result.Catalogs)
	run, err := model.LatestPricingSyncRun()
	require.NoError(t, err)
	require.Equal(t, "partial", run.Status)
	for _, id := range []int{first, second} {
		view, err := ReadSupplierCatalog(id, stale.KeyRef, name)
		require.NoError(t, err)
		if id == first {
			require.NotEqual(t, "expired", view.Status)
			require.GreaterOrEqual(t, view.CollectedAt, now)
		} else {
			require.Equal(t, "expired", view.Status)
			require.Equal(t, stale.ID, view.ID)
			require.Equal(t, stale.ObservedAt, view.CollectedAt)
			require.Empty(t, view.VerifiedGroups)
		}
	}
}

func TestSyncOnlyPreviewsDespiteLegacyAutoPublishSetting(t *testing.T) {
	truncate(t)
	t.Setenv("PRICING_AUTO_PUBLISH", "true")
	name := "review-only-sync"
	qaSeedOffers(t, qaOffer(1, name, 1, 2))
	require.NoError(t, ValidateAndUpsertPricePolicy(qaPolicy(name, "default", 1, 0, 3500, 2000, 0, 0)))
	before, err := model.GetModelPricingSnapshot([]string{name})
	require.NoError(t, err)
	var result PricingOfferSyncResult
	require.NoError(t, CompletePricingOfferSync(context.Background(), &result))
	require.Equal(t, 1, result.CreatedProposals)
	after, err := model.GetModelPricingSnapshot([]string{name})
	require.NoError(t, err)
	assert.Equal(t, before.Entries[0].Version, after.Entries[0].Version)
	var proposal model.ModelPriceProposal
	require.NoError(t, model.DB.Where("public_model = ?", name).First(&proposal).Error)
	assert.Equal(t, model.PricingProposalPending, proposal.Status)
}

func TestFixedSupplierQuoteKeepsItsUnitAndCurrency(t *testing.T) {
	view := CatalogObservation{Status: "verified", VerifiedGroups: []SupplierGroupTerm{{Group: "retail", Basis: "included"}}, Prices: []upstreamPriceItem{{QuotaType: 1, ModelPrice: 0.25, Currency: "USD"}}, GroupRatio: map[string]float64{"retail": 2}}
	result := EstimateSupplierText(view, nil, false, nil)
	require.NotNil(t, result.USD)
	assert.Equal(t, "0.25", result.USD.String())
	view.Currency = "CNY"
	blocked := EstimateSupplierText(view, nil, false, nil)
	assert.Nil(t, blocked.USD)
	assert.Equal(t, "currency_requires_conversion", blocked.Status)
}

func TestMultiKeyCatalogObservesEveryEnabledCredential(t *testing.T) {
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
		fmt.Fprint(w, `{"success":true,"data":[]}`)
	}))
	defer server.Close()
	channel := model.Channel{Id: 94211, Key: "a\nb\nc\na", BaseURL: &server.URL}
	channel.ChannelInfo.IsMultiKey = true
	channel.ChannelInfo.MultiKeyStatusList = map[int]int{1: common.ChannelStatusManuallyDisabled}
	offers, _, err := fetchPricingOffersForChannel(context.Background(), &channel)
	require.NoError(t, err)
	assert.Empty(t, offers)
	assert.Equal(t, []string{"Bearer a", "Bearer c"}, seen)
	var n int64
	require.NoError(t, model.DB.Model(&model.SupplierCatalog{}).Where("channel_id = ?", channel.Id).Count(&n).Error)
	assert.EqualValues(t, 2, n)
}

func TestSupplierModelGroupOverridesGenericRate(t *testing.T) {
	base, override := 1.0, 0.72
	view := CatalogObservation{GroupRatio: map[string]float64{"enterprise": base}, ResolvedGroupPricing: map[string]supplierResolvedGroup{"enterprise": {Base: &base, ModelOverride: &override, Resolved: &override}}}
	_, ok := (SupplierGroupTerm{Group: "enterprise", Basis: "group_ratio"}).multiplier(view)
	assert.False(t, ok)
	value, ok := (SupplierGroupTerm{Group: "enterprise", Basis: "resolved_base_group_ratio"}).multiplier(view)
	require.True(t, ok)
	assert.Equal(t, override, value)
}

func TestReadSupplierCatalogUsesReferencePricingModels(t *testing.T) {
	const channelID = 98199
	keyRef := supplierKeyRef("dddai-economy-key")
	now := common.GetTimestamp()
	raw := `{
		"success": true,
		"group_ratio": {"economy": 1, "default": 1, "premium": 1},
		"reference_pricing": {
			"models": {
				"claude-haiku-4-5": {
					"economy": {"base_group_ratio": 1, "model_group_ratio": 0.25, "resolved_base_group_ratio": 0.25},
					"premium": {"base_group_ratio": 1, "model_group_ratio": 1.2, "resolved_base_group_ratio": 1.2}
				}
			}
		},
		"data": [{
			"model_name": "claude-haiku-4-5",
			"quota_type": 0,
			"model_ratio": 0.5,
			"completion_ratio": 5,
			"cache_ratio": 0.1,
			"cache_creation_ratio": 2,
			"enable_groups": ["economy", "premium"]
		}]
	}`
	require.NoError(t, model.PutSupplierCatalog(channelID, keyRef, now+7200, json.RawMessage(raw)))

	view, err := ReadSupplierCatalog(channelID, keyRef, "claude-haiku-4-5")
	require.NoError(t, err)
	require.NotNil(t, view.ResolvedGroupPricing["economy"].Resolved)
	assert.Equal(t, 0.25, *view.ResolvedGroupPricing["economy"].Resolved)

	// Top-level group_ratio=1 must be rejected when resolved_base_group_ratio=0.25 differs
	err = ReviewSupplierScope(SupplierScopeReview{
		ChannelID:     channelID,
		KeyRef:        keyRef,
		UpstreamModel: "claude-haiku-4-5",
		CatalogDigest: view.Digest,
		Evidence:      "ob-economy fixed key",
		ExpiresAt:     now + 3600,
		Groups:        []SupplierGroupTerm{{Group: "economy", Basis: "group_ratio"}},
	}, 1)
	require.Error(t, err)

	require.NoError(t, ReviewSupplierScope(SupplierScopeReview{
		ChannelID:     channelID,
		KeyRef:        keyRef,
		UpstreamModel: "claude-haiku-4-5",
		CatalogDigest: view.Digest,
		Evidence:      "ob-economy fixed key",
		ExpiresAt:     now + 3600,
		Groups:        []SupplierGroupTerm{{Group: "economy", Basis: "resolved_base_group_ratio"}},
	}, 1))

	verified, err := ReadSupplierCatalog(channelID, keyRef, "claude-haiku-4-5")
	require.NoError(t, err)
	assert.Equal(t, "verified", verified.Status)

	est := EstimateSupplierText(verified, &dto.Usage{PromptTokens: 1000, CompletionTokens: 200}, false, nil)
	assert.Equal(t, "estimated", est.Status)
	require.NotNil(t, est.USD)
	// Base: (1000 * $1 + 200 * $5) / 1M = $0.002; discounted by 0.25x = $0.0005
	assert.InDelta(t, 0.0005, est.USD.InexactFloat64(), 1e-9)
}

func TestReadSupplierCatalogIgnoresPricingVersionChurnAndSanitizesCC12h(t *testing.T) {
	const channelID = 98200
	keyRef := supplierKeyRef("dddai-gpt-key")
	now := common.GetTimestamp()
	makeCatalog := func(pricingVersion string) string {
		return fmt.Sprintf(`{
			"success": true,
			"group_ratio": {"economy": 1},
			"reference_pricing": {
				"models": {
					"gpt-6-sol": {
						"economy": {"base_group_ratio": 1, "model_group_ratio": 0.15, "resolved_base_group_ratio": 0.15}
					}
				}
			},
			"data": [{
				"model_name": "gpt-6-sol",
				"quota_type": 0,
				"billing_mode": "tiered_expr",
				"billing_expr": "len <= 272000 ? tier(\"0_272k\", p * 2 + cr * 0.2 + cc * 2.5 + cc12h * 5 + c * 10) : tier(\"272k_plus\", p * 4 + cr * 0.4 + cc * 5 + cc12h * 10 + c * 15)",
				"pricing_version": %q,
				"enable_groups": ["economy"]
			}]
		}`, pricingVersion)
	}

	require.NoError(t, model.PutSupplierCatalog(channelID, keyRef, now+7200, json.RawMessage(makeCatalog("v1-hash"))))
	v1, err := ReadSupplierCatalog(channelID, keyRef, "gpt-6-sol")
	require.NoError(t, err)

	inCost, outCost, crCost, err := normalizedUpstreamTokenCosts(v1.Prices[0])
	require.NoError(t, err)
	assert.Equal(t, 2.0, inCost)
	assert.Equal(t, 10.0, outCost)
	assert.Equal(t, 0.2, crCost)

	require.NoError(t, ReviewSupplierScope(SupplierScopeReview{
		ChannelID:     channelID,
		KeyRef:        keyRef,
		UpstreamModel: "gpt-6-sol",
		CatalogDigest: v1.Digest,
		Evidence:      "ob-economy fixed key",
		ExpiresAt:     now + 3600,
		Groups:        []SupplierGroupTerm{{Group: "economy", Basis: "resolved_base_group_ratio"}},
	}, 1))

	// Upstream drops or rotates pricing_version without changing rates -> scope stays verified
	require.NoError(t, model.PutSupplierCatalog(channelID, keyRef, now+7200, json.RawMessage(makeCatalog(""))))
	v2, err := ReadSupplierCatalog(channelID, keyRef, "gpt-6-sol")
	require.NoError(t, err)
	assert.Equal(t, v1.Digest, v2.Digest)
	assert.Equal(t, "verified", v2.Status)

	est := EstimateSupplierText(v2, &dto.Usage{PromptTokens: 1000, CompletionTokens: 100}, false, nil)
	assert.Equal(t, "estimated", est.Status)
	require.NotNil(t, est.USD)
	// Base: (1000 * $2 + 100 * $10) / 1M = $0.003; discounted by 0.15x = $0.00045
	assert.InDelta(t, 0.00045, est.USD.InexactFloat64(), 1e-9)
}

func TestImportSupplierWindowUnpaginatedTokenFeed(t *testing.T) {
	const channel = 98201
	var mode atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var items []map[string]any
		switch mode.Load() {
		case 0:
			// Short unpaginated array (< pricingCalibrationPageSize) repeated on every ?p=
			items = []map[string]any{
				{"id": 1, "type": 2, "request_id": "unpag-1", "created_at": 110, "model_name": "claude-haiku-4-5", "prompt_tokens": 10, "completion_tokens": 2, "quota": 5, "other": `{"cache_tokens":0}`},
				{"id": 2, "type": 2, "request_id": "unpag-2", "created_at": 105, "model_name": "claude-haiku-4-5", "prompt_tokens": 8, "completion_tokens": 1, "quota": 4, "other": `{"cache_tokens":0}`},
			}
		case 1:
			// Full cap (>= pricingCalibrationPageSize) all inside window -> must reject as potentially truncated
			for i := 1; i <= pricingCalibrationPageSize; i++ {
				items = append(items, map[string]any{
					"id": i, "type": 2, "request_id": fmt.Sprintf("trunc-%d", i), "created_at": 110,
					"model_name": "claude-haiku-4-5", "prompt_tokens": 10, "completion_tokens": 1, "quota": 2, "other": `{"cache_tokens":0}`,
				})
			}
		case 2:
			// Full cap (>= pricingCalibrationPageSize) extending before `since` -> complete window, must succeed
			for i := 1; i <= pricingCalibrationPageSize; i++ {
				ts := int64(110)
				if i == pricingCalibrationPageSize {
					ts = 80 // older than since=100
				}
				items = append(items, map[string]any{
					"id": i, "type": 2, "request_id": fmt.Sprintf("full-%d", i), "created_at": ts,
					"model_name": "claude-haiku-4-5", "prompt_tokens": 10, "completion_tokens": 1, "quota": 2, "other": `{"cache_tokens":0}`,
				})
			}
		}
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": items}))
	}))
	defer server.Close()

	ctx := context.Background()
	base := "http://api.dddai.dev"
	ch := &model.Channel{Id: channel, Key: "unpag-fixture", BaseURL: &base}
	makeClient := func() *upstreamUsageLogClient {
		client, err := newUpstreamUsageLogClient(ctx, ch)
		require.NoError(t, err)
		dialer := net.Dialer{}
		client.client = &http.Client{Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, server.Listener.Addr().String())
			},
		}}
		return client
	}

	require.NoError(t, importSupplierWindow(ctx, makeClient(), channel, 100, 120))
	var count int64
	require.NoError(t, model.DB.Model(&model.SupplierCharge{}).Where("channel_id = ?", channel).Count(&count).Error)
	assert.EqualValues(t, 2, count)

	mode.Store(1)
	require.ErrorContains(t, importSupplierWindow(ctx, makeClient(), channel, 100, 120), "truncated")

	mode.Store(2)
	require.NoError(t, importSupplierWindow(ctx, makeClient(), channel, 100, 120))
}

func TestSupplierSettlementReimportAndCalibration(t *testing.T) {
	const channel = 98154
	key := supplierKeyRef("fixture")
	const invoice = `{"id":123,"request_id":"provider-settlement-sample","created_at":200,"model_name":"fixture","group":"default","quota":2,"prompt_tokens":4389,"completion_tokens":7,"cache_read_tokens":4224}`
	var legacy upstreamUsageLogRecord
	require.NoError(t, common.UnmarshalJsonStr(invoice, &legacy))
	legacy.KeyRef = key
	require.NoError(t, storeSupplierUsage(channel, []upstreamUsageLogRecord{legacy}))
	initial, err := ReconcileSupplierCharges(channel, key, 123)
	require.NoError(t, err)
	require.Len(t, initial, 1)
	assert.Empty(t, initial[0].Settlements)

	const terms = `{"group_ratio":0.23,"quota_per_unit_snapshot":500000,"quota_consumption_factor":0.14705882352941177,"matched_tier":"standard","billing_source":"wallet","irrelevant":"unrelated"}`
	for _, wrapped := range []bool{true, false} {
		payload := terms
		if wrapped {
			payload = strconv.Quote(terms)
		}
		var observed upstreamUsageLogRecord
		require.NoError(t, common.UnmarshalJsonStr(invoice[:len(invoice)-1]+`,"other":`+payload+"}", &observed))
		observed.KeyRef = key
		require.NoError(t, storeSupplierUsage(channel, []upstreamUsageLogRecord{observed}))
	}
	result, err := ReconcileSupplierCharges(channel, key, 123)
	require.NoError(t, err)
	require.Len(t, result, 1)
	assert.Equal(t, initial[0].Line.ID, result[0].Line.ID)
	require.Len(t, result[0].Settlements, 1)
	seen := result[0].Settlements[0].Terms
	assert.Equal(t, "0.14705882352941177", seen.ConsumptionFactor.String())
	assert.Equal(t, "500000", seen.QuotaPerUnit.String())
	assert.Equal(t, "0.23", seen.GroupRatio.String())
	offer := map[string]model.UpstreamModelOffer{"fixture": {PublicModel: "fixture", InputCost: 0.2, OutputCost: 1.2, CacheReadCost: 0.02}}
	legacy.Settlement = &seen
	samples, skipped := buildCalibrationSamples([]upstreamUsageLogRecord{legacy}, offer, 999)
	assert.Empty(t, samples)
	assert.Equal(t, 1, skipped)
	seen.ConsumptionFactor = "1"
	samples, skipped = buildCalibrationSamples([]upstreamUsageLogRecord{legacy}, offer, 999)
	require.Len(t, samples, 1)
	assert.Zero(t, skipped)
	assert.InDelta(t, 0.000004, samples[0].BilledUSD, 1e-14)
	require.NoError(t, storeSupplierUsage(channel, []upstreamUsageLogRecord{legacy}))
	result, err = ReconcileSupplierCharges(channel, key, 123)
	require.NoError(t, err)
	require.Len(t, result, 1)
	assert.Equal(t, "settlement_revision_requires_review", result[0].Match)
	require.Len(t, result[0].Settlements, 2)
	assert.Equal(t, "2", result[0].Line.SupplierQuota)
}

func TestSupplierRequestIdentityAcrossWindowsAndPageDrift(t *testing.T) {
	const channel = 98162
	const name = "ledger-fixture-model"
	var phase atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("p"))
		var items []map[string]any
		add := func(position int, req string, tokens int) {
			items = append(items, map[string]any{"id": position, "type": 2, "request_id": req, "created_at": 103, "model_name": name, "prompt_tokens": tokens, "completion_tokens": 5, "quota": 1, "other": `{"cache_tokens":0}`})
		}
		switch phase.Load() {
		case 0:
			if page == 1 {
				add(41, "one", 14)
			}
			if page == 2 {
				add(42, "one", 14)
				add(43, "two", 7)
			}
		case 1:
			if page == 1 {
				add(1, "two", 7)
				add(2, "one", 14)
			}
		case 2:
			if page == 1 {
				add(1, "", 14)
			}
		case 3:
			if page == 1 {
				add(1, "one", 15)
			}
		}
		if items == nil {
			items = []map[string]any{}
		}
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{"items": items}}))
	}))
	defer server.Close()
	ctx := context.Background()
	base := "http://api.dddai.dev"
	ch := &model.Channel{Id: channel, Key: "fixture", BaseURL: &base}
	client, err := newUpstreamUsageLogClient(ctx, ch)
	require.NoError(t, err)
	dialer := net.Dialer{}
	tr := &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, server.Listener.Addr().String())
	}}
	defer tr.CloseIdleConnections()
	client.client = &http.Client{Transport: tr}
	key := supplierKeyRef(ch.Key)
	require.ErrorContains(t, importSupplierWindow(ctx, client, channel, 100, 120), "overlapping")
	phase.Store(1)
	require.NoError(t, importSupplierWindow(ctx, client, channel, 90, 120))
	var lines []model.SupplierCharge
	require.NoError(t, model.DB.Where("channel_id = ?", channel).Order("request_id").Find(&lines).Error)
	require.Len(t, lines, 2)
	r := lines[0]
	require.Equal(t, "one", r.RequestID)
	require.Greater(t, r.LineID, int64(43))
	require.Less(t, r.LineID, int64(1<<53))
	other := model.NewLogOther()
	other.SetAdmin("supplier_key_ref", key)
	other.SetPublic("cache_tokens", 0)
	require.NoError(t, model.LOG_DB.Create(&model.Log{RequestId: "local-one", UpstreamRequestId: "one", ChannelId: channel, Type: model.LogTypeConsume, PromptTokens: 9, CompletionTokens: 1, Quota: 1, Other: other.JSONString()}).Error)
	result, err := ReconcileSupplierCharges(channel, key, r.LineID)
	require.NoError(t, err)
	require.Len(t, result, 1)
	assert.Equal(t, "request_id", result[0].Match)
	assert.Equal(t, "mismatch", result[0].UsageCheck)
	require.NotNil(t, result[0].OBPromptTokens)
	require.Equal(t, 9, *result[0].OBPromptTokens)
	require.NotNil(t, result[0].OBCompletionTokens)
	require.Equal(t, 1, *result[0].OBCompletionTokens)
	require.NotNil(t, result[0].OBCacheReadTokens)
	require.Zero(t, *result[0].OBCacheReadTokens)
	count, err := unmatchedSupplierLines(ctx, channel, key, 90, 120)
	require.NoError(t, err)
	assert.EqualValues(t, 2, count)
	phase.Store(2)
	require.ErrorContains(t, importSupplierWindow(ctx, client, channel, 90, 120), "lacks an id")
	phase.Store(3)
	require.NoError(t, importSupplierWindow(ctx, client, channel, 90, 120))
	result, err = ReconcileSupplierCharges(channel, key, r.LineID)
	require.NoError(t, err)
	require.Len(t, result, 2)
	assert.Equal(t, "supplier_revision_requires_review", result[0].Match)
}

func TestHistoricalDisplayLineCannotCertifySameChargeTwice(t *testing.T) {
	const channel = 98163
	const request = "overlap-legacy"
	key := supplierKeyRef("fixture")
	entry := upstreamUsageLogRecord{ID: 1, RequestID: request, KeyRef: key, CreatedAt: 10, OriginalQuota: "1"}
	require.NoError(t, storeSupplierUsage(channel, []upstreamUsageLogRecord{entry}))
	entry.ID = supplierRequestLineID(request)
	require.NoError(t, storeSupplierUsage(channel, []upstreamUsageLogRecord{entry}))
	other := model.NewLogOther()
	other.SetAdmin("supplier_key_ref", key)
	require.NoError(t, model.LOG_DB.Create(&model.Log{Type: model.LogTypeConsume, ChannelId: channel, RequestId: "local-legacy", UpstreamRequestId: request, Other: other.JSONString()}).Error)
	for _, id := range []int64{1, entry.ID} {
		r, err := ReconcileSupplierCharges(channel, key, id)
		require.NoError(t, err)
		require.Len(t, r, 1)
		require.Equal(t, "multiple_invoice_lines_require_review", r[0].Match)
	}
	n, err := unmatchedSupplierLines(context.Background(), channel, key, 1, 50)
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
}

func TestSupplierTokenComparisonsKeepMissingCacheUnknown(t *testing.T) {
	p, c, cache := 14.0, 5.0, 0.0
	log := model.Log{Type: model.LogTypeConsume, PromptTokens: 14, CompletionTokens: 5, Other: `{"cache_tokens":0}`}
	assert.Equal(t, "matched", supplierUsageCheck(&p, &c, &cache, log))
	assert.Equal(t, "incomplete", supplierUsageCheck(&p, &c, nil, log))
	log.Other = `{}`
	assert.Equal(t, "incomplete", supplierUsageCheck(&p, &c, &cache, log))
	log.Other = `{"cache_tokens":7}`
	assert.Equal(t, "mismatch", supplierUsageCheck(&p, &c, &cache, log))
}

func TestPlanAccessUsesActualModelGroups(t *testing.T) {
	configureRequestAutoGroupsTest(t)
	routes := []ModelSalesGroup{{Group: "campus-audit"}, {Group: "faculty-audit"}}
	s, g := PlanModelAccess("", routes)
	require.Equal(t, "depends_on_user_group", s)
	require.Empty(t, g)
	s, g = PlanModelAccess("faculty-audit", routes)
	require.Equal(t, "eligible", s)
	require.Equal(t, []string{"faculty-audit"}, g)
	s, g = PlanModelAccess("other-audit", routes)
	require.Equal(t, "unavailable", s)
	require.Empty(t, g)
	s, _ = PlanModelAccess("", nil)
	require.Equal(t, "unavailable", s)
	s, g = PlanModelAccess("faculty-audit", []ModelSalesGroup{{Group: "vip"}, {Group: "inaccessible-audit"}})
	require.Equal(t, "eligible", s)
	require.Equal(t, []string{"vip"}, g)
}

func TestCatalogOrderDoesNotChangeProcurementScope(t *testing.T) {
	const channel = 98164
	key := supplierKeyRef("order-credential")
	a := `{"auto_groups":["a","b"],"data":[{"model_name":"x","enable_groups":["b","a"]},{"model_name":"y"}],"media":{"amount":0.100000000000000001}}`
	b := `{"data":[{"model_name":"y"},{"enable_groups":["a","b"],"model_name":"x"}],"auto_groups":["a","b"],"media":{"amount":0.100000000000000001}}`
	require.True(t, sameSupplierQuotes(a, b))
	require.False(t, sameSupplierQuotes(a, strings.Replace(b, `"auto_groups":["a","b"]`, `"auto_groups":["b","a"]`, 1)))
	require.False(t, sameSupplierQuotes(a, strings.Replace(b, "000001", "000002", 1)))
	put := func(raw string) string {
		require.NoError(t, model.PutSupplierCatalog(channel, key, common.GetTimestamp()+7200, json.RawMessage(raw)))
		view, e := ReadSupplierCatalog(channel, key, "x")
		require.NoError(t, e)
		return view.Digest
	}
	first := put(a)
	require.NotEmpty(t, first)
	require.Equal(t, first, put(b))
	require.NotEqual(t, first, put(strings.Replace(b, `"auto_groups":["a","b"]`, `"auto_groups":["b","a"]`, 1)))
}

func TestOutboundLedgerDetectsOnlyScopedMissingInvoices(t *testing.T) {
	const channel = 98165
	key := supplierKeyRef("scope-A")
	other := model.NewLogOther()
	other.SetAdmin("supplier_key_ref", key)
	for i, id := range []string{"has-invoice", "wrong-key-invoice", ""} {
		require.NoError(t, model.LOG_DB.Create(&model.Log{Type: model.LogTypeConsume, ChannelId: channel, CreatedAt: 20, RequestId: fmt.Sprintf("scoped-%d", i), UpstreamRequestId: id, Other: other.JSONString()}).Error)
	}
	require.NoError(t, model.LOG_DB.Create(&model.Log{Type: model.LogTypeConsume, ChannelId: channel, CreatedAt: 20, RequestId: "legacy-unscoped", UpstreamRequestId: "unknown-scope"}).Error)
	require.NoError(t, storeSupplierUsage(channel, []upstreamUsageLogRecord{
		{ID: 1, RequestID: "has-invoice", KeyRef: key, CreatedAt: 21, OriginalQuota: "1"},
		{ID: 2, RequestID: "wrong-key-invoice", KeyRef: supplierKeyRef("scope-B"), CreatedAt: 21, OriginalQuota: "1"},
	}))
	n, err := supplierRequestsWithoutInvoices(context.Background(), channel, key, 10, 30)
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
}

func TestStableSupplierInvoiceReferences(t *testing.T) {
	for _, host := range []string{"kuaipao.ai", "dddai.dev", "api.dddai.dev", "example.test"} {
		t.Run(host, func(t *testing.T) {
			c := upstreamUsageLogClient{endpoint: &url.URL{Scheme: "https", Host: host, Path: defaultUpstreamUsageLogPath}, key: "test"}
			rows := []upstreamUsageLogRecord{{ID: 1, RequestID: "a"}, {ID: 1, RequestID: "b"}, {ID: 88, RequestID: "a"}, {ID: 3}}
			c.identifyRows(rows)
			if host == "example.test" {
				require.EqualValues(t, 1, rows[0].ID)
				require.EqualValues(t, 88, rows[2].ID)
				return
			}
			require.Positive(t, rows[0].ID)
			require.NotEqual(t, rows[0].ID, rows[1].ID)
			require.Equal(t, rows[0].ID, rows[2].ID)
			require.Zero(t, rows[3].ID)
		})
	}
}

func TestSupplierLedgerOptInWhileIsolated(t *testing.T) {
	for _, c := range []struct {
		status int
		source string
		want   bool
	}{
		{common.ChannelStatusEnabled, "", true},
		{common.ChannelStatusManuallyDisabled, "", false},
		{common.ChannelStatusManuallyDisabled, "token_api", true},
		{common.ChannelStatusManuallyDisabled, "krill_web", true},
		{common.ChannelStatusAutoDisabled, "token_api", false},
	} {
		setting := fmt.Sprintf(`{"supplier_ledger_source":%q}`, c.source)
		require.Equal(t, c.want, shouldCollectSupplierLedger(&model.Channel{Status: c.status, Setting: &setting}))
	}
}

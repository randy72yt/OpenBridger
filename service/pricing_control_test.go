package service

import (
	"context"
	"os"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestPricingControlDatabaseMatrix(t *testing.T) {
	for _, dialect := range []struct {
		name   string
		env    string
		dbType common.DatabaseType
		openDB func(string) gorm.Dialector
	}{
		{name: "mysql", env: "TEST_MYSQL_DSN", dbType: common.DatabaseTypeMySQL, openDB: func(dsn string) gorm.Dialector { return mysql.Open(dsn) }},
		{name: "postgres", env: "TEST_POSTGRES_DSN", dbType: common.DatabaseTypePostgreSQL, openDB: func(dsn string) gorm.Dialector { return postgres.Open(dsn) }},
	} {
		t.Run(dialect.name, func(t *testing.T) {
			dsn := os.Getenv(dialect.env)
			if dsn == "" {
				t.Skip("set " + dialect.env + " to run this database")
			}
			database, err := gorm.Open(dialect.openDB(dsn), &gorm.Config{})
			require.NoError(t, err)
			previousDB := model.DB
			previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
			model.DB = database
			common.SetDatabaseTypes(dialect.dbType, dialect.dbType)
			// 共享的持久库：先清 pricing 相关表，防御同包其他测试留下的
			// 策略/提案（否则 RecalculatePricingProposals 的计数会数到它们）。
			clearPricingTables(database)
			t.Cleanup(func() {
				clearPricingTables(database)
				model.DB = previousDB
				common.SetDatabaseTypes(previousMain, previousLog)
				sqlDB, closeErr := database.DB()
				if closeErr == nil {
					require.NoError(t, sqlDB.Close())
				}
			})

			models := []any{
				&model.Option{}, &model.Channel{}, &model.UpstreamModelOffer{}, &model.UpstreamCostSnapshot{},
				&model.UpstreamCostCalibration{}, &model.SupplierCatalog{}, &model.SupplierScope{}, &model.SupplierCharge{}, &model.SupplierChargeSettlement{}, &model.SupplierLedgerCursor{},
				&model.ModelPricePolicy{}, &model.ModelPriceProposal{},
			}
			require.NoError(t, database.AutoMigrate(models...))
			require.NoError(t, database.AutoMigrate(models...))
			now := common.GetTimestamp()
			groupRatio := 1.0
			require.NoError(t, ValidateAndImportPricingOffers([]model.UpstreamModelOffer{{
				ChannelID: 101, UpstreamModel: "matrix-upstream", PublicModel: "matrix-public",
				InputCost: 1.25, OutputCost: 6.25, Currency: "USD", SourceType: "test",
				UpstreamGroupRatio: &groupRatio, CollectedAt: now, ExpiresAt: now + 3600, Enabled: true,
			}}))
			require.NoError(t, ValidateAndUpsertPricePolicy(&model.ModelPricePolicy{
				PublicModel: "matrix-public", ServiceTier: "default", PrimaryChannelID: 101,
				TargetMarginBPS: 3500, MinimumMarginBPS: 2000, OverheadBPS: 500, Enabled: true,
			}))
			created, err := RecalculatePricingProposals(context.Background())
			require.NoError(t, err)
			assert.Equal(t, 1, created)
		})
	}
}

func TestPricingControlImportRecalculateAndPublish(t *testing.T) {
	truncate(t)
	now := common.GetTimestamp()
	groupRatio := 1.0
	offers := []model.UpstreamModelOffer{
		{
			ChannelID: 1, UpstreamModel: "provider-model", PublicModel: "pricing-control-model",
			InputCost: 1, OutputCost: 5, CacheReadCost: 0.1, Currency: "usd",
			SourceType: "api", SourceVersion: "primary-v1", SuccessRateBPS: 9950,
			UpstreamGroupRatio: &groupRatio, CollectedAt: now, ExpiresAt: now + 3600, Enabled: true,
		},
		{
			ChannelID: 2, UpstreamModel: "provider-model", PublicModel: "pricing-control-model",
			InputCost: 2, OutputCost: 10, CacheReadCost: 0.2, Currency: "USD",
			SourceType: "api", SourceVersion: "backup-v1", SuccessRateBPS: 9900,
			UpstreamGroupRatio: &groupRatio, CollectedAt: now, ExpiresAt: now + 3600, Enabled: true,
		},
	}
	require.NoError(t, ValidateAndImportPricingOffers(offers))

	var snapshotCount int64
	require.NoError(t, model.DB.Model(&model.UpstreamCostSnapshot{}).Count(&snapshotCount).Error)
	assert.Equal(t, int64(2), snapshotCount)

	policy := &model.ModelPricePolicy{
		PublicModel: "pricing-control-model", ServiceTier: "default",
		PrimaryChannelID: 1, BackupChannelID: 2,
		TargetMarginBPS: 3500, MinimumMarginBPS: 2000, OverheadBPS: 500,
		FallbackProbabilityBPS: 1000, Enabled: true,
	}
	require.NoError(t, ValidateAndUpsertPricePolicy(policy))

	created, err := RecalculatePricingProposals(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, created)

	proposals, err := model.ListModelPriceProposals(model.PricingProposalPending)
	require.NoError(t, err)
	require.Len(t, proposals, 1)
	proposal := proposals[0]
	assert.InDelta(t, 1.05, proposal.ExpectedInputCost, 0.00000001)
	assert.InDelta(t, 5.25, proposal.ExpectedOutputCost, 0.00000001)
	assert.InDelta(t, 1.61538462, proposal.ProposedInputPrice, 0.00000001)
	assert.InDelta(t, 8.07692308, proposal.ProposedOutputPrice, 0.00000001)
	assert.Equal(t, 3500, proposal.ExpectedMarginBPS)

	require.NoError(t, ApprovePricingProposal(proposal.ID, 1))
	require.NoError(t, PublishPricingProposal(proposal.ID))
	assert.ErrorIs(t, PublishPricingProposal(proposal.ID), ErrPricingProposalState)

	pricing, err := model.GetModelPricingSnapshot([]string{"pricing-control-model"})
	require.NoError(t, err)
	require.Len(t, pricing.Entries, 1)
	assert.Equal(t, "tiered_expr", pricing.Entries[0].Configured["billing_setting.billing_mode"])
	assert.Equal(t, `tier("base", p * 1.61538462 + c * 8.07692308)`, pricing.Entries[0].Configured["billing_setting.billing_expr"])

	created, err = RecalculatePricingProposals(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, created)
	reviews, err := ListPricingProposalReviews(model.PricingProposalPending)
	require.NoError(t, err)
	require.Len(t, reviews, 1)
	require.NotNil(t, reviews[0].CurrentInputPrice)
	require.NotNil(t, reviews[0].CurrentOutputPrice)
	assert.InDelta(t, proposal.ProposedInputPrice, *reviews[0].CurrentInputPrice, 0.00000001)
	assert.InDelta(t, proposal.ProposedOutputPrice, *reviews[0].CurrentOutputPrice, 0.00000001)
	assert.Equal(t, 0, *reviews[0].InputPriceChangeBPS)
	assert.Equal(t, 0, *reviews[0].OutputPriceChangeBPS)
	assert.Equal(t, -3000, reviews[0].WorstMarginBPS)
	assert.False(t, reviews[0].PricingChanged)
}

func TestPricingManualPublishPreservesLiveRules(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pricing model.PricingValues
		want    string
	}{
		{
			name: "cache and context tiers",
			pricing: model.PricingValues{
				"billing_setting.billing_mode": "tiered_expr",
				"billing_setting.billing_expr": `(len <= 272000 ? tier("standard", p * 0.12 + c * 0.72 + cr * 0.012 + cc * 0.15) : tier("long_context", p * 0.24 + c * 1.08 + cr * 0.024 + cc * 0.3)) * (param("service_tier") == "fast" ? 2 : 1)`,
			},
		},
		{
			name: "legacy cache ratio",
			pricing: model.PricingValues{
				"ModelRatio": 1.0, "CacheRatio": 0.1, "CreateCacheRatio": 1.25,
			},
		},
		{
			name:    "fixed price",
			pricing: model.PricingValues{"ModelPrice": 0.25},
		},
		{
			name: "ordinary named tier",
			pricing: model.PricingValues{
				"billing_setting.billing_mode": "tiered_expr",
				"billing_setting.billing_expr": `tier("standard", p * 1 + c * 2)`,
			},
			want: `tier("standard", p * 3 + c * 4)`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			truncate(t)
			const name = "manual-price-publish-fixture"
			initial, err := model.GetModelPricingSnapshot([]string{name})
			require.NoError(t, err)
			require.NoError(t, model.UpdateModelPricing([]model.ModelPricingChange{{
				ModelName: name, ExpectedVersion: initial.Entries[0].Version, Pricing: tc.pricing,
			}}))
			before, err := model.GetModelPricingSnapshot([]string{name})
			require.NoError(t, err)
			proposal := approvedManualFixture(t, name)

			publishErr := PublishPricingProposal(proposal.ID)
			after, err := model.GetModelPricingSnapshot([]string{name})
			require.NoError(t, err)
			var stored model.ModelPriceProposal
			require.NoError(t, model.DB.First(&stored, proposal.ID).Error)
			if tc.want == "" {
				assert.ErrorIs(t, publishErr, ErrPricingProposalIncomplete)
				assert.Equal(t, before.Entries[0], after.Entries[0])
				assert.Equal(t, model.PricingProposalApproved, stored.Status)
				assert.Zero(t, stored.PublishedAt)
				return
			}
			require.NoError(t, publishErr)
			assert.Equal(t, tc.want, after.Entries[0].Effective["billing_setting.billing_expr"])
			assert.Equal(t, model.PricingProposalPublished, stored.Status)
		})
	}
}

func approvedManualFixture(t *testing.T, name string) *model.ModelPriceProposal {
	t.Helper()
	qaSeedOffers(t, qaOffer(1, name, 1.5, 2))
	policy := qaPolicy(name, "default", 1, 0, 5000, 1000, 0, 0)
	require.NoError(t, ValidateAndUpsertPricePolicy(policy))
	proposal, err := buildPriceProposal(policy)
	require.NoError(t, err)
	proposal.Status = model.PricingProposalApproved
	require.NoError(t, model.DB.Create(proposal).Error)
	return proposal
}

func TestPricingManualPublishRollsBackWhenStatusWriteFails(t *testing.T) {
	truncate(t)
	const name = "manual-price-publish-rollback-fixture"
	before, err := model.GetModelPricingSnapshot([]string{name})
	require.NoError(t, err)
	proposal := approvedManualFixture(t, name)

	installFailUpdateTrigger(t, "model_price_proposals", int(proposal.ID))

	require.ErrorContains(t, PublishPricingProposal(proposal.ID), "forced update failure")
	after, err := model.GetModelPricingSnapshot([]string{name})
	require.NoError(t, err)
	assert.Equal(t, before.Entries[0], after.Entries[0])
	require.NoError(t, model.DB.First(&proposal, proposal.ID).Error)
	assert.Equal(t, model.PricingProposalApproved, proposal.Status)
	assert.Zero(t, proposal.PublishedAt)
}

func TestPricingControlStableTierAndMissingOfferRisk(t *testing.T) {
	truncate(t)
	now := common.GetTimestamp()
	groupRatio := 1.0
	require.NoError(t, ValidateAndImportPricingOffers([]model.UpstreamModelOffer{
		{ChannelID: 1, UpstreamModel: "m", PublicModel: "stable-model", InputCost: 1, OutputCost: 5, UpstreamGroupRatio: &groupRatio, Currency: "USD", SourceType: "manual", CollectedAt: now, ExpiresAt: now + 3600, Enabled: true},
		{ChannelID: 2, UpstreamModel: "m", PublicModel: "stable-model", InputCost: 2, OutputCost: 10, UpstreamGroupRatio: &groupRatio, Currency: "USD", SourceType: "manual", CollectedAt: now, ExpiresAt: now + 3600, Enabled: true},
	}))
	require.NoError(t, ValidateAndUpsertPricePolicy(&model.ModelPricePolicy{
		PublicModel: "stable-model", ServiceTier: "stable", PrimaryChannelID: 1, BackupChannelID: 2,
		TargetMarginBPS: 3500, MinimumMarginBPS: 2000, OverheadBPS: 500,
		FallbackProbabilityBPS: 1000, Enabled: true,
	}))

	created, err := RecalculatePricingProposals(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, created)
	proposals, err := model.ListModelPriceProposals(model.PricingProposalPending)
	require.NoError(t, err)
	require.Len(t, proposals, 1)
	assert.InDelta(t, 1.61538462, proposals[0].ProposedInputPrice, 0.00000001)
	assert.InDelta(t, 8.07692308, proposals[0].ProposedOutputPrice, 0.00000001)
	assert.Equal(t, 3500, proposals[0].ExpectedMarginBPS)

	require.NoError(t, model.DB.Model(&model.UpstreamModelOffer{}).Where("channel_id = ?", 2).Update("expires_at", now-1).Error)
	risks, err := PricingRisks()
	require.NoError(t, err)
	require.Len(t, risks, 1)
	assert.Equal(t, "backup_offer_missing_or_expired", risks[0]["code"])

	created, err = RecalculatePricingProposals(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 0, created)
}

func TestPricingControlRejectsUnsupportedCurrencyAndInvalidMargin(t *testing.T) {
	groupRatio := 1.0
	assert.ErrorIs(t, ValidateAndImportPricingOffers([]model.UpstreamModelOffer{{
		ChannelID: 1, UpstreamModel: "m", PublicModel: "m", UpstreamGroupRatio: &groupRatio, Currency: "CNY", SourceType: "manual",
	}}), ErrPricingOfferInvalid)
	assert.ErrorIs(t, ValidateAndUpsertPricePolicy(&model.ModelPricePolicy{
		PublicModel: "m", PrimaryChannelID: 1, TargetMarginBPS: 2000, MinimumMarginBPS: 2000,
	}), ErrPricingPolicyInvalid)
}

func clearPricingTables(db *gorm.DB) {
	for _, table := range []string{
		"upstream_model_offers", "upstream_cost_snapshots", "model_price_policies",
		"model_price_proposals", "pricing_sync_runs", "upstream_cost_calibrations",
	} {
		db.Exec("DELETE FROM " + table)
	}
}

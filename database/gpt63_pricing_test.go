package database

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGPT63PricingKeysAndOverrides(t *testing.T) {
	previous := currentModelPricingOverrides()
	t.Cleanup(func() { SetModelPricingOverrides(previous) })
	const model = "gpt-6.3-astra"
	SetModelPricingOverrides(map[string]ModelPricingOverride{
		"gpt-6-astra":   {Source: ModelPricingSourceCustom, Input: 90},
		"gpt-6.2-astra": {Source: ModelPricingSourceCustom, Input: 91},
	})
	for _, id := range []string{model, "openai/GPT-6.3-ASTRA", "gpt6.3-astra", model + "-max", model + "(high)", model + "-2026-12-11", model + "-2026-12-11-xhigh", model + "-openai-compact"} {
		if CanonicalBillingModelKey(id) != model || PricingManagementModelKey(id) != model || PricingAliasTarget(id) != "" {
			t.Fatalf("bad pricing key for %s: %s / %s", id, CanonicalBillingModelKey(id), PricingManagementModelKey(id))
		}
		if p := GetModelPricing(id); p.InputPricePerMToken != 8 || p.UltrafastMultiplier != 0 || p.UltrafastMultiplierAfter != 0 {
			t.Fatalf("unexpected price for %s: %+v", id, p)
		}
	}
	if PricingManagementModelKey(model+"-healthcare") == model || CanonicalBillingModelKey(model+"-new") == model {
		t.Fatal("unknown model variant inherited Astra 6.3 billing")
	}
	raw, err := os.ReadFile("../pricing.json")
	if err != nil {
		t.Fatal(err)
	}
	reference, err := ParseModelPricingOverridesJSON(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	if reference[model] != ModelPricingOverrideFromPricing(GetDefaultModelPricing(model), "") {
		t.Fatalf("pricing.json disagrees with built-in rates: %+v", reference[model])
	}
	usage := &UsageLogInput{Model: "public", EffectiveModel: model + "-2026-12-11", InputTokens: 300000, CodexSubscription: true}
	SetModelPricingOverrides(map[string]ModelPricingOverride{model: {Source: ModelPricingSourceCustom, Input: 7}})
	if got := UsageLogCostBreakdown(usage); got.InputPricePerMToken != 7 || got.LongContext {
		t.Fatalf("custom standard price not used: %+v", got)
	}
	SetModelPricingOverrides(map[string]ModelPricingOverride{model: {Source: ModelPricingSourceCustom, InputLong: 19}})
	if got := UsageLogCostBreakdown(usage); got.InputPricePerMToken != 19 || !got.LongContext {
		t.Fatalf("explicit custom long price not used: %+v", got)
	}
}

func TestGPT63PricingContextAndTier(t *testing.T) {
	previous := currentModelPricingOverrides()
	t.Cleanup(func() { SetModelPricingOverrides(previous) })
	const model = "gpt-6.3-astra"
	for _, synced := range []bool{false, true} {
		SetModelPricingOverrides(nil)
		if synced {
			SetModelPricingOverrides(map[string]ModelPricingOverride{model: {
				Source: ModelPricingSourceSynced, Input: 8, CachedInput: .4, Output: 40, CacheWrite5m: 10, CacheWrite1h: 20,
				InputPriority: 16, CachedInputPriority: .8, OutputPriority: 80,
				InputLong: 16, CachedInputLong: .8, OutputLong: 60, LongContextThresholdTokens: 272000,
				InputLongPriority: 32, CachedInputLongPriority: 1.6, OutputLongPriority: 120,
			}})
		}
		for _, tc := range []struct {
			tokens                                     int
			subscription                               bool
			tier                                       string
			long                                       bool
			input, read, shortWrite, longWrite, output float64
		}{
			{271999, false, "", false, 8, .4, 10, 20, 40},
			{272000, false, "fast", false, 16, .8, 20, 40, 80},
			{272001, false, "standard", true, 16, .8, 20, 40, 60},
			{272001, false, "priority", true, 32, 1.6, 40, 80, 120},
			{272001, true, "priority", false, 16, .8, 20, 40, 80},
			{900000, true, "", false, 8, .4, 10, 20, 40},
		} {
			got := UsageLogCostBreakdown(&UsageLogInput{Model: "public", EffectiveModel: model + "-max", CodexSubscription: tc.subscription, InputTokens: tc.tokens, OutputTokens: 50, CachedTokens: 100000, CacheWrite5mTokens: 700, CacheWrite1hTokens: 300, BillingServiceTier: tc.tier})
			if got.LongContext != tc.long || got.LongContextThreshold != 272000 || got.InputPricePerMToken != tc.input || got.CacheReadPricePerMToken != tc.read ||
				got.CacheWrite5mPricePerMToken != tc.shortWrite || got.CacheWrite1hPricePerMToken != tc.longWrite || got.OutputPricePerMToken != tc.output {
				t.Fatalf("synced=%v case=%+v rates=%+v", synced, tc, got)
			}
			assertFloatEqual(t, got.TotalCost, (float64(tc.tokens-101000)*tc.input+100000*tc.read+700*tc.shortWrite+300*tc.longWrite+50*tc.output)/1e6)
		}
	}
	if !UsageLogCostBreakdown(&UsageLogInput{Model: "gpt-6.2-astra", CodexSubscription: true, InputTokens: 272000}).LongContext {
		t.Fatal("GPT-6.2 threshold changed")
	}
}

func TestGPT63SubscriptionBillingSQLite(t *testing.T) {
	testGPT63SubscriptionBilling(t, "sqlite", filepath.Join(t.TempDir(), "astra-usage.db"))
}

func TestGPT63SubscriptionBillingPostgres(t *testing.T) {
	dsn := os.Getenv("CODEX2API_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires an isolated CODEX2API_TEST_POSTGRES_DSN database")
	}
	testGPT63SubscriptionBilling(t, "postgres", dsn)
}

func testGPT63SubscriptionBilling(t *testing.T, driver, dsn string) {
	previous := currentModelPricingOverrides()
	SetModelPricingOverrides(nil)
	t.Cleanup(func() { SetModelPricingOverrides(previous) })
	db, err := New(driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	id, err := db.InsertAPIKeyWithOptions(ctx, APIKeyInput{Name: "astra-pricing", Key: fmt.Sprintf("sk-astra-pricing-test-%d", time.Now().UnixNano()), QuotaLimit: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := db.conn.ExecContext(ctx, "DELETE FROM usage_logs WHERE api_key_id = $1", id); err != nil {
			t.Errorf("remove test logs: %v", err)
		}
		if err := db.DeleteAPIKey(ctx, id); err != nil {
			t.Errorf("remove test key: %v", err)
		}
	}()
	for _, subscription := range []bool{false, true} {
		if err := db.InsertUsageLog(ctx, &UsageLogInput{
			AccountID: 1, APIKeyID: id, Model: "alias", EffectiveModel: "gpt-6.3-astra-2026-12-11", Endpoint: "/v1/responses",
			Channel: UpstreamChannelCodex, CodexSubscription: subscription, InputTokens: 300000, OutputTokens: 1000,
			CacheWrite5mTokens: 5000, CacheWrite1hTokens: 5000, BillingServiceTier: "priority", StatusCode: 200,
		}); err != nil {
			t.Fatal(err)
		}
	}
	db.FlushUsageLogs()
	start, end := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	logs, err := db.ListUsageLogsByFilter(ctx, UsageLogFilter{APIKeyID: &id, Start: start, End: end})
	if err != nil || len(logs) != 2 {
		t.Fatalf("usage logs %v: %v", logs, err)
	}
	report, err := db.GetAPIKeySelfUsageReport(ctx, id, start, end, 1, 10)
	if err != nil || len(report.RecentLogs) != 2 {
		t.Fatalf("key report %v: %v", report, err)
	}
	costs := map[bool]float64{true: .29*16 + .005*20 + .005*40 + .001*80, false: .29*32 + .005*40 + .005*80 + .001*120}
	for i, l := range logs {
		want := costs[l.CodexSubscription]
		self := report.RecentLogs[i]
		if l.LongContext == l.CodexSubscription || self.LongContext != l.LongContext || self.CodexSubscription != l.CodexSubscription {
			t.Fatalf("subscription mismatch: %+v / %+v", l, self)
		}
		assertFloatEqual(t, l.UserBilled, want)
		assertFloatEqual(t, l.AccountBilled, want)
		assertFloatEqual(t, self.TotalCost, want)
		assertFloatEqual(t, self.OutputPrice, l.OutputPrice)
	}
	assertFloatEqual(t, report.Summary.UserBilled, costs[true]+costs[false])
}

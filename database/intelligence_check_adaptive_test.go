package database

import (
	"context"
	"encoding/json"
	ic "github.com/codex2api/internal/intelligencecheck"
	"testing"
	"time"
)

func TestIntelligenceCheckAdaptiveLifecycle(t *testing.T) {
	db := intelligenceDB(t)
	ctx := context.Background()
	id := intelligenceAccount(t, db)
	cfg, _ := db.GetIntelligenceCheckSettings(ctx)
	cfg.Enabled, cfg.AdaptiveEnabled, cfg.Action = true, true, "pause"
	cfg.IntervalSeconds, cfg.RetrySeconds, cfg.DegradeThreshold, cfg.RecoverThreshold = 1800, 300, 1, 3
	cfg, e := db.SaveIntelligenceCheckSettings(ctx, cfg)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	run := func(o ic.Observation) IntelligenceCheckAccount {
		t.Helper()
		if _, e := db.EnqueueIntelligenceChecks(ctx, []int64{id}, now); e != nil {
			t.Fatal(e)
		}
		r, e := db.ClaimIntelligenceCheck(ctx, "worker", now, time.Minute)
		if e != nil || r == nil {
			t.Fatal(r, e)
		}
		if ok, e := db.FinishIntelligenceCheck(ctx, r.ID, "worker", o, now.Add(time.Second)); e != nil || !ok {
			t.Fatal(ok, e)
		}
		// Re-read persisted JSON; the policy must not rely on worker memory.
		accounts, _, e := db.ListIntelligenceCheckAccounts(ctx, IntelligenceCheckAccountFilter{AccountID: id})
		if e != nil || len(accounts) != 1 {
			t.Fatal(accounts, e)
		}
		now = now.Add(time.Minute)
		return accounts[0]
	}
	bad := ic.Observation{Complete: true, Output: "22", DurationMS: 1}
	good := ic.Observation{Complete: true, Output: "21", DurationMS: 1}
	a := run(bad)
	if !a.QualityPaused || a.NextIntervalSeconds != 1800 {
		t.Fatal(a)
	}
	a = run(ic.Observation{Error: "upstream unavailable"})
	if a.NextIntervalSeconds != 3600 {
		t.Fatal(a)
	}
	a = run(good)
	if a.ProbePhase != "recovering" || a.NextIntervalSeconds != 300 {
		t.Fatal(a)
	}
	a = run(ic.Observation{Error: "timeout"})
	if a.RecoverStreak != 0 || a.NextIntervalSeconds != 3600 || !a.QualityPaused {
		t.Fatal(a)
	}
	for i, want := range []int{300, 120, 1800} {
		a = run(good)
		if a.NextIntervalSeconds != want || a.QualityPaused != (i < 2) {
			t.Fatal(i, a)
		}
	}
	if a.PauseBackoffSeconds != 3600 {
		t.Fatal(a)
	}
	a = run(good)
	if a.PauseBackoffSeconds != 0 {
		t.Fatal(a)
	}
	a = run(bad)
	// Claim then expire a real lease: it must use backoff, not fixed retry_seconds.
	db.EnqueueIntelligenceChecks(ctx, []int64{id}, now)
	r, e := db.ClaimIntelligenceCheck(ctx, "expired", now, time.Minute)
	if e != nil || r == nil {
		t.Fatal(r, e)
	}
	expires := time.UnixMilli(r.LeaseUntil + 1)
	if n, e := db.ExpireIntelligenceCheckLeases(ctx, expires); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	list, _, _ := db.ListIntelligenceCheckAccounts(ctx, IntelligenceCheckAccountFilter{AccountID: id})
	a = list[0]
	if a.NextIntervalSeconds != 3600 || a.NextDueAt.Before(expires.Add(3240*time.Second)) || a.NextDueAt.After(expires.Add(time.Hour)) {
		t.Fatal(a)
	}
	bars, e := db.IntelligenceCheckBars(ctx, []int64{id})
	if e != nil {
		t.Fatal(e)
	}
	if bars[id].ProbePhase != "backoff" || bars[id].NextDueAt == nil {
		t.Fatal(bars)
	}
	// Reducing the cap reschedules a previously distant deadline.
	cfg.PauseMaxSeconds = 1800
	if _, e = db.SaveIntelligenceCheckSettings(ctx, cfg); e != nil {
		t.Fatal(e)
	}
	list, _, _ = db.ListIntelligenceCheckAccounts(ctx, IntelligenceCheckAccountFilter{AccountID: id})
	if list[0].PauseBackoffSeconds != 1800 || list[0].NextDueAt.After(time.Now().Add(1801*time.Second)) {
		t.Fatal(list)
	}
}

func TestIntelligenceCheckAdaptiveCredentialFence(t *testing.T) {
	db := intelligenceDB(t)
	ctx := context.Background()
	id := intelligenceAccount(t, db)
	cfg, _ := db.GetIntelligenceCheckSettings(ctx)
	cfg.Enabled, cfg.AdaptiveEnabled = true, true
	db.SaveIntelligenceCheckSettings(ctx, cfg)
	now := time.Now().UTC()
	db.EnqueueIntelligenceChecks(ctx, []int64{id}, now)
	r, e := db.ClaimIntelligenceCheck(ctx, "worker", now, time.Minute)
	if e != nil || r == nil {
		t.Fatal(r, e)
	}
	ok, e := db.FinishIntelligenceCheck(ctx, r.ID, "worker", ic.Observation{Error: "token revoked", CredentialRejected: true}, now.Add(time.Second))
	if e != nil || !ok {
		t.Fatal(ok, e)
	}
	if n, e := db.EnqueueDueIntelligenceChecks(ctx, now.Add(72*time.Hour), 100); e != nil || n != 0 {
		t.Fatal("revoked credential was scheduled", n, e)
	}
	bars, _ := db.IntelligenceCheckBars(ctx, []int64{id})
	if bars[id].ProbePhase != "credential_blocked" || bars[id].NextDueAt != nil {
		t.Fatal(bars)
	}
	// An explicit manual check is still allowed, but a repair during execution
	// fences its old result from blocking the replacement credentials.
	db.EnqueueIntelligenceChecks(ctx, []int64{id}, now.Add(time.Minute))
	r, e = db.ClaimIntelligenceCheck(ctx, "worker", now.Add(time.Minute), time.Minute)
	if e != nil || r == nil {
		t.Fatal(r, e)
	}
	_, e = db.conn.ExecContext(ctx, `UPDATE accounts SET credential_generation=credential_generation+1 WHERE id=$1`, id)
	if e != nil {
		t.Fatal(e)
	}
	db.FinishIntelligenceCheck(ctx, r.ID, "worker", ic.Observation{Error: "old token revoked", CredentialRejected: true}, now.Add(61*time.Second))
	if n, e := db.EnqueueDueIntelligenceChecks(ctx, now.Add(72*time.Hour), 100); e != nil || n != 1 {
		t.Fatal("replacement credential not scheduled", n, e)
	}
	r, e = db.ClaimIntelligenceCheck(ctx, "new", now.Add(72*time.Hour), time.Minute)
	if e != nil || r == nil {
		t.Fatal(r, e)
	}
}

func TestUpdateOAuthAccountCredentialsUnblocksCredentialFence(t *testing.T) {
	db := intelligenceDB(t)
	ctx := context.Background()
	id, err := db.InsertAccountWithCredentials(ctx, "at-only", map[string]any{
		"access_token": "at-expired",
		"email":        "at-only@example.com",
		"workspace_id": "ws-at-only",
	}, "")
	if err != nil {
		t.Fatalf("InsertAccountWithCredentials: %v", err)
	}
	if err := db.SetIntelligenceCheckEnabled(ctx, []int64{id}, true); err != nil {
		t.Fatalf("SetIntelligenceCheckEnabled: %v", err)
	}
	cfg, err := db.GetIntelligenceCheckSettings(ctx)
	if err != nil {
		t.Fatalf("GetIntelligenceCheckSettings: %v", err)
	}
	cfg.Enabled, cfg.AdaptiveEnabled = true, true
	if _, err := db.SaveIntelligenceCheckSettings(ctx, cfg); err != nil {
		t.Fatalf("SaveIntelligenceCheckSettings: %v", err)
	}

	now := time.Now().UTC()
	if _, err := db.EnqueueIntelligenceChecks(ctx, []int64{id}, now); err != nil {
		t.Fatalf("EnqueueIntelligenceChecks: %v", err)
	}
	r, err := db.ClaimIntelligenceCheck(ctx, "worker", now, time.Minute)
	if err != nil || r == nil {
		t.Fatalf("ClaimIntelligenceCheck: %v %v", r, err)
	}
	if ok, err := db.FinishIntelligenceCheck(ctx, r.ID, "worker", ic.Observation{Error: "token revoked", CredentialRejected: true}, now.Add(time.Second)); err != nil || !ok {
		t.Fatalf("FinishIntelligenceCheck: %v %v", ok, err)
	}
	bars, err := db.IntelligenceCheckBars(ctx, []int64{id})
	if err != nil {
		t.Fatalf("IntelligenceCheckBars: %v", err)
	}
	if bars[id].ProbePhase != "credential_blocked" || bars[id].NextDueAt != nil {
		t.Fatalf("expected credential_blocked before repair, got %+v", bars[id])
	}

	// Metadata-only update must not bump credential_generation or clear the fence.
	if err := db.UpdateOAuthAccountCredentials(ctx, id, map[string]any{"plan_type": "plus"}, ""); err != nil {
		t.Fatalf("metadata-only UpdateOAuthAccountCredentials: %v", err)
	}
	row, err := db.GetAccountByID(ctx, id)
	if err != nil {
		t.Fatalf("GetAccountByID: %v", err)
	}
	if row.CredentialGeneration != 1 {
		t.Fatalf("metadata-only update bumped credential_generation to %d", row.CredentialGeneration)
	}

	// Upgrading the AT-only account with a fresh RT + AT via UpdateOAuthAccountCredentials
	// must advance credential_generation and lift credential_blocked immediately.
	if err := db.UpdateOAuthAccountCredentials(ctx, id, map[string]any{
		"refresh_token": "rt-fresh",
		"access_token":  "at-fresh",
		"email":         "at-only@example.com",
		"workspace_id":  "ws-at-only",
	}, ""); err != nil {
		t.Fatalf("UpdateOAuthAccountCredentials: %v", err)
	}
	row, err = db.GetAccountByID(ctx, id)
	if err != nil {
		t.Fatalf("GetAccountByID after upgrade: %v", err)
	}
	if row.CredentialGeneration != 2 {
		t.Fatalf("credential_generation = %d, want 2", row.CredentialGeneration)
	}
	bars, err = db.IntelligenceCheckBars(ctx, []int64{id})
	if err != nil {
		t.Fatalf("IntelligenceCheckBars after upgrade: %v", err)
	}
	if bars[id].ProbePhase == "credential_blocked" || bars[id].NextDueAt == nil {
		t.Fatalf("expected credential_blocked cleared after upgrade, got %+v", bars[id])
	}
	if n, err := db.EnqueueDueIntelligenceChecks(ctx, now.Add(72*time.Hour), 100); err != nil || n != 1 {
		t.Fatalf("EnqueueDueIntelligenceChecks = %d, %v; want 1", n, err)
	}
}

func TestUpdateOAuthAccountCredentialsATOnlyReplacementAdvancesGeneration(t *testing.T) {
	db := intelligenceDB(t)
	ctx := context.Background()
	id, err := db.InsertAccountWithCredentials(ctx, "at-only-replace", map[string]any{
		"access_token": "at-v1",
		"email":        "at-replace@example.com",
		"workspace_id": "ws-at-replace",
	}, "")
	if err != nil {
		t.Fatalf("InsertAccountWithCredentials: %v", err)
	}
	if err := db.UpdateOAuthAccountCredentials(ctx, id, map[string]any{"plan_type": "plus"}, ""); err != nil {
		t.Fatalf("metadata UpdateOAuthAccountCredentials: %v", err)
	}
	row, err := db.GetAccountByID(ctx, id)
	if err != nil {
		t.Fatalf("GetAccountByID: %v", err)
	}
	if row.CredentialGeneration != 1 {
		t.Fatalf("metadata update bumped generation to %d", row.CredentialGeneration)
	}
	if err := db.UpdateOAuthAccountCredentials(ctx, id, map[string]any{"access_token": "at-v2"}, ""); err != nil {
		t.Fatalf("token UpdateOAuthAccountCredentials: %v", err)
	}
	row, err = db.GetAccountByID(ctx, id)
	if err != nil {
		t.Fatalf("GetAccountByID after AT update: %v", err)
	}
	if row.CredentialGeneration != 2 {
		t.Fatalf("AT-only replacement credential_generation = %d, want 2", row.CredentialGeneration)
	}
}

func TestIntelligenceCheckAdaptiveLegacySettings(t *testing.T) {
	db := intelligenceDB(t)
	ctx := context.Background()
	cfg, _ := db.GetIntelligenceCheckSettings(ctx)
	raw, _ := json.Marshal(cfg)
	var legacy map[string]any
	json.Unmarshal(raw, &legacy)
	for _, key := range []string{"adaptive_enabled", "pause_initial_seconds", "pause_max_seconds", "recovery_initial_seconds", "recovery_min_seconds"} {
		delete(legacy, key)
	}
	raw, _ = json.Marshal(legacy)
	if _, e := db.conn.ExecContext(ctx, `UPDATE intelligence_check_settings SET config_json=$1 WHERE id=1`, string(raw)); e != nil {
		t.Fatal(e)
	}
	cfg, e := db.GetIntelligenceCheckSettings(ctx)
	if e != nil || cfg.AdaptiveEnabled || cfg.PauseMaxSeconds != 172800 || cfg.RecoverThreshold != 1 {
		t.Fatal(cfg, e)
	}
}

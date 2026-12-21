package auth

import (
	"testing"
	"time"
)

func TestReleaseRecoveredAntigravityCooldowns(t *testing.T) {
	const geminiFamily = antigravityQuotaFamilyCooldownPrefix + "gemini"
	now := time.Now()
	type bucket struct {
		id, window string
		remaining  float64
		absent     bool
	}
	full := []bucket{{id: "gemini-5h", window: "5h", remaining: 1}, {id: "gemini-weekly", window: "weekly", remaining: 0.8}, {id: "3p-weekly", window: "weekly"}}
	for _, tc := range []struct {
		name      string
		key       string
		reason    string
		markedAgo time.Duration
		seenAgo   time.Duration
		buckets   []bucket
		released  bool
	}{
		{"recovered family", geminiFamily, "quota_exhausted", time.Hour, time.Minute, full, true},
		{"recovered model", "gemini-3.8-flash-high", "rate_limited_model", time.Hour, time.Minute, full, true},
		{"other family still empty", "claude-opus-5-5-high", "quota_exhausted", time.Hour, time.Minute, full, false},
		{"too early to recheck", geminiFamily, "quota_exhausted", 10 * time.Minute, time.Minute, full, false},
		{"snapshot predates the 429", geminiFamily, "quota_exhausted", time.Hour, 90 * time.Minute, full, false},
		{"one window nearly empty", geminiFamily, "quota_exhausted", time.Hour, time.Minute, []bucket{{id: "gemini-5h", window: "5h", remaining: 1}, {id: "gemini-weekly", window: "weekly", remaining: 0.01}}, false},
		{"unknown value", geminiFamily, "quota_exhausted", time.Hour, time.Minute, []bucket{{id: "gemini-5h", window: "5h", absent: true}}, false},
		{"no matching bucket", geminiFamily, "quota_exhausted", time.Hour, time.Minute, []bucket{{id: "3p-weekly", window: "weekly", remaining: 1}}, false},
		{"unrelated reason", "gemini-3.8-flash-high", ModelCooldownReasonUnsupported, time.Hour, time.Minute, full, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observed := now.Add(-tc.seenAgo)
			group := AntigravityQuotaGroup{}
			for _, b := range tc.buckets {
				item := AntigravityQuotaBucket{BucketID: b.id, Window: b.window, FractionPresent: !b.absent, ObservedAt: observed, TTLSeconds: 7200}
				if !b.absent {
					value := b.remaining
					item.RemainingFraction = &value
				}
				group.Buckets = append(group.Buckets, item)
			}
			account := &Account{DBID: 1, UpstreamType: UpstreamAntigravity, AccessToken: "token", RefreshToken: "refresh"}
			account.AntigravityQuota = AntigravityQuotaSnapshot{
				SchemaVersion: 2, Groups: []AntigravityQuotaGroup{group},
				SourceMetadata: map[string]SourceMeta{"groups": {AppliedSeq: 1, ObservedAt: observed, SummaryIntegrity: true}},
			}
			account.RestoreModelCooldown(tc.key, tc.reason, now.Add(72*time.Hour), now.Add(-tc.markedAgo))
			store := &Store{}
			want := 0
			if tc.released {
				want = 1
			}
			if got := store.releaseRecoveredAntigravityCooldowns(account); got != want {
				t.Fatalf("released %d cooldowns, want %d", got, want)
			}
			if account.IsModelRateLimited(tc.key) == tc.released {
				t.Fatalf("cooldown active = %v, released = %v", !tc.released, tc.released)
			}
		})
	}
}

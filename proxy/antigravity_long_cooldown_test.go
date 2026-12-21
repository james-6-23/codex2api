package proxy

import (
	"net/http"
	"testing"
	"time"
)

func TestAntigravityExplicitDelayOutlivesDefaultCap(t *testing.T) {
	const (
		model    = "gemini-3.8-flash-high"
		window   = `{"error":{"code":429,"details":[{"@type":"type.googleapis.com/google.rpc.QuotaFailure","violations":[{"quotaId":"TokensPerWeek","quotaValue":"1000"}]},{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"19104s"}]}}`
		capacity = `{"error":{"code":503,"details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"MODEL_CAPACITY_EXHAUSTED"}]}}`
	)
	hint := func(delay string) string {
		return `{"error":{"code":429,"details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"QUOTA_EXHAUSTED"},{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"` + delay + `"}]}}`
	}
	for _, tc := range []struct {
		name, body, retryAfter string
		status                 int
		want                   time.Duration
	}{
		{"weekly quota", hint("540000s"), "", 429, 150 * time.Hour},
		{"quota violation", window, "", 429, 19104 * time.Second},
		{"Retry-After header", hint(""), "7200", 429, 2 * time.Hour},
		{"implausible delay", hint("99999999s"), "", 429, antigravityMaxExplicitCooldown},
		{"no hint", hint(""), "", 429, antigravityDefaultQuotaCooldown},
		{"shared capacity stays short", capacity, "7200", 503, antigravityMaxQuotaCooldown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newProxyPremiumTestStore()
			defer store.Stop()
			account := newAntigravityCooldownTestAccount(7471)
			resp := &http.Response{StatusCode: tc.status, Header: http.Header{}}
			if tc.retryAfter != "" {
				resp.Header.Set("Retry-After", tc.retryAfter)
			}
			decision := applyAntigravityCooldown(store, account, tc.status, []byte(tc.body), resp, model)
			for _, key := range []string{model, "gemini-3.8-flash-tiered"} {
				got := account.ModelCooldownRemaining(key)
				if got > tc.want || got < tc.want-5*time.Second {
					t.Fatalf("%s cooldown = %s, want %s (decision %s)", key, got, tc.want, decision.Cooldown)
				}
			}
		})
	}
}

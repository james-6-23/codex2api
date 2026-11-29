package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codex2api/cache"
	"github.com/codex2api/database"
)

func TestAPIKeyWeeklyCacheRefreshesAtBoundaryAndAfterUpgrade(t *testing.T) {
	db, err := database.New("sqlite", filepath.Join(t.TempDir(), "weekly-cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	id, err := db.InsertAPIKey(ctx, "weekly", "sk-weekly-cache-boundary")
	if err != nil {
		t.Fatal(err)
	}

	for _, batch := range []bool{false, true} {
		for _, scenario := range []string{"expired-period", "pre-upgrade-cache"} {
			name := scenario + "/single"
			if batch {
				name = scenario + "/batch"
			}
			t.Run(name, func(t *testing.T) {
				tc := &batchCountingTokenCache{TokenCache: cache.NewMemory(1)}
				t.Cleanup(func() { _ = tc.Close() })
				h := &Handler{db: db, cache: tc}
				row := &database.APIKeyRow{ID: id, Limits: database.APIKeyLimits{CostLimit7d: 120}}
				if batch {
					row.Limits.CostLimit30d = 480
					h.writeAPIKeyLimitCache(ctx, apiKeyLimitsCacheKey(id, "usage", "30d"), &database.APIKeyWindowUsage{})
				}
				stale := database.APIKeyWindowUsage{UserBilled: 120, Tokens: 1000}
				if scenario == "expired-period" {
					windowEnd := time.Now().Add(-time.Second)
					stale.WindowEnd = &windowEnd
				}
				raw, err := json.Marshal(stale)
				if err != nil {
					t.Fatal(err)
				}
				cacheKey := apiKeyLimitsCacheKey(id, "usage", "7d")
				// Keep the backend entry alive to exercise the reader's boundary
				// check independently of TTL expiry (including batch snapshots).
				if err := tc.SetRuntime(ctx, apiKeyLimitsCacheNamespace, cacheKey, raw, time.Minute); err != nil {
					t.Fatal(err)
				}
				status, message := h.enforceAPIKeyLimits(limitTestContext(row), "gpt-5.4")
				if status != 0 {
					t.Fatalf("old weekly bucket still rejected the request: %d %q", status, message)
				}
				if batch && (tc.batches.Load() != 1 || tc.reads.Load() != 0) {
					t.Fatalf("batch cache path changed: batches=%d reads=%d", tc.batches.Load(), tc.reads.Load())
				}
				fresh, ok := h.readAPIKeyLimitCache(ctx, cacheKey)
				if !ok || fresh.WindowEnd == nil || !fresh.WindowEnd.After(time.Now()) || fresh.UserBilled != 0 {
					t.Fatalf("weekly cache was not replaced by the active fixed period: %#v (found=%v)", fresh, ok)
				}
			})
		}
	}
}

func TestAPIKeyWeeklyLimitReportsFixedResetAt(t *testing.T) {
	for _, tokenLimit := range []bool{false, true} {
		name := "cost"
		if tokenLimit {
			name = "tokens"
		}
		t.Run(name, func(t *testing.T) {
			tc := cache.NewMemory(1)
			t.Cleanup(func() { _ = tc.Close() })
			h := &Handler{cache: tc}
			row := &database.APIKeyRow{ID: 42, Limits: database.APIKeyLimits{CostLimit7d: 120}}
			if tokenLimit {
				row.Limits.CostLimit7d = 0
				row.Limits.TokenLimit7d = 1000
			}
			windowEnd := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
			h.writeAPIKeyLimitCache(context.Background(), apiKeyLimitsCacheKey(row.ID, "usage", "7d"), &database.APIKeyWindowUsage{
				UserBilled: 120, Tokens: 1000, WindowEnd: &windowEnd,
			})
			status, message := h.enforceAPIKeyLimits(limitTestContext(row), "gpt-5.4")
			if status != http.StatusTooManyRequests || !strings.Contains(message, "current 7d period") || !strings.Contains(message, "resets at "+windowEnd.Format(time.RFC3339)) {
				t.Fatalf("weekly limit did not report the fixed reset: %d %q", status, message)
			}
		})
	}
}

type weeklyTTLCache struct {
	cache.TokenCache
	ttl    time.Duration
	writes int
}

func (c *weeklyTTLCache) SetRuntime(ctx context.Context, namespace, key string, raw json.RawMessage, ttl time.Duration) error {
	c.ttl = ttl
	c.writes++
	return c.TokenCache.SetRuntime(ctx, namespace, key, raw, ttl)
}

func TestAPIKeyWeeklyCacheTTLStopsAtPeriodEnd(t *testing.T) {
	tc := &weeklyTTLCache{TokenCache: cache.NewMemory(1)}
	t.Cleanup(func() { _ = tc.Close() })
	h := &Handler{cache: tc}
	ctx := context.Background()
	cacheKey := apiKeyLimitsCacheKey(42, "usage", "7d")
	windowEnd := time.Now().Add(10 * time.Second)
	h.writeAPIKeyLimitCache(ctx, cacheKey, &database.APIKeyWindowUsage{WindowEnd: &windowEnd})
	if tc.writes != 1 || tc.ttl <= 0 || tc.ttl > 10*time.Second {
		t.Fatalf("cache lifetime exceeds the weekly boundary: writes=%d ttl=%v", tc.writes, tc.ttl)
	}
	windowEnd = time.Now().Add(-time.Second)
	h.writeAPIKeyLimitCache(ctx, cacheKey, &database.APIKeyWindowUsage{WindowEnd: &windowEnd})
	if tc.writes != 1 {
		t.Fatal("an already expired weekly period was cached")
	}
}

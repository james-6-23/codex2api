package proxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/cache"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/klauspost/compress/zstd"
	"github.com/tidwall/gjson"
)

func readMaybeZstdRequestBody(r *http.Request) []byte {
	raw, _ := io.ReadAll(r.Body)
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Content-Encoding")), "zstd") {
		dec, err := zstd.NewReader(nil)
		if err == nil {
			defer dec.Close()
			if out, derr := dec.DecodeAll(raw, nil); derr == nil {
				return out
			}
		}
	}
	return raw
}

func newQuotaFailoverNativeHandler(t *testing.T, settings *database.SystemSettings, respond func(http.ResponseWriter, *http.Request), accounts ...*auth.Account) (*Handler, *auth.Store) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	server := httptest.NewServer(http.HandlerFunc(respond))
	t.Cleanup(server.Close)

	previousResin := resinCfg.Load()
	t.Cleanup(func() { resinCfg.Store(previousResin) })
	SetResinConfig(&ResinConfig{BaseURL: server.URL, PlatformName: "test"})

	if settings == nil {
		settings = &database.SystemSettings{
			MaxConcurrency:      2,
			MaxRetries:          2,
			MaxRateLimitRetries: 2,
		}
	}
	store := auth.NewStore(nil, nil, settings)
	t.Cleanup(store.Stop)
	for _, acc := range accounts {
		store.AddAccount(acc)
	}
	return NewHandler(store, nil, nil, nil), store
}

func TestQuotaFailoverHTTPAdmitsSameDomainCompactionAndStripsTurnState(t *testing.T) {
	compactionBody := []byte(`{"model":"gpt-5.5","stream":true,"input":[{"type":"compaction","encrypted_content":"enc-compaction-state"},{"type":"reasoning","encrypted_content":"enc-reasoning-state"},{"role":"user","content":"continue"}]}`)

	t.Run("pre-blocked 5h quota fails over within codex:openai domain", func(t *testing.T) {
		var mu sync.Mutex
		var seenAuths []string
		var seenTurnStates []string
		var seenBodies []string

		acc1 := &auth.Account{DBID: 1, AccessToken: "at-limited", PlanType: "pro", AccountID: "acct-1"}
		acc2 := &auth.Account{DBID: 2, AccessToken: "at-healthy", PlanType: "team", AccountID: "acct-2"}
		handler, store := newQuotaFailoverNativeHandler(t, nil, func(w http.ResponseWriter, r *http.Request) {
			raw := readMaybeZstdRequestBody(r)
			mu.Lock()
			seenAuths = append(seenAuths, r.Header.Get("Authorization"))
			seenTurnStates = append(seenTurnStates, r.Header.Get(codexTurnStateHeader))
			seenBodies = append(seenBodies, string(raw))
			mu.Unlock()
			writePinnedSuccessSSE(w)
		}, acc1, acc2)

		store.BindSessionAffinity("compaction-http-5h", acc1, "")
		store.MarkResponsesPremium5hRateLimited(acc1, time.Now().Add(time.Hour))

		recorder := invokeResponsesHandlerWithContext(t, func(c *gin.Context) {
			c.Request.Header.Set("Session-Id", "compaction-http-5h")
			c.Request.Header.Set(codexTurnStateHeader, "turn-state-old")
		}, handler.Responses, compactionBody)

		if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "pinned-ok") {
			t.Fatalf("status=%d body=%s, want 200 after same-domain compaction failover", recorder.Code, recorder.Body.String())
		}
		mu.Lock()
		defer mu.Unlock()
		if len(seenAuths) != 1 || seenAuths[0] != "Bearer at-healthy" {
			t.Fatalf("seen auths=%v, want [Bearer at-healthy]", seenAuths)
		}
		if seenTurnStates[0] != "" {
			t.Fatalf("replacement request still carried %s=%q", codexTurnStateHeader, seenTurnStates[0])
		}
		if !strings.Contains(seenBodies[0], "enc-compaction-state") {
			t.Fatalf("replacement request dropped encrypted compaction item: %s", seenBodies[0])
		}
	})

	t.Run("mid-request 429 transient rate limit fails over on attempt 2", func(t *testing.T) {
		var mu sync.Mutex
		var seenAuths []string
		var seenTurnStates []string

		acc1 := &auth.Account{DBID: 1, AccessToken: "at-throttled", PlanType: "pro", AccountID: "acct-1"}
		acc2 := &auth.Account{DBID: 2, AccessToken: "at-healthy", PlanType: "team", AccountID: "acct-2"}
		handler, store := newQuotaFailoverNativeHandler(t, &database.SystemSettings{
			MaxConcurrency:      2,
			MaxRetries:          2,
			MaxRateLimitRetries: 2,
			RetryIntervalMS:     1,
		}, func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			mu.Lock()
			seenAuths = append(seenAuths, authHeader)
			seenTurnStates = append(seenTurnStates, r.Header.Get(codexTurnStateHeader))
			mu.Unlock()
			if authHeader == "Bearer at-throttled" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, `{"detail":"Rate limit exceeded","error":{"code":"route_rate_limit_exceeded","message":"Rate limit exceeded"}}`)
				return
			}
			writePinnedSuccessSSE(w)
		}, acc1, acc2)

		store.BindSessionAffinity("compaction-http-mid429", acc1, "")

		recorder := invokeResponsesHandlerWithContext(t, func(c *gin.Context) {
			c.Request.Header.Set("Session-Id", "compaction-http-mid429")
			c.Request.Header.Set(codexTurnStateHeader, "turn-state-mid")
		}, handler.Responses, compactionBody)

		if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "pinned-ok") {
			t.Fatalf("status=%d body=%s, want 200 after attempt-2 compaction failover", recorder.Code, recorder.Body.String())
		}
		mu.Lock()
		defer mu.Unlock()
		if len(seenAuths) != 2 || seenAuths[0] != "Bearer at-throttled" || seenAuths[1] != "Bearer at-healthy" {
			t.Fatalf("seen auths=%v, want [Bearer at-throttled, Bearer at-healthy]", seenAuths)
		}
		if seenTurnStates[1] != "" {
			t.Fatalf("attempt 2 still carried %s=%q", codexTurnStateHeader, seenTurnStates[1])
		}
	})
}

func TestQuotaFailoverHTTPCompactionNeverCrossesDomainWhenProvenanceMissing(t *testing.T) {
	var relayCalls atomic.Int32
	relayUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		relayCalls.Add(1)
		writePinnedSuccessSSE(w)
	}))
	t.Cleanup(relayUpstream.Close)

	nativeAcc := &auth.Account{DBID: 1, AccessToken: "at-native", PlanType: "pro", AccountID: "acct-native"}
	relayAcc := &auth.Account{
		DBID:         2,
		UpstreamType: auth.UpstreamOpenAIResponses,
		BaseURL:      relayUpstream.URL,
		APIKey:       "sk-relay",
		Models:       []string{"gpt-5.5"},
		PlanType:     "api",
	}

	handler, store := newQuotaFailoverNativeHandler(t, nil, func(w http.ResponseWriter, _ *http.Request) {
		t.Error("exhausted native account should not be called")
		writePinnedSuccessSSE(w)
	}, nativeAcc, relayAcc)

	// 不写入 compaction-provenance 缓存，模拟 7 天 TTL 过期后仅能依赖原绑定账号的兼容域兜底。
	store.BindSessionAffinity("compaction-cross-domain", nativeAcc, "")
	store.MarkResponsesPremium5hRateLimited(nativeAcc, time.Now().Add(time.Hour))

	body := []byte(`{"model":"gpt-5.5","stream":true,"input":[{"type":"compaction","encrypted_content":"expired-provenance-state"},{"role":"user","content":"continue"}]}`)
	recorder := invokeResponsesHandlerWithContext(t, func(c *gin.Context) {
		c.Request.Header.Set("Session-Id", "compaction-cross-domain")
		c.Request.Header.Set(codexTurnStateHeader, "turn-state-cross")
	}, handler.Responses, body)

	if relayCalls.Load() != 0 {
		t.Fatalf("incompatible relay upstream received %d call(s), want 0", relayCalls.Load())
	}
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("status=%d body=%s, want 429 rate_limit_reached", recorder.Code, recorder.Body.String())
	}
	if code := gjson.GetBytes(recorder.Body.Bytes(), "error.code").String(); code != "rate_limit_reached" {
		t.Fatalf("error.code=%q, want rate_limit_reached; body=%s", code, recorder.Body.String())
	}
}

func TestQuotaFailoverHTTPGrokAccountLocalCompactionReturns429Not409(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var otherCalls atomic.Int32
	otherUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		otherCalls.Add(1)
		writePinnedSuccessSSE(w)
	}))
	t.Cleanup(otherUpstream.Close)

	grok1 := grokCompactionTestAccount(1, otherUpstream.URL, true)
	grok2 := grokCompactionTestAccount(2, otherUpstream.URL, true)
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 2, MaxRetries: 0, MaxRateLimitRetries: 0})
	t.Cleanup(store.Stop)
	store.AddAccount(grok1)
	store.AddAccount(grok2)

	handler := NewHandler(store, nil, nil, nil)
	runtimeCache := cache.NewMemory(1)
	t.Cleanup(func() { _ = runtimeCache.Close() })
	handler.SetRuntimeCache(runtimeCache)
	if err := handler.recordCompactionProvenance(context.Background(), grok1, "grok-local-state"); err != nil {
		t.Fatal(err)
	}

	store.BindSessionAffinity("grok-compaction-turn", grok1, "")
	store.MarkTransientRateLimited(grok1, 45*time.Second)

	body := []byte(`{"model":"grok-4.6","stream":true,"input":[{"type":"compaction","encrypted_content":"grok-local-state"},{"role":"user","content":"continue"}]}`)
	recorder := invokeResponsesHandlerWithContext(t, func(c *gin.Context) {
		c.Request.Header.Set("Session-Id", "grok-compaction-turn")
		c.Request.Header.Set(codexTurnStateHeader, "turn-state-grok")
	}, handler.Responses, body)

	if otherCalls.Load() != 0 {
		t.Fatalf("other grok account received %d call(s), want 0 (grok compaction is account-local)", otherCalls.Load())
	}
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("status=%d body=%s, want 429 instead of 409", recorder.Code, recorder.Body.String())
	}
	if code := gjson.GetBytes(recorder.Body.Bytes(), "error.code").String(); code != "rate_limit_reached" {
		t.Fatalf("error.code=%q, want rate_limit_reached; body=%s", code, recorder.Body.String())
	}
	if retryAfter, err := strconv.Atoi(recorder.Header().Get("Retry-After")); err != nil || retryAfter < 1 {
		t.Fatalf("Retry-After=%q (err=%v), want positive integer seconds", recorder.Header().Get("Retry-After"), err)
	}
}

func TestQuotaFailoverHTTPNonPortableFullInputReturns429InsteadOf409(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{
			name: "item_reference",
			body: `{"model":"gpt-5.5","stream":true,"input":[{"type":"item_reference","id":"item_1"},{"role":"user","content":"continue"}]}`,
		},
		{
			name: "other_encrypted_item",
			body: `{"model":"gpt-5.5","stream":true,"input":[{"type":"message","role":"assistant","content":"opaque","encrypted_content":"secret"},{"role":"user","content":"continue"}]}`,
		},
		{
			name: "incomplete_tool_context",
			body: `{"model":"gpt-5.5","stream":true,"input":[{"type":"function_call_output","call_id":"orphan_1","output":"ok"}]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"_quota_exhausted", func(t *testing.T) {
			acc1 := &auth.Account{DBID: 1, AccessToken: "at-1", PlanType: "pro", AccountID: "acct-1"}
			acc2 := &auth.Account{DBID: 2, AccessToken: "at-2", PlanType: "pro", AccountID: "acct-2"}
			handler, store := newQuotaFailoverNativeHandler(t, nil, func(w http.ResponseWriter, _ *http.Request) {
				t.Error("non-portable request must not switch accounts")
				writePinnedSuccessSSE(w)
			}, acc1, acc2)

			store.BindSessionAffinity("nonportable-quota-"+tc.name, acc1, "")
			store.MarkResponsesPremium5hRateLimited(acc1, time.Now().Add(time.Hour))

			recorder := invokeResponsesHandlerWithContext(t, func(c *gin.Context) {
				c.Request.Header.Set("Session-Id", "nonportable-quota-"+tc.name)
				c.Request.Header.Set(codexTurnStateHeader, "turn-state-np")
			}, handler.Responses, []byte(tc.body))

			if recorder.Code != http.StatusTooManyRequests {
				t.Fatalf("status=%d body=%s, want 429 instead of 409", recorder.Code, recorder.Body.String())
			}
			if code := gjson.GetBytes(recorder.Body.Bytes(), "error.code").String(); code != "rate_limit_reached" {
				t.Fatalf("error.code=%q, want rate_limit_reached; body=%s", code, recorder.Body.String())
			}
			if got := recorder.Header().Get("Retry-After"); got != "" {
				t.Fatalf("Retry-After=%q, want empty for long usage-window exhaustion", got)
			}
		})

		t.Run(tc.name+"_transient_throttle", func(t *testing.T) {
			acc1 := &auth.Account{DBID: 1, AccessToken: "at-1", PlanType: "pro", AccountID: "acct-1"}
			acc2 := &auth.Account{DBID: 2, AccessToken: "at-2", PlanType: "pro", AccountID: "acct-2"}
			handler, store := newQuotaFailoverNativeHandler(t, nil, func(w http.ResponseWriter, _ *http.Request) {
				t.Error("non-portable request must not switch accounts")
				writePinnedSuccessSSE(w)
			}, acc1, acc2)

			store.BindSessionAffinity("nonportable-transient-"+tc.name, acc1, "")
			store.MarkTransientRateLimited(acc1, 30*time.Second)

			recorder := invokeResponsesHandlerWithContext(t, func(c *gin.Context) {
				c.Request.Header.Set("Session-Id", "nonportable-transient-"+tc.name)
				c.Request.Header.Set(codexTurnStateHeader, "turn-state-np")
			}, handler.Responses, []byte(tc.body))

			if recorder.Code != http.StatusTooManyRequests {
				t.Fatalf("status=%d body=%s, want 429", recorder.Code, recorder.Body.String())
			}
			if code := gjson.GetBytes(recorder.Body.Bytes(), "error.code").String(); code != "rate_limit_reached" {
				t.Fatalf("error.code=%q, want rate_limit_reached; body=%s", code, recorder.Body.String())
			}
			if retryAfter, err := strconv.Atoi(recorder.Header().Get("Retry-After")); err != nil || retryAfter < 1 {
				t.Fatalf("Retry-After=%q (err=%v), want positive integer seconds", recorder.Header().Get("Retry-After"), err)
			}
		})
	}
}

func TestQuotaFailoverHTTPPreviousResponseIDDistinguishesQuotaFromTransientThrottle(t *testing.T) {
	resetResponseCacheForTest()
	t.Cleanup(resetResponseCacheForTest)

	body := []byte(`{"model":"gpt-5.5","stream":true,"previous_response_id":"resp_uncached","input":[{"role":"user","content":"next"}]}`)

	t.Run("long quota exhaustion still returns 409 previous_response_not_found", func(t *testing.T) {
		acc1 := &auth.Account{DBID: 1, AccessToken: "at-1", PlanType: "pro", AccountID: "acct-1"}
		acc2 := &auth.Account{DBID: 2, AccessToken: "at-2", PlanType: "pro", AccountID: "acct-2"}
		handler, store := newQuotaFailoverNativeHandler(t, nil, func(w http.ResponseWriter, _ *http.Request) {
			writePinnedSuccessSSE(w)
		}, acc1, acc2)

		store.BindSessionAffinity("prev-id-quota", acc1, "")
		store.MarkResponsesPremium5hRateLimited(acc1, time.Now().Add(time.Hour))

		recorder := invokeResponsesHandlerWithContext(t, func(c *gin.Context) {
			c.Request.Header.Set("Session-Id", "prev-id-quota")
			c.Request.Header.Set(codexTurnStateHeader, "turn-state-prev")
		}, handler.Responses, body)

		if recorder.Code != http.StatusConflict {
			t.Fatalf("status=%d body=%s, want 409", recorder.Code, recorder.Body.String())
		}
		if code := gjson.GetBytes(recorder.Body.Bytes(), "error.code").String(); code != "previous_response_not_found" {
			t.Fatalf("error.code=%q, want previous_response_not_found; body=%s", code, recorder.Body.String())
		}
	})

	t.Run("transient throttle returns 429 with Retry-After instead of 409", func(t *testing.T) {
		acc1 := &auth.Account{DBID: 1, AccessToken: "at-1", PlanType: "pro", AccountID: "acct-1"}
		acc2 := &auth.Account{DBID: 2, AccessToken: "at-2", PlanType: "pro", AccountID: "acct-2"}
		handler, store := newQuotaFailoverNativeHandler(t, nil, func(w http.ResponseWriter, _ *http.Request) {
			writePinnedSuccessSSE(w)
		}, acc1, acc2)

		store.BindSessionAffinity("prev-id-transient", acc1, "")
		store.MarkTransientRateLimited(acc1, 30*time.Second)

		recorder := invokeResponsesHandlerWithContext(t, func(c *gin.Context) {
			c.Request.Header.Set("Session-Id", "prev-id-transient")
			c.Request.Header.Set(codexTurnStateHeader, "turn-state-prev")
		}, handler.Responses, body)

		if recorder.Code != http.StatusTooManyRequests {
			t.Fatalf("status=%d body=%s, want 429", recorder.Code, recorder.Body.String())
		}
		if code := gjson.GetBytes(recorder.Body.Bytes(), "error.code").String(); code != "rate_limit_reached" {
			t.Fatalf("error.code=%q, want rate_limit_reached; body=%s", code, recorder.Body.String())
		}
		if retryAfter, err := strconv.Atoi(recorder.Header().Get("Retry-After")); err != nil || retryAfter < 1 {
			t.Fatalf("Retry-After=%q (err=%v), want positive integer seconds", recorder.Header().Get("Retry-After"), err)
		}
	})
}

func TestQuotaFailoverHTTPTransientHoldWaitsWithinThresholdAndFailsOverAboveThreshold(t *testing.T) {
	previousThreshold := quotaFailoverTransientHoldThreshold
	t.Cleanup(func() { quotaFailoverTransientHoldThreshold = previousThreshold })
	quotaFailoverTransientHoldThreshold = 200 * time.Millisecond

	body := []byte(`{"model":"gpt-5.5","stream":true,"input":[{"type":"compaction","encrypted_content":"enc-compaction"},{"role":"user","content":"continue"}]}`)

	t.Run("holds pinned account when remaining freeze is within threshold", func(t *testing.T) {
		var mu sync.Mutex
		var seenAuths []string
		var seenTurnStates []string

		acc1 := &auth.Account{DBID: 1, AccessToken: "at-pinned", PlanType: "pro", AccountID: "acct-1"}
		acc2 := &auth.Account{DBID: 2, AccessToken: "at-sibling", PlanType: "pro", AccountID: "acct-2"}
		handler, store := newQuotaFailoverNativeHandler(t, &database.SystemSettings{
			MaxConcurrency:       2,
			MaxRetries:           0,
			MaxRateLimitRetries:  0,
			FastSchedulerEnabled: true,
		}, func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			seenAuths = append(seenAuths, r.Header.Get("Authorization"))
			seenTurnStates = append(seenTurnStates, r.Header.Get(codexTurnStateHeader))
			mu.Unlock()
			writePinnedSuccessSSE(w)
		}, acc1, acc2)

		store.BindSessionAffinity("transient-hold-short", acc1, "")
		// MarkTransientRateLimited 下限为 15s，这里先建立瞬态冷却记录，再通过短窗口验证到期前原地等待分支。
		store.MarkTransientRateLimited(acc1, 0)
		// 调整到剩余 40ms 后自然恢复，模拟 15s 瞬时冻结尾段进入阈值内。
		quotaFailoverTransientHoldThreshold = 20 * time.Second

		go func() {
			time.Sleep(40 * time.Millisecond)
			store.ClearCooldown(acc1)
		}()

		recorder := invokeResponsesHandlerWithContext(t, func(c *gin.Context) {
			c.Request.Header.Set("Session-Id", "transient-hold-short")
			c.Request.Header.Set(codexTurnStateHeader, "turn-state-keep-cache")
		}, handler.Responses, body)

		if recorder.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s, want 200 on pinned account recovery", recorder.Code, recorder.Body.String())
		}
		mu.Lock()
		defer mu.Unlock()
		if len(seenAuths) != 1 || seenAuths[0] != "Bearer at-pinned" {
			t.Fatalf("seen auths=%v, want pinned account [Bearer at-pinned]", seenAuths)
		}
		if seenTurnStates[0] != "turn-state-keep-cache" {
			t.Fatalf("turn-state header=%q, want preserved turn-state-keep-cache", seenTurnStates[0])
		}
	})

	t.Run("fails over immediately when remaining freeze exceeds threshold", func(t *testing.T) {
		quotaFailoverTransientHoldThreshold = 5 * time.Second
		var mu sync.Mutex
		var seenAuths []string

		acc1 := &auth.Account{DBID: 1, AccessToken: "at-pinned", PlanType: "pro", AccountID: "acct-1"}
		acc2 := &auth.Account{DBID: 2, AccessToken: "at-sibling", PlanType: "pro", AccountID: "acct-2"}
		handler, store := newQuotaFailoverNativeHandler(t, nil, func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			seenAuths = append(seenAuths, r.Header.Get("Authorization"))
			mu.Unlock()
			writePinnedSuccessSSE(w)
		}, acc1, acc2)

		store.BindSessionAffinity("transient-failover-long", acc1, "")
		store.MarkTransientRateLimited(acc1, 30*time.Second)

		recorder := invokeResponsesHandlerWithContext(t, func(c *gin.Context) {
			c.Request.Header.Set("Session-Id", "transient-failover-long")
			c.Request.Header.Set(codexTurnStateHeader, "turn-state-long")
		}, handler.Responses, body)

		if recorder.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s, want 200 on sibling failover", recorder.Code, recorder.Body.String())
		}
		mu.Lock()
		defer mu.Unlock()
		if len(seenAuths) != 1 || seenAuths[0] != "Bearer at-sibling" {
			t.Fatalf("seen auths=%v, want sibling [Bearer at-sibling]", seenAuths)
		}
	})
}

func TestQuotaFailoverHTTPAllCompactionDomainAccountsThrottledReturns429(t *testing.T) {
	acc1 := &auth.Account{DBID: 1, AccessToken: "at-1", PlanType: "pro", AccountID: "acct-1"}
	acc2 := &auth.Account{DBID: 2, AccessToken: "at-2", PlanType: "team", AccountID: "acct-2"}
	handler, store := newQuotaFailoverNativeHandler(t, nil, func(w http.ResponseWriter, _ *http.Request) {
		t.Error("all throttled accounts must not be called")
		writePinnedSuccessSSE(w)
	}, acc1, acc2)

	runtimeCache := cache.NewMemory(1)
	t.Cleanup(func() { _ = runtimeCache.Close() })
	handler.SetRuntimeCache(runtimeCache)
	if err := handler.recordCompactionProvenance(context.Background(), acc1, "shared-codex-compaction"); err != nil {
		t.Fatal(err)
	}

	store.BindSessionAffinity("all-throttled-compaction", acc1, "")
	store.MarkTransientRateLimited(acc1, 45*time.Second)
	store.MarkTransientRateLimited(acc2, 20*time.Second)

	body := []byte(`{"model":"gpt-5.5","stream":true,"input":[{"type":"compaction","encrypted_content":"shared-codex-compaction"},{"role":"user","content":"continue"}]}`)
	recorder := invokeResponsesHandlerWithContext(t, func(c *gin.Context) {
		c.Request.Header.Set("Session-Id", "all-throttled-compaction")
		c.Request.Header.Set(codexTurnStateHeader, "turn-state-all-throttled")
	}, handler.Responses, body)

	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("status=%d body=%s, want 429 instead of 503/409", recorder.Code, recorder.Body.String())
	}
	if code := gjson.GetBytes(recorder.Body.Bytes(), "error.code").String(); code != "rate_limit_reached" {
		t.Fatalf("error.code=%q, want rate_limit_reached; body=%s", code, recorder.Body.String())
	}
	if retryAfter, err := strconv.Atoi(recorder.Header().Get("Retry-After")); err != nil || retryAfter < 1 {
		t.Fatalf("Retry-After=%q (err=%v), want positive integer seconds", recorder.Header().Get("Retry-After"), err)
	}
}

func TestQuotaFailoverWebSocketSameDomainCompactionAnd429Rejection(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("mid-request 429 with encrypted compaction fails over to same-domain account", func(t *testing.T) {
		previousExec := WebsocketExecuteFunc
		t.Cleanup(func() { WebsocketExecuteFunc = previousExec })

		var mu sync.Mutex
		var selectedIDs []int64
		var seenTurnStates []string
		WebsocketExecuteFunc = func(ctx context.Context, account *auth.Account, requestBody []byte, sessionID string, proxyOverride string, apiKey string, deviceCfg *DeviceProfileConfig, headers http.Header, poolRouteKey string) (*http.Response, error) {
			mu.Lock()
			selectedIDs = append(selectedIDs, account.ID())
			seenTurnStates = append(seenTurnStates, headers.Get(codexTurnStateHeader)+"|"+gjson.GetBytes(requestBody, "client_metadata.x-codex-turn-state").String())
			mu.Unlock()
			if account.ID() == 1 {
				return &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"detail":"Rate limit exceeded","error":{"code":"route_rate_limit_exceeded","message":"Rate limit exceeded"}}`)),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`data: {"type":"response.completed","response":{"id":"resp_ws_compaction_ok"}}` + "\n\n")),
			}, nil
		}

		store := auth.NewStore(nil, nil, &database.SystemSettings{
			MaxConcurrency:      2,
			MaxRetries:          2,
			MaxRateLimitRetries: 2,
			RetryIntervalMS:     1,
		})
		t.Cleanup(store.Stop)
		acc1 := &auth.Account{DBID: 1, AccessToken: "at-1", AccountID: "acct-1", PlanType: "pro"}
		acc2 := &auth.Account{DBID: 2, AccessToken: "at-2", AccountID: "acct-2", PlanType: "team"}
		store.AddAccount(acc1)
		store.AddAccount(acc2)
		store.BindSessionAffinity("ws-compaction-mid429", acc1, "")

		handler := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
		router := gin.New()
		handler.RegisterRoutes(router)
		server := httptest.NewServer(router)
		t.Cleanup(server.Close)

		conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses", nil)
		if err != nil {
			if resp != nil {
				t.Fatalf("dial ws failed: %v status=%d", err, resp.StatusCode)
			}
			t.Fatalf("dial ws failed: %v", err)
		}
		defer conn.Close()

		req := `{"type":"response.create","model":"gpt-5.5","prompt_cache_key":"ws-compaction-mid429","input":[{"type":"compaction","encrypted_content":"ws-compaction-enc"},{"role":"user","content":"continue"}],"client_metadata":{"x-codex-turn-state":"turn-ws-1"}}`
		if err := conn.WriteMessage(websocket.TextMessage, []byte(req)); err != nil {
			t.Fatalf("write ws request: %v", err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		event := readResponsesWSTerminalEvent(t, conn)
		if got := gjson.GetBytes(event, "type").String(); got != "response.completed" {
			t.Fatalf("terminal type=%q, want response.completed; body=%s", got, event)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(selectedIDs) != 2 || selectedIDs[0] != 1 || selectedIDs[1] != 2 {
			t.Fatalf("selected accounts=%v, want [1 2]", selectedIDs)
		}
		if seenTurnStates[1] != "|" {
			t.Fatalf("attempt 2 retained turn-state=%q, want stripped", seenTurnStates[1])
		}
	})

	t.Run("non-portable full input returns WS 429 rate_limit_reached and keeps connection open", func(t *testing.T) {
		previousExec := WebsocketExecuteFunc
		t.Cleanup(func() { WebsocketExecuteFunc = previousExec })
		WebsocketExecuteFunc = func(ctx context.Context, account *auth.Account, requestBody []byte, sessionID string, proxyOverride string, apiKey string, deviceCfg *DeviceProfileConfig, headers http.Header, poolRouteKey string) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`data: {"type":"response.completed","response":{"id":"resp_ws_followup"}}` + "\n\n")),
			}, nil
		}

		store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 2})
		t.Cleanup(store.Stop)
		acc1 := &auth.Account{DBID: 1, AccessToken: "at-1", AccountID: "acct-1", PlanType: "pro"}
		acc2 := &auth.Account{DBID: 2, AccessToken: "at-2", AccountID: "acct-2", PlanType: "pro"}
		store.AddAccount(acc1)
		store.AddAccount(acc2)
		store.BindSessionAffinity("ws-nonportable", acc1, "")
		store.MarkResponsesPremium5hRateLimited(acc1, time.Now().Add(time.Hour))

		handler := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
		router := gin.New()
		handler.RegisterRoutes(router)
		server := httptest.NewServer(router)
		t.Cleanup(server.Close)

		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses", nil)
		if err != nil {
			t.Fatalf("dial ws failed: %v", err)
		}
		defer conn.Close()

		badReq := `{"type":"response.create","model":"gpt-5.5","prompt_cache_key":"ws-nonportable","input":[{"type":"item_reference","id":"item_9"}],"client_metadata":{"x-codex-turn-state":"turn-ws-np"}}`
		if err := conn.WriteMessage(websocket.TextMessage, []byte(badReq)); err != nil {
			t.Fatalf("write ws request: %v", err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		event := readResponsesWSTerminalEvent(t, conn)
		if gjson.GetBytes(event, "status").Int() != http.StatusTooManyRequests || gjson.GetBytes(event, "error.code").String() != "rate_limit_reached" {
			t.Fatalf("unexpected ws error event: %s", event)
		}

		// 连接应保持可用，后续正常请求可直接走健康账号 2 完成。
		okReq := `{"type":"response.create","model":"gpt-5.5","prompt_cache_key":"ws-fresh-followup","input":"hello"}`
		if err := conn.WriteMessage(websocket.TextMessage, []byte(okReq)); err != nil {
			t.Fatalf("write followup ws request: %v", err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		followup := readResponsesWSTerminalEvent(t, conn)
		if got := gjson.GetBytes(followup, "type").String(); got != "response.completed" {
			t.Fatalf("followup terminal type=%q, want response.completed; body=%s", got, followup)
		}
	})

	t.Run("explicit previous_response_id distinguishes quota 409 from transient 429", func(t *testing.T) {
		resetResponseCacheForTest()
		t.Cleanup(resetResponseCacheForTest)
		previousExec := WebsocketExecuteFunc
		t.Cleanup(func() { WebsocketExecuteFunc = previousExec })
		WebsocketExecuteFunc = func(ctx context.Context, account *auth.Account, requestBody []byte, sessionID string, proxyOverride string, apiKey string, deviceCfg *DeviceProfileConfig, headers http.Header, poolRouteKey string) (*http.Response, error) {
			t.Fatalf("unexpected upstream call on account %d", account.ID())
			return nil, nil
		}

		store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 2})
		t.Cleanup(store.Stop)
		quotaAcc := &auth.Account{DBID: 1, AccessToken: "at-1", AccountID: "acct-1", PlanType: "pro"}
		transientAcc := &auth.Account{DBID: 2, AccessToken: "at-2", AccountID: "acct-2", PlanType: "pro"}
		healthyAcc := &auth.Account{DBID: 3, AccessToken: "at-3", AccountID: "acct-3", PlanType: "pro"}
		store.AddAccount(quotaAcc)
		store.AddAccount(transientAcc)
		store.AddAccount(healthyAcc)
		store.BindSessionAffinity("ws-prev-quota", quotaAcc, "")
		store.MarkResponsesPremium5hRateLimited(quotaAcc, time.Now().Add(time.Hour))
		store.BindSessionAffinity("ws-prev-transient", transientAcc, "")
		store.MarkTransientRateLimited(transientAcc, 30*time.Second)

		handler := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
		router := gin.New()
		handler.RegisterRoutes(router)
		server := httptest.NewServer(router)
		t.Cleanup(server.Close)

		runCase := func(session string, wantStatus int64, wantCode string) {
			t.Helper()
			conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses", nil)
			if err != nil {
				t.Fatalf("dial ws failed: %v", err)
			}
			defer conn.Close()
			req := `{"type":"response.create","model":"gpt-5.5","prompt_cache_key":"` + session + `","previous_response_id":"resp_missing","input":"next","client_metadata":{"x-codex-turn-state":"turn-ws-prev"}}`
			if err := conn.WriteMessage(websocket.TextMessage, []byte(req)); err != nil {
				t.Fatalf("write ws request: %v", err)
			}
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			event := readResponsesWSTerminalEvent(t, conn)
			if gjson.GetBytes(event, "status").Int() != wantStatus || gjson.GetBytes(event, "error.code").String() != wantCode {
				t.Fatalf("%s event=%s, want status=%d code=%s", session, event, wantStatus, wantCode)
			}
		}

		runCase("ws-prev-quota", http.StatusConflict, "previous_response_not_found")
		runCase("ws-prev-transient", http.StatusTooManyRequests, "rate_limit_reached")
	})
}

func TestQuotaFailoverCompactionDomainAndOpaqueMatrix(t *testing.T) {
	codexAcc := &auth.Account{DBID: 1, AccessToken: "at", PlanType: "pro"}
	relayAcc := &auth.Account{DBID: 2, UpstreamType: auth.UpstreamOpenAIResponses, BaseURL: "https://relay.example/v1", APIKey: "sk"}
	grokAcc := grokCompactionTestAccount(3, "https://grok.example", true)

	if domain, ok := quotaFailoverCompactionDomain(codexAcc, compactionAffinityResolution{}); !ok || domain != nativeCodexCompactionDomain {
		t.Fatalf("codex fallback domain=(%q,%v), want (%q,true)", domain, ok, nativeCodexCompactionDomain)
	}
	if domain, ok := quotaFailoverCompactionDomain(relayAcc, compactionAffinityResolution{}); !ok || domain != "responses:https://relay.example/v1" {
		t.Fatalf("relay fallback domain=(%q,%v), want (responses:https://relay.example/v1,true)", domain, ok)
	}
	if domain, ok := quotaFailoverCompactionDomain(grokAcc, compactionAffinityResolution{}); ok || domain != "grok:account:3" {
		t.Fatalf("grok domain=(%q,%v), want (grok:account:3,false)", domain, ok)
	}
	// provenance 兼容域与原绑定账号冲突时必须拒绝迁移。
	if domain, ok := quotaFailoverCompactionDomain(codexAcc, compactionAffinityResolution{
		Known:               true,
		CompatibilityDomain: "responses:https://relay.example/v1",
	}); ok || domain != "" {
		t.Fatalf("conflicting domain=(%q,%v), want (\"\",false)", domain, ok)
	}

	compactionItem := gjson.Parse(`{"type":"compaction","encrypted_content":"enc"}`)
	compactionSummaryItem := gjson.Parse(`{"type":"compaction_summary","encrypted_content":"enc"}`)
	reasoningItem := gjson.Parse(`{"type":"reasoning","encrypted_content":"enc"}`)
	itemRef := gjson.Parse(`{"type":"item_reference","id":"item_1"}`)
	otherEncrypted := gjson.Parse(`{"type":"custom_opaque","encrypted_content":"enc"}`)

	if !quotaFailoverOpaqueItem(compactionItem) {
		t.Fatal("default strict quotaFailoverOpaqueItem should treat compaction as opaque")
	}
	allowOpts := quotaFailoverReplayOptions{allowEncryptedCompaction: true}
	if quotaFailoverOpaqueItemWithOptions(compactionItem, allowOpts) {
		t.Fatal("allowEncryptedCompaction should admit compaction")
	}
	if quotaFailoverOpaqueItemWithOptions(compactionSummaryItem, allowOpts) {
		t.Fatal("allowEncryptedCompaction should admit compaction_summary")
	}
	if quotaFailoverOpaqueItemWithOptions(reasoningItem, allowOpts) {
		t.Fatal("reasoning should remain portable")
	}
	if !quotaFailoverOpaqueItemWithOptions(itemRef, allowOpts) {
		t.Fatal("item_reference must never become portable")
	}
	if !quotaFailoverOpaqueItemWithOptions(otherEncrypted, allowOpts) {
		t.Fatal("unknown encrypted item must never become portable")
	}
}

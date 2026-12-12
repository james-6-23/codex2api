package proxy

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/codex2api/auth"
)

func TestPersistentTimingUsesFinalMode(t *testing.T) {
	prev := CurrentRuntimeSettings()
	t.Cleanup(func() { ApplyRuntimeSettings(prev) })
	settings := DefaultRuntimeSettings()
	settings.FirstTokenTimeoutSec = 30
	ApplyRuntimeSettings(settings)
	for _, tc := range []struct {
		name, body string
		persistent bool
	}{
		{"cli", `{"model":"gpt-6.3-astra","reasoning":{"effort":"disabled"}}`, true},
		{"snapshot", `{"model":"gpt-6.3-astra-2026-12-11","reasoning":{"effort":"disabled"}}`, true},
		{"non-astra cli", `{"model":"gpt-6.2-astra","reasoning":{"effort":"disabled"}}`, false},
		{"public", `{"model":"gpt-6.3-astra","reasoning":{"experimental":{"persistent":{"deadline":"24h"}}}}`, true},
		{"public extension", `{"model":"custom","reasoning":{"experimental":{"persistent":{"deadline":"24h"}}}}`, true},
		{"false positive", `{"model":"custom","input":"persistent","metadata":{"persistent":true},"tools":[{"type":"clock"}],"background":true}`, false},
		{"null", `{"model":"custom","reasoning":{"experimental":{"persistent":null}}}`, false},
		{"last valid", `{"model":"gpt-6.3-astra","reasoning":{"effort":"high"},"input":[{"type":"configuration_update","reasoning":{"effort":"disabled"}},{"type":"configuration_update","reasoning":{"effort":"invalid"}}]}`, true},
		{"back to fixed", `{"model":"gpt-6.3-astra","reasoning":{"effort":"disabled"},"input":[{"type":"configuration_update","reasoning":{"effort":"max"}}]}`, false},
		{"public back to fixed", `{"model":"custom","reasoning":{"experimental":{"persistent":{}}},"input":[{"type":"configuration_update","reasoning":{"effort":"high"}}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, cancel := context.WithCancel(context.Background())
			defer cancel()
			guard := newFirstTokenTimeoutGuard(currentFirstTokenTimeout(), cancel)
			defer guard.Stop()
			if isPersistentResponsesRequest([]byte(tc.body)) != tc.persistent {
				t.Fatal("wrong request classification")
			}
			ctx, _, err := prepareOpenAIModelControls(withFirstTokenTimeoutGuard(base, guard), []byte(tc.body))
			want := 30 * time.Second
			if tc.persistent {
				want = 600 * time.Second
			}
			if err != nil || guard.duration() != want || IsPersistentResponsesTurn(ctx) != tc.persistent || ResponsesTurnSilenceExempt(ctx) != tc.persistent {
				t.Fatalf("watchdog=%v mode=%+v err=%v", guard.duration(), responsesTurnFromContext(ctx), err)
			}
			if IsPersistentResponsesTurn(base) {
				t.Fatal("attempt state leaked into parent context")
			}
		})
	}
}

func TestPersistentWatchdogDeadlineAndCancellation(t *testing.T) {
	prev := CurrentRuntimeSettings()
	t.Cleanup(func() { ApplyRuntimeSettings(prev) })
	settings := DefaultRuntimeSettings()
	settings.FirstTokenTimeoutSec = 20
	ApplyRuntimeSettings(settings)
	synctest.Test(t, func(t *testing.T) {
		base, cancel := context.WithCancel(context.Background())
		defer cancel()
		guard := newFirstTokenTimeoutGuard(currentFirstTokenTimeout(), cancel)
		defer guard.Stop()
		time.Sleep(10 * time.Second)
		turn := withResponsesTurnMode(withFirstTokenTimeoutGuard(base, guard), "persistent")
		guard.MarkProgress("response.in_progress")
		time.Sleep(589 * time.Second)
		synctest.Wait()
		if turn.Err() != nil || guard.TimedOut() {
			t.Fatal("expired before persistent deadline")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if turn.Err() == nil || !guard.TimedOut() {
			t.Fatal("timer must count from attempt start")
		}
	})
	synctest.Test(t, func(t *testing.T) {
		base, cancel := context.WithCancel(context.Background())
		guard := newFirstTokenTimeoutGuard(currentFirstTokenTimeout(), cancel)
		ctx := withFirstTokenTimeoutGuard(base, guard)
		turn := withResponsesTurnMode(ctx, "persistent")
		guard.MarkProgress("response.output_item.added")
		guard.extendTo(time.Hour)
		time.Sleep(2 * time.Hour)
		synctest.Wait()
		if guard.TimedOut() || turn.Err() != nil {
			t.Fatal("disarmed timer restarted")
		}
		cancel()
		if turn.Err() != context.Canceled {
			t.Fatal("persistent mode lost cancellation")
		}
	})
	for _, compaction := range []bool{false, true} {
		base := time.Duration(0)
		if compaction {
			base = 20 * time.Second
		}
		guard := newFirstTokenTimeoutGuard(firstTokenTimeoutForRequest(base, compaction), func() { t.Error("disabled timer fired") })
		_ = withResponsesTurnMode(withFirstTokenTimeoutGuard(context.Background(), guard), "persistent")
		if guard != nil {
			t.Fatal("persistent mode must not install a disabled watchdog")
		}
	}
	for _, tc := range []struct{ ordinary, persistent, want int }{
		{20, 0, 20},
		{20, 900, 900},
		{600, 400, 600},
	} {
		settings.FirstTokenTimeoutSec = tc.ordinary
		settings.PersistentFirstTokenTimeoutSec = tc.persistent
		settings.PersistentSilenceExempt = false
		ApplyRuntimeSettings(settings)
		guard := newFirstTokenTimeoutGuard(currentFirstTokenTimeout(), func() {})
		turn := withResponsesTurnMode(withFirstTokenTimeoutGuard(context.Background(), guard), "persistent")
		guard.Stop()
		ApplyRuntimeSettings(DefaultRuntimeSettings())
		want := time.Duration(tc.want) * time.Second
		if guard.duration() != want || responsesTurnFromContext(turn).headerWait != want || ResponsesTurnSilenceExempt(turn) {
			t.Fatalf("dispatch settings %+v not retained: timer=%s turn=%+v", tc, guard.duration(), responsesTurnFromContext(turn))
		}
	}
}

func TestPersistentTimingAfterPayloadRulesAndRetry(t *testing.T) {
	prev, oldExecute := CurrentRuntimeSettings(), WebsocketExecuteFunc
	t.Cleanup(func() { ApplyRuntimeSettings(prev); WebsocketExecuteFunc = oldExecute })
	ApplyRuntimeSettings(DefaultRuntimeSettings())
	withPayloadRules(t, `{"override":[{"account_plans":["pro"],"params":{"reasoning.effort":"disabled"}},{"account_plans":["plus"],"params":{"reasoning.effort":"low"}}]}`)
	const body = `{"model":"gpt-6.3-astra","input":"go","reasoning":{"effort":"high"}}`
	for _, plan := range []string{"pro", "plus"} {
		account := &auth.Account{DBID: 99, PlanType: plan, AccessToken: "synthetic"}
		ctx, cancel := context.WithCancel(context.Background())
		guard := newFirstTokenTimeoutGuard(30*time.Second, cancel)
		ctx = withFirstTokenTimeoutGuard(ctx, guard)
		ctx = WithPayloadRuleIdentity(ctx, (&PayloadRuleIdentity{}).WithSelectedAccount(account, nil))
		WebsocketExecuteFunc = func(ctx context.Context, _ *auth.Account, body []byte, _, _, _ string, _ *DeviceProfileConfig, _ http.Header, _ string) (*http.Response, error) {
			want := plan == "pro"
			if IsPersistentResponsesTurn(ctx) != want || ResponsesTurnSilenceExempt(ctx) != want || (guard.duration() == 600*time.Second) != want {
				t.Fatalf("plan %s got mode=%+v wait=%s body=%s", plan, responsesTurnFromContext(ctx), guard.duration(), body)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		resp, err := ExecuteRequest(ctx, account, []byte(body), "session", "", "synthetic", nil, nil, true)
		guard.Stop()
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
	}
}

func TestPersistentHTTPHeaderPoolIsolation(t *testing.T) {
	t.Setenv("CODEX_TRANSPORT_MODE", "standard")
	withResin(t, nil)
	previous := CurrentRuntimeSettings()
	t.Cleanup(func() { ApplyRuntimeSettings(previous) })
	ApplyRuntimeSettings(DefaultRuntimeSettings())
	account := &auth.Account{DBID: 998203}
	normal := context.Background()
	long := withResponsesTurnMode(normal, "persistent")
	defer recycleRequestClient(normal, account, "")
	defer recycleRequestClient(long, account, "")
	client := getRequestClient(long, account, "")
	standard := getRequestClient(normal, account, "")
	if client == standard || client.Transport.(*http.Transport).ResponseHeaderTimeout != 600*time.Second || standard.Transport.(*http.Transport).ResponseHeaderTimeout != 5*time.Minute {
		t.Fatal("ordinary and persistent HTTP header deadlines must be isolated")
	}
	if ResolveCodexRequestEgress(long, account, "https://example.test/responses", "", false).Client() != client {
		t.Fatal("Codex and relay transport selection disagree")
	}
	recycleRequestClient(long, account, "")
	if getRequestClient(normal, account, "") != standard || getRequestClient(long, account, "") == client {
		t.Fatal("recycled wrong client")
	}
}

func TestPersistentUTLSClientTTLSweep(t *testing.T) {
	server, conn := newIdleHTTP2ClientConn(t)
	defer server.Close()
	defer conn.Close()
	if !conn.ReserveNewRequest() {
		t.Fatal("reserve HTTP/2 request")
	}
	rt := NewUTLSTransport("").(*utlsRoundTripper)
	entry := &utlsConn{conn: conn}
	entry.lastUsed.Store(time.Now().Add(-time.Hour).UnixNano())
	rt.connections["example.test"] = entry
	client := &poolEntry{client: &http.Client{Transport: rt}}
	client.lastUsed.Store(time.Now().Add(-time.Hour).UnixNano())
	key := "test-persistent-utls-ttl"
	clientPool.Store(key, client)
	defer clientPool.Delete(key)
	evictExpiredClients()
	if _, ok := clientPool.Load(key); !ok || conn.State().Closing || conn.State().Closed || rt.connCountForTest() != 1 {
		t.Fatal("TTL sweep started a forced shutdown of a busy stream")
	}
	req, _ := http.NewRequest(http.MethodGet, "http://example.test/", nil)
	resp, err := conn.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for entry.busy() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	evictExpiredClients()
	if _, ok := clientPool.Load(key); ok || rt.connCountForTest() != 0 || !conn.State().Closed {
		t.Fatal("drained connection survived idle sweep")
	}
}

package proxy

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

const claudeCreditBalanceRejectionBody = `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API. Please go to Plans & Billing to upgrade or purchase credits."},"request_id":"req_test"}`

const claudeCreditBalanceRequestBody = `{"model":"claude-sonnet-4-6","max_tokens":32,"messages":[{"role":"user","content":"hi"}]}`

const claudeCreditBalanceSuccessBody = `{"id":"msg_test","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"text","text":"OK"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`

func TestIsClaudeCreditBalanceRejection(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{name: "anthropic credit balance", status: http.StatusBadRequest, body: claudeCreditBalanceRejectionBody, want: true},
		{name: "billing error type", status: http.StatusBadRequest, body: `{"type":"error","error":{"type":"billing_error","message":"Your credit balance is too low to access the Anthropic API."}}`, want: true},
		{name: "flattened relay error", status: http.StatusBadRequest, body: `{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API."}`, want: true},
		{name: "payment required keeps existing path", status: http.StatusPaymentRequired, body: claudeCreditBalanceRejectionBody},
		{name: "rate limit", status: http.StatusTooManyRequests, body: claudeCreditBalanceRejectionBody},
		{name: "ordinary invalid request", status: http.StatusBadRequest, body: `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: Field required"}}`},
		{name: "echoed content outside error fields", status: http.StatusBadRequest, body: `{"type":"error","error":{"type":"invalid_request_error","message":"messages.0.content: invalid"},"echo":"Your credit balance is too low"}`},
		{name: "other error type", status: http.StatusBadRequest, body: `{"type":"error","error":{"type":"authentication_error","message":"Your credit balance is too low"}}`},
		{name: "marker split across fields", status: http.StatusBadRequest, body: `{"error":{"type":"invalid_request_error","message":"credit balance"},"message":"is too low"}`},
		{name: "explicit cyber policy keeps terminal handling", status: http.StatusBadRequest, body: `{"error":{"type":"invalid_request_error","code":"cyber_policy","message":"Your credit balance is too low"}}`},
		{name: "empty body", status: http.StatusBadRequest, body: ``},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isClaudeCreditBalanceRejection(tc.status, []byte(tc.body)); got != tc.want {
				t.Fatalf("isClaudeCreditBalanceRejection(%d) = %t, want %t", tc.status, got, tc.want)
			}
		})
	}
}

func newClaudeCreditBalanceTestHandler(t *testing.T, maxRetries int) (*auth.Store, *Handler) {
	t.Helper()
	t.Setenv("CODEX_TRANSPORT_MODE", "standard")
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 2, MaxRetries: maxRetries})
	t.Cleanup(store.Stop)
	// NewStore treats MaxRetries <= 0 as the default budget; set the exact
	// budget so a zero value really disables retries.
	store.SetMaxRetries(maxRetries)
	return store, NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
}

func newClaudeCreditBalanceAPIKeyAccount(id int64) *auth.Account {
	return &auth.Account{DBID: id, UpstreamType: auth.UpstreamClaude, ClaudeAuthKind: auth.ClaudeAuthKindAPIKey, AccessToken: "key", ClaudeBaseURL: "https://example.com", Status: auth.StatusReady, Models: []string{"claude-sonnet-4-6"}}
}

func invokeClaudeCreditBalanceMessages(handler *Handler, body string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
	handler.Messages(c)
	return recorder
}

func jsonResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

// A promotional API key can serve ordinary API traffic while Anthropic refuses
// to bill another kind of usage to it. The rejected request must move to
// another pool account instead of surfacing the billing error, and the
// rejected account must stay schedulable for the traffic it can serve.
func TestClaudeCreditBalanceRejectionFailsOverToAnotherAccount(t *testing.T) {
	store, handler := newClaudeCreditBalanceTestHandler(t, 1)
	apiKeyAccount := newClaudeCreditBalanceAPIKeyAccount(965101)
	oauthAccount := &auth.Account{DBID: 965102, UpstreamType: auth.UpstreamClaude, AccessToken: "test-token", AccountID: "test-account", Status: auth.StatusReady, Models: []string{"claude-sonnet-4-6"}}
	accounts := map[int64]*auth.Account{apiKeyAccount.DBID: apiKeyAccount, oauthAccount.DBID: oauthAccount}
	var calls []int64
	for _, account := range accounts {
		account := account
		store.AddAccount(account)
		installClaudeBoundaryTransport(t, account, func(req *http.Request) (*http.Response, error) {
			_, _ = io.Copy(io.Discard, req.Body)
			calls = append(calls, account.DBID)
			if len(calls) == 1 {
				return jsonResponse(http.StatusBadRequest, claudeCreditBalanceRejectionBody), nil
			}
			return jsonResponse(http.StatusOK, claudeCreditBalanceSuccessBody), nil
		})
	}

	recorder := invokeClaudeCreditBalanceMessages(handler, claudeCreditBalanceRequestBody)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"text":"OK"`) {
		t.Fatalf("credit-balance rejection was not failed over: status=%d calls=%v body=%s", recorder.Code, calls, recorder.Body.String())
	}
	if len(calls) != 2 || calls[0] == calls[1] {
		t.Fatalf("expected one rejected attempt and one different account, calls=%v", calls)
	}
	rejected := accounts[calls[0]]
	if rejected.HasActiveCooldown() {
		t.Fatal("credit-balance rejection must not cool down the whole account")
	}
	if rejected.FailureStreak != 0 || rejected.LastFailureKind != "" {
		t.Fatalf("credit-balance rejection penalized account health: streak=%d kind=%q", rejected.FailureStreak, rejected.LastFailureKind)
	}
}

// With no other account able to serve the request, the client must still see
// the upstream billing reason (unchanged behaviour), not a generic pool 503,
// and the gateway must not loop on the rejecting account.
func TestClaudeCreditBalanceRejectionKeepsUpstreamReasonWhenPoolExhausted(t *testing.T) {
	for _, maxRetries := range []int{0, 1} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("retries=%d/stream=%t", maxRetries, stream), func(t *testing.T) {
				store, handler := newClaudeCreditBalanceTestHandler(t, maxRetries)
				id := int64(965110 + maxRetries*10)
				if stream {
					id++
				}
				account := newClaudeCreditBalanceAPIKeyAccount(id)
				store.AddAccount(account)
				calls := 0
				installClaudeBoundaryTransport(t, account, func(req *http.Request) (*http.Response, error) {
					_, _ = io.Copy(io.Discard, req.Body)
					calls++
					return jsonResponse(http.StatusBadRequest, claudeCreditBalanceRejectionBody), nil
				})
				body := strings.TrimSuffix(claudeCreditBalanceRequestBody, "}") + fmt.Sprintf(`,"stream":%t}`, stream)
				recorder := invokeClaudeCreditBalanceMessages(handler, body)
				if recorder.Code != http.StatusBadRequest || calls != 1 {
					t.Fatalf("status=%d calls=%d body=%s", recorder.Code, calls, recorder.Body.String())
				}
				responseBody := recorder.Body.String()
				if !strings.Contains(responseBody, "credit balance is too low") || !strings.Contains(responseBody, `"type":"invalid_request_error"`) {
					t.Fatalf("upstream billing reason was not preserved: %s", responseBody)
				}
				if account.HasActiveCooldown() || account.FailureStreak != 0 {
					t.Fatalf("credit-balance rejection changed account state: cooldown=%t streak=%d", account.HasActiveCooldown(), account.FailureStreak)
				}
			})
		}
	}
}

// The failover spends the configured retry budget: with retries disabled the
// rejection is returned at once even when another account is available.
func TestClaudeCreditBalanceRejectionRespectsDisabledRetries(t *testing.T) {
	store, handler := newClaudeCreditBalanceTestHandler(t, 0)
	calls := 0
	for _, id := range []int64{965131, 965132} {
		account := newClaudeCreditBalanceAPIKeyAccount(id)
		store.AddAccount(account)
		installClaudeBoundaryTransport(t, account, func(req *http.Request) (*http.Response, error) {
			_, _ = io.Copy(io.Discard, req.Body)
			calls++
			if calls == 1 {
				return jsonResponse(http.StatusBadRequest, claudeCreditBalanceRejectionBody), nil
			}
			return jsonResponse(http.StatusOK, claudeCreditBalanceSuccessBody), nil
		})
	}
	recorder := invokeClaudeCreditBalanceMessages(handler, claudeCreditBalanceRequestBody)
	if recorder.Code != http.StatusBadRequest || calls != 1 || !strings.Contains(recorder.Body.String(), "credit balance is too low") {
		t.Fatalf("zero retry budget must not fail over: status=%d calls=%d body=%s", recorder.Code, calls, recorder.Body.String())
	}
}

// The rejection itself adds no cooldown, but authoritative unified quota
// headers on the same response still report account-wide window exhaustion and
// keep their existing cooldown handling.
func TestClaudeCreditBalanceRejectionKeepsAuthoritativeQuotaCooldown(t *testing.T) {
	store, handler := newClaudeCreditBalanceTestHandler(t, 1)
	accounts := map[int64]*auth.Account{}
	var calls []int64
	for _, id := range []int64{965141, 965142} {
		account := &auth.Account{DBID: id, UpstreamType: auth.UpstreamClaude, AccessToken: "test-token", AccountID: "test-account", Status: auth.StatusReady, Models: []string{"claude-sonnet-4-6"}}
		accounts[id] = account
		store.AddAccount(account)
		installClaudeBoundaryTransport(t, account, func(req *http.Request) (*http.Response, error) {
			_, _ = io.Copy(io.Discard, req.Body)
			calls = append(calls, account.DBID)
			if len(calls) == 1 {
				resp := jsonResponse(http.StatusBadRequest, claudeCreditBalanceRejectionBody)
				resp.Header.Set("anthropic-ratelimit-unified-status", "rejected")
				resp.Header.Set("anthropic-ratelimit-unified-5h-utilization", "1.0")
				resp.Header.Set("anthropic-ratelimit-unified-5h-reset", fmt.Sprint(time.Now().Add(time.Hour).Unix()))
				return resp, nil
			}
			return jsonResponse(http.StatusOK, claudeCreditBalanceSuccessBody), nil
		})
	}
	recorder := invokeClaudeCreditBalanceMessages(handler, claudeCreditBalanceRequestBody)
	if recorder.Code != http.StatusOK || len(calls) != 2 || calls[0] == calls[1] {
		t.Fatalf("credit-balance rejection was not failed over: status=%d calls=%v body=%s", recorder.Code, calls, recorder.Body.String())
	}
	if !accounts[calls[0]].HasActiveCooldown() {
		t.Fatal("authoritative unified quota rejection must keep its account cooldown")
	}
}

// Ordinary request-content 400s keep their historical non-retryable contract.
func TestClaudeOrdinaryBadRequestDoesNotFailOver(t *testing.T) {
	store, handler := newClaudeCreditBalanceTestHandler(t, 1)
	calls := 0
	for _, id := range []int64{965121, 965122} {
		account := newClaudeCreditBalanceAPIKeyAccount(id)
		store.AddAccount(account)
		installClaudeBoundaryTransport(t, account, func(req *http.Request) (*http.Response, error) {
			_, _ = io.Copy(io.Discard, req.Body)
			calls++
			return jsonResponse(http.StatusBadRequest, `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: Field required"}}`), nil
		})
	}
	recorder := invokeClaudeCreditBalanceMessages(handler, claudeCreditBalanceRequestBody)
	if recorder.Code != http.StatusBadRequest || calls != 1 || !strings.Contains(recorder.Body.String(), "max_tokens: Field required") {
		t.Fatalf("ordinary 400 must not fail over: status=%d calls=%d body=%s", recorder.Code, calls, recorder.Body.String())
	}
}

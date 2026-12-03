package proxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/config"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

func TestNativeImagesRetryUsesOneTurnAndOnlyOnExplicitRejection(t *testing.T) {
	previousResin := resinCfg.Load()
	t.Cleanup(func() { resinCfg.Store(previousResin) })
	for _, tc := range []struct {
		name       string
		status     int
		wantCalls  int32
		wantStatus int
		accounts   int
	}{
		{"rate limited", http.StatusTooManyRequests, 2, http.StatusOK, 2},
		{"no other account", http.StatusTooManyRequests, 1, http.StatusTooManyRequests, 1},
		{"ambiguous server error", http.StatusBadGateway, 1, http.StatusBadGateway, 2},
		{"redirect", http.StatusTemporaryRedirect, 1, http.StatusTemporaryRedirect, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			type observation struct{ auth, turn string }
			observations := make(chan observation, 3)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				observations <- observation{r.Header.Get("Authorization"), r.Header.Get(codexImageTurnHeader)}
				if calls.Add(1) == 1 {
					w.Header().Set("Location", "/wrong")
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, `{"error":{"message":"refused"}}`)
					return
				}
				_, _ = io.WriteString(w, `{"data":[]}`)
			}))
			t.Cleanup(server.Close)
			SetResinConfig(&ResinConfig{BaseURL: server.URL, PlatformName: "images-retry-test"})
			store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 1, MaxRetries: 2, MaxRateLimitRetries: 2})
			t.Cleanup(store.Stop)
			for index, token := range []string{"test-a", "test-b"}[:tc.accounts] {
				store.AddAccount(&auth.Account{DBID: int64(index + 1), AccountID: token, AccessToken: token, PlanType: "plus", GroupIDs: []int64{10}})
			}
			db := newTestModelRegistryDB(t)
			handler := NewHandler(store, db, &config.Config{AllowAnonymousV1: true}, nil)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
			scope := database.APIKeyScopeLimit{ScopeType: database.APIKeyScopeTypeGroup, ScopeID: 10, MaxConcurrency: 1}
			c.Set(contextScopeBudgetGate, newScopeBudgetGate(959, []database.APIKeyScopeLimit{scope}))
			handler.forwardNativeImagesRequest(c, c.Request.URL.Path, "gpt-image-2", "gpt-image-2", "", []byte(`{"model":"gpt-image-2","prompt":"draw"}`))
			if got := calls.Load(); got != tc.wantCalls || recorder.Code != tc.wantStatus {
				t.Fatalf("got %d calls, HTTP %d (%s); want %d calls, HTTP %d", got, recorder.Code, recorder.Body.String(), tc.wantCalls, tc.wantStatus)
			}
			first := <-observations
			if first.turn == "" || first.auth == "" {
				t.Fatal("missing account identity or turn ID")
			}
			if tc.wantCalls > 1 {
				if second := <-observations; second.turn != first.turn || second.auth == first.auth {
					t.Fatal("retry must use another account and retain the same turn ID")
				}
			}
			if got := APIKeyScopeInflight(959, database.APIKeyScopeTypeGroup, 10); got != 0 {
				t.Fatalf("scope leases after response = %d, want 0", got)
			}
			logs := grokMediaUsageLogs(t, db, time.Now())
			if len(logs) != int(tc.wantCalls) {
				t.Fatalf("logged %d attempts, want %d", len(logs), tc.wantCalls)
			}
			for _, log := range logs {
				if log.IsRetryAttempt != (log.AttemptIndex < int(tc.wantCalls)) {
					t.Fatalf("wrong retry flag on attempt %d (HTTP %d)", log.AttemptIndex, log.StatusCode)
				}
			}
		})
	}
}

func TestNativeImagesRequiresOfficialOAuthCredentials(t *testing.T) {
	for _, upstream := range []string{"", "codex", " Codex "} {
		if !nativeImagesOAuthAccount(&auth.Account{UpstreamType: upstream, AccessToken: "official"}) {
			t.Fatalf("expected official upstream type %q to qualify", upstream)
		}
	}
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 1})
	t.Cleanup(store.Stop)
	for i, account := range []*auth.Account{
		{UpstreamType: auth.UpstreamOpenAIResponses, BaseURL: "https://example.invalid", APIKey: "relay", AccessToken: "unexpected"},
		{UpstreamType: auth.UpstreamOpenAIResponses, AccessToken: "incomplete-relay"},
		{UpstreamType: "future-provider", AccessToken: "unknown"},
		{CodexAuthMode: auth.CodexAuthModeAgentIdentity, AgentRuntimeID: "task", AgentPrivateKey: "key", AccessToken: "unexpected"},
		{CodexAuthMode: auth.CodexAuthModeAgentIdentity, AccessToken: "incomplete-agent"},
	} {
		account.DBID = int64(i + 1)
		store.AddAccount(account)
		if nativeImagesOAuthAccount(account) {
			t.Fatalf("accepted unsupported candidate #%d", account.ID())
		}
	}
	h := NewHandler(store, nil, &config.Config{AllowAnonymousV1: true}, nil)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
	h.forwardNativeImagesRequest(c, c.Request.URL.Path, "gpt-image-2", "gpt-image-2", "", []byte(`{"model":"gpt-image-2","prompt":"draw"}`))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("pool without official OAuth credentials returned %d, want 503", rec.Code)
	}
}

func TestNativeImageUsageTracksOnlyReportedTokensAndImageDimensions(t *testing.T) {
	const base = `{"data":[{"b64_json":"` + tinyPNGBase64 + `"}]`
	var input database.UsageLogInput
	recordNativeImagesUsage(&input, "gpt-image-2", []byte(base+"}"))
	if input.ImageCount != 1 || input.ImageWidth != 1 || input.ImageHeight != 1 || input.ImageBytes != 68 || input.ImageFormat != "png" ||
		input.OutputTokens != 0 || input.ImageReportedModel != "" || input.UpstreamResponseModel != "" {
		t.Fatalf("unexpected native usage without upstream token/model fields: %+v", input)
	}
	recordNativeImagesUsage(&input, "gpt-image-2", []byte(base+`,"model":"container","image_model":"gpt-image-reported","usage":{"input_tokens":12,"output_tokens":34,"total_tokens":46,"input_tokens_details":{"image_tokens":2},"output_tokens_details":{"image_tokens":31}}}`))
	if input.InputTokens != 12 || input.OutputTokens != 34 || input.TotalTokens != 46 || input.ImageInputTokens != 2 || input.ImageOutputTokens != 31 ||
		input.ImageReportedModel != "gpt-image-reported" || input.UpstreamResponseModel != "container" || input.ImageSentModel != "gpt-image-2" {
		t.Fatalf("native upstream reports were lost: %+v", input)
	}
}

func TestNativeImagesLocalQuotaFailureRecordsNoUpstreamDispatch(t *testing.T) {
	previousResin := resinCfg.Load()
	t.Cleanup(func() { resinCfg.Store(previousResin) })
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("local quota rejection reached upstream")
	}))
	t.Cleanup(server.Close)
	SetResinConfig(&ResinConfig{BaseURL: server.URL, PlatformName: "images-quota-test"})
	db := newTestModelRegistryDB(t)
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 1})
	t.Cleanup(store.Stop)
	account := &auth.Account{DBID: 1, AccountID: "workspace", AccessToken: "credential"}
	store.AddAccount(account)
	h := NewHandler(store, db, &config.Config{AllowAnonymousV1: true}, nil)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	quota := &apiKeyModelRequestQuota{keyID: 1, rules: []database.APIKeyModelRequestLimit{{Model: "gpt-image-2"}}}
	ctx := context.WithValue(context.Background(), apiKeyModelRequestContextKey{}, quota)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil).WithContext(ctx)
	h.forwardNativeImagesRequest(c, c.Request.URL.Path, "gpt-image-2", "gpt-image-2", "", []byte(`{"model":"gpt-image-2","prompt":"draw"}`))
	logs := grokMediaUsageLogs(t, db, time.Now())
	if rec.Code != http.StatusServiceUnavailable || len(logs) != 1 {
		t.Fatalf("HTTP %d, logged %d rows", rec.Code, len(logs))
	}
	if entry := logs[0]; entry.StatusCode != rec.Code || entry.ImageSentModel != "" || entry.UpstreamEndpoint != "" || entry.UpstreamErrorKind != "local" || entry.IsRetryAttempt {
		t.Fatalf("local rejection logged as upstream dispatch: %+v", entry)
	}
}

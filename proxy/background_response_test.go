package proxy

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const backgroundRequest = `{"model":"gpt-5.5","input":"hello","background":true}`
const backgroundCompleted = `{"id":"resp_job","status":"completed","model":"gpt-5.5","output":[],"usage":{"input_tokens":1000,"output_tokens":100,"total_tokens":1100}}`

type backgroundFixture struct {
	handler *Handler
	router  *gin.Engine
	db      *database.DB
	owner   int64
}

func newBackgroundFixture(t *testing.T, serve http.HandlerFunc) *backgroundFixture {
	t.Helper()
	prev := CurrentRuntimeSettings()
	t.Cleanup(func() { ApplyRuntimeSettings(prev) })
	settings := DefaultRuntimeSettings()
	settings.BackgroundResponsesEnabled = true
	ApplyRuntimeSettings(settings)
	server := httptest.NewServer(serve)
	t.Cleanup(server.Close)
	db := newTestModelRegistryDB(t)
	owner, err := db.InsertAPIKeyWithOptions(t.Context(), database.APIKeyInput{Name: "owner", Key: "sk-test-background-owner", Limits: database.APIKeyLimits{MaxConcurrency: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertAPIKey(t.Context(), "other", "sk-test-background-other"); err != nil {
		t.Fatal(err)
	}
	store := auth.NewStore(db, nil, &database.SystemSettings{MaxConcurrency: 4, MaxRetries: 1, MaxRateLimitRetries: 1})
	t.Cleanup(store.Stop)
	for i := range 2 {
		id, err := db.InsertOpenAIResponsesAccount(t.Context(), "relay", map[string]any{
			"upstream_type": auth.UpstreamOpenAIResponses, "api_key": fmt.Sprintf("relay-%d", i+1), "base_url": server.URL,
			"models": []string{"gpt-5.5", "gpt-6.3-astra"}, "plan_type": "api",
		}, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := store.LoadAccountByID(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	fixture := &backgroundFixture{db: db, owner: owner}
	fixture.restart(store)
	return fixture
}
func (f *backgroundFixture) restart(store *auth.Store) {
	f.handler = NewHandler(store, f.db, nil, nil)
	f.router = gin.New()
	f.handler.RegisterRoutes(f.router)
}
func (f *backgroundFixture) send(method, path, key, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer sk-test-background-"+key)
	req.Header.Set("Content-Type", "application/json")
	f.router.ServeHTTP(rec, req)
	return rec
}
func (f *backgroundFixture) expect(t *testing.T, status int, method, path, key, body string) string {
	t.Helper()
	rec := f.send(method, path, key, body)
	if rec.Code != status {
		t.Fatalf("%s %s status=%d want=%d body=%s", method, path, rec.Code, status, rec.Body.String())
	}
	return rec.Body.String()
}

func TestBackgroundResponseOwnershipAndSettlement(t *testing.T) {
	var posts, gets atomic.Int32
	var submitted atomic.Value
	f := newBackgroundFixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "POST" {
			posts.Add(1)
			submitted.Store(r.Header.Get("Authorization"))
			if !wantsBackgroundResponse(readUpstreamRequestBody(r)) || r.URL.Path != "/v1/responses" {
				t.Errorf("invalid create")
			}
			w.WriteHeader(202)
			_, _ = io.WriteString(w, `{"id":"resp_job","status":"queued","output":[]}`)
			return
		}
		gets.Add(1)
		if r.Header.Get("Authorization") != submitted.Load() || r.URL.Path != "/v1/responses/resp_job" {
			t.Errorf("lost account or response")
		}
		_, _ = io.WriteString(w, backgroundCompleted)
	})
	created := f.expect(t, 202, "POST", "/v1/responses", "owner", backgroundRequest)
	if gjson.Get(created, "status").String() != "queued" || posts.Load() != 1 {
		t.Fatalf("create=%s posts=%d", created, posts.Load())
	}
	b, err := f.db.ResponseBinding(t.Context(), "resp_job")
	if err != nil || b == nil || b.Settled || b.APIKeyID != f.owner || b.ExpiresAt-b.CreatedAt != int64(25*time.Hour/time.Second) {
		t.Fatalf("bad binding %+v %v", b, err)
	}
	f.expect(t, 429, "POST", "/responses", "owner", backgroundRequest)
	f.expect(t, 404, "GET", "/responses/resp_job", "other", "")
	f.expect(t, 404, "POST", "/v1/responses/resp_job/cancel", "other", "")
	f.expect(t, 409, "POST", "/responses", "other", `{"model":"gpt-5.5","previous_response_id":"resp_job","input":"hi"}`)
	f.expect(t, 409, "POST", "/responses", "owner", `{"model":"gpt-5.5","previous_response_id":"resp_job","input":"hi"}`)
	f.expect(t, 400, "GET", "/v1/responses/resp_job?stream=true", "owner", "")
	f.expect(t, 400, "GET", "/v1/responses/resp_job?starting_after=2", "owner", "")
	f.expect(t, 400, "GET", "/v1/responses/resp_job?extra=1", "owner", "")
	if posts.Load() != 1 || gets.Load() != 0 {
		t.Fatal("unauthorized upstream call")
	}
	f.db.FlushUsageLogs()
	logs, err := f.db.ListRecentUsageLogs(t.Context(), 10)
	if err != nil || len(logs) != 0 {
		t.Fatalf("pending job billed %+v", logs)
	}
	f.restart(f.handler.store)
	UpdateRuntimeSettings(func(s RuntimeSettings) RuntimeSettings { s.BackgroundResponsesEnabled = false; return s })
	var wg sync.WaitGroup
	for i := range 5 {
		wg.Go(func() {
			if i == 4 {
				if err := f.handler.pollBackgroundResponse(t.Context(), "resp_job"); err != nil {
					t.Error(err)
				}
				return
			}
			rec := f.send("GET", "/responses/resp_job", "owner", "")
			if rec.Code != 200 || rec.Body.String() != backgroundCompleted {
				t.Errorf("concurrent status=%d %s", rec.Code, rec.Body.String())
			}
		})
	}
	wg.Wait()
	f.expect(t, 200, "GET", "/v1/responses/resp_job", "owner", "")
	logs, err = f.db.ListRecentUsageLogs(t.Context(), 10)
	if err != nil || len(logs) != 1 || logs[0].TotalTokens != 1100 || logs[0].AccountID != b.AccountID || logs[0].APIKeyID != f.owner {
		t.Fatalf("wrong usage %+v err=%v", logs, err)
	}
	a := f.handler.store.FindByID(b.AccountID)
	a.Mu().Lock()
	a.CredentialGeneration++
	a.Mu().Unlock()
	count := gets.Load()
	f.expect(t, 404, "GET", "/v1/responses/resp_job", "owner", "")
	f.expect(t, 409, "POST", "/responses", "owner", `{"model":"gpt-5.5","previous_response_id":"resp_job","input":"hi"}`)
	if gets.Load() != count || posts.Load() != 1 {
		t.Fatal("credential replacement escaped binding")
	}
}

func TestBackgroundStreamResumeAndCancel(t *testing.T) {
	var calls atomic.Int32
	f := newBackgroundFixture(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/responses":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: response.created\ndata: "+`{"type":"response.created","sequence_number":0,"response":{"id":"resp_job","status":"in_progress"}}`+"\n\n")
		case "GET /v1/responses/resp_job":
			if r.URL.Query().Get("starting_after") != "0" || r.URL.Query().Get("stream") != "true" {
				t.Errorf("wrong cursor")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: "+`{"type":"response.output_text.delta","sequence_number":1,"delta":"hi"}`+"\n\n")
		case "POST /v1/responses/resp_job/cancel":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"resp_job","status":"cancelled","output":[]}`)
		default:
			t.Errorf("unexpected path or method")
			w.WriteHeader(404)
		}
	})
	for _, a := range f.handler.store.Accounts() {
		a.Mu().Lock()
		a.ResponsesUpstreamTransport = auth.OpenAIResponsesTransportWebsocket
		a.Mu().Unlock()
	}
	create := f.expect(t, 200, "POST", "/responses", "owner", `{"model":"gpt-5.5","background":true,"stream":true,"input":"hi"}`)
	if !strings.Contains(create, `"sequence_number":0`) {
		t.Fatal(create)
	}
	f.expect(t, 400, "GET", "/v1/responses/resp_job?stream=true&starting_after=-1", "owner", "")
	data := f.expect(t, 200, "GET", "/v1/responses/resp_job?stream=true&starting_after=0", "owner", "")
	if !strings.Contains(data, `"sequence_number":1`) {
		t.Fatal(data)
	}
	f.expect(t, 200, "POST", "/responses/resp_job/cancel", "owner", "")
	b, err := f.db.ResponseBinding(t.Context(), "resp_job")
	if err != nil || b == nil || b.Status != "cancelled" || !b.Settled || calls.Load() != 3 {
		t.Fatalf("cancel error %+v calls=%d %v", b, calls.Load(), err)
	}
}

func TestBackgroundGuardAndNoRetry(t *testing.T) {
	var calls atomic.Int32
	f := newBackgroundFixture(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if !wantsBackgroundResponse(readUpstreamRequestBody(r)) {
			_, _ = io.WriteString(w, `{"id":"resp_wrong","status":"in_progress"}`)
			return
		}
		w.Header().Set("Location", "/replayed")
		w.WriteHeader(307)
	})
	f.expect(t, 400, "POST", "/responses", "owner", `{"model":"gpt-5.5","background":true,"store":false,"input":"hi"}`)
	f.expect(t, 400, "POST", "/responses", "owner", `{"model":"gpt-5.5","background":false,"background":true,"input":"hi"}`)
	f.expect(t, 400, "POST", "/responses/compact", "owner", backgroundRequest)
	f.expect(t, 502, "POST", "/v1/responses", "owner", backgroundRequest)
	UpdateRuntimeSettings(func(s RuntimeSettings) RuntimeSettings { s.BackgroundResponsesEnabled = false; return s })
	f.expect(t, 400, "POST", "/responses", "owner", backgroundRequest)
	f.expect(t, 502, "POST", "/responses", "owner", `{"model":"gpt-5.5","input":"hello"}`)
	if calls.Load() != 2 {
		t.Fatalf("sent %d upstream calls", calls.Load())
	}
}

func TestPersistentRelayPreviousResponseBinding(t *testing.T) {
	var calls atomic.Int32
	var orig atomic.Value
	f := newBackgroundFixture(t, func(w http.ResponseWriter, r *http.Request) {
		body := readUpstreamRequestBody(r)
		if calls.Add(1) == 1 {
			orig.Store(r.Header.Get("Authorization"))
		} else if r.Header.Get("Authorization") != orig.Load() || gjson.GetBytes(body, "previous_response_id").String() != "resp_parent" {
			t.Error("wrong account or missing previous_response_id")
		}
		w.Header().Set("Content-Type", "application/json")
		id := "resp_parent"
		if calls.Load() > 1 {
			id = "resp_child"
		}
		_, _ = fmt.Fprintf(w, `{"id":%q,"status":"completed","output":[],"model":"gpt-6.3-astra"}`, id)
	})
	f.expect(t, 200, "POST", "/v1/responses", "owner", `{"model":"gpt-6.3-astra","input":"hi","reasoning":{"experimental":{"persistent":{"deadline":"24h"}}},"tools":[{"type":"clock"}]}`)
	f.restart(f.handler.store)
	follow := `{"model":"gpt-6.3-astra","previous_response_id":"resp_parent","input":"continue"}`
	f.expect(t, 409, "POST", "/v1/responses", "other", follow)
	f.expect(t, 200, "POST", "/v1/responses", "owner", follow)
	if calls.Load() != 2 {
		t.Fatalf("calls=%d", calls.Load())
	}
}

func TestBackgroundPersistentCompletionWithClock(t *testing.T) {
	var calls atomic.Int32
	f := newBackgroundFixture(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body := readUpstreamRequestBody(r)
		if !wantsBackgroundResponse(body) || gjson.GetBytes(body, "tools.0.type").String() != "clock" || gjson.GetBytes(body, "reasoning.experimental.persistent.deadline").String() != "24h" || gjson.GetBytes(body, "reasoning.effort").Exists() {
			t.Error("lost persistent mode controls")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: "+`{"type":"response.created","sequence_number":0,"response":{"id":"resp_job","status":"in_progress"}}`+"\n\n")
		_, _ = io.WriteString(w, "data: "+`{"type":"response.incomplete","sequence_number":1,"response":{"id":"resp_job","status":"incomplete","incomplete_details":{"reason":"reasoning_deadline_exceeded"},"usage":{"input_tokens":12,"output_tokens":0,"total_tokens":12}}}`+"\n\n")
	})
	req := `{"model":"gpt-6.3-astra","input":"hi","tools":[{"type":"clock"}],"reasoning":{"experimental":{"persistent":{"deadline":"24h"}}},"background":true,"stream":true}`
	f.expect(t, 400, "POST", "/v1/responses", "owner", strings.Replace(req, "24h", "1h", 1))
	response := f.expect(t, 200, "POST", "/v1/responses", "owner", req)
	if calls.Load() != 1 || !strings.Contains(response, "reasoning_deadline_exceeded") {
		t.Fatal(response)
	}
	b, err := f.db.ResponseBinding(t.Context(), "resp_job")
	if err != nil || b == nil || !b.Settled || b.Status != "incomplete" || b.Effort != "persistent" {
		t.Fatalf("binding=%+v err=%v", b, err)
	}
	logs, err := f.db.ListRecentUsageLogs(t.Context(), 10)
	if err != nil || len(logs) != 1 || logs[0].TotalTokens != 12 || logs[0].ReasoningEffort != "persistent" {
		t.Fatalf("logs=%+v err=%v", logs, err)
	}
}

func TestBackgroundOAuthUnsupported(t *testing.T) {
	f := newBackgroundFixture(t, func(w http.ResponseWriter, r *http.Request) { t.Errorf("unexpected submit"); w.WriteHeader(500) })
	store := newContinuationCodexStore()
	t.Cleanup(store.Stop)
	f.restart(store)
	f.expect(t, 400, "POST", "/v1/responses", "owner", backgroundRequest)
}

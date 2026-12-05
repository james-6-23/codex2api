package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

func TestOpenAIResponsesIdentityModeLifecycle(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newTestAdminDB(t)
	store := auth.NewStore(db, nil, nil)
	handler := &Handler{db: db, store: store}
	mode := auth.ResponsesIdentityModeAPI
	id := addResponsesIdentityTestAccount(t, handler, "https://relay.example", &mode)
	assertResponsesIdentityMode(t, db, store, id, mode)

	list := httptest.NewRecorder()
	listContext, _ := gin.CreateTestContext(list)
	listContext.Request = httptest.NewRequest(http.MethodGet, "/api/admin/accounts", nil)
	handler.ListAccounts(listContext)
	var listed accountsResponse
	if list.Code != http.StatusOK || json.Unmarshal(list.Body.Bytes(), &listed) != nil {
		t.Fatalf("list failed: %d %s", list.Code, list.Body.String())
	}
	if len(listed.Accounts) != 1 || listed.Accounts[0].ResponsesIdentityMode != mode {
		t.Fatal("list did not read back the saved identity mode")
	}
	detail := httptest.NewRecorder()
	detailContext, _ := gin.CreateTestContext(detail)
	detailContext.Params = gin.Params{{Key: "id", Value: fmt.Sprint(id)}}
	detailContext.Request = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/admin/accounts/%d", id), nil)
	handler.GetAccount(detailContext)
	var detailed accountResponse
	if detail.Code != http.StatusOK || json.Unmarshal(detail.Body.Bytes(), &detailed) != nil {
		t.Fatalf("detail failed: %d %s", detail.Code, detail.Body.String())
	}
	if detailed.ResponsesIdentityMode != mode {
		t.Fatalf("detail mode = %q, want %q", detailed.ResponsesIdentityMode, mode)
	}

	path := fmt.Sprintf("/api/admin/accounts/%d/openai-responses", id)
	params := gin.Params{{Key: "id", Value: fmt.Sprint(id)}}
	update := addOpenAIResponsesAccountReq{BaseURL: "https://relay.example", Models: []string{"gpt-5.6"}}
	preserved := invokeOpenAIResponsesJSONHandler(t, http.MethodPatch, path, params, update, handler.UpdateOpenAIResponsesAccount)
	if preserved.Code != http.StatusOK {
		t.Fatalf("omitted-mode update failed: %d %s", preserved.Code, preserved.Body.String())
	}
	assertResponsesIdentityMode(t, db, store, id, mode)

	invalid := "automatic"
	update.ResponsesIdentityMode = &invalid
	rejected := invokeOpenAIResponsesJSONHandler(t, http.MethodPatch, path, params, update, handler.UpdateOpenAIResponsesAccount)
	if rejected.Code != http.StatusBadRequest {
		t.Fatalf("invalid-mode status = %d, want 400", rejected.Code)
	}
	assertResponsesIdentityMode(t, db, store, id, mode)

	mode = auth.ResponsesIdentityModeCodex
	update.ResponsesIdentityMode = &mode
	changed := invokeOpenAIResponsesJSONHandler(t, http.MethodPatch, path, params, update, handler.UpdateOpenAIResponsesAccount)
	if changed.Code != http.StatusOK {
		t.Fatalf("mode change failed: %d %s", changed.Code, changed.Body.String())
	}
	assertResponsesIdentityMode(t, db, store, id, mode)
}

func TestAddResponsesIdentityModeDefaultsAndValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name   string
		mode   *string
		want   string
		status int
	}{
		{name: "omitted", want: auth.ResponsesIdentityModeCodex, status: http.StatusOK},
		{name: "normalized", mode: responsesIdentityModePointer(" API "), want: auth.ResponsesIdentityModeAPI, status: http.StatusOK},
		{name: "empty explicit", mode: responsesIdentityModePointer(""), status: http.StatusBadRequest},
		{name: "unsupported", mode: responsesIdentityModePointer("off"), status: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newTestAdminDB(t)
			store := auth.NewStore(db, nil, nil)
			handler := &Handler{db: db, store: store}
			result := invokeOpenAIResponsesJSONHandler(t, http.MethodPost, "/api/admin/accounts/openai-responses", nil, addOpenAIResponsesAccountReq{
				BaseURL: "https://relay.example", APIKey: "test-key", Models: []string{"gpt-5.6"},
				ResponsesIdentityMode: tc.mode,
			}, handler.AddOpenAIResponsesAccount)
			if result.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", result.Code, tc.status, result.Body.String())
			}
			if tc.status == http.StatusOK {
				var added struct{ ID int64 }
				if err := json.Unmarshal(result.Body.Bytes(), &added); err != nil {
					t.Fatalf("decode add: %v", err)
				}
				assertResponsesIdentityMode(t, db, store, added.ID, tc.want)
			}
		})
	}
}

func TestFetchResponsesModelsPreviewsIdentityModeWithoutSaving(t *testing.T) {
	gin.SetMode(gin.TestMode)
	requests := make(chan http.Header, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{{"id": "gpt-5.6"}}})
	}))
	defer server.Close()
	db := newTestAdminDB(t)
	store := auth.NewStore(db, nil, nil)
	handler := &Handler{db: db, store: store}
	apiMode := auth.ResponsesIdentityModeAPI
	codexMode := auth.ResponsesIdentityModeCodex
	id := addResponsesIdentityTestAccount(t, handler, server.URL, &apiMode)
	for _, tc := range []struct {
		name      string
		req       fetchOpenAIResponsesModelsReq
		wantCodex bool
	}{
		{"new defaults to codex", fetchOpenAIResponsesModelsReq{BaseURL: server.URL, APIKey: "new-test-key"}, true},
		{"new api preview", fetchOpenAIResponsesModelsReq{BaseURL: server.URL, APIKey: "new-test-key", ResponsesIdentityMode: &apiMode}, false},
		{"saved api omitted key", fetchOpenAIResponsesModelsReq{AccountID: id}, false},
		{"saved api replaced key", fetchOpenAIResponsesModelsReq{AccountID: id, BaseURL: server.URL, APIKey: "replacement-test-key"}, false},
		{"unsaved codex preview", fetchOpenAIResponsesModelsReq{AccountID: id, ResponsesIdentityMode: &codexMode}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := invokeOpenAIResponsesJSONHandler(t, http.MethodPost, "/api/admin/accounts/openai-responses/models", nil, tc.req, handler.FetchOpenAIResponsesModels)
			if result.Code != http.StatusOK {
				t.Fatalf("fetch status = %d: %s", result.Code, result.Body.String())
			}
			headers := <-requests
			if tc.wantCodex {
				if headers.Get("Originator") != "codex-tui" || headers.Get("X-Codex-Installation-Id") == "" {
					t.Fatalf("legacy discovery identity missing: originator=%q installation=%q", headers.Get("Originator"), headers.Get("X-Codex-Installation-Id"))
				}
			} else {
				for _, name := range []string{"Originator", "Version", "X-Codex-Installation-Id", "X-Codex-Session-Id"} {
					if got := headers.Get(name); got != "" {
						t.Errorf("API discovery generated %s = %q", name, got)
					}
				}
				if ua := headers.Get("User-Agent"); strings.HasPrefix(ua, "codex-tui/") || strings.HasPrefix(ua, "codex_cli_rs/") {
					t.Errorf("API discovery generated a Codex client user-agent: %q", ua)
				}
			}
			assertResponsesIdentityMode(t, db, store, id, apiMode)
		})
	}
	invalid := "unknown"
	result := invokeOpenAIResponsesJSONHandler(t, http.MethodPost, "/api/admin/accounts/openai-responses/models", nil, fetchOpenAIResponsesModelsReq{
		BaseURL: server.URL, APIKey: "test-key", ResponsesIdentityMode: &invalid,
	}, handler.FetchOpenAIResponsesModels)
	if result.Code != http.StatusBadRequest {
		t.Fatalf("invalid discovery mode status = %d, want 400", result.Code)
	}
	select {
	case <-requests:
		t.Fatal("invalid mode made an upstream discovery request")
	default:
	}
}

func responsesIdentityModePointer(mode string) *string {
	return &mode
}

func addResponsesIdentityTestAccount(t *testing.T, handler *Handler, baseURL string, mode *string) int64 {
	t.Helper()
	result := invokeOpenAIResponsesJSONHandler(t, http.MethodPost, "/api/admin/accounts/openai-responses", nil, addOpenAIResponsesAccountReq{
		Name: "identity-mode-test", BaseURL: baseURL, APIKey: "test-key",
		Models: []string{"gpt-5.6"}, ResponsesIdentityMode: mode,
	}, handler.AddOpenAIResponsesAccount)
	if result.Code != http.StatusOK {
		t.Fatalf("add status = %d: %s", result.Code, result.Body.String())
	}
	var added struct{ ID int64 }
	if err := json.Unmarshal(result.Body.Bytes(), &added); err != nil {
		t.Fatalf("decode add: %v", err)
	}
	return added.ID
}

func assertResponsesIdentityMode(t *testing.T, db *database.DB, store *auth.Store, id int64, want string) {
	t.Helper()
	row, err := db.GetAccountByID(context.Background(), id)
	if err != nil {
		t.Fatalf("load account: %v", err)
	}
	if got := row.GetCredential(auth.ResponsesIdentityModeCredentialKey); got != want {
		t.Fatalf("stored mode = %q, want %q", got, want)
	}
	account := store.FindByID(id)
	if account == nil || account.OpenAIResponsesIdentityMode() != want {
		t.Fatalf("runtime identity mode does not match %q", want)
	}
}

func TestFetchResponsesModelsReplacementKeyDoesNotInheritSavedHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	requests := make(chan http.Header, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"data\":[{\"id\":\"gpt-5.6\"}]}"))
	}))
	defer server.Close()
	db := newTestAdminDB(t)
	store := auth.NewStore(db, nil, nil)
	handler := &Handler{db: db, store: store}
	apiMode := auth.ResponsesIdentityModeAPI
	codexMode := auth.ResponsesIdentityModeCodex
	added := invokeOpenAIResponsesJSONHandler(t, http.MethodPost, "/api/admin/accounts/openai-responses", nil, addOpenAIResponsesAccountReq{
		BaseURL: "https://saved.example", APIKey: "saved-key", Models: []string{"gpt-5.6"},
		ResponsesIdentityMode: &apiMode,
		CustomHeaders: map[string]string{
			"Authorization": "Bearer saved-header-credential",
			"X-Saved-Only":  "saved-value",
			"User-Agent":    "saved-client/1.0",
		},
	}, handler.AddOpenAIResponsesAccount)
	var account struct{ ID int64 }
	if added.Code != http.StatusOK || json.Unmarshal(added.Body.Bytes(), &account) != nil {
		t.Fatalf("add status = %d: %s", added.Code, added.Body.String())
	}
	for _, tc := range []struct {
		name       string
		mode       *string
		apiKey     string
		headers    map[string]string
		wantAuth   string
		wantSaved  bool
		wantCustom string
	}{
		{name: "saved key retains saved headers", wantAuth: "Bearer saved-header-credential", wantSaved: true},
		{name: "replacement key inherits saved mode only", apiKey: "replacement-key", wantAuth: "Bearer replacement-key"},
		{name: "replacement api key", mode: &apiMode, apiKey: "  replacement-key  ", wantAuth: "Bearer replacement-key"},
		{name: "replacement codex key", mode: &codexMode, apiKey: "replacement-key", wantAuth: "Bearer replacement-key"},
		{name: "explicit replacement headers", mode: &apiMode, apiKey: "replacement-key",
			headers:  map[string]string{"Authorization": "Bearer explicit-header-credential", "X-Preview": "explicit-value"},
			wantAuth: "Bearer explicit-header-credential", wantCustom: "explicit-value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := invokeOpenAIResponsesJSONHandler(t, http.MethodPost, "/api/admin/accounts/openai-responses/models", nil, fetchOpenAIResponsesModelsReq{
				AccountID: account.ID, BaseURL: server.URL, APIKey: tc.apiKey,
				ResponsesIdentityMode: tc.mode, CustomHeaders: tc.headers,
			}, handler.FetchOpenAIResponsesModels)
			if result.Code != http.StatusOK {
				t.Fatalf("fetch status = %d: %s", result.Code, result.Body.String())
			}
			headers := <-requests
			if got := headers.Get("Authorization"); got != tc.wantAuth {
				t.Errorf("Authorization = %q, want %q", got, tc.wantAuth)
			}
			if got := headers.Get("X-Saved-Only"); (got != "") != tc.wantSaved {
				t.Errorf("saved header present = %v, want %v", got != "", tc.wantSaved)
			}
			if !tc.wantSaved && headers.Get("User-Agent") == "saved-client/1.0" {
				t.Error("replacement key inherited the saved account identity")
			}
			if tc.apiKey != "" && tc.mode == nil && headers.Get("X-Codex-Installation-Id") != "" {
				t.Error("replacement key did not inherit the saved API identity mode")
			}
			if got := headers.Get("X-Preview"); got != tc.wantCustom {
				t.Errorf("explicit custom header = %q, want %q", got, tc.wantCustom)
			}
		})
	}
	assertResponsesIdentityMode(t, db, store, account.ID, apiMode)
}

func TestFetchResponsesModelsSelectedModeKeepsLiveIdentitySettings(t *testing.T) {
	gin.SetMode(gin.TestMode)
	requests := make(chan http.Header, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"data\":[{\"id\":\"gpt-5.6\"}]}"))
	}))
	defer server.Close()
	db := newTestAdminDB(t)
	store := auth.NewStore(db, nil, nil)
	handler := &Handler{db: db, store: store}
	apiMode := auth.ResponsesIdentityModeAPI
	codexMode := auth.ResponsesIdentityModeCodex
	id := addResponsesIdentityTestAccount(t, handler, server.URL, &apiMode)
	store.ApplyAccountCustomHeaders(id, map[string]string{
		"User-Agent": "saved-client/1.0", "Originator": "saved-originator",
	})
	result := invokeOpenAIResponsesJSONHandler(t, http.MethodPost, "/api/admin/accounts/openai-responses/models", nil, fetchOpenAIResponsesModelsReq{
		AccountID: id, ResponsesIdentityMode: &codexMode,
		CustomHeaders: map[string]string{"X-Preview": "explicit-value"},
	}, handler.FetchOpenAIResponsesModels)
	if result.Code != http.StatusOK {
		t.Fatalf("fetch status = %d: %s", result.Code, result.Body.String())
	}
	headers := <-requests
	if headers.Get("User-Agent") != "saved-client/1.0" || headers.Get("Originator") != "saved-originator" {
		t.Fatal("selected Codex preview discarded the saved account's other identity settings")
	}
	if headers.Get("X-Codex-Installation-Id") == "" {
		t.Fatal("selected Codex preview used the live account's API mode")
	}
	if headers.Get("X-Preview") != "explicit-value" {
		t.Fatal("selected preview dropped explicit custom headers")
	}
	assertResponsesIdentityMode(t, db, store, id, apiMode)
}

func TestUpdateResponsesIdentityModeOmissionDoesNotMaterializeLegacyDefault(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, nullMode := range []bool{false, true} {
		t.Run(fmt.Sprintf("null=%v", nullMode), func(t *testing.T) {
			db := newTestAdminDB(t)
			store := auth.NewStore(db, nil, nil)
			handler := &Handler{db: db, store: store}
			id, err := db.InsertOpenAIResponsesAccount(context.Background(), "legacy", map[string]interface{}{
				"upstream_type": auth.UpstreamOpenAIResponses, "base_url": "https://relay.example",
				"api_key": "test-key", "models": []string{"gpt-5.6"},
			}, "")
			if err != nil {
				t.Fatal(err)
			}
			if err := store.LoadAccountByID(context.Background(), id); err != nil {
				t.Fatal(err)
			}
			body := map[string]interface{}{"base_url": "https://relay.example", "models": []string{"gpt-5.6"}}
			if nullMode {
				body["responses_identity_mode"] = nil
			}
			result := invokeOpenAIResponsesJSONHandler(t, http.MethodPatch, fmt.Sprintf("/api/admin/accounts/%d/openai-responses", id),
				gin.Params{{Key: "id", Value: fmt.Sprint(id)}}, body, handler.UpdateOpenAIResponsesAccount)
			if result.Code != http.StatusOK {
				t.Fatalf("update status = %d: %s", result.Code, result.Body.String())
			}
			row, err := db.GetAccountByID(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			if _, exists := row.Credentials[auth.ResponsesIdentityModeCredentialKey]; exists {
				t.Fatal("an omitted mode was written back from the handler's stale read")
			}
			if mode := store.FindByID(id).OpenAIResponsesIdentityMode(); mode != auth.ResponsesIdentityModeCodex {
				t.Fatalf("effective legacy mode = %q, want codex", mode)
			}
		})
	}
}

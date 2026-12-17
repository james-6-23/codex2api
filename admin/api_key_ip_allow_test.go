package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

func TestAPIKeyIPAllowAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &Handler{db: newTestAdminDB(t), store: auth.NewStore(nil, nil, nil)}
	t.Cleanup(h.store.Stop)
	r := gin.New()
	r.POST("/keys", h.CreateAPIKey)
	r.PATCH("/keys/:id", h.UpdateAPIKey)
	r.GET("/keys", h.ListAPIKeys)
	call := func(method, path, raw string, want int) []byte {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(raw)))
		if w.Code != want {
			t.Fatalf("%s %s: got %d, want %d", method, path, w.Code, want)
		}
		return w.Body.Bytes()
	}
	body := call("POST", "/keys", `{"limits":{"allow_live":false,"ip_allow":[" 192.0.2.7 ","192.0.2.7/32","2001:db8::1/64"]}}`, http.StatusOK)
	var created createAPIKeyResponse
	want := []string{"192.0.2.7", "2001:db8::/64"}
	if err := json.Unmarshal(body, &created); err != nil || created.ID < 1 || !slices.Equal(created.Limits.IPAllow, want) || created.Limits.AllowLive {
		t.Fatalf("created limits = %+v, err=%v", created.Limits, err)
	}
	path := fmt.Sprintf("/keys/%d", created.ID)
	check := func(expected []string) {
		t.Helper()
		row, err := h.db.GetAPIKeyByID(t.Context(), created.ID)
		if err != nil || !slices.Equal(row.Limits.IPAllow, expected) {
			t.Fatalf("stored IP rules differ from %v, err=%v", expected, err)
		}
		for _, query := range []string{"", "?view=lite"} {
			var list apiKeysResponse
			err := json.Unmarshal(call("GET", "/keys"+query, "", http.StatusOK), &list)
			if err != nil || len(list.Keys) != 1 || !slices.Equal(list.Keys[0].Limits.IPAllow, expected) {
				t.Fatalf("unexpected key list %s, err=%v", query, err)
			}
		}
	}
	check(want)
	for _, raw := range []string{
		`null`, `{"limits":null}`, `{"limits":{"ip_allow":null}}`, `{"limits":{"ip_allow":""}}`,
		`{"limits":{"ip_allow":[null]}}`, `{"limits":{"ip_allow":[42]}}`, `{"limits":{"ip_allow":[" "]}}`,
		`{"limits":{"ip_allow":["192.0.2.1","192.0.2.1/33"]}}`, `{"limits":{"ip_allow":["example.org"]}}`,
		`{"limits":{"ip_allow":[` + strings.Repeat(`"192.0.2.1",`, 128) + `"192.0.2.2"]}}`,
		`{"limits":{"ip_allow":["192.0.2.1"],"ip_allow":[]}}`, `{"limits":{},"limits":{}}`,
		`{"limits":{"ip_alow":[]}}`, `{"limits":{"ip_allow":[]}}{}`, `{"limits":{"ip_allow":[`,
	} {
		call("POST", "/keys", raw, http.StatusBadRequest)
		call("PATCH", path, raw, http.StatusBadRequest)
	}
	check(want)
	for _, raw := range []string{`{"name":"renamed"}`, `{"limits":{"rpm":7}}`} {
		var updated struct {
			Limits database.APIKeyLimits `json:"limits"`
		}
		err := json.Unmarshal(call("PATCH", path, raw, http.StatusOK), &updated)
		if err != nil || !slices.Equal(updated.Limits.IPAllow, want) {
			t.Fatalf("omitted ip_allow lost on edit, err=%v", err)
		}
		check(want)
	}
	call("PATCH", path, `{"quota_limit":18,"expires_at":"2099-01-01T12:00:55Z","limits":{"rpm":7,"allow_live":true,"plan_allow":["plus"],"model_request_limits":[{"model":"gpt-6*","max_requests":42}]}}`, http.StatusOK)
	before, err := h.db.GetAPIKeyByID(t.Context(), created.ID)
	if err != nil || len(before.Limits.ModelRequestLimits) != 1 {
		t.Fatalf("missing model request rule, err=%v", err)
	}
	for _, tc := range []struct {
		body string
		want []string
	}{
		{`{"limits":{"ip_allow":["198.51.100.6/24"]}}`, []string{"198.51.100.0/24"}},
		{`{"limits":{"ip_allow":[]}}`, nil},
	} {
		var updated struct {
			Limits database.APIKeyLimits `json:"limits"`
		}
		if err := json.Unmarshal(call("PATCH", path, tc.body, http.StatusOK), &updated); err != nil {
			t.Fatal(err)
		}
		check(tc.want)
		if h.store.APIKeyAllowsAccount(created.ID, &auth.Account{PlanType: "free"}) || !h.store.APIKeyAllowsAccount(created.ID, &auth.Account{PlanType: "plus"}) {
			t.Fatal("IP-only patch dropped the scheduler plan restriction")
		}
		row, err := h.db.GetAPIKeyByID(t.Context(), created.ID)
		if err != nil {
			t.Fatal(err)
		}
		if row.QuotaLimit != 18 || !row.ExpiresAt.Valid || row.ExpiresAt.Time.Second() != 55 || !row.ExpiresAt.Time.Equal(before.ExpiresAt.Time) {
			t.Fatal("IP-only patch changed quota or expiration")
		}
		for _, limits := range []database.APIKeyLimits{updated.Limits, row.Limits} {
			if !slices.Equal(limits.IPAllow, tc.want) || limits.RPM != 7 || !limits.AllowLive ||
				!slices.Equal(limits.PlanAllow, []string{"plus"}) || !slices.Equal(limits.ModelRequestLimits, before.Limits.ModelRequestLimits) {
				t.Fatalf("IP-only patch changed other limits: %+v", limits)
			}
		}
	}
	call("PATCH", path, `{"limits":{"ip_allow":[],"rpm":0}}`, http.StatusOK)
	row, err := h.db.GetAPIKeyByID(t.Context(), created.ID)
	if err != nil || row.Limits.AllowLive || row.Limits.RPM != 0 || len(row.Limits.ModelRequestLimits) != 0 {
		t.Fatalf("multi-field patch must replace limits, err=%v", err)
	}
	var defaults createAPIKeyResponse
	if err := json.Unmarshal(call("POST", "/keys", "", http.StatusOK), &defaults); err != nil || !defaults.Limits.AllowLive {
		t.Fatalf("empty creation lost the Live default, err=%v", err)
	}
}

func TestAPIKeyIPAllowValidationLanguages(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &Handler{db: newTestAdminDB(t)}
	id, err := h.db.InsertAPIKey(t.Context(), "localized", "sk-ip-validation-fixture")
	if err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.POST("/keys", h.CreateAPIKey)
	r.PATCH("/keys/:id", h.UpdateAPIKey)
	for _, tc := range []struct{ lang, invalid, tooMany string }{
		{"zh", "第 2 条规则无效", "最多允许 128 条"},
		{"zh-TW", "第 2 筆規則無效", "最多允許 128 筆"},
		{"ja", "2 件目が無効", "上限は 128 件"},
		{"en", "Rule 2 in the IP allowlist is invalid", "up to 128 rules"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			for _, endpoint := range []struct{ method, path string }{
				{"POST", "/keys"}, {"PATCH", fmt.Sprintf("/keys/%d", id)},
			} {
				for _, input := range []struct{ entries, want string }{
					{`"192.0.2.1","invalid.example"`, tc.invalid},
					{strings.Repeat(`"192.0.2.1",`, 128) + `"192.0.2.2"`, tc.tooMany},
				} {
					req := httptest.NewRequest(endpoint.method, endpoint.path, strings.NewReader(`{"limits":{"ip_allow":[`+input.entries+`]}}`))
					req.Header.Set("X-Codex-Lang", tc.lang)
					w := httptest.NewRecorder()
					r.ServeHTTP(w, req)
					if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), input.want) || strings.Contains(w.Body.String(), "invalid.example") {
						t.Errorf("%s: expected localized rule error, got %d %s", endpoint.method, w.Code, w.Body.String())
					}
				}
			}
		})
	}
}

func TestAPIKeyIPAllowPublicPortals(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newTestAdminDB(t)
	h := &Handler{db: db}
	const key = "sk-portal-ip-allow-fixture"
	const subnet = "192.0.2.0/24"
	_, err := db.InsertAPIKeyWithOptions(t.Context(), database.APIKeyInput{
		Key: key, Name: "portal",
		Limits: database.APIKeyLimits{IPAllow: []string{subnet}, RPM: 7},
	})
	if err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	if err := r.SetTrustedProxies(nil); err != nil {
		t.Fatal(err)
	}
	r.GET("/usage", h.GetPublicAPIKeyUsageSummary)
	r.GET("/quota", h.GetPortalImageQuota)
	r.GET("/jobs", h.imageStudioPortalAuthMiddleware(), h.ListPortalImageJobs)
	r.POST("/jobs", h.imageStudioPortalAuthMiddleware(), func(c *gin.Context) { c.Status(http.StatusOK) })
	for _, target := range []struct{ method, path string }{
		{"GET", "/usage"}, {"GET", "/quota"}, {"GET", "/jobs"}, {"POST", "/jobs"},
	} {
		for addr, expected := range map[string]int{"192.0.2.1:8000": http.StatusOK, "198.51.100.1:8000": http.StatusForbidden} {
			req := httptest.NewRequest(target.method, target.path, nil)
			req.RemoteAddr = addr
			req.Header.Set("Authorization", "Bearer "+key)
			req.Header.Set("X-Forwarded-For", "192.0.2.1")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != expected {
				t.Fatalf("%s %s from %s: got %d, want %d", target.method, target.path, addr, w.Code, expected)
			}
			for _, secret := range []string{key, "ip_allow", subnet} {
				if strings.Contains(w.Body.String(), secret) {
					t.Fatalf("%s disclosed private key configuration", target.path)
				}
			}
			if target.path == "/usage" && expected == http.StatusOK && !strings.Contains(w.Body.String(), `"rpm":7`) {
				t.Fatal("public usage lost the non-sensitive limits")
			}
		}
	}
}

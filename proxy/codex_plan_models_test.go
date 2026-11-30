package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

func TestCodexPlanModelAdmissionAndDiscovery(t *testing.T) {
	store := auth.NewStore(nil, nil, nil)
	defer store.Stop()
	free := &auth.Account{DBID: 1, AccountID: "free-account", AccessToken: "test", PlanType: "free"}
	store.AddAccount(free)
	store.SetCodexPlanModelAllowlists(map[string][]string{"free": {"gpt-5.5", "gpt-6.2-sol(high)"}})
	store.SetReasoningEffortModels(`[{"model":"gpt-5.5","effort":"high"},{"model":"gpt-6.2-sol","effort":"high"}]`)
	store.SetCodexModelMapping(`{"free-alias":"gpt-5.5","sol-alias":"gpt-6.2-sol"}`)
	snapshot := free.BeginDaybreakObservation()
	snapshot.Models = map[string][]string{"gpt-5.5": {auth.DaybreakBlue}, "gpt-6.2-sol": {auth.DaybreakBlue}}
	free.ApplyDaybreakSnapshot(snapshot)

	for _, filter := range []auth.AccountFilter{
		accountFilterForResponsesModel("gpt-6.2-sol", true),
		accountFilterForCompactResponsesModelWithOriginal("sol-alias", "gpt-6.2-sol", true),
		accountFilterForResponsesWebSocket("gpt-6.2-sol"),
	} {
		if filter(free) {
			t.Fatal("restricted Codex account passed text admission")
		}
	}
	if !imageCapableAccountFilter(free) || free.SupportsDaybreak("gpt-6.2-sol", auth.DaybreakBlue) {
		t.Fatal("plan rule affected image admission or allowed a restricted Daybreak model")
	}
	h := NewHandler(store, nil, nil, nil)
	for _, row := range []*database.APIKeyRow{nil, {ID: 44}} {
		models := listScopedModelsForTest(t, h, row)
		for _, id := range []string{"gpt-5.5", "gpt-5.5(high)", "free-alias", "gpt-5.5-daybreak-blue", "gpt-image-2"} {
			if _, _, ok := scopedModelByID(models, id); !ok {
				t.Errorf("key %v: allowed model %q missing", row, id)
			}
		}
		for _, id := range []string{"gpt-6.2-sol", "gpt-6.2-sol(high)", "sol-alias", "gpt-6.2-sol-daybreak-blue"} {
			if _, _, ok := scopedModelByID(models, id); ok {
				t.Errorf("key %v: restricted model %q visible", row, id)
			}
		}
	}

	store.SetCodexPlanModelAllowlists(nil)
	if !accountFilterForModel("gpt-6.2-sol")(free) {
		t.Fatal("removing the rule did not restore unrestricted admission")
	}
	if _, _, ok := scopedModelByID(listScopedModelsForTest(t, h, nil), "gpt-6.2-sol"); !ok {
		t.Fatal("removing the rule did not restore the unscoped catalog")
	}
}

func TestCodexPlanManifestUsesVisibleAccountUnion(t *testing.T) {
	const upstream = `{"models":[{"slug":"gpt-5.5"},{"slug":"gpt-6.2-sol","display_name":"Upstream Sol"},{"slug":"gpt-6.1-sol"},{"slug":"gpt-5.5-daybreak-red"},{"slug":"gpt-image-2"}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("ChatGPT-Account-ID") != "free-account" {
			t.Error("expected manifest from first visible account")
		}
		w.Header().Set("ETag", `"unchanged"`)
		_, _ = w.Write([]byte(upstream))
	}))
	defer server.Close()
	previousURL := codexModelsManifestURLForTest
	codexModelsManifestURLForTest = server.URL
	t.Cleanup(func() { codexModelsManifestURLForTest = previousURL })

	store := auth.NewStore(nil, nil, nil)
	defer store.Stop()
	free := &auth.Account{DBID: 1, AccessToken: "test", AccountID: "free-account", PlanType: "free"}
	store.AddAccount(free)
	observed := free.BeginDaybreakObservation()
	observed.Models = map[string][]string{"gpt-5.5": {auth.DaybreakBlue}}
	free.ApplyDaybreakSnapshot(observed)
	paid := &auth.Account{DBID: 2, AccessToken: "test-paid", AccountID: "paid-account", PlanType: "plus"}
	paid.SetAllowedAPIKeyIDs([]int64{7})
	store.AddAccount(paid)
	store.SetCodexPlanModelAllowlists(map[string][]string{"free": {"gpt-5.5", "gpt-5.6-luna", "gpt-6.1-sol", "gpt-5.5-daybreak-red"}, "plus": {"gpt-6.2-sol", "gpt-6.2-astra"}})
	db := newTestModelRegistryDB(t)
	if err := db.UpsertModelRegistryRows(context.Background(), []database.ModelRegistryRow{
		{ID: "gpt-6.1-sol", Enabled: false, Category: ModelCategoryCodex, Source: "manual"},
	}); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(store, db, nil, nil)

	list := func(row *database.APIKeyRow) map[string]string {
		t.Helper()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/models?client_version=0.140.0", nil)
		if row != nil {
			c.Set(contextAPIKeyRow, row)
		}
		h.listModelsOrManifest(c)
		if rec.Code != http.StatusOK {
			t.Fatalf("manifest response %d: %s", rec.Code, rec.Body.String())
		}
		var payload struct {
			Models []struct {
				Slug string `json:"slug"`
				Name string `json:"display_name"`
			} `json:"models"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		names := make(map[string]string)
		for _, item := range payload.Models {
			names[item.Slug] = item.Name
		}
		return names
	}
	for _, row := range []*database.APIKeyRow{nil, {ID: 9}} {
		names := list(row)
		for _, slug := range []string{"gpt-5.6-luna", "gpt-5.5-daybreak-blue"} {
			if _, ok := names[slug]; !ok {
				t.Fatalf("missing model %q for key %v", slug, row)
			}
		}
		for _, slug := range []string{"gpt-6.1-sol", "gpt-5.5-daybreak-red"} {
			if _, ok := names[slug]; ok {
				t.Fatalf("disabled or unsupported model %q visible for key %v", slug, row)
			}
		}
		if _, ok := names["gpt-image-2"]; !ok {
			t.Fatalf("image model hidden for key %v", row)
		}
		if _, ok := names["gpt-6.2-sol"]; ok {
			t.Fatalf("inaccessible paid model leaked to key %v", row)
		}
		if _, ok := names["gpt-6.2-astra"]; ok {
			t.Fatalf("inaccessible paid model synthesized for key %v", row)
		}
	}
	names := list(&database.APIKeyRow{ID: 7})
	if names["gpt-6.2-sol"] != "Upstream Sol" || names["gpt-6.2-astra"] != "gpt-6.2-astra" {
		t.Fatalf("mixed pool lost upstream metadata or the additional paid model: %v", names)
	}
	names = list(&database.APIKeyRow{ID: 7, Limits: database.APIKeyLimits{ModelDeny: []string{"gpt-6.2-astra"}}})
	if _, ok := names["gpt-6.2-astra"]; ok {
		t.Fatal("account union bypassed the key model policy")
	}
}

func TestCodexPlanIndexedDispatchSkipsWaitForExcludedPool(t *testing.T) {
	store := auth.NewStore(nil, nil, nil)
	defer store.Stop()
	store.SetSchedulerEngine("indexed")
	store.SetCodexPlanModelAllowlists(map[string][]string{"free": {"gpt-5.5"}})
	h := NewHandler(store, nil, nil, nil)
	opts := selectionOptionsForCandidatePool(nil, "gpt-6.2-sol", auth.DispatchPolicyStandard, true)
	if h.codexPlanExcludesPool(7, opts) {
		t.Fatal("empty pool must keep waiting for capacity")
	}
	free := &auth.Account{DBID: 1, AccessToken: "test", PlanType: "free"}
	store.AddAccount(free)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, _, _, err := h.nextRetryAccountWithGuard(ctx, "", 7, newRetryAccountExclusions(), accountFilterForModel(opts.Model), false, opts)
	if got != nil || err != nil || store.GetSchedulerMetrics().WaitStarted != 0 || free.TotalRequests.Load() != 0 {
		t.Fatalf("indexed selection reserved an account or queued: account=%v err=%v waits=%d", got, err, store.GetSchedulerMetrics().WaitStarted)
	}
	if h.codexPlanExcludesPool(7, auth.SelectionOptions{Model: "gpt-image-2"}) {
		t.Fatal("text plan policy must not short-circuit media admission")
	}
	// Another provider can route a public name through its own model mapping.
	relay := &auth.Account{DBID: 2, UpstreamType: auth.UpstreamOpenAIResponses, BaseURL: "https://relay.example", APIKey: "test", Models: []string{"internal-target"}, ModelMapping: `{"gpt-6.2-sol":"internal-target"}`}
	relay.SetAllowedAPIKeyIDs([]int64{7})
	store.AddAccount(relay)
	if h.codexPlanExcludesPool(7, opts) || !h.codexPlanExcludesPool(8, opts) {
		t.Fatal("fast failure did not respect the relay's key scope")
	}
	paid := &auth.Account{DBID: 3, AccessToken: "test-paid", PlanType: "plus"}
	store.AddAccount(paid)
	paid.ActiveRequests.Store(100)
	if h.codexPlanExcludesPool(8, opts) {
		t.Fatal("a busy authorized account must keep its capacity wait")
	}
}

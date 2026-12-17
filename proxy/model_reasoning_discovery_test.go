package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func TestOrdinaryModelListReportsReasoningForItsKey(t *testing.T) {
	const model = "gpt-6.2-sol"
	ctx := context.Background()
	db := newTestModelRegistryDB(t)
	store := auth.NewStore(nil, nil, nil)
	t.Cleanup(store.Stop)
	addAccount := func(name, levels, defaultLevel string) *auth.Account {
		t.Helper()
		id, err := db.InsertAccount(ctx, name, "test-refresh-"+name, "")
		if err != nil {
			t.Fatal(err)
		}
		row, err := db.GetAccountByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		account := &auth.Account{DBID: id, CredentialGeneration: row.CredentialGeneration, AccessToken: "test-token", PlanType: "plus"}
		store.AddAccount(account)
		window := "200000"
		if name == "secondary" {
			window = "120000"
		}
		manifest := CodexModelsManifest{
			capabilityAccount: account,
			capabilitySnapshot: database.ModelCapabilitySnapshot{
				AccountID: id, CredentialGeneration: row.CredentialGeneration, ObservedAt: time.Now().UnixNano(),
			},
			Body: []byte(`{"models":[{"slug":"gpt-6.2-sol","context_window":` + window + `,"max_context_window":300000,"max_output_tokens":4096,"supported_reasoning_levels":` + levels + `,"default_reasoning_level":"` + defaultLevel + `"}]}`),
		}
		if err := manifest.SaveCapabilities(ctx, db); err != nil {
			t.Fatal(err)
		}
		return account
	}
	primary := addAccount("primary", `["low",{"effort":"medium","description":"Balanced"},"high"]`, "medium")
	secondary := addAccount("secondary", `["medium","high","xhigh"]`, "high")
	observed, err := CatalogObservations(ctx, db, store.Accounts())
	if err != nil || observed[model] == nil || observed[model].ContextWindow != 120000 || observed[model].Accounts != 2 || len(observed[model].Reasoning) != 2 {
		t.Fatalf("admin observations=%+v, err=%v", observed[model], err)
	}
	secondary.SetAllowedAPIKeyIDs([]int64{2})
	handler := NewHandler(store, db, nil, nil)

	var upstreamCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamCalls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(upstream.Close)
	previousURL := codexModelsManifestURLForTest
	codexModelsManifestURLForTest = upstream.URL
	t.Cleanup(func() { codexModelsManifestURLForTest = previousURL })

	assertMenu := func(key int64, want []string, wantDefault string) {
		t.Helper()
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
		c.Set(contextAPIKeyRow, &database.APIKeyRow{ID: key, Limits: database.APIKeyLimits{ModelAllow: []string{model}}})
		handler.listModelsOrManifest(c)
		body := recorder.Body.Bytes()
		items := gjson.GetBytes(body, "data").Array()
		if recorder.Code != http.StatusOK || gjson.GetBytes(body, "object").String() != "list" || len(items) != 1 || items[0].Get("id").String() != model {
			t.Fatalf("key %d: unexpected list %s", key, body)
		}
		if want == nil {
			for _, field := range []string{"context_window", "max_context_window", "max_output_tokens"} {
				if items[0].Get(field).Exists() {
					t.Fatalf("unknown route leaked %s", field)
				}
			}
		} else {
			expected := int64(200000)
			if key == 2 {
				expected = 120000
			}
			if items[0].Get("context_window").Int() != expected || items[0].Get("max_context_window").Int() != 300000 || items[0].Get("max_output_tokens").Int() != 4096 {
				t.Fatal("incorrect scoped limits", items[0])
			}
		}
		menu := items[0].Get("supported_reasoning_levels")
		var efforts []string
		for _, entry := range menu.Array() {
			if !entry.IsObject() || entry.Get("description").String() == "" {
				t.Fatalf("key %d: unexpected level %s", key, entry.Raw)
			}
			efforts = append(efforts, entry.Get("effort").String())
		}
		defaultValue := items[0].Get("default_reasoning_level")
		if menu.Exists() != (len(want) > 0) || !slices.Equal(efforts, want) || defaultValue.Exists() != (wantDefault != "") || defaultValue.String() != wantDefault {
			t.Fatalf("key %d: got %s, want %v and default %q", key, items[0].Raw, want, wantDefault)
		}
	}
	assertMenu(1, []string{"low", "medium", "high"}, "medium")
	assertMenu(2, []string{"medium", "high"}, "")
	secondary.SetCooldownWithReason(time.Minute, "rate_limited")
	assertMenu(2, []string{"medium", "high"}, "")

	relay := &auth.Account{DBID: 990, UpstreamType: auth.UpstreamOpenAIResponses, BaseURL: upstream.URL, APIKey: "test-only", Models: []string{model}}
	relay.SetAllowedAPIKeyIDs([]int64{2})
	store.AddAccount(relay)
	assertMenu(2, nil, "")
	assertMenu(1, []string{"low", "medium", "high"}, "medium")
	primary.Mu().Lock()
	primary.CredentialGeneration++
	primary.Mu().Unlock()
	assertMenu(1, nil, "")
	if calls := upstreamCalls.Load(); calls != 0 {
		t.Fatalf("ordinary discovery made %d upstream calls", calls)
	}
}

func TestOrdinaryReasoningOnlyOffersSelectableEfforts(t *testing.T) {
	levels := json.RawMessage(`["none",{"effort":"HIGH","description":"Think longer"},"high","max","future",{"id":"low"}]`)
	choice := codexModelReasoning("gpt-5.5", levels, json.RawMessage(`"max"`))
	menu, defaultLevel := commonModelReasoning([]modelReasoningChoice{choice})
	if len(menu) != 2 || menu[0].Effort != "none" || menu[1].Effort != "high" || menu[1].Description != "Think longer" || defaultLevel != "" {
		t.Fatalf("ordinary menu = %v, default = %q", menu, defaultLevel)
	}
}

func TestOrdinaryGrokReasoningUsesAccountCatalog(t *testing.T) {
	account := &auth.Account{DBID: 42, UpstreamType: auth.UpstreamGrok, APIKey: "test", CredentialGeneration: 2}
	route := auth.GrokModelRoute{ModelID: "grok-4.7", ReasoningEfforts: []string{"max", "high"}, ReasoningEffort: "high"}
	account.SetGrokRoutingState(auth.GrokRoutingState{CredentialGeneration: 2, Models: []auth.GrokModelRoute{route}})
	menu, def := commonModelReasoning([]modelReasoningChoice{accountModelReasoning(account, route.ModelID, route.ModelID, nil)})
	if len(menu) != 2 || menu[0].Effort != "max" || def != "high" {
		t.Fatalf("Grok menu = %v, default = %q", menu, def)
	}
	route.APIBackend = auth.GrokProtocolResponses
	route.ReasoningEffort = "max"
	account.SetGrokRoutingState(auth.GrokRoutingState{CredentialGeneration: 2, Models: []auth.GrokModelRoute{route}})
	for _, effective := range []string{"grok-4.7", "gpt-6.2-sol"} {
		request := []byte(`{"model":"` + effective + `","messages":[{"role":"user","content":"test"}],"reasoning_effort":"max"}`)
		body, err := prepareRoutedGrokProtocolRequest(ResolveGrokUpstreamRoute(account, route.ModelID, GrokProtocolChatCompletions, time.Now()), GrokProtocolChatCompletions, request, []byte(`{"model":"grok-4.7"}`))
		if err != nil {
			t.Fatal(err)
		}
		maxOnWire := gjson.GetBytes(body.Body, "reasoning.effort").String() == "max"
		choice := accountModelReasoning(account, effective, route.ModelID, nil)
		menu, def := commonModelReasoning([]modelReasoningChoice{choice})
		if len(menu) == 0 || (menu[0].Effort == "max") != maxOnWire || (def == "max") != maxOnWire {
			t.Fatalf("Chat to Responses via %s: menu %v default %q disagrees with body %s", effective, menu, def, body.Body)
		}
	}
	for _, state := range []auth.GrokRoutingState{
		{CredentialGeneration: 1, Models: []auth.GrokModelRoute{route}},
		{CredentialGeneration: 2, ObservedAt: time.Now().Add(-2 * time.Hour), Models: []auth.GrokModelRoute{route}},
		{CredentialGeneration: 2, Models: []auth.GrokModelRoute{{ModelID: route.ModelID, ReasoningEffortSupportKnown: true, ReasoningEfforts: route.ReasoningEfforts}}},
	} {
		account.SetGrokRoutingState(state)
		if choice := accountModelReasoning(account, route.ModelID, route.ModelID, nil); len(choice.levels) > 0 {
			t.Fatalf("unexpected menu from stale or disabled Grok catalog: %v", choice)
		}
	}
}

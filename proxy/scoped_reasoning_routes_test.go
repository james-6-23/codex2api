package proxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

func TestScopedReasoningResolvesOriginalAndEffectiveMappings(t *testing.T) {
	store := auth.NewStore(nil, nil, nil)
	t.Cleanup(store.Stop)
	account := &auth.Account{DBID: 1, UpstreamType: auth.UpstreamGrok, APIKey: "test-key", Models: []string{"grok-a", "grok-b"}, ModelMapping: `{"public-*":"grok-b"}`}
	account.SetGrokRoutingState(auth.GrokRoutingState{Models: []auth.GrokModelRoute{
		{ModelID: "grok-a", APIBackend: auth.GrokProtocolResponses, ReasoningEfforts: []string{"low"}, ReasoningEffort: "low"},
		{ModelID: "grok-b", APIBackend: auth.GrokProtocolResponses, ReasoningEfforts: []string{"high"}, ReasoningEffort: "high"},
	}})
	store.AddAccount(account)
	store.SetCodexModelMapping(`{"public-model":"grok-a","direct-model":"grok-a"}`)
	store.SetReasoningEffortModels(`[{"model":"grok-a","effort":"low"}]`)
	handler := NewHandler(store, nil, nil, nil)
	key := &database.APIKeyRow{ID: 101}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	c.Set(contextAPIKeyRow, key)

	list := func() map[string][]string {
		result := map[string][]string{}
		for _, model := range handler.scopedModelChoices(c, context.Background(), key) {
			result[model.ID] = nil
			for _, level := range model.SupportedReasoningLevels {
				result[model.ID] = append(result[model.ID], level.Effort)
			}
		}
		return result
	}
	catalog := list()
	for model, want := range map[string][]string{
		"public-model": {"high"}, "direct-model": {"low"}, "grok-a": {"low"}, "grok-a(low)": nil,
	} {
		got, found := catalog[model]
		if !found || !slices.Equal(got, want) {
			t.Errorf("%s got %v (listed %v), want %v", model, got, found, want)
		}
	}

	// A wildcard on an accessible relay is a real route for an existing public
	// ID even when that relay didn't contribute the name to the catalog.
	store.AddAccount(&auth.Account{DBID: 2, UpstreamType: auth.UpstreamOpenAIResponses, BaseURL: "https://relay.example/v1", APIKey: "relay", Models: []string{"relay-only"}, ModelMapping: `{"public-*":"relay-only"}`})
	catalog = list()
	if len(catalog["public-model"]) != 0 || !slices.Equal(catalog["direct-model"], []string{"low"}) {
		t.Fatalf("wildcard route did not block exactly the ambiguous model: %+v", catalog)
	}
}

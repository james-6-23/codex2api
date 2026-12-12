package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/codex2api/auth"
	"github.com/gin-gonic/gin"
)

func TestRelayBillingOptionLifecycle(t *testing.T) {
	db := newTestAdminDB(t)
	store := auth.NewStore(db, nil, nil)
	t.Cleanup(store.Stop)
	h := &Handler{db: db, store: store}
	endpoint := "/api/admin/accounts/openai-responses"
	yes, no := true, false
	req := addOpenAIResponsesAccountReq{BaseURL: "https://relay.example/v1/", APIKey: "local-test", Models: []string{"gpt-6.3-astra"}, IgnoreDefaultTier: &yes}
	resp := invokeOpenAIResponsesJSONHandler(t, http.MethodPost, endpoint, nil, req, h.AddOpenAIResponsesAccount)
	var added struct{ ID int64 }
	if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &added) != nil || added.ID == 0 {
		t.Fatalf("add status %d", resp.Code)
	}
	check := func(want bool) {
		t.Helper()
		row, err := db.GetAccountByID(context.Background(), added.ID)
		if err != nil {
			t.Fatal(err)
		}
		if row.GetCredentialBool(auth.IgnoreDefaultTierKey) != want || store.FindByID(added.ID).IgnoreDefaultTierDowngrade() != want {
			t.Fatalf("saved/runtime mismatch, want %t", want)
		}
	}
	check(true)
	req.APIKey = ""
	params := gin.Params{{Key: "id", Value: fmt.Sprint(added.ID)}}
	for _, tc := range []struct {
		url   string
		value *bool
		want  bool
	}{
		{"https://relay.example/v1", nil, true},
		{"https://relay.example/other", nil, false},
		{"https://relay.example/other", &yes, true},
		{"https://relay.example/other", &no, false},
		{"https://relay.example/other", &yes, true},
		{"https://API.OpenAI.com.:443/v1", &yes, false},
		{"https://eu.api.openai.com", &yes, false},
		{"https://relay.example", nil, false},
	} {
		req.BaseURL, req.IgnoreDefaultTier = tc.url, tc.value
		result := invokeOpenAIResponsesJSONHandler(t, http.MethodPatch, fmt.Sprintf("/api/admin/accounts/%d/openai-responses", added.ID), params, req, h.UpdateOpenAIResponsesAccount)
		if result.Code != 200 {
			t.Fatalf("update %s status %d", tc.url, result.Code)
		}
		check(tc.want)
	}
}

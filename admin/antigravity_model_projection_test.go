package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

func TestAntigravityModelsForPersistenceExpandsLogicalModelsButKeepsAliasesFixed(t *testing.T) {
	logical := antigravityModelsForPersistence([]string{"gemini-3.6-flash", "gemini-3.1-pro"})
	wantLogical := []string{
		"gemini-3.1-pro-low",
		"gemini-3.6-flash-high",
		"gemini-3.6-flash-low",
		"gemini-3.6-flash-medium",
		"gemini-pro-agent",
	}
	if !reflect.DeepEqual(logical, wantLogical) {
		t.Fatalf("logical persisted models = %v, want %v", logical, wantLogical)
	}

	aliases := antigravityModelsForPersistence([]string{
		"gemini-3.6-flash-high",
		"gemini-3.1-pro-high",
	})
	wantAliases := []string{"gemini-3.6-flash-high", "gemini-pro-agent"}
	if !reflect.DeepEqual(aliases, wantAliases) {
		t.Fatalf("alias persisted models = %v, want %v", aliases, wantAliases)
	}
	wantPublished := []string{"gemini-3.6-flash-high", "gemini-3.1-pro-high"}
	if published := antigravityPublishedModels(aliases); !reflect.DeepEqual(published, wantPublished) {
		t.Fatalf("fixed-tier backings published = %v, want %v", published, wantPublished)
	}
}

func TestAntigravityAccountResponseProjectsRawModelsAndQuota(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	// The upstream catalog still lists retired Gemini 3.5 Flash backings; they
	// must stay in durable raw facts but never surface in the response.
	rawModels := []string{
		"gemini-3.5-flash-extra-low",
		"gemini-3.5-flash-low",
		"gemini-3-flash-agent",
		"gemini-3.6-flash-low",
		"gemini-3.6-flash-medium",
		"gemini-3.6-flash-high",
		"gemini-3.7-flash-tiered",
		"gemini-3.1-pro-low",
		"gemini-pro-agent",
		"claude-opus-4-6-thinking",
		"claude-sonnet-4-6",
		"gpt-oss-120b-medium",
	}
	rawQuotaModels := make([]auth.AntigravityModelQuota, 0, len(rawModels))
	for index, model := range rawModels {
		rawQuotaModels = append(rawQuotaModels, auth.AntigravityModelQuota{
			ModelID: model, DisplayName: "Provider " + model, RemainingPercent: 100 - index,
		})
	}
	quotaJSON, err := json.Marshal(auth.AntigravityQuotaSnapshot{
		Models:               rawQuotaModels,
		ModelForwardingRules: map[string]string{rawModels[0]: rawModels[3]},
		UpdatedAt:            now,
	})
	if err != nil {
		t.Fatal(err)
	}
	row := &database.AccountRow{
		ID: 1, Name: "Antigravity", Status: "active", Enabled: true, CreatedAt: now, UpdatedAt: now,
		Credentials: map[string]any{
			"upstream_type":     auth.UpstreamAntigravity,
			"access_token":      "token",
			"models":            rawModels,
			"antigravity_quota": string(quotaJSON),
		},
	}
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 4})
	t.Cleanup(store.Stop)
	response := (&Handler{store: store}).buildAccountResponse(row, nil, nil, nil, nil, true)
	wantModels := []string{
		"gemini-3.6-flash-low", "gemini-3.6-flash-medium", "gemini-3.6-flash-high",
		"gemini-3.7-flash-low", "gemini-3.7-flash-medium", "gemini-3.7-flash-high",
		"gemini-3.1-pro-low", "gemini-3.1-pro-high",
		"claude-opus-4-6-thinking",
		"claude-sonnet-4-6",
		"gpt-oss-120b-medium",
	}
	if !reflect.DeepEqual(response.Models, wantModels) {
		t.Fatalf("response models = %v, want %v", response.Models, wantModels)
	}
	var quota auth.AntigravityQuotaSnapshot
	if err := json.Unmarshal(response.AntigravityQuota, &quota); err != nil {
		t.Fatal(err)
	}
	quotaModels := make([]string, 0, len(quota.Models))
	for _, model := range quota.Models {
		quotaModels = append(quotaModels, model.ModelID)
		if model.DisplayName != model.ModelID {
			t.Fatalf("quota display name = %q, model = %q", model.DisplayName, model.ModelID)
		}
	}
	if !reflect.DeepEqual(quotaModels, wantModels) || quota.ModelForwardingRules != nil {
		t.Fatalf("projected quota = %+v", quota)
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"gemini-3.5-flash-extra-low", "gemini-3-flash-agent", "gemini-3.7-flash-tiered", "gemini-pro-agent"} {
		if bytes.Contains(encoded, []byte(raw)) {
			t.Fatalf("account response leaked raw model %q: %s", raw, encoded)
		}
	}
	if got := row.GetCredentialStringSlice("models"); !reflect.DeepEqual(got, rawModels) || !bytes.Contains([]byte(row.GetCredential("antigravity_quota")), []byte("gemini-3.7-flash-tiered")) {
		t.Fatalf("response projection mutated durable raw facts: models=%v quota=%s", got, row.GetCredential("antigravity_quota"))
	}
}

func TestAntigravityPublishedQuotaKeepsDiscoveredModels(t *testing.T) {
	maxOutput := 128000
	raw := auth.AntigravityQuotaSnapshot{Models: []auth.AntigravityModelQuota{
		{ModelID: "gemini-3.1-pro-low", RemainingPercent: 90},
		{ModelID: "claude-opus-5-5-high", DisplayName: "Claude Opus 5.5 (High)", RemainingPercent: 80, MaxOutputTokens: &maxOutput},
		{ModelID: "gemini-3-flash", RemainingPercent: 70},
	}}
	projected := antigravityPublishedQuota(raw)
	got := make(map[string]auth.AntigravityModelQuota, len(projected.Models))
	for _, model := range projected.Models {
		got[model.ModelID] = model
	}
	if len(got) != 3 {
		t.Fatalf("projected quota models = %+v", projected.Models)
	}
	if claude := got["claude-opus-5-5-high"]; claude.RemainingPercent != 80 || claude.MaxOutputTokens == nil || *claude.MaxOutputTokens != 128000 {
		t.Fatalf("discovered claude quota = %+v", claude)
	}
	if flash := got["gemini-3-flash"]; flash.RemainingPercent != 70 {
		t.Fatalf("discovered gemini quota = %+v", flash)
	}
	if low := got["gemini-3.1-pro-low"]; low.RemainingPercent != 90 {
		t.Fatalf("fixed-tier quota = %+v", low)
	}
}

func TestAntigravityAPIKeyAdminModelWritesPreservePublicIDs(t *testing.T) {
	handler, db, _, _ := newImportGroupsTestHandler(t)
	handler.store = nil
	ctx := context.Background()

	create := httptest.NewRecorder()
	createContext, _ := gin.CreateTestContext(create)
	createContext.Request = httptest.NewRequest(http.MethodPost, "/api/admin/accounts/antigravity", strings.NewReader(`{
		"name":"public models",
		"auth_kind":"api_key",
		"api_key":"public-model-key",
		"models":["gemini-3.1-pro","gemini-3.7-flash"]
	}`))
	createContext.Request.Header.Set("Content-Type", "application/json")
	handler.AddAntigravityAccount(createContext)
	if create.Code != http.StatusOK {
		t.Fatalf("create response = %d %s", create.Code, create.Body.String())
	}
	var created struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil || created.ID <= 0 {
		t.Fatalf("create payload = %+v, err=%v", created, err)
	}
	row, err := db.GetAccountByID(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	wantCreated := []string{"gemini-3.1-pro", "gemini-3.7-flash"}
	if got := row.GetCredentialStringSlice("models"); !reflect.DeepEqual(got, wantCreated) {
		t.Fatalf("created persisted models = %v, want %v", got, wantCreated)
	}

	update := httptest.NewRecorder()
	updateContext, _ := gin.CreateTestContext(update)
	updateContext.Params = gin.Params{{Key: "id", Value: itoa(created.ID)}}
	updateContext.Request = httptest.NewRequest(http.MethodPatch, "/api/admin/accounts/"+itoa(created.ID)+"/antigravity", strings.NewReader(`{
		"models":["gemini-3.1-pro","gemini-3.6-flash"]
	}`))
	updateContext.Request.Header.Set("Content-Type", "application/json")
	handler.UpdateAntigravityAccount(updateContext)
	if update.Code != http.StatusOK {
		t.Fatalf("update response = %d %s", update.Code, update.Body.String())
	}
	row, err = db.GetAccountByID(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	wantUpdated := []string{"gemini-3.1-pro", "gemini-3.6-flash"}
	if got := row.GetCredentialStringSlice("models"); !reflect.DeepEqual(got, wantUpdated) {
		t.Fatalf("updated persisted models = %v, want %v", got, wantUpdated)
	}

	batch := httptest.NewRecorder()
	batchContext, _ := gin.CreateTestContext(batch)
	batchContext.Request = httptest.NewRequest(http.MethodPost, "/api/admin/accounts/antigravity/batch-models", strings.NewReader(`{
		"ids":[`+itoa(created.ID)+`],
		"models":["gemini-3.7-flash","gemini-3.8-flash-high"]
	}`))
	batchContext.Request.Header.Set("Content-Type", "application/json")
	handler.BatchUpdateAntigravityModels(batchContext)
	if batch.Code != http.StatusOK || strings.Contains(batch.Body.String(), "gemini-3.7-flash-tiered") {
		t.Fatalf("batch response = %d %s", batch.Code, batch.Body.String())
	}
	var batchPayload struct {
		Models []string `json:"models"`
	}
	if err := json.Unmarshal(batch.Body.Bytes(), &batchPayload); err != nil {
		t.Fatal(err)
	}
	wantPublished := []string{"gemini-3.7-flash-low", "gemini-3.7-flash-medium", "gemini-3.7-flash-high", "gemini-3.8-flash-high"}
	if !reflect.DeepEqual(batchPayload.Models, wantPublished) {
		t.Fatalf("batch public models = %v, want %v", batchPayload.Models, wantPublished)
	}
	row, err = db.GetAccountByID(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	wantBatchRaw := []string{"gemini-3.7-flash", "gemini-3.8-flash-high"}
	if got := row.GetCredentialStringSlice("models"); !reflect.DeepEqual(got, wantBatchRaw) {
		t.Fatalf("batch persisted models = %v, want %v", got, wantBatchRaw)
	}
}

func TestFetchAntigravityModelsProjectsWireCatalog(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/admin/accounts/antigravity/models", strings.NewReader(`{
		"models":["gemini-3.6-flash","gemini-3.7-flash","gemini-3.1-pro","claude-sonnet-4-6"]
	}`))
	c.Request.Header.Set("Content-Type", "application/json")
	(&Handler{}).FetchAntigravityModels(c)
	if recorder.Code != http.StatusOK {
		t.Fatalf("fetch response = %d %s", recorder.Code, recorder.Body.String())
	}
	for _, raw := range []string{"gemini-3.7-flash-tiered", "gemini-pro-agent"} {
		if strings.Contains(recorder.Body.String(), raw) {
			t.Fatalf("model selection leaked raw model %q: %s", raw, recorder.Body.String())
		}
	}
	for _, publicID := range []string{"gemini-3.6-flash-low", "gemini-3.6-flash-medium", "gemini-3.6-flash-high", "gemini-3.7-flash-low", "gemini-3.7-flash-medium", "gemini-3.7-flash-high", "gemini-3.1-pro-low", "gemini-3.1-pro-high", "claude-sonnet-4-6"} {
		if !strings.Contains(recorder.Body.String(), publicID) {
			t.Fatalf("model selection missing %q: %s", publicID, recorder.Body.String())
		}
	}
}

func TestAntigravityAdminProjectsCatalogCapabilitiesWithoutQuota(t *testing.T) {
	const visible = "gemini-future-high"
	const disabled = "gemini-future-disabled"
	const internal = "gemini-future-internal"
	const tiered = "gemini-3.8-flash-tiered"
	const raw = `{
        "catalog_model_ids":["gemini-future-high","gemini-future-disabled","gemini-future-internal","gemini-3.8-flash-tiered"],
        "internal_model_ids":["gemini-future-internal"],
        "catalog_models":[
            {"model_id":"gemini-future-high","display_name":"Future (High)","max_tokens":524288,"max_output_tokens":32768,"supports_images":true,"supports_thinking":true,"thinking_level":"high"},
            {"model_id":"gemini-future-disabled","display_name":"Coming soon"},
            {"model_id":"gemini-future-internal","display_name":"Hidden model"},
            {"model_id":"gemini-3.8-flash-tiered","display_name":"Internal gemini-3.8-flash-tiered","max_tokens":131072}
        ],
        "models":[{"model_id":"gemini-3.8-flash-tiered","remaining_fraction":0,"fraction_present":true}]
    }`
	row := &database.AccountRow{ID: 7, Credentials: map[string]any{
		"upstream_type": auth.UpstreamAntigravity, "models": []string{visible, disabled, internal, tiered},
		"access_token": "token", "antigravity_quota": raw,
	}}
	store := auth.NewStore(nil, nil, &database.SystemSettings{MaxConcurrency: 1})
	t.Cleanup(store.Stop)
	handler := &Handler{store: store}
	response := handler.buildAccountResponse(row, nil, nil, nil, nil, false)
	state := antigravityStateFromRow(row)
	want := []string{"gemini-3.8-flash-low", "gemini-3.8-flash-medium", "gemini-3.8-flash-high", disabled, visible}
	if !reflect.DeepEqual(response.Models, want) || !reflect.DeepEqual(state.Catalog.Models, want) {
		t.Fatalf("visible catalogs = %+v / %+v, want %+v", response.Models, state.Catalog.Models, want)
	}
	stateJSON, err := json.Marshal(state.Quota)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{response.AntigravityQuota, stateJSON} {
		if bytes.Contains(data, []byte(internal)) || bytes.Contains(data, []byte("Hidden model")) || bytes.Contains(data, []byte(tiered)) {
			t.Fatalf("projected catalog leaked private backing: %s", data)
		}
		var snapshot auth.AntigravityQuotaSnapshot
		if err := json.Unmarshal(data, &snapshot); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(snapshot.CatalogModelIDs, want) || len(snapshot.CatalogModels) != len(want) || len(snapshot.Models) != 3 {
			t.Fatalf("projected catalog fabricated quota or dropped model details: %s", data)
		}
		for i, info := range snapshot.CatalogModels {
			if want[i] != info.ModelID {
				t.Fatalf("catalog entry %d = %+v", i, info)
			}
			switch info.ModelID {
			case visible:
				if info.DisplayName != "Future (High)" || info.MaxTokens == nil || *info.MaxTokens != 524288 || info.MaxOutputTokens == nil || *info.MaxOutputTokens != 32768 || info.SupportsImages == nil || !*info.SupportsImages || info.SupportsThinking == nil || !*info.SupportsThinking || info.ThinkingLevel != "high" {
					t.Fatalf("missing catalog capabilities: %+v", info)
				}
			case disabled:
				if info.DisplayName != "Coming soon" {
					t.Fatalf("disabled placeholder lost label: %+v", info)
				}
			default:
				if info.MaxTokens == nil || *info.MaxTokens != 131072 || info.DisplayName != info.ModelID {
					t.Fatalf("alias lost context or exposed backing: %+v", info)
				}
				observed := snapshot.Models[i]
				if !observed.FractionPresent || observed.RemainingFraction == nil || *observed.RemainingFraction != 0 {
					t.Fatalf("observed zero quota was lost: %+v", observed)
				}
			}
		}
	}
	if row.GetCredential("antigravity_quota") != raw {
		t.Fatal("account display mutated persisted metadata")
	}
}

func TestAntigravityProbeRejectsInternalAndDisabledCatalog(t *testing.T) {
	handler, _, id := newAntigravityStateTestHandler(t, map[string]any{
		"upstream_type": auth.UpstreamAntigravity, "access_token": "test-token", "project_id": "test-project",
		"models":            []string{"gemini-future-high", "gemini-future-disabled"},
		"antigravity_quota": `{"catalog_model_ids":["gemini-future-high","gemini-future-disabled"],"internal_model_ids":["gemini-future-high"]}`,
	})
	handler.antigravityCapabilityProbe = func(context.Context, *auth.Account, string, []byte, bool, string) (*http.Response, error) {
		t.Fatal("internal/disabled model reached probe")
		return nil, nil
	}
	rec := callAntigravityAdminHandler(t, http.MethodPost, "/probe", id, handler.ProbeAntigravityAccountCapabilities)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "no probe model") {
		t.Fatalf("probe = %d %s", rec.Code, rec.Body.String())
	}
}

func TestAntigravityAdminModelChoicesExcludeInternalAndDisabled(t *testing.T) {
	store := auth.NewStore(nil, nil, nil)
	t.Cleanup(store.Stop)
	account := newAntigravityConnectionTestAccount()
	account.Models = []string{"gemini-future-high", "gemini-preview-disabled", "gemini-future-low"}
	account.AntigravityQuota = auth.AntigravityQuotaSnapshot{
		InternalModelIDs: []string{"gemini-future-low"},
		CatalogModels: []auth.AntigravityCatalogModel{
			{ModelID: "gemini-future-high", DisplayName: "Future (High)"},
			{ModelID: "gemini-future-low", DisplayName: "Future (Low)"},
		},
	}
	store.AddAccount(account)
	handler := &Handler{store: store}
	want := []string{"gemini-future-high"}
	if got := handler.channelTestModelChoices()[channelTestChannelAntigravity]; !reflect.DeepEqual(got, want) {
		t.Errorf("channel test choices = %v, want %v", got, want)
	}
	if got := handler.qualityTestOptionsForAccount(t.Context(), account).Models; !reflect.DeepEqual(got, want) {
		t.Errorf("quality test choices = %v, want %v", got, want)
	}
	if got, err := antigravityConnectionTestModel(account, "gemini-preview-disabled"); err != nil || got != "gemini-preview-disabled" {
		t.Fatalf("manual diagnosis = %q %v", got, err)
	}
}

func TestGoogleInteractionsAdminCatalog(t *testing.T) {
	h := &Handler{store: auth.NewStore(nil, nil, nil)}
	t.Cleanup(h.store.Stop)
	row := &database.AccountRow{ID: 41, Credentials: map[string]any{
		"upstream_type": auth.UpstreamAntigravity, "api_key": "test-key",
		"models": []string{"gemini-3.8-flash", "gemini-4-hydrogen-low"},
	}}
	want := []string{"gemini-3.8-flash-low", "gemini-3.8-flash-medium", "gemini-3.8-flash-high", "gemini-4-hydrogen-low"}
	detail := h.buildAccountResponse(row, nil, nil, nil, nil, true)
	if !reflect.DeepEqual(detail.AntigravityDeclaredModels, row.GetCredentialStringSlice("models")) ||
		!reflect.DeepEqual(detail.Models, want) || !reflect.DeepEqual(antigravityStateFromRow(row).Catalog.Models, want) {
		t.Fatalf("declared %v projected %v", detail.AntigravityDeclaredModels, detail.Models)
	}
	stripAccountDetailFields(&detail)
	if detail.AntigravityDeclaredModels != nil {
		t.Fatal("raw models in summary")
	}
	row.Credentials["models"] = []string{"claude-sonnet-4-6"}
	if len(antigravityStateFromRow(row).Catalog.Models) != 0 {
		t.Fatal("legacy unsupported list fell back to default models")
	}
	delete(row.Credentials, "models")
	defaults := antigravityStateFromRow(row).Catalog.Models
	if len(defaults) == 0 || strings.Contains(strings.Join(defaults, ","), "gpt-oss") {
		t.Fatalf("API-key defaults = %v", defaults)
	}
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"auth_kind":"api_key"}`, 200},
		{`{"auth_kind":"api_key","models":["claude-sonnet-4-6"]}`, 400},
		{`{"auth_kind":"api_key","models":["gemini-4-hydrogen","gpt-oss-120b-medium"]}`, 400},
	} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/admin/accounts/antigravity/models", strings.NewReader(tc.body))
		h.FetchAntigravityModels(c)
		if rec.Code != tc.status || tc.status == 200 && !strings.Contains(rec.Body.String(), "gemini-4-hydrogen-xhigh") {
			t.Fatalf("fetch models HTTP %d: %s", rec.Code, rec.Body)
		}
	}
}

func TestGoogleInteractionsProbeRequiresCompletedText(t *testing.T) {
	for _, raw := range []string{`{"ok":true}`, `{"id":"unconverted","outputs":[]}`, `{"object":"response","status":"completed","output":[]}`, `{"object":"response","status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":"hi"}]}]}`} {
		var envelope map[string]any
		if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
			t.Fatal(err)
		}
		if antigravityProbeEnvelopeVerified(envelope, "interactions") {
			t.Fatalf("false positive probe: %s", raw)
		}
	}
}

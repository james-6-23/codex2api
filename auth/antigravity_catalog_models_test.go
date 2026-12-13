package auth

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const antigravityGroupedCatalog = `{
	"models":{
		"gemini-future-low":{"displayName":"Gemini Future","supportsImages":false,"supportsThinking":true,"maxTokens":123456,"maxOutputTokens":54321,"supportedMimeTypes":{"image/png":true}},
		"gemini-future-medium":{"displayName":"Gemini Future (Medium)"},
		"gemini-future-high":{"displayName":"Gemini Future"},
		"gemini-future-xhigh":{"displayName":"Gemini Future","isInternal":true},
		"gemini-null":null
	},
	"groupedModels":{
		"gemini-future":{"supportedThinkingLevels":[{"thinkingSuffix":"HIGH"},{"thinkingSuffix":"low"},{"thinkingSuffix":"low"},{"thinkingSuffix":"xhigh"},{"thinkingSuffix":" medium "}]},
		"unknown":{"supportedThinkingLevels":[{"thinkingSuffix":"low"},{"thinkingSuffix":"high"}]}
	}
}`

func decodeAntigravityTestCatalog(t *testing.T, payload string) AntigravityQuotaSnapshot {
	t.Helper()
	var wire antigravityQuotaResponse
	if err := json.Unmarshal([]byte(payload), &wire); err != nil {
		t.Fatal(err)
	}
	return normalizeAntigravityQuota(wire, time.Now())
}

func TestAntigravityCatalogCapabilitiesIndependentOfQuota(t *testing.T) {
	snapshot := decodeAntigravityTestCatalog(t, antigravityGroupedCatalog)
	if len(snapshot.Models) != 0 || len(snapshot.CatalogModels) != 4 {
		t.Fatalf("quota rows=%d, catalog=%d", len(snapshot.Models), len(snapshot.CatalogModels))
	}
	if _, ok := antigravitySchedulingUsedPercent(snapshot); ok {
		t.Fatal("catalog metadata alone produced a quota observation")
	}
	want := []AntigravityEffortGroup{{ModelID: "gemini-future", DisplayName: "Gemini Future", Levels: []string{"low", "high"}}}
	if groups := snapshot.EffortGroups(); !reflect.DeepEqual(groups, want) {
		t.Fatalf("groups=%#v, want %#v", groups, want)
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	account := &Account{UpstreamType: UpstreamAntigravity, AccessToken: "test", Models: snapshot.CatalogModelIDs}
	account.applyAntigravityQuotaSchedulingLocked(string(raw))
	if account.AntigravitySupportsModel("gemini-future-xhigh") {
		t.Fatal("stale account list exposed internal model")
	}
	if _, ok := account.AntigravityCatalogModel("gemini-future-xhigh"); ok {
		t.Fatal("internal metadata is not public")
	}
	if _, _, ok := account.AntigravityModelEffort("gemini-future-medium"); ok {
		t.Fatal("undeclared member was inferred from its display name")
	}
	if !account.HasAntigravityEffortModel("gemini-future") || !account.HasAntigravityEffortModel("gemini-future-high") ||
		account.HasAntigravityEffortModel("gemini-future-medium") || account.HasAntigravityEffortModel("gemini-future-xhigh") {
		t.Fatal("fast lookup disagrees with the confirmed group")
	}
	if _, _, ok := account.AntigravityModelEffort("gemini-future"); ok {
		t.Fatal("a logical name is not a fixed tier")
	}
	m, ok := account.AntigravityCatalogModel("GEMINI-FUTURE-LOW")
	if !ok || m.SupportsImages == nil || *m.SupportsImages || m.SupportsThinking == nil || !*m.SupportsThinking || m.MaxTokens == nil || *m.MaxTokens != 123456 || m.MaxOutputTokens == nil || !m.SupportedMIMEs["image/png"] {
		t.Fatalf("metadata missing after round trip: %+v", m)
	}
	*m.MaxOutputTokens = 0
	delete(m.SupportedMIMEs, "image/png")
	groups := account.AntigravityEffortGroups()
	groups[0].Levels[0] = "bad"
	if limit, ok := account.AntigravityModelMaxOutputTokens("gemini-future-low"); !ok || limit != 54321 {
		t.Fatalf("output limit=%d ok=%v", limit, ok)
	}
	if m, _ := account.AntigravityCatalogModel("gemini-future-low"); !m.SupportedMIMEs["image/png"] || !reflect.DeepEqual(account.AntigravityEffortGroups(), want) {
		t.Fatal("caller modified cached catalog metadata")
	}
}

func TestAntigravityCatalogGroupEvidence(t *testing.T) {
	const models = `"sample-low":{"displayName":"Sample (Low)"},"sample-high":{"displayName":"Sample (High)"}`
	for _, tc := range []struct {
		name, fields string
		eligible     bool
	}{
		{"matched names", `"models":{` + models + `}`, true},
		{"bare conflict", `"models":{` + models + `,"sample":{}}`, false},
		{"missing name", `"models":{"sample-low":{},"sample-high":{}}`, false},
		{"name conflict", `"models":{"sample-low":{"displayName":"A (Low)"},"sample-high":{"displayName":"B (High)"}}`, false},
		{"suffix mismatch", `"models":{"sample-low":{"displayName":"A (High)"},"sample-high":{"displayName":"A (High)"}}`, false},
		{"only one", `"models":{"sample-high":{"displayName":"Sample (High)"}}`, false},
		{"disabled", `"models":{` + strings.ReplaceAll(models, "sample-", "sample-disabled-") + `}`, false},
		{"mixed case", `"models":{` + strings.ReplaceAll(models, "sample-", "Sample-") + `}`, false},
		{"internal", `"models":{"sample-low":{"displayName":"A (Low)","isInternal":true},"sample-high":{"displayName":"A (High)"}}`, false},
		{"no thinking", `"models":{"sample-low":{"displayName":"A (Low)","supportsThinking":false},"sample-high":{"displayName":"A (High)"}}`, false},
		{"partial group", `"models":{` + models + `},"groupedModels":{"sample":{"supportedThinkingLevels":[{"thinkingSuffix":"low"},{"thinkingSuffix":"medium"}]}}`, false},
		{"unsupported group", `"models":{` + models + `},"groupedModels":{"sample":{"supportedThinkingLevels":"low,high"}}`, false},
		{"malformed optional field", `"models":{"sample-low":{},"sample-high":{}},"groupedModels":["sample"]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := decodeAntigravityTestCatalog(t, "{"+tc.fields+"}")
			if groups := q.EffortGroups(); (len(groups) > 0) != tc.eligible {
				t.Fatalf("groups=%+v", groups)
			}
		})
	}
}

func TestAntigravityCatalogExplicitEvidenceWinsRegardlessOfOrder(t *testing.T) {
	q := AntigravityQuotaSnapshot{CatalogModels: []AntigravityCatalogModel{
		{ModelID: "gemini-next-low", DisplayName: "Next (Low)"},
		{ModelID: "gemini-next-medium", ThinkingLevel: "medium"},
		{ModelID: "gemini-next-high", ThinkingLevel: "high"},
	}}
	want := []AntigravityEffortGroup{{ModelID: "gemini-next", DisplayName: "gemini-next", Levels: []string{"medium", "high"}}}
	for i := 0; i < 16; i++ {
		slices.Reverse(q.CatalogModels)
		if groups := q.EffortGroups(); !reflect.DeepEqual(groups, want) {
			t.Fatalf("explicit group changed with iteration order: %+v", groups)
		}
	}
	q.CatalogModels = q.CatalogModels[:2]
	if groups := q.EffortGroups(); len(groups) != 0 {
		t.Fatalf("partial evidence must not manufacture a group: %+v", groups)
	}
}

func TestAntigravityCatalogOutboxProjectionWithoutQuotaGroups(t *testing.T) {
	dst := &Account{UpstreamType: UpstreamAntigravity, AccessToken: "test", antigravityQuotaEpoch: 2}
	dst.applyAntigravityQuotaSchedulingLocked(antigravityQuotaRawForTest(t, 7, 0, true))
	src := &Account{antigravityQuotaEpoch: 1}
	raw, err := json.Marshal(decodeAntigravityTestCatalog(t, antigravityGroupedCatalog))
	if err != nil {
		t.Fatal(err)
	}
	src.applyAntigravityQuotaSchedulingLocked(string(raw))
	dst.mergeAntigravityQuotaProjectionLocked(src, false)
	if dst.HasAntigravityEffortModel("gemini-future") {
		t.Fatal("older epoch changed the current catalog")
	}
	src.antigravityQuotaEpoch = 2
	dst.mergeAntigravityQuotaProjectionLocked(src, false)
	if !dst.HasAntigravityEffortModel("gemini-future") || antigravityQuotaAppliedSeq(dst.AntigravityQuota) != 7 ||
		!dst.antigravityQuotaValid || dst.antigravityQuotaUsedPercent != 100 {
		t.Fatal("catalog-only update must publish capabilities without replacing quota observations")
	}
	dst.APIKey = "test-key"
	if dst.HasAntigravityEffortModel("gemini-future") || len(dst.AntigravityEffortGroups()) > 0 {
		t.Fatal("API key inherited OAuth capabilities")
	}
	dst.APIKey = ""
	dst.mergeAntigravityQuotaProjectionLocked(&Account{}, true)
	if dst.HasAntigravityEffortModel("gemini-future") {
		t.Fatal("new identity inherited stale capabilities")
	}
}

func TestAntigravityCatalogAndSummaryRefreshPreserveEachOther(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/quota":
			_, _ = io.WriteString(w, antigravityGroupedCatalog)
		case "/summary":
			close(entered)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			_, _ = io.WriteString(w, antigravityQuotaSummaryBody(time.Now().Add(2*time.Hour)))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	useAntigravityTestEndpoints(t, server.URL)
	store, db, account, id := newAntigravityRefreshTestAccount(t, map[string]any{"antigravity_quota": `{"models":[{"model_id":"gemini-old","max_output_tokens":123}]}`})
	ctx := t.Context()
	if limit, ok := account.AntigravityModelMaxOutputTokens("gemini-old"); !ok || limit != 123 {
		t.Fatal("legacy snapshot lost its output limit")
	}
	done := make(chan error, 1)
	go func() { done <- store.RefreshAntigravityQuotaSummary(ctx, account) }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("summary returned before making a request: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("summary request never reached the server")
	}
	err := store.RefreshAntigravityCatalog(ctx, account)
	close(release)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	first, err := db.GetAccountByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !account.HasAntigravityEffortModel("gemini-future") || !strings.Contains(first.GetCredential("antigravity_quota"), "gemini-future-high") {
		t.Fatal("in-flight summary replaced the more recent catalog")
	}
	// A fresh catalog after a successful summary must also preserve the gate.
	if err := store.RefreshAntigravityCatalog(ctx, account); err != nil {
		t.Fatal(err)
	}
	row, err := db.GetAccountByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot AntigravityQuotaSnapshot
	if err := json.Unmarshal([]byte(row.GetCredential("antigravity_quota")), &snapshot); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.EffortGroups()) != 1 || len(snapshot.Groups) != 1 || snapshot.SourceMetadata["groups"].AppliedSeq == 0 || !slices.Contains(snapshot.InternalModelIDs, "gemini-future-xhigh") {
		t.Fatalf("mixed refresh lost a catalog or summary observation: %+v", snapshot)
	}
	if base, level, ok := account.AntigravityModelEffort("gemini-future-high"); !ok || base != "gemini-future" || level != "high" {
		t.Fatalf("runtime effort = %q %q %v", base, level, ok)
	}
	if _, ok := account.AntigravityModelMaxOutputTokens("gemini-old"); ok {
		t.Fatal("summary brought back a withdrawn catalog entry")
	}
	if limit, ok := account.AntigravityModelMaxOutputTokens("gemini-future-low"); !ok || limit != 54321 {
		t.Fatalf("output limit after refresh=%d ok=%v", limit, ok)
	}
}

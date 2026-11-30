package admin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/codex2api/proxy"
	"github.com/gin-gonic/gin"
)

func TestCodexImportAndManualModelSync(t *testing.T) {
	h, db, _ := newImagesSettingsHandler(t)
	ctx := context.Background()
	id, err := db.InsertAccountWithCredentials(ctx, "codex", map[string]any{"access_token": "test-model-sync", "plan_type": "free"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.LoadAccountByID(ctx, id); err != nil {
		t.Fatal(err)
	}
	acc := h.store.FindByID(id)
	h.readCodexAccountModelList = func(context.Context, *auth.Account) ([]string, error) { return []string{"gpt-a", "gpt-b"}, nil }
	h.refreshImportedDaybreak(ctx, id)
	if len(acc.CodexModels()) != 0 {
		t.Fatal("mode off stored a list")
	}
	h.store.SetCodexModelAutoSyncMode(auth.CodexModelAutoSyncFree)
	h.refreshImportedDaybreak(ctx, id)
	if !slices.Equal(acc.CodexModels(), []string{"gpt-a", "gpt-b"}) || acc.CodexModelObservation().Source != database.CodexModelsUpstream {
		t.Fatalf("import did not sync: %v", acc.CodexModels())
	}
	h.readCodexAccountModelList = func(context.Context, *auth.Account) ([]string, error) { return nil, errors.New("unavailable") }
	h.refreshImportedDaybreak(ctx, id)
	if len(acc.CodexModels()) != 2 {
		t.Fatal("failed sync lost models")
	}
	h.readCodexAccountModelList = func(context.Context, *auth.Account) ([]string, error) { return []string{"gpt-c"}, nil }
	if err := h.saveManualCodexModels(ctx, acc, []string{"pinned"}); err != nil {
		t.Fatal(err)
	}
	preview, saved, err := h.syncCodexModels(ctx, acc, false)
	if err != nil || saved || !slices.Equal(preview, []string{"gpt-c"}) || !acc.SupportsCodexModel("pinned") {
		t.Fatalf("manual preview: %v %t %v", preview, saved, err)
	}
	if _, err = h.syncAndSaveCodexModels(ctx, acc); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(acc.CodexModels(), "pinned") || acc.CodexModelObservation().Source != database.CodexModelsUpstream {
		t.Fatal("explicit sync did not replace manual override")
	}
}

func TestCodexManifestAllowlistRejectsPartialOrEmpty(t *testing.T) {
	for _, body := range []string{`{"models":[]}`, `{"models":[{"slug":"gpt-a"},{}]}`, `{"models":[{"slug":"gpt-a"},{"slug":"*-sol"}]}`, `{"models":[{"slug":"gpt-a"}]`} {
		if _, err := codexManifestAllowlist([]byte(body)); err == nil {
			t.Fatalf("accepted manifest %s", body)
		}
	}
}

func TestManualRefreshWaitsForPlanDiscoveryBeforeQueuingModelSync(t *testing.T) {
	h, db, _ := newImagesSettingsHandler(t)
	ctx := context.Background()
	id, err := db.InsertAccountWithCredentials(ctx, "plan-after-probe", map[string]any{"access_token": "pending-plan"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.LoadAccountByID(ctx, id); err != nil {
		t.Fatal(err)
	}
	h.store.SetCodexModelAutoSyncMode(auth.CodexModelAutoSyncFree)
	h.refreshAccount = func(context.Context, int64) error { return nil }
	h.probeUsage = func(ctx context.Context, acc *auth.Account) error {
		h.store.UpdateAccountPlanType(acc, "free")
		return nil
	}
	read := make(chan struct{})
	h.readCodexAccountModelList = func(context.Context, *auth.Account) ([]string, error) {
		close(read)
		return nil, errors.New("test upstream unavailable")
	}
	if err := h.refreshAccountByIDWithProbe(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-read:
	case <-time.After(3 * time.Second):
		t.Fatal("free account did not refresh its manifest following plan discovery")
	}
}

func TestCodexModelProbePreservesInheritedRules(t *testing.T) {
	h, db, _ := newImagesSettingsHandler(t)
	ctx := context.Background()
	id, err := db.InsertAccountWithCredentials(ctx, "probe", map[string]any{"access_token": "probe-only", "plan_type": "free"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.LoadAccountByID(ctx, id); err != nil {
		t.Fatal(err)
	}
	h.store.SetCodexModelAutoSyncMode(auth.CodexModelAutoSyncFree)
	// Exercise the real probe endpoint without dispatching inference requests.
	var disabled []database.ModelRegistryRow
	for _, m := range proxy.TextTestModelIDs(ctx, db) {
		disabled = append(disabled, database.ModelRegistryRow{ID: m, Category: "codex", Source: "manual"})
	}
	if err := db.UpsertModelRegistryRows(ctx, disabled); err != nil {
		t.Fatal(err)
	}
	if ids := proxy.TextTestModelIDs(ctx, db); len(ids) != 0 {
		t.Fatalf("test models still enabled: %v", ids)
	}
	read := false
	h.readCodexAccountModelList = func(context.Context, *auth.Account) ([]string, error) { read = true; return []string{"gpt-a"}, nil }
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/models/probe", nil)
	c.Params = gin.Params{{Key: "id", Value: strconv.FormatInt(id, 10)}}
	h.ProbeAccountModels(c)
	if w.Code != http.StatusOK || !read {
		t.Fatalf("probe returned %d, read=%v", w.Code, read)
	}
	row, err := db.GetAccountByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if row.CodexModelState().Revision != 0 || len(h.store.FindByID(id).CodexModels()) > 0 {
		t.Fatal("probe modified model rules")
	}
}

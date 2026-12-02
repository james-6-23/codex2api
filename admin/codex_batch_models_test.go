package admin

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

type codexBatchTestResult struct {
	batchOperationEvent
	Results []batchOperationEvent `json:"results"`
}

func callCodexBatch(t *testing.T, h *Handler, payload any, stream bool) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	target := "/api/admin/accounts/codex/batch-models"
	if stream {
		target += "?stream=true"
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, target, strings.NewReader(string(body)))
	c.Request.Header.Set("Content-Type", "application/json")
	h.BatchCodexModels(c)
	return w
}

func codexBatchJSON(t *testing.T, h *Handler, payload any) codexBatchTestResult {
	t.Helper()
	w := callCodexBatch(t, h, payload, false)
	var result codexBatchTestResult
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil {
		t.Fatalf("response %d: %s", w.Code, w.Body.String())
	}
	return result
}

func TestCodexBatchModelsFixedAcrossFilteredPagesAndClear(t *testing.T) {
	h, codex, grok := newPagedAccountsHandler(t)
	ctx := context.Background()
	rules := map[string][]string{"free": {"gpt-5.5"}}
	if err := h.db.UpdateSystemSettings(ctx, &database.SystemSettings{CodexPlanModelAllowlists: rules}); err != nil {
		t.Fatal(err)
	}
	h.store.SetCodexPlanModelAllowlists(rules)
	free := []int64{codex[2]}
	// The extra rows are deliberately outside the resident pool and exceed a
	// list page. A fixed override requires no live credential or upstream call.
	for i := range 26 {
		id, err := h.db.InsertAccountWithCredentials(ctx, fmt.Sprintf("additional-free-%d", i), map[string]any{
			"refresh_token": fmt.Sprintf("test-refresh-%d", i), "plan_type": "free",
		}, "")
		if err != nil {
			t.Fatal(err)
		}
		free = append(free, id)
	}
	res := codexBatchJSON(t, h, map[string]any{"selector": map[string]any{"channel": "codex", "plan": "free"}, "action": "set", "models": []string{"gpt-6.2-sol"}})
	if res.Total != len(free) || res.Success != int64(len(free)) || res.Failed != 0 || len(res.Results) != len(free) {
		t.Fatalf("unexpected cross-page result: %+v", res)
	}
	modelsFor := func(id int64) []string {
		t.Helper()
		row, err := h.db.GetAccountByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return row.GetCredentialStringSlice("models")
	}
	for _, id := range free {
		if !slices.Equal(modelsFor(id), []string{"gpt-6.2-sol"}) {
			t.Errorf("free row %d missing override", id)
		}
	}
	if len(modelsFor(codex[0])) != 0 || len(modelsFor(grok[0])) != 0 {
		t.Fatal("filtered operation modified another plan or channel")
	}
	res = codexBatchJSON(t, h, map[string]any{"ids": []int64{free[0], free[0], grok[0], 999999}, "action": "set", "models": []string{}})
	if res.Success != 1 || res.Failed != 2 || res.Total != 3 || len(res.Results) != 3 {
		t.Fatalf("partial result with duplicate IDs: %+v", res)
	}
	outcomes := make(map[int64]int)
	for _, result := range res.Results {
		outcomes[result.AccountID] = result.HTTPStatus
	}
	acc := h.store.FindByID(free[0])
	if outcomes[free[0]] != http.StatusOK || outcomes[grok[0]] != http.StatusBadRequest || outcomes[999999] != http.StatusNotFound ||
		len(modelsFor(free[0])) != 0 || len(modelsFor(grok[0])) != 0 || !acc.SupportsCodexModel("gpt-5.5") || acc.SupportsCodexModel("gpt-6.2-sol") {
		t.Fatalf("clear outcomes %v, stored %v, runtime %v plan %q rules %v", outcomes, modelsFor(free[0]), acc.CodexModels(), acc.GetPlanType(), h.store.GetCodexPlanModelAllowlists())
	}
}

func TestCodexBatchModelsRejectsAmbiguousRequests(t *testing.T) {
	h, _, _ := newPagedAccountsHandler(t)
	for _, body := range []map[string]any{
		{"ids": []int{1}, "action": "set"},
		{"ids": []int{1}, "action": "set", "models": []string{"   "}},
		{"ids": []int{1}, "action": "sync", "models": []string{}},
		{"ids": []int{}, "action": "sync"},
		{"action": "sync"},
		{"selector": map[string]any{"channel": "grok"}, "action": "sync"},
		{"selector": map[string]any{"channel": "codex", "plna": "free"}, "action": "sync"},
		{"ids": []int{1}, "selector": map[string]any{"channel": "codex"}, "action": "sync"},
	} {
		if w := callCodexBatch(t, h, body, false); w.Code != http.StatusBadRequest {
			t.Errorf("%v: response %d %s", body, w.Code, w.Body.String())
		}
	}
}

func codexBatchEvents(t *testing.T, w *httptest.ResponseRecorder) []batchOperationEvent {
	t.Helper()
	if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream status %d body %s", w.Code, w.Body.String())
	}
	var events []batchOperationEvent
	s := bufio.NewScanner(w.Body)
	for s.Scan() {
		line, ok := strings.CutPrefix(s.Text(), "data: ")
		if !ok {
			continue
		}
		var event batchOperationEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	return events
}

func TestCodexBatchModelsSyncUnavailablePreservesSavedListAndStreams(t *testing.T) {
	h, ids, _ := newPagedAccountsHandler(t)
	codexBatchJSON(t, h, map[string]any{"action": "set", "ids": ids[:1], "models": []string{"gpt-5.5"}})
	events := codexBatchEvents(t, callCodexBatch(t, h, map[string]any{"action": "sync", "ids": ids[:1]}, true))
	if len(events) != 3 || events[0].Type != "start" || events[1].AccountID != ids[0] || events[1].Status != "failed" ||
		events[1].HTTPStatus != http.StatusConflict || events[2].Type != "complete" || events[2].Failed != 1 || events[2].Success != 0 {
		t.Fatalf("unexpected events: %+v", events)
	}
	row, err := h.db.GetAccountByID(context.Background(), ids[0])
	if err != nil || !slices.Equal(row.GetCredentialStringSlice("models"), []string{"gpt-5.5"}) {
		t.Fatalf("failed sync changed saved list: %v", err)
	}
}

func TestCodexBatchModelsSyncWritesPerAccountAndRetriesFailures(t *testing.T) {
	// The scheduler outbox reloads accounts after model writes. Seed the
	// tokens in the database so reloading cannot erase a memory-only fixture.
	h, ids, _ := newPagedAccountsHandler(t, "test-active-token", "test-retry-token")
	active, failing := ids[0], ids[1]
	fixed := codexBatchJSON(t, h, map[string]any{"action": "set", "ids": ids[:2], "models": []string{"gpt-5.5"}})
	if fixed.Success != 2 {
		t.Fatalf("setup failed: %+v", fixed)
	}
	var activeFetches, failingFetches atomic.Int64
	h.readCodexAccountModelList = func(_ context.Context, account *auth.Account) ([]string, error) {
		switch account.ID() {
		case active:
			activeFetches.Add(1)
			return []string{"gpt-6.2-sol"}, nil
		case failing:
			if failingFetches.Add(1) == 1 {
				return nil, errors.New("temporary manifest error")
			}
			return []string{"gpt-5.6-luna"}, nil
		}
		return nil, errors.New("unexpected account")
	}
	result := codexBatchJSON(t, h, map[string]any{"action": "sync", "ids": ids[:2]})
	if result.Success != 1 || result.Failed != 1 {
		t.Fatalf("sync outcomes %+v", result)
	}
	verify := func(id int64, source, model string) {
		t.Helper()
		row, err := h.db.GetAccountByID(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		state := row.CodexModelState()
		if state.Source != source || !slices.Equal(state.Models, []string{model}) ||
			!slices.Equal(h.store.FindByID(id).CodexModels(), []string{model}) {
			t.Fatalf("account %d state %+v, want %s %s", id, state, source, model)
		}
	}
	verify(active, database.CodexModelsUpstream, "gpt-6.2-sol")
	verify(failing, database.CodexModelsManual, "gpt-5.5")
	var failedIDs []int64
	for _, r := range result.Results {
		if r.Status == "failed" {
			failedIDs = append(failedIDs, r.AccountID)
		}
	}
	retry := codexBatchJSON(t, h, map[string]any{"action": "sync", "ids": failedIDs})
	if retry.Success != 1 || retry.Failed != 0 || activeFetches.Load() != 1 || failingFetches.Load() != 2 {
		t.Fatalf("retry %+v, calls %d/%d", retry, activeFetches.Load(), failingFetches.Load())
	}
	verify(failing, database.CodexModelsUpstream, "gpt-5.6-luna")
}

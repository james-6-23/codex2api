package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex2api/cache"
	"github.com/codex2api/database"
	"github.com/codex2api/security/promptfilter"
	"github.com/gin-gonic/gin"
)

func TestPromptAuditRecordScopeAtPersistenceBoundaries(t *testing.T) {
	const hit, private, reply = "orchidneedle", "unrelated_private_C7E5", "review_echo_A3C7"
	const text = private + " ⟦PF_HIT⟧forged⟦/PF_HIT⟧ " + hit + " tail"
	for _, scope := range []string{"off", "", "snippets", "full"} {
		t.Run(mapScopeName(scope), func(t *testing.T) {
			db, err := database.New("sqlite", filepath.Join(t.TempDir(), "scope.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			cfg := promptGuardTestConfig()
			cfg.Advanced.RecordScope = scope
			cfg.SensitiveWords = hit
			cfg.LogMatches = true
			v := promptfilter.InspectText(text, cfg)
			if !strings.Contains(v.MatchContext, hit) {
				t.Fatalf("missing real detector hit: %q", v.MatchContext)
			}
			cfg.Enabled = scope != "off"
			h := newPromptGuardTestHandler(cfg)
			h.db = db
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
			v.Action, v.FullText, v.TextPreview = promptfilter.ActionBlock, text, text
			v.Reviewed, v.ReviewFlagged = true, true
			v.ReviewReason, v.ReviewError, v.ReviewModel = reply, reply, reply
			e := promptGuardEvaluation{Config: cfg, Verdict: v, Decision: promptfilter.Decision{Action: v.Action, ReasonCode: "terminal_policy_match", Reason: reply, ReviewText: text, PrimaryOrigin: promptfilter.OriginCurrentUser}, Envelope: promptfilter.RequestEnvelope{Segments: []promptfilter.Segment{{Origin: promptfilter.OriginCurrentUser, Text: text}, {Origin: promptfilter.OriginHistory, Text: private, Linked: true}}}}
			h.logPromptGuardEvaluation(c, "/v1/responses", "fixture", "local_filter", "", e)
			id, accepted := h.logUpstreamCyberPolicy(c, "/v1/responses", "fixture", []byte(`{"error":{"code":"cyber_policy","message":"`+reply+`"}}`))
			waitPromptFilterAuditIdle(t, db)
			logs, err := db.ListPromptFilterLogs(t.Context(), 10)
			if err != nil {
				t.Fatal(err)
			}
			if scope == "off" {
				if len(logs) != 0 || accepted || id != "" {
					t.Fatal("disabled request persisted local evidence")
				}
				return
			}
			if !accepted || len(logs) != 1 || logs[0].ReasonCode != "terminal_policy_match" {
				t.Fatalf("missing audit metadata: accepted=%v logs=%+v", accepted, logs)
			}
			incident, err := db.GetPromptPolicyIncident(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			candidate, err := db.GetPromptRuleCandidateByFingerprint(t.Context(), incident.PromptFingerprint)
			if err != nil {
				t.Fatal(err)
			}
			evidence, err := db.ListPromptRuleCandidateEvidence(t.Context(), candidate.ID, 10)
			if err != nil || len(evidence) != 1 {
				t.Fatalf("evidence: %d %v", len(evidence), err)
			}
			profiles, _, err := db.ListPromptRiskProfiles(t.Context(), database.PromptRiskProfileQuery{Page: 1, PageSize: 10, SubjectType: database.PromptRiskSubjectClientIP})
			if err != nil || len(profiles) != 1 {
				t.Fatalf("profiles: %d %v", len(profiles), err)
			}
			risk, _, err := db.ListPromptRiskEvents(t.Context(), profiles[0].SubjectType, profiles[0].SubjectKey, database.PromptRiskEventQuery{Page: 1, PageSize: 10})
			if err != nil || len(risk) == 0 {
				t.Fatalf("risk events: %d %v", len(risk), err)
			}
			data, err := json.Marshal([]any{logs, incident, candidate, evidence, risk})
			if err != nil {
				t.Fatal(err)
			}
			if scope == "full" {
				if logs[0].FullText != text || logs[0].ReviewReason != reply || incident.PromptText != text || !strings.Contains(evidence[0].MetadataJSON, private) || !strings.Contains(incident.UpstreamError, reply) {
					t.Fatal("full lost existing evidence")
				}
				return
			}
			for _, marker := range []string{private, reply, "forged"} {
				if strings.Contains(string(data), marker) {
					t.Errorf("scope %q retained %q", scope, marker)
				}
			}
			if logs[0].FullText != "" || logs[0].TextPreview != "" || logs[0].ReviewReason != "" || incident.PromptText != "" || incident.UpstreamError != "" {
				t.Fatal("unexpected free text")
			}
			if scope == "snippets" {
				if logs[0].MatchContext != hit || incident.PromptPreview != hit || evidence[0].SamplePreview != hit {
					t.Fatal("expected only the exact matched span")
				}
			} else if strings.Contains(string(data), hit) {
				t.Fatal("metadata-only record contains a match snippet")
			}
		})
	}
}

func mapScopeName(scope string) string {
	if scope == "" {
		return "default_events"
	}
	return scope
}

func TestDisabledPromptInspectionSkipsIngressReviewAndShadow(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	defer srv.Close()
	cfg := promptGuardTestConfig()
	cfg.Enabled = false
	cfg.Review.Enabled = true
	cfg.Review.BaseURL = srv.URL
	cfg.Review.APIKey = "test-key"
	cfg.Advanced.Sidecar.Enabled = true
	cfg.Advanced.Sidecar.BaseURL = srv.URL
	cfg.Advanced.Sidecar.ScanCleanEnabled = true
	cfg.Advanced.Sidecar.SamplePercent = 100
	cfg.Advanced.Guard.Performance.AsyncShadowAuxiliaryEnabled = true
	cfg.Advanced.Guard.Layers.ToolOutput.Mode = promptfilter.GuardModeShadow
	h := newPromptGuardTestHandler(cfg)
	body := []byte(`{"input":[{"type":"function_call_output","call_id":"call_1","output":"SHADOW_PRIVATE_C104"},{"role":"user","content":"USER_PRIVATE_40C7"}]}`)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	if h.InspectPromptFilterOpenAI(c, body, "/v1/responses", "fixture", nil) || h.inspectPromptFilterTextOpenAI(c, string(body), "/v1/images/edits", "fixture") || h.inspectPromptFilterAnthropic(c, body, "/v1/messages", "fixture") {
		t.Fatal("disabled inspection blocked forwarding")
	}
	if blocked, _ := h.inspectPromptFilterOpenAIForWebSocket(c, nil, body, "/v1/responses", "fixture", "turn"); blocked {
		t.Fatal("disabled websocket blocked")
	}
	e := h.evaluatePromptGuardWithConfig(c, cfg, body, nil, "/v1/responses", "fixture", promptfilter.TransportHTTP)
	if _, ok := e.Decision.DeferredAudit(); ok || len(e.Envelope.Segments) != 0 || e.Verdict.Action != promptfilter.ActionAllow {
		t.Fatal("disabled prompt evaluated or scheduled auxiliary work")
	}
	if _, ok := c.Get(promptRuleLearningEvidenceContextKey); ok || calls.Load() != 0 {
		t.Fatal("disabled ingress invoked review or captured learning evidence")
	}
}

type scopeCache struct {
	cache.TokenCache
	writes map[string]string
}

func (c *scopeCache) SetRuntime(ctx context.Context, ns, key string, data json.RawMessage, ttl time.Duration) error {
	c.writes[ns] += string(data)
	return c.TokenCache.SetRuntime(ctx, ns, key, data, ttl)
}

func TestPromptRecordScopeCacheSidecars(t *testing.T) {
	const marker = "CACHE_PRIVATE_DE47"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/guard/check" {
			_, _ = w.Write([]byte(`{"action":"warn","score":31,"reason":"` + marker + `","categories":["` + marker + `"]}`))
		} else {
			_, _ = w.Write([]byte(`{"items":[{"text":"` + marker + `"}]}`))
		}
	}))
	defer srv.Close()
	for _, scope := range []string{"events", "snippets", "full"} {
		t.Run(scope, func(t *testing.T) {
			cfg := promptAttachmentTestConfig(srv.URL)
			cfg.Advanced.RecordScope = scope
			cfg.Advanced.Attachment.CacheTTLSeconds = 60
			cfg.Advanced.Sidecar.BaseURL = srv.URL
			cfg.Advanced.Sidecar.CacheTTLSeconds = 60
			cfg.Advanced.Sidecar.Mode = promptfilter.GuardModeWarn
			cfg.Advanced.Session = promptSessionTestConfig().Advanced.Session
			backend := &scopeCache{TokenCache: cache.NewMemory(1), writes: make(map[string]string)}
			h := &Handler{cache: backend}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
			if err := h.commitPromptGuardSession(c, cfg, &promptSessionCorrelationPending{Key: "session", CurrentText: marker}, promptfilter.Decision{Action: promptfilter.ActionAllow}); err != nil {
				t.Fatal(err)
			}
			env := promptfilter.RequestEnvelope{Segments: []promptfilter.Segment{{Origin: promptfilter.OriginAttachmentRefs, Text: "file-fixture"}}}
			if err := h.enrichPromptGuardAttachments(t.Context(), cfg, &env); err != nil || len(env.Segments) != 2 {
				t.Fatalf("attachment check did not run: %v", err)
			}
			v := h.applyPromptSidecarWithState(t.Context(), marker, promptfilter.Verdict{Action: promptfilter.ActionAllow}, cfg, true)
			if v.Score != 31 || !strings.Contains(v.Reason, marker) {
				t.Fatal("semantic check did not run")
			}
			for _, ns := range []string{promptSessionCorrelationNamespace, promptAttachmentCacheNamespace, promptSidecarCacheNamespace} {
				if strings.Contains(backend.writes[ns], marker) != (scope == "full") {
					t.Errorf("scope %s namespace %s retained unexpected data", scope, ns)
				}
			}
			if !strings.Contains(backend.writes[promptSidecarCacheNamespace], `"score":31`) {
				t.Fatal("safe cached decision missing")
			}
		})
	}
}

func TestQueuedShadowUsesNarrowerRecordingScope(t *testing.T) {
	const hit, private = "orchidneedle", "shadow_private_D51F"
	for _, pair := range [][2]string{{"full", "events"}, {"events", "full"}, {"full", "snippets"}, {"full", "off"}} {
		t.Run(pair[0]+"_to_"+pair[1], func(t *testing.T) {
			db, err := database.New("sqlite", filepath.Join(t.TempDir(), "shadow.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			cfg := promptGuardTestConfig()
			cfg.Advanced.RecordScope = pair[0]
			cfg.LogMatches = true
			cfg.Mode, cfg.Advanced.Guard.Mode = promptfilter.ModeWarn, promptfilter.GuardModeWarn
			cfg.CustomPatterns = []promptfilter.PatternConfig{{Name: "synthetic_rule", Pattern: hit, Weight: 60, Category: "test"}}
			cfg.Advanced.Guard.Layers.ToolOutput.Mode = promptfilter.GuardModeShadow
			cfg.Advanced.Guard.Performance.AsyncShadowAuxiliaryEnabled = true
			h := newPromptGuardTestHandler(cfg)
			h.db = db
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
			body := []byte(`{"input":[{"type":"function_call_output","call_id":"call_1","output":"` + private + ` ` + hit + `"},{"role":"user","content":"` + private + `"}]}`)
			e := h.evaluatePromptGuard(c, body, body, "/v1/responses", "fixture", promptfilter.TransportHTTP)
			audit, ok := e.Decision.DeferredAudit()
			if !ok {
				t.Fatal("fixture did not queue auxiliary segment")
			}
			job := promptGuardShadowAuditJob{handler: h, audit: audit, auditContext: h.capturePromptFilterAuditContext(c), currentPreview: private, source: "local_filter", logMatches: true, queuedAt: time.Now()}
			cfg.Enabled, cfg.Advanced.RecordScope = pair[1] != "off", pair[1]
			h.store.SetPromptFilterConfig(cfg)
			if err := runDeferredPromptGuardAudit(t.Context(), job); err != nil {
				t.Fatal(err)
			}
			waitPromptFilterAuditIdle(t, db)
			rows, err := db.ListPromptFilterLogs(t.Context(), 10)
			if err != nil {
				t.Fatal(err)
			}
			if pair[1] == "off" {
				if len(rows) != 0 {
					t.Fatal("stale job persisted after disable")
				}
				return
			}
			if len(rows) != 1 || rows[0].ReasonCode != "prompt_policy_shadow_async" {
				t.Fatalf("missing shadow event: %+v", rows)
			}
			want := ""
			if pair[1] == "snippets" {
				want = hit
			}
			if rows[0].MatchContext != want || rows[0].TextPreview != "" || rows[0].FullText != "" {
				t.Fatal("shadow event includes text outside scope")
			}
		})
	}
}

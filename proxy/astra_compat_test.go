package proxy

import (
	"context"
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
	"github.com/tidwall/gjson"
)

func TestAstra63ModelAliasesAndCatalog(t *testing.T) {
	store := auth.NewStore(nil, nil, nil)
	t.Cleanup(store.Stop)
	h := NewHandler(store, nil, nil, nil)
	models := h.supportedModelIDs(context.Background())
	if !slices.Contains(BuiltinModelIDs(), astra63Model) || !slices.Contains(models, astra63Snapshot) {
		t.Fatalf("missing cold-start models: %v", models)
	}
	for _, base := range []string{astra63Model, astra63Snapshot} {
		for _, level := range []string{"low", "medium", "high", "xhigh", "max", "none", "minimal"} {
			alias := base + "-" + level
			body := []byte(`{"model":"` + alias + `","input":"ok"}`)
			mapped, orig, actual, ok := h.applyConfiguredModelMappingToBody(body, models)
			if !ok || orig != alias || actual != base || gjson.GetBytes(mapped, "reasoning.effort").String() != level || gjson.GetBytes(mapped, "reasoning_effort").String() != level {
				t.Fatalf("mapping %s: %s", alias, mapped)
			}
			if _, _, err := prepareOpenAIModelControls(context.Background(), mapped); (err == nil) != isGPT63FixedReasoningEffort(level) {
				t.Fatalf("unexpected validation %s: %v", alias, err)
			}
			msg := h.resolveMessagesRoutingBody(body, alias, models)
			if gjson.GetBytes(msg, "model").String() != base || gjson.GetBytes(msg, "reasoning.effort").String() != level {
				t.Fatalf("messages %s: %s", alias, msg)
			}
		}
	}
	for _, m := range []string{"gpt-6.3-astra-test-high", "gpt-6.3-astra-2026-12-11-preview", "gpt-6.3-astra-ultra", "my-model-high"} {
		if _, ok := astra63EffortAlias(m, models); ok {
			t.Fatalf("rewrote unrelated model %s", m)
		}
	}
	if _, ok := astra63EffortAlias(astra63Model+"-high", []string{astra63Model, astra63Model + "-high"}); ok {
		t.Fatal("shadowed declared relay model")
	}
	choice := codexModelReasoning(astra63Model, json.RawMessage(`["low","medium","high","xhigh","max","persistent","ultra","disabled","none","minimal"]`), json.RawMessage(`"low"`))
	if len(choice.levels) != 5 || choice.defaultLevel != "low" {
		t.Fatalf("unexpected fixed reasoning menu: %+v", choice)
	}
}

func TestChatAudioConversionAndNativePreservation(t *testing.T) {
	for _, tc := range []struct{ format, data, mime string }{
		{"wav", "AQID", "audio/wav"}, {"mp3", "Zm9v", "audio/mpeg"}, {"wav", "", ""}, {"wav", "!?@", ""}, {"aac", "AQID", ""},
	} {
		raw := []byte(fmt.Sprintf(`{"model":"gpt-6.3-astra","messages":[{"role":"user","content":[{"type":"text","text":"listen"},{"type":"input_audio","input_audio":{"format":%q,"data":%q}}]}]}`, tc.format, tc.data))
		got, err := TranslateRequest(raw)
		if tc.mime == "" {
			if err == nil {
				t.Fatal("malformed audio must return an error")
			}
			continue
		}
		if err != nil || gjson.GetBytes(got, "input.0.content.1.type").String() != "input_audio" || gjson.GetBytes(got, "input.0.content.1.audio_url").String() != "data:"+tc.mime+";base64,"+tc.data || gjson.GetBytes(got, "input.0.content.0.text").String() != "listen" {
			t.Fatalf("got %s, err %v", got, err)
		}
	}
	body := []byte(`{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_audio","file_id":"file-local"}]}]}`)
	codex, _ := PrepareResponsesBody(body)
	for _, got := range [][]byte{codex, PrepareOpenAIResponsesBody(body)} {
		if gjson.GetBytes(got, "input.0.content.0.file_id").String() != "file-local" {
			t.Fatalf("lost native audio %s", got)
		}
	}
}

func TestRelayTierKeepsObservationAndHonorsScope(t *testing.T) {
	prev := CurrentRuntimeSettings()
	t.Cleanup(func() { ApplyRuntimeSettings(prev) })
	ApplyRuntimeSettings(DefaultRuntimeSettings())
	for _, tc := range []struct {
		url                           string
		enabled                       bool
		requested, observed, expected string
	}{
		{"https://relay.example", true, "fast", "default", "priority"},
		{"https://relay.example", true, "ultrafast", "default", "ultrafast"},
		{"https://relay.example", true, "ultrafast", "priority", "priority"},
		{"https://relay.example", true, "priority", "flex", "flex"},
		{"https://relay.example", false, "priority", "default", "default"},
		{"https://api.openai.com/v1", true, "priority", "default", "default"},
	} {
		a := &auth.Account{UpstreamType: auth.UpstreamOpenAIResponses, BaseURL: tc.url, APIKey: "test", IgnoreDefaultTier: tc.enabled}
		outbound := relayBillingTier(a, []byte(`{"service_tier":"`+tc.requested+`"}`))
		got := resolveRelayUsageTiers(tc.observed, tc.requested, outbound)
		if got.ActualServiceTier != tc.observed || got.RequestedServiceTier != tc.requested || got.BillingServiceTier != tc.expected {
			t.Errorf("%+v: %+v", tc, got)
		}
	}
}

func TestSubscriptionBillingCapturedAtDispatch(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader("{}"))
	attachUpstreamTrace(c, nil)
	for i, account := range []*auth.Account{{DBID: 1, AccessToken: "fixture"}, {DBID: 2, UpstreamType: auth.UpstreamOpenAIResponses, APIKey: "key", BaseURL: "https://relay.example"}} {
		beginUpstreamTrace(c.Request.Context(), account, "", false)(nil)
		log := &database.UsageLogInput{AccountID: account.ID()}
		populateUpstreamTrace(c, log)
		var hidden database.UsageLogInput
		hidden.AccountID = account.ID()
		snapshotUpstreamTrace(c.Request.Context()).apply(&hidden)
		if log.CodexSubscription != (i == 0) || log.CodexSubscription != hidden.CodexSubscription {
			t.Fatal("wrong subscription billing after retry")
		}
	}
}

func TestAstraManifestAudioScope(t *testing.T) {
	ctx := context.Background()
	db := newTestModelRegistryDB(t)
	store := auth.NewStore(nil, nil, nil)
	t.Cleanup(store.Stop)
	store.AddAccount(&auth.Account{DBID: 1, AccessToken: "fixture", PlanType: "plus"})
	relay := &auth.Account{DBID: 2, UpstreamType: auth.UpstreamOpenAIResponses, APIKey: "fixture", BaseURL: "https://relay.example", Models: []string{astra63Model}}
	relay.SetAllowedAPIKeyIDs([]int64{2})
	store.AddAccount(relay)
	h := NewHandler(store, db, nil, nil)
	live := []byte(`{"models":[{"slug":"gpt-6.3-astra","input_modalities":["text","image","audio"]}]}`)
	for _, id := range []int64{1, 2} {
		key := &database.APIKeyRow{ID: id}
		for _, manifest := range [][]byte{h.applyUpstreamModelCapabilities(ctx, key, live), h.applyStoredModelCapabilities(ctx, key, live)} {
			have := gjson.GetBytes(manifest, `models.0.input_modalities.#(=="audio")`).Exists()
			if have != (id == 1) {
				t.Fatalf("key=%d manifest=%s", id, manifest)
			}
		}
	}
	official := &auth.Account{UpstreamType: auth.UpstreamOpenAIResponses, APIKey: "fixture", BaseURL: "https://api.openai.com/v1"}
	if !astraDefaultAudio(official, astra63Snapshot) || astraDefaultAudio(official, "gpt-6-astra") || astraDefaultAudio(relay, astra63Model) {
		t.Fatal("bad audio default")
	}
}

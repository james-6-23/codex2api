package proxy

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/codex2api/auth"
)

func TestAntigravityPublicModelCatalogIsExact(t *testing.T) {
	want := []string{
		"gemini-3.6-flash-low", "gemini-3.6-flash-medium", "gemini-3.6-flash-high",
		"gemini-3.7-flash-low", "gemini-3.7-flash-medium", "gemini-3.7-flash-high",
		"gemini-3.8-flash-low", "gemini-3.8-flash-medium", "gemini-3.8-flash-high",
		"gemini-4-argon-low", "gemini-4-argon-medium", "gemini-4-argon-high",
		"gemini-4-neon-low", "gemini-4-neon-medium", "gemini-4-neon-high", "gemini-4-neon-xhigh",
		"gemini-4-carbon-low", "gemini-4-carbon-medium", "gemini-4-carbon-high",
		"gemini-4-hydrogen-low", "gemini-4-hydrogen-medium", "gemini-4-hydrogen-high", "gemini-4-hydrogen-xhigh",
		"gemini-3.1-pro-low", "gemini-3.1-pro-high",
		"claude-opus-5-5-low", "claude-opus-5-5-medium", "claude-opus-5-5-high",
		"claude-sonnet-5-5-low", "claude-sonnet-5-5-medium", "claude-sonnet-5-5-high",
		"claude-opus-4-6-thinking",
		"claude-sonnet-4-6",
		"gpt-oss-120b-medium",
	}
	if got := antigravityPublicModelIDs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("public catalog = %v, want %v", got, want)
	}

	for _, logical := range []string{
		"gemini-3.6-flash", "gemini-3.7-flash", "gemini-3.1-pro", "gemini-4-argon", "claude-opus-5-5", "claude-sonnet-5-5",
	} {
		if _, ok := antigravityPublicModel(logical); ok {
			t.Fatalf("logical compatibility model %q leaked into the public catalog", logical)
		}
		if _, ok := antigravityLogicalCompatibilityModel(logical); !ok {
			t.Fatalf("logical compatibility model %q is not accepted", logical)
		}
	}
}

func TestAntigravityFixedTierModelsDoNotExposeReasoningLevels(t *testing.T) {
	for _, model := range antigravityPublicModelIDs() {
		if got := antigravityCodexReasoningLevels(model); len(got) != 0 {
			t.Fatalf("%s reasoning levels = %v, want none", model, got)
		}
	}
}

func TestAntigravityLogicalModelsResolveEffortToBacking(t *testing.T) {
	for _, test := range []struct {
		model, effort, wire string
		budget              int
	}{
		{model: "gemini-3.6-flash", effort: "low", wire: "gemini-3.6-flash-low", budget: 4096},
		{model: "gemini-3.6-flash", effort: "medium", wire: "gemini-3.6-flash-medium", budget: 8192},
		{model: "gemini-3.6-flash", effort: "high", wire: "gemini-3.6-flash-high", budget: 24576},
		{model: "gemini-3.7-flash", effort: "low", wire: "gemini-3.7-flash-tiered", budget: 4096},
		{model: "gemini-3.7-flash", effort: "medium", wire: "gemini-3.7-flash-tiered", budget: 8192},
		{model: "gemini-3.7-flash", effort: "high", wire: "gemini-3.7-flash-tiered", budget: 24576},
		{model: "gemini-3.1-pro", effort: "low", wire: "gemini-3.1-pro-low", budget: 1001},
		{model: "gemini-3.1-pro", effort: "high", wire: "gemini-pro-agent", budget: 10001},
		{model: "gemini-3.1-pro", effort: "medium", wire: "gemini-pro-agent", budget: 10001},
	} {
		t.Run(test.model+"/"+test.effort, func(t *testing.T) {
			reasoning := map[string]any{"effort": test.effort}
			variant, ok := antigravityResolvedVariant(test.model, reasoning)
			if !ok || variant.wireModel != test.wire || variant.thinkingBudget != test.budget {
				t.Fatalf("variant = %#v, want wire=%q budget=%d", variant, test.wire, test.budget)
			}
		})
	}
	if variant, _ := antigravityResolvedVariant("gemini-3.6-flash", nil); variant.level != "medium" {
		t.Fatalf("Flash default = %q, want medium", variant.level)
	}
	if variant, _ := antigravityResolvedVariant("gemini-3.1-pro", nil); variant.level != "high" {
		t.Fatalf("Pro default = %q, want high", variant.level)
	}
}

func TestAntigravityPublishedModelsProjectCompleteRawCatalog(t *testing.T) {
	raw := []string{
		"gemini-3.5-flash-extra-low", "gemini-3.5-flash-low", "gemini-3-flash-agent",
		"gemini-3.6-flash-low", "gemini-3.6-flash-medium", "gemini-3.6-flash-high",
		"gemini-3.7-flash-tiered", "gemini-3.8-flash-tiered", "gemini-4-argon-high", "gemini-3.1-pro-low", "gemini-pro-agent",
		"gemini-4-neon-low", "gemini-4-neon-medium", "gemini-4-neon-high", "gemini-4-neon-xhigh",
		"gemini-4-carbon-low", "gemini-4-carbon-medium", "gemini-4-carbon-high",
		"gemini-4-hydrogen-low", "gemini-4-hydrogen-medium", "gemini-4-hydrogen-high", "gemini-4-hydrogen-xhigh",
		"claude-opus-5-5-low", "claude-opus-5-5-medium", "claude-opus-5-5-high",
		"claude-sonnet-5-5-low", "claude-sonnet-5-5-medium", "claude-sonnet-5-5-high",
		"claude-opus-4-6-thinking", "claude-sonnet-4-6", "gpt-oss-120b-medium",
	}
	want := slices.DeleteFunc(antigravityPublicModelIDs(), antigravityDelistedModel)
	if got := AntigravityPublishedModelIDs(raw); !reflect.DeepEqual(got, want) {
		t.Fatalf("published raw projection = %v, want %v", got, want)
	}
	// Every plan has Hydrogen. Claude and the other Gemini 4 families need an
	// account sync to establish that their backing is available.
	wantDefault := make([]string, 0, len(want))
	for _, model := range want {
		if !strings.HasPrefix(model, "claude-") && (!strings.HasPrefix(model, "gemini-4-") || strings.HasPrefix(model, "gemini-4-hydrogen-")) {
			wantDefault = append(wantDefault, model)
		}
	}
	if got := AntigravityPublishedModelIDs(auth.AntigravityDefaultModelIDs()); !reflect.DeepEqual(got, wantDefault) {
		t.Fatalf("default raw projection = %v, want %v", got, wantDefault)
	}

	account := &auth.Account{UpstreamType: auth.UpstreamAntigravity, AccessToken: "token", Models: raw}
	if got := antigravityPublicModelsForAccount(account); !reflect.DeepEqual(got, want) {
		t.Fatalf("account public models = %v, want %v", got, want)
	}
	for _, model := range append(want, "gemini-3.7-flash-high") {
		if !antigravityAccountSupportsPublicModel(account, model) {
			t.Fatalf("account support helper rejected %q", model)
		}
	}
}

func TestAntigravityPublishedModelsRequireCompleteLogicalFamily(t *testing.T) {
	raw := []string{"gemini-3.1-pro-low", "gemini-4-argon-high"}
	want := []string{"gemini-4-argon-low", "gemini-4-argon-medium", "gemini-4-argon-high", "gemini-3.1-pro-low"}
	if got := AntigravityPublishedModelIDs(raw); !reflect.DeepEqual(got, want) {
		t.Fatalf("partial raw projection = %v, want %v", got, want)
	}
}

func TestAntigravityRetiredModelsAreNeitherPublishedNorRouted(t *testing.T) {
	retired := []string{
		"gemini-3.5-flash-extra-low", "gemini-3.5-flash-low", "gemini-3-flash-agent", "gemini-2.5-pro",
	}
	raw := append([]string{"gemini-4-hydrogen-low", "gemini-3.1-pro-low"}, retired...)
	want := []string{"gemini-4-hydrogen-low", "gemini-3.1-pro-low"}
	if got := AntigravityPublishedModelIDs(raw); !reflect.DeepEqual(got, want) {
		t.Fatalf("published = %v, want %v", got, want)
	}
	account := &auth.Account{UpstreamType: auth.UpstreamAntigravity, AccessToken: "token", Models: raw}
	for _, model := range append(retired, "gemini-3.5-flash", "gemini-3.5-flash-medium", "gemini-3.5-flash-high") {
		if wire, ok := antigravityResolvePublicModelForAccount(account, model); ok {
			t.Fatalf("retired model %q routed to %q", model, wire)
		}
	}
	for _, model := range want {
		if !antigravityAccountSupportsPublicModel(account, model) {
			t.Fatalf("live model %q rejected", model)
		}
	}
}

func TestAntigravityDelistedFlashModelsAreHiddenForOAuthOnly(t *testing.T) {
	raw := []string{
		"gemini-3.8-flash-tiered", "gemini-3.8-flash", "gemini-3.7-flash-tiered", "gemini-3.6-flash-low", "gemini-3.6-flash-medium", "gemini-3.6-flash-high",
		"gemini-3-flash", "gemini-3.1-flash-lite", "gemini-3.5-flash-lite", "gemini-2.5-flash", "gemini-2.5-flash-lite", "gemini-2.5-flash-thinking",
		"gemini-4-hydrogen-low", "gemini-9-flash",
	}
	want := []string{"gemini-4-hydrogen-low", "gemini-9-flash"}
	if got := AntigravityPublishedModelIDs(raw); !reflect.DeepEqual(got, want) {
		t.Fatalf("published = %v, want %v", got, want)
	}
	if got := AntigravityAdminModelIDs(raw); !reflect.DeepEqual(got, want) {
		t.Fatalf("admin = %v, want %v", got, want)
	}
	for _, id := range append(antigravityAcceptedModelIDs(), AntigravityLogicalModelIDs(nil)...) {
		if strings.Contains(id, "-flash") {
			t.Fatalf("static list still offers %q", id)
		}
	}
	published := AntigravityAccountModelIDs(&auth.Account{UpstreamType: auth.UpstreamAntigravity, APIKey: "key"})
	for _, id := range []string{"gemini-3.5-flash-lite", "gemini-3.8-flash-low"} {
		if !slices.Contains(published, id) {
			t.Fatalf("API-key catalog lost %q: %v", id, published)
		}
	}
	if !slices.Contains(AntigravityLogicalModelIDs(published), "gemini-3.8-flash") {
		t.Fatal("an API-key account's Flash family is missing from the logical list")
	}
}

func TestAntigravityTextBridgeRejectsImageModels(t *testing.T) {
	for _, model := range []string{"imagen-3", "gemini-3.1-flash-image", "image-generation"} {
		if antigravityResponsesTextModel(model) {
			t.Fatalf("image model %q was admitted", model)
		}
	}
}

func TestAntigravityClaude55LogicalModelsSelectTierByEffort(t *testing.T) {
	for _, family := range []string{"claude-opus-5-5", "claude-sonnet-5-5"} {
		for _, effort := range []string{"low", "medium", "high"} {
			variant, ok := antigravityResolvedVariant(family, map[string]any{"effort": effort})
			if !ok || variant.wireModel != family+"-"+effort || variant.thinkingBudget != 0 {
				t.Fatalf("%s/%s variant = %#v", family, effort, variant)
			}
		}
		if variant, _ := antigravityResolvedVariant(family, nil); variant.wireModel != family+"-high" {
			t.Fatalf("%s default = %q, want high", family, variant.wireModel)
		}
		if budget, enabled := antigravityGeminiThinkingBudget(family, family+"-high", nil); enabled {
			t.Fatalf("%s must not send a thinking budget, got %d", family, budget)
		}
	}

	migrated := &auth.Account{UpstreamType: auth.UpstreamAntigravity, AccessToken: "token", Models: []string{
		"claude-opus-5-5-low", "claude-opus-5-5-medium", "claude-opus-5-5-high",
	}}
	if wire, ok := antigravityResolvePublicModelForAccount(migrated, "claude-opus-5-5"); !ok || wire != "claude-opus-5-5-high" {
		t.Fatalf("migrated account resolve = %q, %v", wire, ok)
	}
	legacy := &auth.Account{UpstreamType: auth.UpstreamAntigravity, AccessToken: "token", Models: []string{"claude-opus-4-6-thinking", "claude-sonnet-4-6"}}
	for _, model := range []string{"claude-opus-5-5", "claude-opus-5-5-high", "claude-sonnet-5-5"} {
		if _, ok := antigravityResolvePublicModelForAccount(legacy, model); ok {
			t.Fatalf("account still on 4.6 accepted %q", model)
		}
	}
	if !antigravityAccountSupportsPublicModel(legacy, "claude-opus-4-6-thinking") {
		t.Fatal("account still on 4.6 must keep serving 4.6")
	}
}

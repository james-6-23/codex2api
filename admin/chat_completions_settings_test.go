package admin

import (
	"context"
	"net/http"
	"testing"

	"github.com/codex2api/database"
	"github.com/codex2api/proxy"
)

func TestDisableChatCompletionsSettingsRoundTrip(t *testing.T) {
	handler, db, _ := newImagesSettingsHandler(t)

	for _, tc := range []struct {
		patch map[string]any
		want  bool
	}{
		{map[string]any{"disable_chat_completions": true}, true},
		{map[string]any{"site_name": "chat policy test"}, true},
		{map[string]any{"disable_chat_completions": false}, false},
	} {
		response := invokeResponseCacheSettingsAdmin(t, handler, http.MethodPut, tc.patch)
		if response.Code != http.StatusOK {
			t.Fatalf("PUT status=%d: %s", response.Code, response.Body.String())
		}
		got := decodeResponseCacheSettingsResponse(t, response)
		if got.DisableChatCompletions != tc.want {
			t.Fatalf("PUT response disable_chat_completions = %v, want %v", got.DisableChatCompletions, tc.want)
		}
		if handler.store.DisableChatCompletions() != tc.want {
			t.Fatalf("store.DisableChatCompletions() = %v, want %v", handler.store.DisableChatCompletions(), tc.want)
		}
		if proxy.CurrentRuntimeSettings().DisableChatCompletions != tc.want {
			t.Fatalf("runtime DisableChatCompletions = %v, want %v", proxy.CurrentRuntimeSettings().DisableChatCompletions, tc.want)
		}

		persisted, err := db.GetSystemSettings(context.Background())
		if err != nil || persisted == nil || persisted.DisableChatCompletions != tc.want {
			t.Fatalf("persisted DisableChatCompletions = %v (err=%v), want %v", persisted != nil && persisted.DisableChatCompletions, err, tc.want)
		}

		proxy.ApplyRuntimeSettings(proxy.DefaultRuntimeSettings())
		proxy.ApplyRuntimeSettingsFromSystem(persisted)
		if proxy.CurrentRuntimeSettings().DisableChatCompletions != tc.want {
			t.Fatalf("reloaded runtime DisableChatCompletions = %v, want %v", proxy.CurrentRuntimeSettings().DisableChatCompletions, tc.want)
		}

		getResp := invokeResponseCacheSettingsAdmin(t, handler, http.MethodGet, nil)
		loaded := decodeResponseCacheSettingsResponse(t, getResp)
		if getResp.Code != http.StatusOK || loaded.DisableChatCompletions != tc.want {
			t.Fatalf("GET disable_chat_completions = %v (status=%d), want %v", loaded.DisableChatCompletions, getResp.Code, tc.want)
		}
	}
}

func TestSanitizeAPIKeyLimitsChatCompletionsPolicy(t *testing.T) {
	cases := []struct {
		raw      string
		want     string
		wantZero bool
	}{
		{"", database.ChatCompletionsPolicyInherit, true},
		{"inherit", database.ChatCompletionsPolicyInherit, true},
		{"unknown", database.ChatCompletionsPolicyInherit, true},
		{" ALLOW ", database.ChatCompletionsPolicyAllow, false},
		{"block", database.ChatCompletionsPolicyBlock, false},
	}

	for _, tc := range cases {
		sanitized := sanitizeAPIKeyLimits(database.APIKeyLimits{ChatCompletionsPolicy: tc.raw})
		if sanitized.ChatCompletionsPolicy != tc.want {
			t.Fatalf("sanitize(%q) = %q, want %q", tc.raw, sanitized.ChatCompletionsPolicy, tc.want)
		}
		if sanitized.IsZero() != tc.wantZero {
			t.Fatalf("sanitize(%q).IsZero() = %v, want %v", tc.raw, sanitized.IsZero(), tc.wantZero)
		}
	}
}

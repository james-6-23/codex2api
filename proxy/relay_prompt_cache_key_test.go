package proxy

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/codex2api/auth"
)

func TestWithRelayPromptCacheKey(t *testing.T) {
	relay := &auth.Account{DBID: 1, UpstreamType: auth.UpstreamOpenAIResponses, BaseURL: "https://relay.example/v1", APIKey: "k"}
	oauth := &auth.Account{DBID: 2, AccessToken: "at"}
	body := []byte(`{"model":"gpt-x","input":[]}`)
	key := func(b []byte) string { return gjson.GetBytes(b, "prompt_cache_key").String() }

	if got := key(withRelayPromptCacheKey(body, relay, "thread-1", "sess-1")); got != "sess-1" {
		t.Fatalf("explicit session on a relay: got %q", got)
	}
	if got := key(withRelayPromptCacheKey(body, relay, "", "random-per-request")); got != "" {
		t.Fatalf("no explicit session must not set a key: got %q", got)
	}
	if got := key(withRelayPromptCacheKey([]byte(`{"prompt_cache_key":"client"}`), relay, "thread-1", "sess-1")); got != "client" {
		t.Fatalf("client key must win: got %q", got)
	}
	if got := key(withRelayPromptCacheKey(body, oauth, "thread-1", "sess-1")); got != "" {
		t.Fatalf("non-relay account untouched: got %q", got)
	}
	if got := key(withRelayPromptCacheKey(body, nil, "thread-1", "sess-1")); got != "" {
		t.Fatalf("nil account untouched: got %q", got)
	}
}

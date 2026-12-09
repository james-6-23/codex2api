package proxy

import (
	"strings"

	"github.com/tidwall/gjson"

	"github.com/codex2api/auth"
	"github.com/codex2api/proxy/internal/jsonbody"
)

// withRelayPromptCacheKey gives a Chat Completions or Messages request that is
// relayed to an OpenAI Responses account the same stable prompt_cache_key that
// ExecuteRequest gives an OAuth account. Both translations keep only the Codex
// fields, so without this a relay never sees a cache key: an explicit client
// session (Session-Id, X-Session-Affinity, X-Claude-Code-Session-Id, ...) pinned
// the local account but not the upstream prompt cache, and every step of a long
// thread re-read its whole prefix.
// Only an explicit session counts: a per-request isolation UUID would not help a
// cache, and a key the client already set is kept.
func withRelayPromptCacheKey(body []byte, account *auth.Account, explicitSessionID, upstreamSessionID string) []byte {
	if account == nil || !account.IsOpenAIResponsesAPI() {
		return body
	}
	if strings.TrimSpace(explicitSessionID) == "" || strings.TrimSpace(upstreamSessionID) == "" {
		return body
	}
	if strings.TrimSpace(gjson.GetBytes(body, "prompt_cache_key").String()) != "" {
		return body
	}
	return jsonbody.SetString(body, "prompt_cache_key", upstreamSessionID)
}

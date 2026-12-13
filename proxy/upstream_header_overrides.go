package proxy

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"strings"

	"golang.org/x/net/http/httpguts"
)

// UpstreamHeaderOverrides is an immutable snapshot. Only model request builders
// use it. Shared transports also carry OAuth, billing and third-party downloads.
type UpstreamHeaderOverrides struct {
	values map[string]string
	scope  string
}

func NewUpstreamHeaderOverrides(raw map[string]string) (UpstreamHeaderOverrides, error) {
	if len(raw) == 0 {
		return UpstreamHeaderOverrides{}, nil
	}
	if len(raw) > 64 {
		return UpstreamHeaderOverrides{}, fmt.Errorf("upstream_header_overrides 最多支持 64 个请求头")
	}
	values := make(map[string]string, len(raw))
	for key, value := range raw {
		name := strings.Trim(key, " ")
		if len(name) > 128 || !httpguts.ValidHeaderFieldName(name) {
			return UpstreamHeaderOverrides{}, fmt.Errorf("upstream_header_overrides 请求头名称无效或超过 128 字节")
		}
		name = http.CanonicalHeaderKey(name)
		if reservedUpstreamHeader(name) {
			return UpstreamHeaderOverrides{}, fmt.Errorf("upstream_header_overrides 不能覆盖网关保留的请求头 %s", name)
		}
		if _, exists := values[name]; exists {
			return UpstreamHeaderOverrides{}, fmt.Errorf("upstream_header_overrides 请求头名称重复 %s", name)
		}
		value = strings.Trim(value, " ")
		if value == "" || len(value) > 8192 || !httpguts.ValidHeaderFieldValue(value) || strings.ContainsRune(value, '\t') {
			return UpstreamHeaderOverrides{}, fmt.Errorf("upstream_header_overrides 的 %s 值不能为空、包含控制字符或超过 8192 字节", name)
		}
		values[name] = value
	}
	// JSON sorts map keys. Scope new WS pool leases by configuration without
	// putting header values in pool keys or logging them.
	encoded, err := json.Marshal(values)
	if err != nil {
		return UpstreamHeaderOverrides{}, err
	}
	digest := sha256.Sum256(encoded)
	return UpstreamHeaderOverrides{values: values, scope: fmt.Sprintf("%x", digest[:16])}, nil
}

func reservedUpstreamHeader(name string) bool {
	// Some intermediaries treat underscores as hyphens (including Session_id).
	key := strings.ReplaceAll(strings.ToLower(name), "_", "-")
	if strings.HasPrefix(key, "sec-websocket-") || strings.HasPrefix(key, "proxy-") ||
		strings.HasPrefix(key, "x-forwarded-") || strings.HasPrefix(key, "x-codex2api-") {
		return true
	}
	switch key {
	case "authorization", "cookie", "set-cookie", "api-key", "x-api-key", "x-admin-key",
		"x-auth-token", "x-access-token", "x-api-token", "anthropic-auth-token", "x-goog-api-key",
		"x-xai-token-auth", "x-authenticateresponse", "tokentype",
		"x-amz-security-token", "x-oai-attestation",
		"host", "connection", "keep-alive", "upgrade", "transfer-encoding", "te", "trailer",
		"content-type", "content-length", "content-encoding", "accept", "accept-encoding",
		"expect", "range", "forwarded", "x-real-ip", "x-http-method-override",
		"chatgpt-account-id", "openai-organization", "openai-project", "x-resin-account",
		"x-goog-user-project", "x-amzn-kiro-profile-arn", "x-amz-target", "x-grok-model-override",
		"session-id", "thread-id", "conversation-id", "x-session-id", "x-client-request-id",
		"idempotency-key", "x-request-id", "x-claude-code-session-id", "x-opencode-session",
		"x-grok-session-id", "x-grok-conv-id", "x-grok-conv-group-id", "x-grok-req-id",
		"x-grok-agent-id", "x-grok-user-id", "x-userid", "x-grok-turn-idx",
		"x-codex-turn-state", "x-codex-turn-metadata", "x-codex-routing-hint",
		"x-codex-installation-id", "x-codex-image-turn-id", "x-openai-internal-codex-responses-lite":
		return true
	}
	return false
}

// Values returns a detached settings object. An explicit {} clears overrides.
func (o UpstreamHeaderOverrides) Values() map[string]string {
	if o.values == nil {
		return map[string]string{}
	}
	return maps.Clone(o.values)
}

func CurrentUpstreamHeaderOverrides() UpstreamHeaderOverrides {
	return runtimeSettings.Load().(RuntimeSettings).UpstreamHeaderOverrides
}

func (o UpstreamHeaderOverrides) Apply(headers http.Header) {
	if headers == nil || len(o.values) == 0 {
		return
	}
	// Header.Set alone leaves manually constructed, non-canonical keys behind.
	for key := range headers {
		if _, ok := o.values[http.CanonicalHeaderKey(key)]; ok {
			delete(headers, key)
		}
	}
	for name, value := range o.values {
		headers.Set(name, value)
	}
}

// ScopeWebsocketKey isolates independent requests after a settings change.
// Explicit continuations can still use their original, immutable handshake.
func (o UpstreamHeaderOverrides) ScopeWebsocketKey(key string) string {
	if key == "" || o.scope == "" {
		return key
	}
	return key + "|headers:" + o.scope
}

// Apply only at the selected provider's model endpoint, after account defaults
// and before any protocol-specific finalization (attestation, version checks).
func applyUpstreamHeaderOverrides(req *http.Request) {
	overrides := CurrentUpstreamHeaderOverrides()
	overrides.Apply(req.Header)
	if ua, ok := overrides.values["User-Agent"]; ok {
		RecordUpstreamUserAgent(req.Context(), ua)
	}
}

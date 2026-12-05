package proxy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/codex2api/auth"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// API identity describes this gateway honestly when the caller supplied no UA.
// It deliberately does not identify the request as an official Codex client.
const openAIResponsesAPIUserAgent = "codex2api"

func openAIResponsesAPIIdentityEnabled(account *auth.Account) bool {
	return account != nil && account.OpenAIResponsesIdentityMode() == auth.ResponsesIdentityModeAPI
}

type openAIResponsesIdentitySnapshotKey struct{}

type openAIResponsesIdentitySnapshot struct {
	account *auth.Account
	mode    string
}

// Bind the policy to this selected account for one request attempt. This keeps
// body preparation, headers and pooled handshakes consistent across live edits;
// retrying with a different account always takes a new snapshot.
func withOpenAIResponsesIdentitySnapshot(ctx context.Context, account *auth.Account) (context.Context, string) {
	if ctx == nil {
		ctx = context.Background()
	}
	if snapshot, ok := ctx.Value(openAIResponsesIdentitySnapshotKey{}).(openAIResponsesIdentitySnapshot); ok && snapshot.account == account {
		return ctx, snapshot.mode
	}
	mode := account.OpenAIResponsesIdentityMode()
	return context.WithValue(ctx, openAIResponsesIdentitySnapshotKey{}, openAIResponsesIdentitySnapshot{account: account, mode: mode}), mode
}

// Only client identity and supported API controls cross the gateway boundary.
// In particular, downstream credentials, cookies and forwarding headers do not.
func openAIResponsesCallerIdentityHeader(name string) bool {
	name = strings.ToLower(name)
	if strings.HasPrefix(name, "x-codex-") {
		return true
	}
	switch name {
	case "user-agent", "originator", "version", "x-client-request-id",
		"session_id", "conversation_id", "session-id", "thread-id",
		"x-openai-internal-codex-responses-lite":
		return true
	default:
		return false
	}
}

func openAIResponsesAPIForwardHeader(name string) bool {
	if openAIResponsesCallerIdentityHeader(name) {
		return true
	}
	switch strings.ToLower(name) {
	case "openai-organization", "openai-project", "idempotency-key", "openai-beta":
		return true
	default:
		return false
	}
}

// Copy rather than Get/Set so repeated values and explicit caller values survive.
// Sorting also makes non-canonical duplicate header keys deterministic.
func copyOpenAIResponsesHeaders(dst, src http.Header, allowed func(string) bool) {
	names := make([]string, 0, len(src))
	for name := range src {
		if allowed(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	copied := make(map[string]bool, len(names))
	for _, name := range names {
		key := http.CanonicalHeaderKey(name)
		if !copied[key] {
			deleteHeaderCaseInsensitive(dst, key)
			copied[key] = true
		}
		dst[key] = append(dst[key], src[name]...)
	}
}

func applyOpenAIResponsesAPIIdentityHeaders(headers http.Header, account *auth.Account, caller http.Header) {
	headers.Set("User-Agent", openAIResponsesAPIUserAgent)
	copyOpenAIResponsesHeaders(headers, caller, openAIResponsesAPIForwardHeader)
	applyAccountCustomHeaders(&http.Request{Header: headers}, account)
	// This mode opts out of gateway-generated identity, not genuine caller
	// identity. An account override must not erase a caller's Codex markers.
	copyOpenAIResponsesHeaders(headers, caller, openAIResponsesCallerIdentityHeader)
	if strings.TrimSpace(headers.Get("User-Agent")) == "" {
		headers.Set("User-Agent", openAIResponsesAPIUserAgent)
	}
}

// Legacy Chat/compact preparation may omit metadata. In API identity mode retain
// exactly the caller's fields and JSON types, without synthesizing any metadata.
func preserveOpenAIResponsesAPIMetadata(identityMode string, original, prepared []byte) []byte {
	if identityMode != auth.ResponsesIdentityModeAPI || !gjson.ValidBytes(original) {
		return prepared
	}
	for _, name := range []string{"client_metadata", "metadata"} {
		value := gjson.GetBytes(original, name)
		if !value.Exists() {
			continue
		}
		updated, err := sjson.SetRawBytes(prepared, name, []byte(value.Raw))
		if err == nil {
			prepared = updated
		}
	}
	return prepared
}

// Handshake identity is immutable for a live socket. Keep API callers with
// different identities or routing controls in different connection scopes.
// Only a digest is retained in the pool key, never cleartext header values.
func openAIResponsesWSAPIIdentityScope(headers http.Header) string {
	identity := make(http.Header)
	copyOpenAIResponsesHeaders(identity, headers, openAIResponsesAPIForwardHeader)
	encoded, _ := json.Marshal(identity) // map[string][]string cannot fail
	digest := sha256.Sum256(encoded)
	return fmt.Sprintf("%x", digest[:])
}

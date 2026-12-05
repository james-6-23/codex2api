package auth

import "strings"

const (
	// ResponsesIdentityModeCredentialKey stores the gateway identity policy for Responses API accounts.
	ResponsesIdentityModeCredentialKey = "responses_identity_mode"
	// ResponsesIdentityModeCodex preserves the existing Codex identity behavior.
	ResponsesIdentityModeCodex = "codex"
	// ResponsesIdentityModeAPI disables gateway-generated Codex identity for ordinary API clients.
	ResponsesIdentityModeAPI = "api"
)

// NormalizeResponsesIdentityMode preserves legacy behavior for empty or invalid stored values.
func NormalizeResponsesIdentityMode(value string) string {
	if strings.EqualFold(strings.TrimSpace(value), ResponsesIdentityModeAPI) {
		return ResponsesIdentityModeAPI
	}
	return ResponsesIdentityModeCodex
}

// IsValidResponsesIdentityMode reports whether value is an explicit supported identity policy.
func IsValidResponsesIdentityMode(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case ResponsesIdentityModeCodex, ResponsesIdentityModeAPI:
		return true
	default:
		return false
	}
}

// OpenAIResponsesIdentityMode returns the effective identity policy. OAuth and other upstreams
// retain Codex behavior even if their credentials contain the Responses-only setting.
func (a *Account) OpenAIResponsesIdentityMode() string {
	if a == nil {
		return ResponsesIdentityModeCodex
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if !a.isOpenAIResponsesAPILocked() {
		return ResponsesIdentityModeCodex
	}
	return NormalizeResponsesIdentityMode(a.ResponsesIdentityMode)
}

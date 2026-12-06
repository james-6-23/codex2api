package proxy

import (
	"net/http"
	"strings"

	"github.com/tidwall/gjson"
)

// claudeCreditBalanceMarker is the stable fragment of Anthropic's
// "Your credit balance is too low to access the Anthropic API" rejection.
const claudeCreditBalanceMarker = "credit balance is too low"

// isClaudeCreditBalanceRejection recognizes Anthropic's credit-balance
// rejection. Anthropic reports it as HTTP 400 invalid_request_error, but it
// describes the billing state of the selected account's organization, or that
// the organization's credits do not cover this kind of usage. It says nothing
// about the request content, so the same request can still succeed on another
// account in the pool.
//
// Only the structured error fields are inspected, each on its own: scanning the
// raw body, or joining fields, would let echoed request content steer the
// classification. Explicit upstream refusals that shouldRetryHTTPStatus never
// retries keep their terminal handling even when their message also mentions
// the balance.
func isClaudeCreditBalanceRejection(statusCode int, body []byte) bool {
	if statusCode != http.StatusBadRequest || len(body) == 0 {
		return false
	}
	errType := strings.ToLower(strings.TrimSpace(gjson.GetBytes(body, "error.type").String()))
	if errType == "" {
		errType = strings.ToLower(strings.TrimSpace(gjson.GetBytes(body, "type").String()))
	}
	if errType != ErrorTypeInvalidRequest && errType != "billing_error" {
		return false
	}
	matched := false
	for _, path := range []string{"error.message", "message"} {
		if strings.Contains(strings.ToLower(gjson.GetBytes(body, path).String()), claudeCreditBalanceMarker) {
			matched = true
			break
		}
	}
	return matched &&
		!isExplicitUpstreamCyberPolicy(body) &&
		!isExplicitUpstreamSafetyPolicy(body) &&
		!isInvalidInputImagePayload(body)
}

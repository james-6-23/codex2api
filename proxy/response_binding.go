package proxy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/codex2api/api"
	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

var responseIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,200}$`)
var errResponseUnavailable = errors.New("response unavailable")

func validBoundResponseID(id string) bool {
	return id != "compact" && id != "input_tokens" && responseIDPattern.MatchString(id)
}

func wantsBackgroundResponse(body []byte) bool {
	return gjson.GetBytes(body, "background").Type == gjson.True
}

func responseRequestError(c *gin.Context, status int, code, message string) {
	kind := "invalid_request_error"
	if status >= 500 {
		kind = "server_error"
	}
	c.JSON(status, gin.H{"error": gin.H{"message": message, "type": kind, "code": code}})
}

func (h *Handler) allowBackgroundResponse(c *gin.Context, raw []byte, compact bool) bool {
	if !wantsBackgroundResponse(raw) {
		return true
	}
	switch {
	case !CurrentRuntimeSettings().BackgroundResponsesEnabled || compact || strings.HasPrefix(c.FullPath(), "/backend-api/"):
		api.SendError(c, api.NewAPIError(api.ErrCodeUnsupportedFeature, "background requires enabled HTTP Responses relay support", api.ErrorTypeInvalidRequest))
	case h.db == nil || requestAPIKeyID(c) <= 0 || apiKeyRowFromContext(c) == nil:
		responseRequestError(c, http.StatusForbidden, "background_key_required", "Background responses require an authenticated API key")
	case gjson.GetBytes(raw, "store").Type == gjson.False:
		api.SendError(c, api.NewAPIError(api.ErrCodeInvalidParameter, "background requires response storage", api.ErrorTypeInvalidRequest))
	default:
		key := apiKeyRowFromContext(c)
		for _, a := range h.store.Accounts() {
			if a.IsOpenAIResponsesAPI() && auth.APIKeyRowAllowsAccount(key, a) {
				return true
			}
		}
		api.SendError(c, api.NewAPIError(api.ErrCodeUnsupportedFeature, "background requires an OpenAI Responses API key relay", api.ErrorTypeInvalidRequest))
	}
	return false
}

// Include the endpoint and credential fingerprint: some older account edits
// predate credential_generation. Never persist a URL with credentials or a key.
func relayCredentialFingerprint(base, key string) string {
	sum := sha256.Sum256([]byte(base + "\x00" + key))
	return hex.EncodeToString(sum[:])
}

func bindingMatchesAccount(b *database.ResponseBinding, a *auth.Account) bool {
	if a == nil || a.ID() != b.AccountID || a.GetCredentialGeneration() != b.CredentialGeneration || !a.IsOpenAIResponsesAPI() {
		return false
	}
	base, key := a.OpenAIResponsesCredentials()
	return base != "" && key != "" && relayCredentialFingerprint(base, key) == b.Domain
}

func newResponseBinding(c *gin.Context, a *auth.Account, body []byte, model, routeModel string) database.ResponseBinding {
	base, key := a.OpenAIResponsesCredentials()
	now := time.Now()
	ttl := max(CurrentRuntimeSettings().ResponseBindingTTLHours, 25)
	effort := extractReasoningEffort(body)
	if isPersistentResponsesRequest(body) {
		effort = "persistent"
	}
	return database.ResponseBinding{
		APIKeyID: requestAPIKeyID(c), AccountID: a.ID(), CredentialGeneration: a.GetCredentialGeneration(),
		CreatedAt: now.Unix(), ExpiresAt: now.Add(time.Duration(ttl) * time.Hour).Unix(), Background: wantsBackgroundResponse(body), Stream: gjson.GetBytes(body, "stream").Bool(),
		ResponseMetadata: database.ResponseMetadata{
			Domain: relayCredentialFingerprint(base, key), Model: model, RouteModel: routeModel, EffectiveModel: gjson.GetBytes(body, "model").String(),
			Effort: effort, RequestedTier: extractServiceTier(body), RelayTier: relayBillingTier(a, body),
			APIKeyName: c.GetString(contextAPIKeyName), APIKeyMasked: c.GetString(contextAPIKeyMasked),
			RequestID: c.Writer.Header().Get("X-Request-ID"),
		},
	}
}

func (h *Handler) responseParent(c *gin.Context, raw []byte) (*database.ResponseBinding, *api.APIError) {
	id := strings.TrimSpace(gjson.GetBytes(raw, "previous_response_id").String())
	if h.db == nil || id == "" {
		return nil, nil
	}
	b, err := h.db.ResponseBinding(c.Request.Context(), id)
	if err != nil {
		return nil, api.NewAPIError(api.ErrCodeServiceUnavailable, "Could not check response ownership", api.ErrorTypeServer)
	}
	if b == nil {
		return nil, nil
	}
	pin, pinned := pinnedAccountIDFromContext(c)
	if b.APIKeyID != requestAPIKeyID(c) || b.ExpiresAt <= time.Now().Unix() || (pinned && pin != b.AccountID) || !b.Settled || (b.Status != "completed" && b.Status != "incomplete") {
		return nil, api.NewAPIError(api.ErrCodeResponseContextUnavailable, "Previous response is unavailable or not complete", api.ErrorTypeInvalidRequest)
	}
	if _, err := h.boundResponseAccount(c.Request.Context(), b); err != nil {
		return nil, api.NewAPIError(api.ErrCodeResponseContextUnavailable, "Previous response is unavailable or not complete", api.ErrorTypeInvalidRequest)
	}
	return b, nil
}

func responseBindingFilter(next auth.AccountFilter, b *database.ResponseBinding, background bool) auth.AccountFilter {
	if b == nil && !background {
		return next
	}
	return func(a *auth.Account) bool {
		return a != nil && a.IsOpenAIResponsesAPI() && (b == nil || bindingMatchesAccount(b, a)) && (next == nil || next(a))
	}
}

// Ordinary persistent HTTP responses are billed by the normal request path.
// Only store enough data to route subsequent previous_response_id turns.
func (h *Handler) bindPersistentRelay(b *database.ResponseBinding, result gjson.Result) error {
	if b == nil || b.ID != "" {
		return nil
	}
	status := result.Get("status").String()
	if status != "completed" && status != "incomplete" {
		return nil
	}
	id := result.Get("id").String()
	if !validBoundResponseID(id) {
		return nil
	}
	b.ID, b.Status = id, status
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return h.db.BindResponse(ctx, *b, "")
}

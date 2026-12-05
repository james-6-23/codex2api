package proxy

import (
	"net/http"

	"github.com/codex2api/api"
	"github.com/codex2api/internal/i18n"
	"github.com/gin-gonic/gin"
)

// clientMessage translates a human-readable message into the language the
// downstream client asked for (X-Codex-Lang / Accept-Language / CODEX_LANG).
// Use it only at the point a message is serialized to the client; internal
// comparisons, logs and upstream payloads must keep the source text.
func clientMessage(c *gin.Context, msg string) string {
	var r *http.Request
	if c != nil {
		r = c.Request
	}
	return i18n.ForRequest(r, msg)
}

// ToGinHFor is ToGinH with the message localized for the request in c. The
// shared *Error is not mutated.
func (e *Error) ToGinHFor(c *gin.Context) gin.H {
	h := e.ToGinH()
	if info, ok := h["error"].(gin.H); ok {
		info["message"] = clientMessage(c, e.Message)
	}
	return h
}

// clientAPIError returns a copy of err whose message is localized for the
// request in c; err itself (often shared or recorded) is left untouched.
func clientAPIError(c *gin.Context, err *api.APIError) *api.APIError {
	if err == nil {
		return nil
	}
	msg := clientMessage(c, err.Message)
	if msg == err.Message {
		return err
	}
	out := *err
	out.Message = msg
	return &out
}

// clientAPIErrorIfKnown localizes only when the request context is known;
// conn-only writers get messages already localized by their callers.
func clientAPIErrorIfKnown(c *gin.Context, err *api.APIError) *api.APIError {
	if c == nil {
		return err
	}
	return clientAPIError(c, err)
}

// clientErrorH localizes error.message in a freshly built {"error": {...}}
// body for the request in c and returns the same map.
func clientErrorH(c *gin.Context, h gin.H) gin.H {
	if info, ok := h["error"].(gin.H); ok {
		if msg, ok := info["message"].(string); ok {
			info["message"] = clientMessage(c, msg)
		}
	}
	return h
}

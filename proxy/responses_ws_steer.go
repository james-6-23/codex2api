package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/codex2api/api"
	"github.com/codex2api/auth"
	"github.com/codex2api/proxy/internal/wssteer"
	"github.com/codex2api/security"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

// A target is visible only inside the connection that received response.created.
// The current account and transport lease may not be exchanged after admission.
type responsesWSSteerTarget struct {
	account                    *auth.Account
	generation                 int64
	publicModel, upstreamModel string
	cancel                     context.CancelFunc
}

type responsesWSSteering struct {
	target      *responsesWSSteerTarget
	createdID   string
	lease       wssteer.Lease
	input       json.RawMessage
	reservation *security.RequestMemoryReservation
	timer       *time.Timer
}

func (s *responsesWSSteering) clear() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	s.reservation.Release()
	s.reservation = nil
	s.input = nil
	s.lease = wssteer.Lease{}
}

// A client tool can leave accepted input pending beyond the parent terminal.
// Without a connection-pinned explicit tool-result turn the gateway cannot
// safely promise to apply that input. Decline before sending any control frame.
func supportsWSSteer(body []byte, model string) bool {
	if model != "gpt-6" && !strings.HasPrefix(model, "gpt-6-") && !strings.HasPrefix(model, "gpt-6.") {
		return false
	}
	root := gjson.ParseBytes(body)
	for _, name := range []string{"conversation", "context_management", "multi_agent", "additional_tools"} {
		if f := root.Get(name); f.Exists() && f.Type != gjson.Null {
			return false
		}
	}
	if root.Get("background").Bool() || root.Get("input.#(type==\"compaction_trigger\")").Exists() {
		return false
	}
	for _, tool := range root.Get("tools").Array() {
		switch tool.Get("type").String() {
		case "web_search", "web_search_preview", "file_search", "code_interpreter", "image_generation", "clock":
		default:
			return false
		}
	}
	return true
}

func configureWSSteering(ctx context.Context, account *auth.Account, publicModel, upstreamModel string, raw, outbound []byte, enabled bool, cancel context.CancelFunc) {
	state := responsesWSInterruptFromContext(ctx)
	if state == nil {
		return
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	state.steering.target = nil
	state.steering.createdID = ""
	if enabled && supportsWSSteer(raw, upstreamModel) && supportsWSSteer(outbound, upstreamModel) {
		state.steering.target = &responsesWSSteerTarget{account: account, generation: account.GetCredentialGeneration(), publicModel: publicModel, upstreamModel: upstreamModel, cancel: cancel}
	}
}

// Only canonical fields, without duplicates, may reach the control channel.
// This keeps the inspected text identical to the text seen by the upstream.
func steerObject(v gjson.Result, fields ...string) bool {
	if !v.IsObject() {
		return false
	}
	seen := map[string]bool{}
	valid := true
	v.ForEach(func(key, _ gjson.Result) bool {
		name := key.String()
		valid = false
		for _, allowed := range fields {
			if name == allowed && !seen[name] {
				valid = true
				seen[name] = true
				break
			}
		}
		return valid
	})
	return valid
}

func steerText(v gjson.Result) bool {
	return v.Type == gjson.String && strings.TrimSpace(v.String()) != ""
}

func validSteerInput(input gjson.Result) bool {
	if steerText(input) {
		return true
	}
	if !input.IsArray() || input.Get("#").Int() == 0 {
		return false
	}
	valid := true
	input.ForEach(func(_, msg gjson.Result) bool {
		kind := msg.Get("type")
		valid = steerObject(msg, "role", "type", "content") && (!kind.Exists() || kind.String() == "message") && msg.Get("role").String() == "user"
		if !valid {
			return false
		}
		content := msg.Get("content")
		if steerText(content) {
			return true
		}
		valid = content.IsArray() && content.Get("#").Int() > 0
		if valid {
			content.ForEach(func(_, part gjson.Result) bool {
				valid = steerObject(part, "type", "text") && part.Get("type").String() == "input_text" && steerText(part.Get("text"))
				return valid
			})
		}
		return valid
	})
	return valid
}

func (h *Handler) handleWSSteer(c *gin.Context, conn *websocket.Conn, registry *responsesWSInterruptRegistry, message responsesWSInboundMessage) error {
	raw, eventID := stripNewAPIPolicyWebSocketEventID(message.payload)
	root := gjson.ParseBytes(raw)
	parent := root.Get("previous_response_id")
	input := root.Get("input")
	if len(raw) > security.MaxRequestBodySize || !steerObject(root, "type", "previous_response_id", "input") ||
		root.Get("type").String() != "response.steer" || parent.Type != gjson.String || !validBoundResponseID(parent.String()) || !validSteerInput(input) {
		return writeResponsesWSError(conn, api.NewAPIError(api.ErrCodeInvalidRequest, "response.steer requires previous_response_id and user text input without stream_id or response settings", api.ErrorTypeInvalidRequest))
	}
	var state *responsesWSInterruptState
	for candidate := range registry.active {
		if candidate.matches(parent.String(), "") {
			if state != nil {
				return writeResponsesWSError(conn, api.NewAPIError(api.ErrCodeInvalidRequest, "ambiguous steering target", api.ErrorTypeInvalidRequest))
			}
			state = candidate
		}
	}
	if state == nil {
		return writeResponsesWSError(conn, api.NewAPIError(api.ErrorCode("response_not_found"), "response is not active on this connection", api.ErrorTypeInvalidRequest))
	}
	state.mu.Lock()
	target, binding := state.steering.target, state.binding
	err := state.canSteerLocked(parent.String())
	state.mu.Unlock()
	reject := func(e *api.APIError) error {
		return writeResponsesWSErrorForStream(conn, e, state.streamID, responsesWSWriteTimeout)
	}
	if err != nil {
		return reject(err)
	}

	frame := c.Copy()
	frame.Request = c.Request.Clone(c.Request.Context())
	frame.Writer = &responsesWSFrameWriter{header: c.Writer.Header().Clone()}
	frame.Set(responsesWSStreamContextKey, state.streamID)
	resetPromptRequestSecurityFrame(frame)
	resetPromptPolicyRequestCorrelationID(frame)
	defer releasePromptRequestFrameBody(frame)
	if eventID == "" {
		eventID = fmt.Sprintf("responses:%d", message.turn)
	}
	frame.Set(promptGuardPolicyEventIDContextKey, eventID)
	frame.Set("raw_body", raw)
	if apiErr := h.refreshNewAPIWebSocketBinding(frame, time.Now()); apiErr != nil {
		return reject(apiErr)
	}
	keyID := requestAPIKeyID(frame)
	if keyID > 0 && h.db != nil {
		ctx, cancel := context.WithTimeout(frame.Request.Context(), 3*time.Second)
		defer cancel()
		key, keyErr := h.db.GetAPIKeyByID(ctx, keyID)
		original := apiKeyRowFromContext(frame)
		if keyErr != nil || key == nil || original == nil || key.Key != original.Key || !key.Enabled || key.IsExpired(time.Now()) || key.Limits.ExternalScheduler {
			return reject(api.NewAPIError(api.ErrCodeInvalidAuth, "WebSocket authorization changed", api.ErrorTypeAuthentication))
		}
		if denied := checkAPIKeyIP(frame, key); denied != nil {
			return reject(denied)
		}
		if key.IsQuotaExhausted() {
			return reject(api.NewAPIError(api.ErrCodeRateLimitReached, "API key quota exhausted", api.ErrorTypeRateLimit))
		}
		if !auth.APIKeyRowAllowsAccount(key, target.account) {
			return reject(api.NewAPIError(api.ErrCodeInvalidAuth, "Steering target is no longer authorized", api.ErrorTypePermission))
		}
		frame.Set(contextAPIKeyRow, key)
	}
	account := target.account
	if h.store.FindByID(account.ID()) != account || !h.accountVisibleToAPIKey(account, keyID, time.Now()) {
		return reject(api.NewAPIError(api.ErrCodeInvalidAuth, "Steering target is no longer authorized", api.ErrorTypePermission))
	}
	if blocked, _ := h.inspectPromptFilterOpenAIForWebSocket(frame, conn, raw, "/v1/responses", target.publicModel, eventID); blocked {
		return nil
	}
	h.attachAPIKeyModelRequestQuota(frame, true)
	if status, msg := h.enforceAPIKeyLimits(frame, target.publicModel); status != 0 {
		if status == http.StatusForbidden {
			return reject(api.NewAPIError(api.ErrCodeInvalidRequest, msg, api.ErrorTypePermission))
		}
		return reject(api.NewAPIError(api.ErrCodeRateLimitReached, msg, api.ErrorTypeRateLimit))
	}
	if scopeBudgetGateFromContext(frame).blocks(account) {
		return reject(api.NewAPIError(api.ErrCodeRateLimitReached, "Account budget exhausted", api.ErrorTypeRateLimit))
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.binding != binding || state.steering.target != target || target.generation != account.GetCredentialGeneration() {
		return reject(api.NewAPIError(api.ErrCodeInvalidRequest, "Steering target changed", api.ErrorTypeInvalidRequest))
	}
	if apiErr := state.canSteerLocked(parent.String()); apiErr != nil {
		return reject(apiErr)
	}
	reservation, ok := security.TryAcquireRequestMemory(int64(len(input.Raw)))
	if !ok {
		return reject(api.ErrServiceUnavailable)
	}
	if quotaErr := ConsumeAPIKeyModelRequestQuota(frame.Request.Context(), target.upstreamModel); quotaErr != nil {
		reservation.Release()
		if e := apiKeyModelRequestError(quotaErr); e != nil {
			return reject(e.apiErr)
		}
		return reject(api.ErrServiceUnavailable)
	}
	if sendErr := state.send(raw); sendErr != nil {
		reservation.Release()
		return reject(api.NewAPIError(api.ErrCodeUpstreamError, "Could not steer the active response", api.ErrorTypeUpstream))
	}
	state.steering.lease.Parent = strings.Clone(parent.String())
	state.steering.input = json.RawMessage(input.Raw)
	state.steering.reservation = reservation
	state.armSteerTimeoutLocked()
	return nil
}

func (s *responsesWSInterruptState) canSteerLocked(parent string) *api.APIError {
	switch {
	case s.finished || s.responseID != parent || s.steering.createdID != parent:
		return api.NewAPIError(api.ErrorCode("response_not_found"), "response is not active on this connection", api.ErrorTypeInvalidRequest)
	case s.steering.target == nil || s.send == nil || s.requested:
		return api.NewAPIError(api.ErrCodeUnsupportedFeature, "Steering needs a live single-agent GPT-6 WebSocket response without client tools, conversation or automatic compaction", api.ErrorTypeInvalidRequest)
	case s.steering.lease.Parent != "":
		return api.NewAPIError(api.ErrorCode("too_many_pending_steers"), "Wait for the steering successor before sending more input", api.ErrorTypeInvalidRequest)
	}
	return nil
}

func (s *responsesWSInterruptState) armSteerTimeoutLocked() {
	if s.steering.timer != nil {
		s.steering.timer.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(ResponsesWSInterruptAckTimeout, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.steering.timer == timer && s.steering.target != nil {
			s.steering.target.cancel()
		}
	})
	s.steering.timer = timer
}

type steerProgress struct {
	hold      bool
	end       bool
	successor []byte
	immediate bool
}

// Only forward steering IDs and the locally inspected input. An upstream may
// attach diagnostic headers, request bodies or credentials to a failed steer.
func observeWSSteer(ctx context.Context, kind string, frame []byte) ([]byte, steerProgress, error) {
	var progress steerProgress
	s := responsesWSInterruptFromContext(ctx)
	if s == nil {
		return frame, progress, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	control := &s.steering
	progress.immediate = kind == "response.created" && control.target != nil && s.send != nil
	if control.lease.Parent == "" && !strings.HasPrefix(kind, "response.steer.") {
		return frame, progress, nil
	}
	parent := control.lease.Parent
	step, err := control.lease.Advance(kind, frame)
	if err != nil {
		return nil, progress, err
	}
	progress.hold = step == wssteer.Hold
	progress.end = step == wssteer.End
	if kind == "response.steer.accepted" || kind == "response.steer.failed" {
		id := gjson.GetBytes(frame, "steer.id").String()
		if id != "" && (!strings.HasPrefix(id, "steer_") || !validBoundResponseID(id)) {
			return nil, progress, fmt.Errorf("invalid steering id")
		}
		steer := map[string]any{"previous_response_id": parent}
		if id != "" {
			steer["id"] = id
		}
		event := map[string]any{"type": kind, "steer": steer, "sequence_number": gjson.GetBytes(frame, "sequence_number").Int()}
		if kind == "response.steer.failed" {
			code := gjson.GetBytes(frame, "error.code").String()
			switch code {
			case "invalid_input", "steering_not_supported", "response_not_found", "too_many_pending_steers":
			default:
				code = "steering_failed"
			}
			steer["input"] = control.input
			event["error"] = map[string]string{"code": code, "message": code}
			control.clear()
		} else if control.timer != nil && !control.lease.Terminal {
			control.timer.Stop()
			control.timer = nil
		}
		frame, err = json.Marshal(event)
	}
	if step == wssteer.Hold && isResponsesSuccessTerminalEvent(kind) {
		s.armSteerTimeoutLocked()
	}
	if step == wssteer.Successor {
		input := control.input
		if text := gjson.ParseBytes(input); text.Type == gjson.String {
			input, err = json.Marshal([]any{map[string]string{"role": "user", "content": text.String()}})
		}
		if err == nil {
			progress.successor, err = json.Marshal(map[string]any{"previous_response_id": parent, "input": input})
		}
		control.clear()
	}
	return frame, progress, err
}

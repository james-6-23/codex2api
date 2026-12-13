package proxy

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/tidwall/gjson"
)

// One Responses lifecycle spans all the upstream requests. Each request has
// its own step indices, cumulative usage snapshots and continuation checkpoint.
type googleInteractionResponse struct {
	*antigravitySSEBody
	stream bool
	resume func(string) (*http.Response, error)
	final  map[string]any

	mu            sync.Mutex // Close can race a blocked Read or a new upstream response.
	closed        bool
	used          map[string]bool
	token, status string
	dirty, next   bool
	previous      geminiNativeUsage

	steps        map[int]*googleInteractionOutput
	pendingCalls int
	output       []*googleInteractionOutput
	callIDs      map[string]bool
	totalBytes   int
}

func convertGoogleInteractionResponse(resp *http.Response, stream bool, model string, customTools map[string]bool, exposeThoughts bool, replay *antigravityToolReplay, resume func(string) (*http.Response, error)) (*http.Response, error) {
	if resp == nil || resp.Body == nil {
		return nil, errors.New("missing Google Interactions response body")
	}
	s := &googleInteractionResponse{
		antigravitySSEBody: newAntigravitySSEResponseBodyWithThoughts(resp.Body, customTools, exposeThoughts, model),
		stream:             stream, resume: resume, used: make(map[string]bool),
		steps: make(map[int]*googleInteractionOutput), callIDs: make(map[string]bool),
	}
	s.replay = replay
	if resp.Header == nil {
		resp.Header = make(http.Header)
	}
	resp.Header.Del("Content-Length")
	resp.ContentLength = -1
	if stream {
		resp.Header.Set("Content-Type", "text/event-stream")
		resp.Body = s
		return resp, nil
	}

	for !s.terminal {
		raw, err := readBoundedAntigravityBody(s.source, antigravityResponseBodyLimit)
		s.source = nil // readBoundedAntigravityBody closed the current request.
		if err != nil || !json.Valid(raw) {
			return nil, errors.New("failed to read Google Interactions JSON response")
		}
		s.complete(gjson.ParseBytes(antigravityGoogleErrorBody(raw)))
		if s.next {
			s.continueRequest()
		}
	}
	body, err := json.Marshal(s.final)
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
	resp.Header.Set("Content-Type", "application/json")
	return resp, nil
}

func (s *googleInteractionResponse) Close() error {
	s.mu.Lock()
	s.closed = true
	source := s.source
	s.source = nil
	s.mu.Unlock()
	if source != nil {
		return source.Close()
	}
	return nil
}

func (s *googleInteractionResponse) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for s.queue.Len() == 0 {
		switch {
		case s.terminal:
			return 0, io.EOF
		case !s.started:
			s.enqueueStart()
		case s.next:
			s.continueRequest()
		default:
			raw, err := s.events.next()
			switch {
			case errors.Is(err, errAntigravityStreamEventTooLarge):
				s.invalid("Google Interactions event exceeded the size limit")
			case err != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("[DONE]")):
				// A checkpoint before an unfinished call cannot establish
				// whether reissuing the call would be safe.
				if (s.status == "" || s.status == "in_progress" || s.status == "requires_continuation") && s.canContinue() {
					s.endSegment(true, "")
				} else {
					s.fail(map[string]any{"code": ErrorCodeUpstreamStreamBreak, "message": "Google Interactions stream ended before completion"})
				}
			case !json.Valid(raw):
				s.invalid("invalid Google Interactions event")
			default:
				s.event(gjson.ParseBytes(antigravityGoogleErrorBody(raw)))
			}
		}
	}
	return s.queue.Read(p)
}

func (s *googleInteractionResponse) checkpoint(token gjson.Result) {
	if token.Type == gjson.String && token.Str != "" && token.Str != s.token {
		if len(token.Str) > 64<<10 || strings.TrimSpace(token.Str) == "" {
			s.token = ""
			return
		}
		s.token = strings.Clone(token.Str)
		s.dirty = false
	}
}

func (s *googleInteractionResponse) canContinue() bool {
	return s.resume != nil && !s.dirty && s.pendingCalls == 0 &&
		s.token != "" && !s.used[s.token] && len(s.used) < 16
}

func (s *googleInteractionResponse) continueRequest() {
	s.next = false
	s.mu.Lock()
	source := s.source
	s.source = nil
	closed := s.closed
	s.mu.Unlock()
	if source != nil {
		_ = source.Close()
	}
	if closed {
		s.terminal = true
		return
	}
	resp, err := s.resume(s.token)
	if err != nil || resp == nil || resp.Body == nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		s.invalid("Google Interactions continuation failed")
		return
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// The HTTP layer has already sanitized non-successful responses.
		raw, readErr := readBoundedAntigravityBody(resp.Body, antigravityErrorBodyLimit)
		detail := map[string]any{"code": ErrorCodeUpstreamError}
		if readErr == nil && json.Valid(raw) {
			_, detail = antigravityUpstreamErrorFields(gjson.GetBytes(raw, "error").Value())
		}
		detail["message"] = "Google Interactions continuation failed"
		detail["status_code"] = resp.StatusCode
		s.fail(detail)
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = resp.Body.Close()
		s.terminal = true
		return
	}
	s.source = resp.Body
	s.mu.Unlock()
	s.events = newAntigravitySSEReader(bufio.NewReader(resp.Body))
	s.used[s.token] = true
	s.token, s.status, s.dirty = "", "", false
	s.previous = s.usage
	s.usage.totalTokens = 0
	clear(s.steps)
}

// Only the first prompt is logical input. Google bills the prompt again on
// each continuation. Output and thinking accumulate across requests, never
// across snapshots (step.stop, status_update, completed) within one request.
func (s *googleInteractionResponse) observeUsage(usage gjson.Result) {
	if !usage.IsObject() {
		return
	}
	usage.ForEach(func(key, value gjson.Result) bool {
		if value.Type != gjson.Number {
			return true
		}
		n := max(0, int(value.Int()))
		switch key.Str {
		case "total_output_tokens":
			s.usage.observeCounter("candidatesTokenCount", s.previous.outputTokens+n)
		case "total_thought_tokens":
			s.usage.observeCounter("thoughtsTokenCount", s.previous.reasoningTokens+n)
		case "total_input_tokens":
			if len(s.used) == 0 {
				s.usage.observeCounter("promptTokenCount", n)
			}
		case "total_cached_tokens":
			if len(s.used) == 0 {
				s.usage.observeCounter("cachedContentTokenCount", n)
			}
		case "total_tokens":
			if len(s.used) == 0 {
				s.usage.observeCounter("totalTokenCount", n)
			}
		}
		return true
	})
}

func (s *googleInteractionResponse) event(event gjson.Result) {
	s.observeUsage(event.Get("usage"))
	kind := event.Get("event_type").Str
	if detail := event.Get("error"); detail.Type != gjson.Null || kind == "error" {
		s.upstreamError(detail)
		return
	}
	switch kind {
	case "interaction.created":
		s.observeUsage(event.Get("interaction.usage"))
	case "interaction.status_update":
		s.status = event.Get("status").Str
		s.checkpoint(event.Get("continuation_token"))
	case "interaction.completed":
		s.complete(event.Get("interaction"))
	case "step.start", "step.delta", "step.stop":
		index := event.Get("index")
		id, err := strconv.Atoi(index.Raw)
		if index.Type != gjson.Number || err != nil || id < 0 {
			s.invalid("invalid Google Interactions step index")
			return
		}
		step := s.steps[id]
		if kind == "step.start" && step == nil {
			s.startStep(id, event.Get("step"))
		} else if step == nil || step.stopped || kind == "step.start" {
			s.invalid("unexpected Google Interactions step order")
		} else if kind == "step.delta" {
			s.dirty = true
			s.delta(step, event.Get("delta"))
		} else {
			s.stopStep(step)
		}
	case "":
		s.invalid("missing Google Interactions event type")
	}
}

func (s *googleInteractionResponse) complete(interaction gjson.Result) {
	s.observeUsage(interaction.Get("usage"))
	status := interaction.Get("status").Str
	if detail := interaction.Get("error"); detail.Type != gjson.Null {
		s.upstreamError(detail)
		return
	}
	switch status {
	case "failed", "cancelled":
		s.upstreamError(interaction.Get("errors.0"))
		return
	case "completed", "requires_action", "incomplete", "requires_continuation":
	default:
		s.invalid("unexpected Google Interactions terminal status")
		return
	}
	// Create returns generated steps in JSON. In SSE, interaction.completed
	// is metadata only; replaying a summary there would duplicate the deltas.
	if !s.stream {
		steps := interaction.Get("steps")
		if steps.Exists() && !steps.IsArray() {
			s.invalid("invalid Google Interactions steps")
			return
		}
		steps.ForEach(func(index, value gjson.Result) bool {
			s.startStep(int(index.Int()), value)
			if !s.terminal {
				s.stopStep(s.steps[int(index.Int())])
			}
			return !s.terminal
		})
		if s.terminal {
			return
		}
	}
	if status == "requires_continuation" {
		s.checkpoint(interaction.Get("continuation_token"))
		if !s.canContinue() {
			s.invalid("no safe Google Interactions continuation checkpoint")
			return
		}
	}
	s.endSegment(status == "requires_continuation", status)
}

func (s *googleInteractionResponse) endSegment(continued bool, status string) {
	for _, step := range s.output {
		if !step.stopped {
			s.stopStep(step)
			if s.terminal {
				return
			}
		}
	}
	if continued {
		s.next = true
		return
	}
	if status == "requires_action" && len(s.functions) == 0 {
		s.invalid("Google Interactions requested an action without a function call")
		return
	}
	if status != "incomplete" {
		if s.text.Len() == 0 && len(s.functions) == 0 {
			s.invalid("Google Interactions returned no usable output")
			return
		}
		status = "completed"
		s.replay.remember(s.functions)
	}
	output := make([]any, 0, len(s.output))
	for _, item := range s.output {
		output = append(output, item.item)
	}
	response := s.response(status, output)
	response["output_text"] = s.text.String()
	if status == "incomplete" {
		response["incomplete_details"] = map[string]any{"reason": "max_output_tokens"}
	}
	s.finish(response)
}

func (s *googleInteractionResponse) finish(response map[string]any) {
	s.final, s.terminal = response, true
	if s.stream {
		s.enqueue("response."+response["status"].(string), map[string]any{"response": response})
	}
}

func (s *googleInteractionResponse) fail(detail map[string]any) {
	response := s.response("failed", nil)
	detail["type"] = "upstream_error"
	response["error"] = detail
	s.finish(response)
}

func (s *googleInteractionResponse) invalid(message string) {
	s.fail(map[string]any{"code": ErrorCodeUpstreamError, "message": message, "status_code": http.StatusBadGateway})
}

func (s *googleInteractionResponse) upstreamError(detail gjson.Result) {
	s.fail(googleInteractionErrorFields(detail))
}

func googleInteractionErrorFields(detail gjson.Result) map[string]any {
	// Even an error message can echo a signature, API key, rejected output
	// or continuation token. Expose only known codes and a fixed diagnostic.
	code := detail.Get("code")
	status := detail.Get("status").Str
	if status == "" {
		status = code.Str
	}
	if status == "" {
		status = detail.Get("error_type").Str
	}
	status = strings.ToUpper(strings.TrimSpace(status))
	message := "Google Interactions request failed"
	switch status {
	case "GATEWAY_TIMEOUT":
		status = "DEADLINE_EXCEEDED"
	case "RATE_LIMIT_EXCEEDED":
		status = "RESOURCE_EXHAUSTED"
	case "SAFETY", "CONTENT_BLOCKED":
		message = "Google Interactions response blocked by safety policy"
	case "INVALID_ARGUMENT", "UNAUTHENTICATED", "PERMISSION_DENIED", "NOT_FOUND",
		"RESOURCE_EXHAUSTED", "UNAVAILABLE", "DEADLINE_EXCEEDED", "INTERNAL",
		"MALFORMED_FUNCTION_CALL", "MISSING_THOUGHT_SIGNATURE":
	default:
		status = ""
	}
	fields := map[string]any{"code": ErrorCodeUpstreamError, "message": message,
		"status_code": antigravityStreamErrorStatusCode(code.String(), status)}
	if status != "" {
		fields["status"] = status
	}
	if details := antigravityQuotaErrorDetails(detail.Get("details").Value()); len(details) > 0 {
		fields["details"] = details
	}
	return fields
}

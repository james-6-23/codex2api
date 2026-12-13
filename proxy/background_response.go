package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/codex2api/security/outputguard"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

func backgroundTerminal(status string) bool {
	switch status {
	case "completed", "failed", "incomplete", "cancelled":
		return true
	}
	return false
}

func backgroundPending(status string) bool { return status == "queued" || status == "in_progress" }

func backgroundUsage(b *database.ResponseBinding, r gjson.Result) *database.UsageLogInput {
	tier := resolveRelayUsageTiers(r.Get("service_tier").String(), b.RequestedTier, b.RelayTier)
	in := &database.UsageLogInput{
		AccountID: b.AccountID, APIKeyID: b.APIKeyID, APIKeyName: b.APIKeyName, APIKeyMasked: b.APIKeyMasked, RequestID: b.RequestID,
		Channel: database.UpstreamChannelCodex, Model: b.Model, EffectiveModel: b.EffectiveModel, UpstreamResponseModel: r.Get("model").String(),
		Endpoint: "/v1/responses", InboundEndpoint: "/v1/responses", UpstreamEndpoint: "/v1/responses",
		ReasoningEffort: b.Effort, AttemptIndex: 1, Stream: b.Stream, StatusCode: http.StatusOK,
		DurationMs:  int(time.Since(time.Unix(b.CreatedAt, 0)).Milliseconds()),
		ServiceTier: tier.ServiceTier, RequestedServiceTier: tier.RequestedServiceTier, ActualServiceTier: tier.ActualServiceTier, BillingServiceTier: tier.BillingServiceTier,
	}
	if b.Status == "failed" {
		in.StatusCode = http.StatusBadGateway
		in.UpstreamErrorKind = "background_failed"
	}
	if b.Status == "cancelled" {
		// A provider-confirmed cancellation can still include billable work.
		// The local 499 status would suppress quota and scope accounting.
		if !r.Get("usage").IsObject() {
			in.StatusCode = 499
		}
		in.UpstreamErrorKind = "background_cancelled"
	}
	if u := extractUsageFromResult(r.Get("usage")); u != nil {
		in.PromptTokens, in.CompletionTokens, in.TotalTokens = u.PromptTokens, u.CompletionTokens, u.TotalTokens
		in.InputTokens, in.OutputTokens = u.InputTokens, u.OutputTokens
		in.ReasoningTokens, in.CachedTokens = u.ReasoningTokens, u.CachedTokens
		in.ImageInputTokens, in.ImageOutputTokens, in.CachedImageInputTokens = u.ImageInputTokens, u.ImageOutputTokens, u.CachedImageInputTokens
		applyUsageCacheWritesToLog(in, u)
	}
	applyImageUsageLogInfo(in, imageUsageLogInfoFromResponseJSON([]byte(r.Raw)))
	return database.SnapshotUsageLogBilling(in)
}

func (h *Handler) observeBackgroundResponse(b *database.ResponseBinding, reservation string, r gjson.Result) error {
	id, status := r.Get("id").String(), r.Get("status").String()
	if r.Get("id").Type != gjson.String || !validBoundResponseID(id) || (!backgroundTerminal(status) && !backgroundPending(status)) ||
		(b.ID != "" && id != b.ID) || (backgroundPending(status) && r.Get("error").Exists() && r.Get("error").Type != gjson.Null) {
		return errResponseUnavailable
	}
	// Once accepted, client disconnection must not undo ownership or charging.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if b.ID == "" {
		next := *b
		next.ID, next.Status = id, status
		if err := h.db.BindResponse(ctx, next, reservation); err != nil {
			return err
		}
		*b = next
	}
	if !backgroundTerminal(status) || b.Settled {
		return nil
	}
	b.Status = status
	usage := backgroundUsage(b, r)
	won, err := h.db.SettleBackgroundResponse(ctx, *b, usage)
	if err != nil {
		return err
	}
	b.Settled = true
	if won {
		h.recordAPIKeyScopeUsage(usage)
	}
	return nil
}

func responseClientNoRedirects(client *http.Client) *http.Client {
	copyClient := *client
	copyClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &copyClient
}

// Load the current database record as well as the runtime account to avoid
// using stale credentials after a change made by another replica.
func (h *Handler) boundResponseAccount(ctx context.Context, b *database.ResponseBinding) (*auth.Account, error) {
	a := h.store.FindByID(b.AccountID)
	if !bindingMatchesAccount(b, a) {
		return nil, errResponseUnavailable
	}
	row, err := h.db.GetAccountByID(ctx, b.AccountID)
	if err != nil || row == nil || !row.Enabled || row.CredentialGeneration != b.CredentialGeneration ||
		relayCredentialFingerprint(strings.TrimRight(strings.TrimSpace(row.GetCredential("base_url")), "/"), strings.TrimSpace(row.GetCredential("api_key"))) != b.Domain {
		return nil, errResponseUnavailable
	}
	return a, nil
}

func (h *Handler) fetchBackgroundResponse(ctx context.Context, b *database.ResponseBinding, method string, q url.Values, caller *database.APIKeyRow) (*http.Response, error) {
	if b == nil || !b.Background || !validBoundResponseID(b.ID) || b.ExpiresAt <= time.Now().Unix() {
		return nil, errResponseUnavailable
	}
	a, err := h.boundResponseAccount(ctx, b)
	if err != nil {
		return nil, err
	}
	if caller != nil {
		key, err := h.db.GetAPIKeyByID(ctx, b.APIKeyID)
		if err != nil || key == nil || key.ID != caller.ID || key.Key != caller.Key || !key.Enabled || key.IsExpired(time.Now()) || checkAPIKeyModel(b.RouteModel, key.Limits) != "" {
			return nil, errResponseUnavailable
		}
		if !auth.APIKeyRowAllowsAccount(key, a) || !a.ModelCatalogEligible() {
			return nil, errResponseUnavailable
		}
	}
	base, apiKey := a.OpenAIResponsesCredentials()
	if relayCredentialFingerprint(base, apiKey) != b.Domain || a.GetCredentialGeneration() != b.CredentialGeneration {
		return nil, errResponseUnavailable
	}
	endpoint := auth.OpenAIResponsesEndpoint(base, "/v1/responses/"+b.ID)
	if method == http.MethodPost {
		endpoint += "/cancel"
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.URL.RawQuery = q.Encode()
	if err := applyOpenAIResponsesRequestHeadersForIdentityMode(req, a, apiKey, nil, a.OpenAIResponsesIdentityMode()); err != nil {
		return nil, err
	}
	applyUpstreamHeaderOverrides(req)
	req.Header.Set("Accept", "application/json")
	if q.Get("stream") == "true" {
		req.Header.Set("Accept", "text/event-stream")
	}
	route := h.resolveProxyForAttempt(a, "")
	return doTracedUpstreamRequest(responseClientNoRedirects(getRequestClient(ctx, a, route)), req, a, route)
}

// Only fetch final usage; no response content is persisted or sent to a client.
// Account rotation stops reconciliation. A client's expired quota never does.
func (h *Handler) pollBackgroundResponse(ctx context.Context, id string) error {
	b, err := h.db.ResponseBinding(ctx, id)
	if err != nil || b == nil || b.Settled {
		return err
	}
	resp, err := h.fetchBackgroundResponse(ctx, b, http.MethodGet, nil, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errResponseUnavailable
	}
	raw, err := readAllLimited(resp.Body, maxUpstreamResponseBodyBytes)
	if err != nil {
		return err
	}
	if !json.Valid(raw) {
		return errResponseUnavailable
	}
	return h.observeBackgroundResponse(b, "", gjson.ParseBytes(raw))
}

func backgroundQuery(c *gin.Context, b *database.ResponseBinding) (url.Values, bool) {
	q, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil || (c.Request.Method == http.MethodPost && len(q) > 0) {
		return nil, false
	}
	for k, values := range q {
		if len(values) != 1 {
			return nil, false
		}
		switch k {
		case "stream":
			if values[0] != "false" && (values[0] != "true" || !b.Stream) {
				return nil, false
			}
		case "starting_after":
			if _, err := strconv.ParseUint(values[0], 10, 63); err != nil || q.Get("stream") != "true" {
				return nil, false
			}
		default:
			return nil, false
		}
	}
	return q, true
}

func (h *Handler) BackgroundResponse(c *gin.Context) {
	id := c.Param("response_id")
	notFound := func() { responseRequestError(c, 404, "response_not_found", "Response not found") }
	caller := apiKeyRowFromContext(c)
	if !validBoundResponseID(id) || h.db == nil || requestAPIKeyID(c) <= 0 || caller == nil {
		notFound()
		return
	}
	if outputGuardHTTPGateArmed() && !RequireOutputGuardReadyHTTP(c) {
		return
	}
	b, err := h.db.ResponseBinding(c.Request.Context(), id)
	if err != nil {
		responseRequestError(c, 503, "response_unavailable", "Cannot read response binding")
		return
	}
	pin, pinned := pinnedAccountIDFromContext(c)
	if b == nil || !b.Background || b.APIKeyID != requestAPIKeyID(c) || (pinned && pin != b.AccountID) {
		notFound()
		return
	}
	q, ok := backgroundQuery(c, b)
	if !ok {
		responseRequestError(c, 400, "invalid_parameter", "Invalid stream or starting_after for this response")
		return
	}
	stream := q.Get("stream") == "true"
	ctx := c.Request.Context()
	if !stream {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}
	resp, err := h.fetchBackgroundResponse(ctx, b, c.Request.Method, q, caller)
	if errors.Is(err, errResponseUnavailable) {
		notFound()
		return
	}
	if err != nil {
		responseRequestError(c, 502, "upstream_error", "Failed to retrieve response")
		return
	}
	defer resp.Body.Close()
	h.writeBackgroundResponse(c, b, "", resp, stream, newResponsesGuard())
}

func newResponsesGuard() *outputguard.RequestGuard {
	cfg := CurrentOutputGuardConfig()
	return outputguard.NewRequestGuard(outputguard.Config{Enabled: cfg.Enabled, MaxToolArgumentBytes: cfg.MaxToolArgumentBytes,
		MaxToolArgumentDeltas: cfg.MaxToolArgumentDeltas, MaxChannelBytes: cfg.MaxChannelBytes, MaxRequestBytes: cfg.MaxRequestBytes})
}

func (h *Handler) submitBackgroundResponse(c *gin.Context, a *auth.Account, body []byte, route, model, routeModel string, guard *outputguard.RequestGuard) {
	b := newResponseBinding(c, a, body, model, routeModel)
	ctx := c.Request.Context()
	if _, err := h.boundResponseAccount(ctx, &b); err != nil || !b.Background {
		responseRequestError(c, 409, "background_account_unavailable", "Background response account is unavailable")
		return
	}
	reservation := ":" + uuid.NewString()
	b.ID = reservation
	err := h.db.ReserveBackgroundResponse(ctx, b, apiKeyRowFromContext(c).Limits.MaxConcurrency)
	if errors.Is(err, database.ErrResponseConcurrency) {
		SendAPIKeyLimitError(c, 429, "Background response concurrency limit exceeded")
		return
	}
	if err != nil {
		responseRequestError(c, 503, "response_unavailable", "Could not reserve a background response")
		return
	}
	b.ID = ""
	defer func() {
		if b.ID == "" {
			cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := h.db.ReleaseResponseReservation(cleanup, reservation); err != nil {
				log.Print("释放后台响应占位失败，等待过期清理")
			}
		}
	}()
	ctx = context.WithValue(ctx, backgroundBindingKey{}, &b)
	resp, err := ExecuteOpenAIResponsesRequest(ctx, a, body, route, c.Request.Header.Clone())
	if err != nil {
		var local *Error
		if errors.As(err, &local) && local.HTTPStatus == http.StatusBadRequest && local.Code == ErrorCodeBadRequest {
			ErrorToGinResponse(c, local)
			return
		}
		if apiKeyModelRequestError(err) != nil {
			sendAPIKeyModelRequestQuotaError(c, err)
			return
		}
		responseRequestError(c, 502, "upstream_error", "Background submission outcome unknown. No automatic retry was made.")
		return
	}
	defer resp.Body.Close()
	h.writeBackgroundResponse(c, &b, reservation, resp, b.Stream, guard)
}

type backgroundBindingKey struct{}

func (h *Handler) writeBackgroundResponse(c *gin.Context, b *database.ResponseBinding, reservation string, resp *http.Response, stream bool, guard *outputguard.RequestGuard) {
	fail := func() {
		if !c.Writer.Written() {
			responseRequestError(c, 502, "background_response_error", "Could not verify or save the background response")
			return
		}
		_, _ = c.Writer.Write([]byte("event: error\ndata: {\"type\":\"error\",\"code\":\"background_response_error\",\"message\":\"Background stream interrupted\"}\n\n"))
		c.Writer.Flush()
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode < 400 {
			fail()
			return
		}
		raw, err := readAllLimited(resp.Body, maxUpstreamResponseBodyBytes)
		if err != nil {
			fail()
			return
		}
		h.sendFinalUpstreamError(c, resp.StatusCode, raw)
		return
	}
	projector := NewResponsesProjector()
	safe := func(event string, data []byte) bool {
		if err := ObserveEvent(guard, projector, event, data); err != nil || guard.IsTripped() {
			gone := false
			_ = SendDownstreamGuardTerminalHTTP(c, nil, &gone, "responses", guard.TrippedReason())
			return false
		}
		return true
	}
	if !stream || !strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		raw, err := readAllLimited(resp.Body, maxUpstreamResponseBodyBytes)
		if err != nil || !json.Valid(raw) {
			fail()
			return
		}
		if !safe("", raw) {
			return
		}
		if err := h.observeBackgroundResponse(b, reservation, gjson.ParseBytes(raw)); err != nil {
			fail()
			return
		}
		if scan := newWSPromptOutputBuffer(h.promptFilterConfigForRequest(c)); scan != nil {
			if _, err := scan.Push(raw); err != nil {
				responseRequestError(c, 502, "output_blocked", "Response blocked by output policy")
				return
			}
		}
		c.Data(resp.StatusCode, "application/json", raw)
		return
	}
	setSSEStreamHeaders(c, "text/event-stream")
	writer := h.newStreamFlushWriter(c, c.Writer, c.Writer)
	stopped := false
	err := ReadSSEStreamWithEvent(resp.Body, func(event string, data []byte) bool {
		stopped = true
		if !json.Valid(data) {
			fail()
			return false
		}
		kind := normalizedUpstreamSSEEventType(event, data)
		if kind == "" || strings.ContainsAny(kind, "\r\n") {
			fail()
			return false
		}
		if !safe(kind, data) {
			return false
		}
		if responseID := gjson.GetBytes(data, "response_id"); responseID.Exists() && responseID.String() != b.ID {
			fail()
			return false
		}
		result := gjson.GetBytes(data, "response")
		if result.Exists() {
			if err := h.observeBackgroundResponse(b, reservation, result); err != nil {
				fail()
				return false
			}
		} else if b.ID == "" && kind != "error" {
			fail()
			return false
		}
		var payload bytes.Buffer
		payload.Grow(len(data) + len(kind) + 16)
		payload.WriteString("event: ")
		payload.WriteString(kind)
		payload.WriteString("\ndata: ")
		if err := json.Compact(&payload, data); err != nil {
			fail()
			return false
		}
		payload.WriteString("\n\n")
		if err := writer.WriteBytes(payload.Bytes()); err != nil {
			writer.DiscardBuffered()
			fail()
			return false
		}
		if kind == "error" || (result.Exists() && backgroundTerminal(result.Get("status").String())) {
			if err := writer.Finalize(); err != nil {
				fail()
			}
			return false
		}
		if err := writer.Flush(); err != nil {
			return false
		}
		stopped = false
		return true
	})
	if !stopped && (err != nil || b.ID == "") && c.Request.Context().Err() == nil {
		fail()
	}
}

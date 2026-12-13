package proxy

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/codex2api/proxy/internal/jsonbody"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const codexImageTurnHeader = "X-Codex-Image-Turn-Id"

func nativeImagesOAuthAccount(account *auth.Account) bool {
	token, _ := account.CodexOAuthCredentials()
	return token != ""
}

// One turn identifies this client request across eligible accounts. Codex turn IDs
// are opaque, so accept incoming header values without requiring a UUID format.
func nativeImageTurnID(headers http.Header) string {
	if id := strings.TrimSpace(headers.Get(codexImageTurnHeader)); id != "" && len(id) <= 256 && validHTTPHeaderValue(id) {
		return id
	}
	return NewUpstreamSessionUUID()
}

func (h *Handler) executeNativeImagesRequest(c *gin.Context, account *auth.Account, proxyURL, path, sentModel, turnID string, body []byte) (*http.Response, error) {
	ctx := c.Request.Context()
	token, accountID := account.CodexOAuthCredentials()
	if token == "" {
		return nil, ErrNoAvailableAccount()
	}
	egress := ResolveCodexRequestEgress(ctx, account, CodexBaseURL+path, requestProxyURL(ctx, proxyURL), false)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, egress.URL, bytes.NewReader(body))
	if err != nil {
		return nil, ErrInternalError("cannot construct native Images request", err)
	}
	// Only the chosen remote OAuth credential and workspace authenticate this request.
	headers := c.Request.Header
	apiKey := strings.TrimSpace(strings.TrimPrefix(headers.Get("Authorization"), "Bearer "))
	identity, err := ResolveCodexOutboundClientIdentity(CodexClientIdentityInput{Account: account, APIKey: apiKey, DeviceConfig: h.deviceCfg, Headers: headers})
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", identity.UserAgent)
	req.Header.Set("Originator", CodexOriginatorForGeneratedUserAgent(identity.UserAgent))
	if originator := headers.Get("Originator"); !identity.Generated && IsCodexOfficialClientByHeaders("", originator) {
		req.Header.Set("Originator", originator)
	}
	if metadata := headers.Get(codexTurnMetadataHeader); metadata != "" {
		req.Header.Set(codexTurnMetadataHeader, metadata)
	}
	ApplyCodexFingerprintHeaders(req.Header, account, headers)
	applyAccountCustomHeaders(req, account)
	CurrentUpstreamHeaderOverrides().Apply(req.Header)
	req.Header.Set("Authorization", "Bearer "+token)
	if accountID != "" {
		req.Header.Set("Chatgpt-Account-Id", accountID)
	}
	req.Header.Set(codexImageTurnHeader, turnID)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Del("Content-Encoding")
	req.Header.Del("Accept-Encoding") // Let the transport negotiate and decode gzip.
	if err := ApplyCodexAttestation(ctx, CodexAttestationInput{Headers: req.Header, Account: account}); err != nil {
		return nil, err
	}
	FinalizeCodexIdentityHeaders(req.Header, account)
	RecordUpstreamUserAgent(ctx, req.Header.Get("User-Agent"))
	egress.ApplyHeaders(req.Header)
	if err := ConsumeAPIKeyModelRequestQuota(ctx, sentModel); err != nil {
		return nil, err
	}
	// A redirect must not redirect this credential or repeat a submitted image operation.
	client := *egress.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := doTracedUpstreamRequest(&client, req, account, proxyURL)
	if err != nil {
		if shouldRecyclePooledClient(err) {
			recycleRequestClient(ctx, account, proxyURL)
		}
		return nil, ErrUpstream(http.StatusBadGateway, "Native Images upstream request failed; its outcome may be unknown", err)
	}
	return resp, nil
}

func writeNativeImagesResponse(c *gin.Context, status int, headers http.Header, body []byte) {
	for _, key := range []string{"X-Codex-Imagegen-Request-Id", "X-Request-Id", "Request-Id", "Retry-After", "Cache-Control", "Content-Language", "Content-Encoding"} {
		if value := headers.Get(key); value != "" {
			c.Header(key, value)
		}
	}
	c.Data(status, headers.Get("Content-Type"), body)
}

func recordNativeImagesUsage(input *database.UsageLogInput, sentModel string, body []byte) {
	// Read at most an image header for statistics. Neither convert the full Base64
	// output to a second byte buffer nor fetch a provider-supplied URL.
	var info imageUsageLogInfo
	data := jsonbody.GetView(body, "data")
	if data.IsArray() {
		data.ForEach(func(_, item gjson.Result) bool {
			encoded := item.Get("b64_json").String()
			if encoded == "" && item.Get("url").String() == "" {
				return true
			}
			entry := imageUsageLogInfo{Count: 1}
			if encoded != "" {
				reader := base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded))
				if cfg, format, err := image.DecodeConfig(io.LimitReader(reader, 64<<10)); err == nil {
					entry.Width, entry.Height, entry.Format = cfg.Width, cfg.Height, format
					entry.Size = imageActualSize(cfg.Width, cfg.Height)
					if !strings.ContainsAny(encoded, "\r\n") {
						entry.Bytes = base64.RawStdEncoding.DecodedLen(len(strings.TrimRight(encoded, "=")))
					}
				}
			}
			info = mergeImageUsageLogInfo(info, entry)
			return true
		})
	}
	applyImageUsageLogInfo(input, info)
	applyNativeImageModelObservation(input, sentModel, body)
	if usage := extractUsageFromResult(gjson.GetBytes(body, "usage")); usage != nil {
		input.PromptTokens, input.CompletionTokens, input.TotalTokens = usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens
		input.InputTokens, input.OutputTokens = usage.InputTokens, usage.OutputTokens
		input.ReasoningTokens, input.CachedTokens = usage.ReasoningTokens, usage.CachedTokens
		input.ImageInputTokens, input.ImageOutputTokens = usage.ImageInputTokens, usage.ImageOutputTokens
		input.CachedImageInputTokens = usage.CachedImageInputTokens
		applyUsageCacheWritesToLog(input, usage)
	}
}

func (h *Handler) forwardNativeImagesRequest(c *gin.Context, inboundEndpoint, sentModel, requestModel, effectiveModel string, body []byte) {
	path := strings.TrimPrefix(inboundEndpoint, "/v1")
	if path != "/images/generations" && path != "/images/edits" {
		ErrorToGinResponse(c, ErrInternalError("invalid native Images endpoint", nil))
		return
	}
	if channel := requestUpstreamChannel(c); channel != database.UpstreamChannelAuto && channel != database.UpstreamChannelCodex {
		c.JSON(http.StatusForbidden, gin.H{"error": gin.H{"type": "invalid_request_error", "message": "Native Images requires the Codex upstream channel"}})
		return
	}
	defer h.ReleaseAPIKeyScopeConcurrency(c)
	ctx := c.Request.Context()
	apiKeyID := requestAPIKeyID(c)
	identity := resolveRequestSessionIdentity(c.Request.Header, nil)
	preferred := h.imageDispatchFilter(c, sentModel, identity, func(account *auth.Account) bool {
		return nativeImagesOAuthAccount(account) && auth.IsPlusOrHigherPlan(account.GetPlanType())
	})
	eligible := h.imageDispatchFilter(c, sentModel, identity, nativeImagesOAuthAccount)
	excluded := make(map[int64]bool)
	maxRetries, maxRateRetries := h.getMaxRetries(), h.getMaxRateLimitRetries()
	var generalRetries, rateRetries int
	turnID := nativeImageTurnID(c.Request.Header)
	selectAccount := func() (*auth.Account, string, error) {
		account, stickyProxy := h.nextImageAccountWithFilters(apiKeyID, excluded, preferred, eligible)
		if account == nil && h.accountPoolConcurrencySaturated(apiKeyID, excluded, eligible, dispatchPolicyForModel(sentModel)) {
			return h.waitForRetryAccountAvailable(ctx, "", apiKeyID, excluded, eligible, false, dispatchPolicyForModel(sentModel))
		}
		return account, stickyProxy, nil
	}
	account, stickyProxy, selectionErr := selectAccount()
	if account == nil {
		if writeSchedulerQueueError(c, selectionErr, continuousRetryProtocolOpenAI) {
			return
		}
		if msg := scopeBudgetExhaustedMessage(c); msg != "" {
			SendAPIKeyLimitError(c, http.StatusTooManyRequests, msg)
		} else if h.accountPoolConcurrencySaturated(apiKeyID, excluded, eligible, dispatchPolicyForModel(sentModel)) {
			setConcurrencySaturatedRetryAfter(c)
			c.JSON(http.StatusServiceUnavailable, clientErrorH(c, concurrencySaturatedError()))
		} else {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": ErrorTypeServerError, "code": ErrorCodeNoAvailableAccount, "message": "No eligible Codex OAuth account is available for native Images"}})
		}
		return
	}

	for attempt := 1; ; attempt++ {
		if ctx.Err() != nil {
			h.store.Release(account)
			return
		}
		start := time.Now()
		h.AcquireAPIKeyScopeConcurrency(c, account)
		proxyURL := h.resolveProxyForAttempt(account, stickyProxy)
		resp, err := h.executeNativeImagesRequest(c, account, proxyURL, path, sentModel, turnID, body)
		input := &database.UsageLogInput{
			AccountID: account.ID(), Endpoint: inboundEndpoint, InboundEndpoint: inboundEndpoint,
			Model: requestModel, EffectiveModel: effectiveModel, AttemptIndex: attempt,
		}
		if err != nil {
			h.store.Release(account)
			if ctx.Err() != nil {
				return
			}
			input.StatusCode, input.DurationMs = StatusCodeFromError(err), int(time.Since(start).Milliseconds())
			input.UpstreamErrorKind, input.ErrorMessage = "local", "Could not prepare native Images request"
			if quotaErr := apiKeyModelRequestError(err); quotaErr != nil {
				input.StatusCode, input.ErrorMessage = quotaErr.status, quotaErr.Error()
			}
			var upstreamErr *Error
			if errors.As(err, &upstreamErr) && upstreamErr.Code == ErrorCodeUpstreamError {
				input.UpstreamEndpoint = "/backend-api/codex" + path
				applyNativeImageModelObservation(input, sentModel, nil)
				input.UpstreamErrorKind, input.ErrorMessage = classifyTransportFailure(upstreamErr.Cause), upstreamErr.Message
				if shouldPenalizeTransportKind(input.UpstreamErrorKind) {
					h.store.ReportRequestFailure(account, input.UpstreamErrorKind, time.Since(start))
				}
			}
			h.logUsageForRequest(c, input)
			ErrorToGinResponse(c, err)
			return
		}

		input.UpstreamEndpoint = "/backend-api/codex" + path
		applyNativeImageModelObservation(input, sentModel, nil)
		out, readErr := readAllLimited(resp.Body, maxUpstreamResponseBodyBytes)
		resp.Body.Close()
		input.StatusCode, input.DurationMs = resp.StatusCode, int(time.Since(start).Milliseconds())
		input.ImagegenRequestID = strings.TrimSpace(resp.Header.Get("X-Codex-Imagegen-Request-Id"))
		SyncCodexUsageState(h.store, account, resp)
		if readErr != nil {
			h.store.Release(account)
			input.StatusCode, input.UpstreamErrorKind, input.ErrorMessage = http.StatusBadGateway, "upstream_read_error", "Could not read complete native Images response"
			h.logUsageForRequest(c, input)
			if ctx.Err() == nil {
				writeNativeImagesReadError(c, resp.Header, readErr)
			}
			return
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			account.Mu().RLock()
			c.Set("x-account-email", account.Email)
			account.Mu().RUnlock()
			c.Set("x-account-proxy", proxyURL)
			c.Set("x-model", requestModel)
			recordNativeImagesUsage(input, sentModel, out)
			h.logUsageForRequest(c, input)
			h.store.ClearModelCooldown(account, sentModel)
			h.store.ReportRequestSuccess(account, time.Since(start))
			h.store.Release(account)
			writeNativeImagesResponse(c, resp.StatusCode, resp.Header, out)
			return
		}

		if kind := classifyHTTPFailure(resp.StatusCode, out); kind != "" {
			h.store.ReportRequestFailure(account, kind, time.Since(start))
		}
		decision := h.applyCooldownForModel(account, resp.StatusCode, out, resp, sentModel)
		h.store.Release(account)
		h.ReleaseAPIKeyScopeConcurrency(c)
		input.PromptPolicyIncidentID = acceptedPromptPolicyIncidentID(h.logUpstreamCyberPolicy(c, inboundEndpoint, requestModel, out, upstreamCyberPolicyAttempt{
			Transport: upstreamPromptPolicyTransport(false, false), StatusCode: resp.StatusCode, AccountID: account.ID(), AttemptIndex: attempt,
		}))
		input.UpstreamErrorKind = upstreamErrorKind(resp.StatusCode, out, decision)
		input.ErrorMessage = usageLogErrorMessage(resp.StatusCode, out)
		// A transport break or generic 5xx can follow accepted, billed work. Only
		// rotate after an explicit rejection and never submit twice to the same account.
		rejected := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusUnauthorized
		if ctx.Err() == nil && attempt < maxImageAttempts && rejected && shouldRetryHTTPStatus(resp.StatusCode, out, &generalRetries, &rateRetries, maxRetries, maxRateRetries) {
			excluded[account.ID()] = true
			// Keep the last actual HTTP status and IDs when no replacement is
			// available (including a queue rejection during failover).
			account, stickyProxy, _ = selectAccount()
			input.IsRetryAttempt = account != nil
		}
		h.logUsageForRequest(c, input)
		if !input.IsRetryAttempt {
			writeNativeImagesResponse(c, resp.StatusCode, resp.Header, out)
			return
		}
		clearNewAPIUpstreamCyberPolicyDecision(c)
	}
}

func writeNativeImagesReadError(c *gin.Context, headers http.Header, err error) {
	for _, key := range []string{"X-Codex-Imagegen-Request-Id", "X-Request-Id", "Request-Id"} {
		if value := headers.Get(key); value != "" {
			c.Header(key, value)
		}
	}
	ErrorToGinResponse(c, ErrUpstream(http.StatusBadGateway, "Could not read complete native Images response; the upstream operation may have completed", err))
}

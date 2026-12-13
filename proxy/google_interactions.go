package proxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/codex2api/auth"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const googleInteractionsPath = "/v1beta/interactions"

var antigravityInteractionsEndpoint = "https://generativelanguage.googleapis.com" + googleInteractionsPath

func antigravityGenerationEndpoint(account *auth.Account, stream bool) string {
	if account.AntigravityAuthKind() == auth.AntigravityAuthKindAPIKey {
		return googleInteractionsPath
	}
	return antigravityUpstreamEndpoint(stream)
}

// ExecuteAntigravityProbe keeps an explicit API-key capability check to one
// request, even when the service asks for a continuation.
func ExecuteAntigravityProbe(ctx context.Context, account *auth.Account, model string, body []byte, stream bool, proxyURL string) (*http.Response, error) {
	if account.AntigravityAuthKind() == auth.AntigravityAuthKindAPIKey {
		resetUpstreamAttemptTrace(ctx)
		return executeGoogleInteractions(ctx, account, model, body, stream, proxyURL, false)
	}
	return ExecuteAntigravityResponsesRequest(ctx, account, model, body, stream, proxyURL)
}

func executeAntigravityInteractionsRequest(ctx context.Context, account *auth.Account, model string, body []byte, stream bool, proxyURL string) (*http.Response, error) {
	return executeGoogleInteractions(ctx, account, model, body, stream, proxyURL, true)
}

// store=false has no upstream session ID. Bind the cache to the credential
// and first user turn in addition to the required downstream session + owner.
// Neither the digest nor the original credential is sent in the request body.
func googleInteractionReplay(ctx context.Context, account *auth.Account, generation int64, key, model, wireModel string, body []byte) *antigravityToolReplay {
	if _, ok := ctx.Value(antigravityToolSessionKey{}).(antigravityToolSession); !ok {
		return nil
	}
	input := gjson.GetBytes(body, "input")
	var first string
	if input.Type == gjson.String {
		first = input.String()
	} else {
		input.ForEach(func(_, item gjson.Result) bool {
			if item.Get("role").String() == "user" {
				content := item.Get("content")
				first = content.String()
				if content.IsArray() && content.Get("#").Int() == 1 && content.Get("0.text").Type == gjson.String {
					first = content.Get("0.text").String()
				}
				return false
			}
			return true
		})
	}
	if first == "" {
		return nil
	}
	scope := fmt.Sprintf("interactions/%x", sha256.Sum256([]byte(key)))
	return newAntigravityToolReplay(ctx, account, generation, scope, model, wireModel, antigravitySessionIDFromSeed(first))
}

func executeGoogleInteractions(ctx context.Context, account *auth.Account, model string, body []byte, stream bool, proxyURL string, allowResume bool) (*http.Response, error) {
	generation := account.GetCredentialGeneration()
	key := account.AntigravityAPIKey()
	if key == "" {
		return nil, fmt.Errorf("antigravity API-key account %d has no api_key", account.ID())
	}
	wireModel, level, err := googleInteractionsModel(account, model, body)
	if err != nil {
		return nil, err
	}
	expose := antigravityExposeThoughtsForRequest(body)
	body, aliases := prepareAntigravityResponsesTools(body)
	replay := googleInteractionReplay(ctx, account, generation, key, model, wireModel, body)
	request, err := buildGoogleInteractionsRequest(body, wireModel, level, stream, replay)
	if err != nil {
		return nil, err
	}
	config := request["generation_config"].(map[string]any)
	if expose {
		config["thinking_summaries"] = "auto"
	} else {
		config["thinking_summaries"] = "none"
	}
	payload, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	proxyURL = requestProxyURL(ctx, proxyURL)
	shared, err := auth.BuildHTTPClientChecked(proxyURL)
	if err != nil {
		return nil, err
	}
	// The shared authentication client has a short timeout. Bound the entire
	// generation (including all continuation requests) instead of each read.
	client := responseClientNoRedirects(shared)
	client.Timeout = 0
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	send := func(data []byte) (*http.Response, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, antigravityInteractionsEndpoint, bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		if stream {
			req.Header.Set("Accept", "text/event-stream")
		}
		req.Header.Set("x-goog-api-key", key)
		applyUpstreamHeaderOverrides(req)
		if err := ConsumeAPIKeyModelRequestQuota(ctx, wireModel); err != nil {
			return nil, err
		}
		resp, err := doTracedUpstreamRequest(client, req, account, proxyURL)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			normalizeGoogleInteractionsError(resp, key)
		} else {
			mediaType, _, parseErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
			if parseErr != nil || mediaType != req.Header.Get("Accept") {
				_ = resp.Body.Close()
				return nil, ErrUpstream(http.StatusBadGateway, "Unexpected Google Interactions content type", nil)
			}
			// Responses headers describe the converted representation.
			resp.Header = make(http.Header)
		}
		return resp, nil
	}
	resp, err := send(payload)
	if err != nil || resp.StatusCode != http.StatusOK {
		cancel()
		return resp, err
	}
	var resume func(string) (*http.Response, error)
	if allowResume {
		resume = func(token string) (*http.Response, error) {
			if token == "" || len(token) > 64<<10 {
				return nil, fmt.Errorf("invalid Google Interactions continuation token")
			}
			// Only the converter can supply the upstream checkpoint. Reuse
			// the exact original request, with no intermediate output added.
			next, err := sjson.SetBytes(payload, "continuation_token", token)
			if err != nil {
				return nil, err
			}
			return send(next)
		}
	}
	resp, err = convertGoogleInteractionResponse(resp, stream, model, antigravityCustomToolNames(body), expose, replay, resume)
	if err != nil {
		cancel()
		return nil, err
	}
	if len(aliases) > 0 && resp.StatusCode == http.StatusOK {
		resp.Body = newGrokNamespaceReverser(resp.Body, stream, aliases)
		resp.ContentLength = -1
		resp.Header.Del("Content-Length")
	}
	resp.Body = &googleInteractionsBody{resp.Body, cancel}
	return resp, nil
}

type googleInteractionsBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *googleInteractionsBody) Close() error {
	// Also interrupt a resume that is still waiting for response headers.
	b.cancel()
	return b.ReadCloser.Close()
}

func normalizeGoogleInteractionsError(resp *http.Response, key string) {
	raw, _ := readAntigravityHTTPError(resp)
	if resp.StatusCode < 400 {
		resp.StatusCode = http.StatusBadGateway
		resp.Status = "502 Bad Gateway"
		raw = nil
	}
	fields := googleInteractionErrorFields(gjson.GetBytes(raw, "error"))
	fields["status_code"] = resp.StatusCode
	fields["type"] = ErrorTypeUpstreamError
	body, _ := json.Marshal(map[string]any{"error": fields})
	if key != "" && strings.Contains(string(body), key) {
		body, _ = json.Marshal(map[string]any{"error": map[string]any{
			"message": "Google Interactions request failed", "status_code": resp.StatusCode, "type": ErrorTypeUpstreamError,
		}})
	}
	retryAfter := normalizedRetryAfter(resp.Header.Get("Retry-After"))
	resp.Header = http.Header{"Content-Type": {"application/json"}, "Content-Length": {strconv.Itoa(len(body))}}
	if retryAfter != "" {
		resp.Header.Set("Retry-After", retryAfter)
	}
	resp.ContentLength = int64(len(body))
	resp.Body = io.NopCloser(bytes.NewReader(body))
}

// Chat and Messages share the existing translation for history and tool
// names. Restore only the controls deliberately omitted on the Codex path.
func googleInteractionsControls(translated, raw []byte, protocol GrokProtocol) ([]byte, error) {
	controls := make(map[string]any)
	switch protocol {
	case GrokProtocolChatCompletions:
		req := cachedOrParse(raw)
		if err := copyChatResponsesControls(controls, req); err != nil {
			return nil, ErrBadRequest(err.Error())
		}
		applyCodexToolNameMap(controls, buildCodexToolNameMap(collectChatToolNames(req)))
		if format := chatResponseFormatToResponses(req.ResponseFormat); format != nil {
			controls["text"] = map[string]any{"format": format}
		}
	case GrokProtocolMessages:
		var req anthropicRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, ErrBadRequest("Invalid Messages request")
		}
		if err := copyAnthropicResponsesControls(controls, req); err != nil {
			return nil, ErrBadRequest(err.Error())
		}
		if req.Thinking != nil && req.Thinking.Type == "disabled" {
			controls["reasoning.summary"] = "none"
		}
	}
	for name, value := range controls {
		var err error
		translated, err = sjson.SetBytes(translated, name, value)
		if err != nil {
			return nil, ErrBadRequest("Invalid generation controls")
		}
	}
	return translated, nil
}

func googleInteractionHasToolCall(response gjson.Result) bool {
	return response.Get("status").String() == "completed" &&
		(response.Get(`output.#(type=="function_call")`).Exists() || response.Get(`output.#(type=="custom_tool_call")`).Exists())
}

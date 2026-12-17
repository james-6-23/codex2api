package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/codex2api/proxy/internal/jsonbody"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// Only match published spellings. A relay model such as gpt-6.3-astra-preview
// can have different controls. Keep the actual snapshot ID in the request.
func isGPT63AstraModel(model string) bool {
	id := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(model)), compactOpenAIModelSuffix)
	if id == astra63Model {
		return true
	}
	date, ok := strings.CutPrefix(id, astra63Model+"-")
	if !ok || len(date) != len(time.DateOnly) {
		return false
	}
	_, err := time.Parse(time.DateOnly, date)
	return err == nil
}

func isGPT63FixedReasoningEffort(effort string) bool {
	switch effort {
	case "low", "medium", "high", "xhigh", "max":
		return true
	}
	return false
}

// Codex CLI sends "disabled" for persistent mode. The public Responses API
// represents the same mode by an object, not by an effort named "persistent".
func astraReasoningMode(reasoning gjson.Result) (string, error) {
	effort := strings.ToLower(strings.TrimSpace(reasoning.Get("effort").String()))
	if persistent := reasoning.Get("experimental.persistent"); persistent.IsObject() {
		// The hosted clock is caller-controlled. Preserve its declaration and
		// let the provider resolve missing tools on a stored continuation.
		if deadline := persistent.Get("deadline"); deadline.Exists() && (deadline.Type != gjson.String || deadline.String() != "24h") {
			return "", ErrBadRequest(`gpt-6.3-astra reasoning.experimental.persistent.deadline must be "24h"`)
		}
		if effort != "" {
			return "", ErrBadRequest("gpt-6.3-astra cannot combine reasoning.experimental.persistent with reasoning.effort")
		}
		return "persistent", nil
	}
	switch effort {
	case "disabled":
		return "persistent", nil
	case "none", "minimal", "ultra", "persistent":
		return "", invalidAstraEffort(effort)
	}
	if isGPT63FixedReasoningEffort(effort) {
		return effort, nil
	}
	return "", nil
}

// The client replays earlier updates until compaction. Only the last recognized
// update is active. Never rewrite history or let a trailing empty item hide it.
func astraActiveReasoningMode(reasoning, input gjson.Result) (string, error) {
	return activeResponsesReasoningMode(reasoning, input, astraReasoningMode)
}

func activeResponsesReasoningMode(reasoning, input gjson.Result, decode func(gjson.Result) (string, error)) (string, error) {
	mode, err := decode(reasoning)
	if err != nil || !input.IsArray() || (!strings.Contains(input.Raw, "configuration_update") && !strings.Contains(input.Raw, `\u`)) {
		return mode, err
	}
	input.ForEach(func(_, item gjson.Result) bool {
		if item.Get("type").String() == "configuration_update" {
			updated, updateErr := decode(item.Get("reasoning"))
			if updated != "" || updateErr != nil {
				mode, err = updated, updateErr
			}
		}
		return true
	})
	return mode, err
}

const outputLogprobsInclude = "message.output_text.logprobs"

// Check after routing and payload rules, before quota admission and transport.
// The error is local and non-retryable: no account cooldown or failover.
func prepareOpenAIModelControls(ctx context.Context, body []byte) (context.Context, []byte, error) {
	if !isGPT63AstraModel(jsonbody.GetView(body, "model").String()) {
		mode := ""
		if publicPersistentResponsesRequest(body) {
			mode = "persistent"
		} else if upstreamTraceFromContext(ctx) != nil {
			// Capture the serialized controls after route selection and payload rules.
			// A literal "persistent" must never grant the long-turn timing exemption.
			if effort := extractReasoningEffort(body); effort != "persistent" && len(effort) <= 100 {
				mode = effort
			}
		}
		return withResponsesTurnMode(ctx, mode), body, nil
	}
	// Scan the top-level fields once. A large audio input or long history
	// would otherwise be scanned again for every absent sampling parameter.
	var reasoning, input, include gjson.Result
	var tier, tierAlias string
	var remove []string
	var invalid *Error
	jsonbody.View(body).ForEach(func(key, value gjson.Result) bool {
		switch name := key.String(); name {
		case "reasoning":
			reasoning = value
		case "input":
			input = value
		case "include":
			include = value
		case "service_tier":
			tier = value.String()
		case "serviceTier":
			tierAlias = value.String()
		case "reasoning_effort", "output_config":
			if name == "output_config" {
				value = value.Get("effort")
			}
			switch effort := strings.ToLower(strings.TrimSpace(value.String())); effort {
			case "none", "minimal", "ultra", "persistent":
				invalid = invalidAstraEffort(effort)
			}
		case "temperature", "top_p", "top_logprobs", "logprobs":
			remove = append(remove, name)
		}
		return invalid == nil
	})
	if invalid != nil {
		return ctx, body, invalid
	}
	if tier == "" {
		tier = tierAlias
	}
	if normalizeServiceTierValue(tier) == "ultrafast" {
		return ctx, body, ErrBadRequest("gpt-6.3-astra does not support service_tier=ultrafast. Use priority or omit service_tier")
	}
	mode, err := astraActiveReasoningMode(reasoning, input)
	if err != nil {
		return ctx, body, err
	}
	ctx = withResponsesTurnMode(ctx, mode)
	if include.IsArray() && (strings.Contains(include.Raw, outputLogprobsInclude) || strings.Contains(include.Raw, `\u`)) {
		items := include.Array()
		keep := make([]json.RawMessage, 0, len(items))
		for _, item := range items {
			if item.String() != outputLogprobsInclude {
				keep = append(keep, json.RawMessage(item.Raw))
			}
		}
		if len(keep) != len(items) {
			body, err = sjson.SetBytes(body, "include", keep)
			if err != nil {
				return ctx, body, ErrBadRequest("invalid Responses include list")
			}
		}
	}
	for _, key := range remove {
		body = jsonbody.DeletePath(body, key)
	}
	return ctx, body, nil
}

func invalidAstraEffort(effort string) *Error {
	return ErrBadRequest(fmt.Sprintf("gpt-6.3-astra does not support reasoning effort %q. Use low, medium, high, xhigh or max", effort))
}

// Chat and Messages are translated once before account selection. Recompute
// only model-dependent compatibility aliases when a relay remaps the target.
// Native Responses reasoning is authoritative, even when both forms exist.
func mappedOpenAIEffort(body, source []byte, model string, protocol GrokProtocol) []byte {
	path := "reasoning_effort"
	switch protocol {
	case GrokProtocolResponses:
		if gjson.GetBytes(source, "reasoning.effort").Exists() {
			return body
		}
	case GrokProtocolMessages:
		path = "output_config.effort"
	}
	requested := strings.ToLower(strings.TrimSpace(gjson.GetBytes(source, path).String()))
	switch requested {
	case "max", "persistent", "disabled":
		return jsonbody.SetString(body, "reasoning.effort", normalizeReasoningEffortForModel(requested, model))
	}
	return body
}

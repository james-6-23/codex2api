package proxy

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"
)

// Function parameters, results and schema constraints can all contain IDs
// outside the exact integer range of float64.
func googleInteractionsObject(raw []byte) map[string]any {
	var obj map[string]any
	if !json.Valid(raw) || decodeGrokJSONPreservingNumbers(raw, &obj) != nil {
		return nil
	}
	return obj
}

// Interactions uses stateless, ordered steps. Construct the envelope explicitly:
// Cloud Code identity, client metadata and upstream continuation IDs are private
// to their original protocols.
func buildGoogleInteractionsRequest(body []byte, wireModel, level string, stream bool, replay *antigravityToolReplay) (map[string]any, error) {
	in := googleInteractionsObject(body)
	if in == nil {
		return nil, ErrBadRequest("Google Interactions requires a JSON object")
	}
	steps, system, err := googleInteractionsSteps(in, replay)
	if err != nil {
		return nil, err
	}
	config, err := googleInteractionsConfig(in, level)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"model": wireModel, "stream": stream, "store": false,
		"input": steps, "generation_config": config,
	}
	if system != "" {
		out["system_instruction"] = system
	}
	switch tier := lowerStringField(in, "service_tier"); tier {
	case "standard", "flex", "priority":
		out["service_tier"] = tier
	}
	tools, err := googleInteractionsTools(in, config)
	if err != nil {
		return nil, err
	}
	if len(tools) != 0 {
		out["tools"] = tools
	}
	text, _ := in["text"].(map[string]any)
	format := text["format"]
	if format == nil {
		format = in["response_format"]
	}
	if format != nil && format != "text" {
		raw, _ := format.(map[string]any)
		f := responsesTextFormatFromResponseFormat(raw)
		switch f["type"] {
		case "text":
		case "json_object":
			out["response_format"] = map[string]any{"type": "text", "mime_type": "application/json"}
		case "json_schema":
			schema, ok := f["schema"].(map[string]any)
			if !ok {
				return nil, ErrBadRequest("Google Interactions json_schema output requires a schema object")
			}
			out["response_format"] = map[string]any{"type": "text", "mime_type": "application/json", "schema": schema}
		default:
			return nil, ErrBadRequest("Unsupported Google Interactions response format")
		}
	}
	return out, nil
}

func googleInteractionsConfig(in map[string]any, level string) (map[string]any, error) {
	cfg := map[string]any{}
	switch level {
	case "":
	case "minimal", "low", "medium", "high", "xhigh":
		cfg["thinking_level"] = level
	default:
		return nil, ErrBadRequest("Unsupported Google Interactions thinking level")
	}
	reasoning, _ := in["reasoning"].(map[string]any)
	switch lowerStringField(reasoning, "summary") {
	case "none":
		cfg["thinking_summaries"] = "none"
	case "auto", "concise", "detailed":
		cfg["thinking_summaries"] = "auto"
	}
	for _, key := range []string{"temperature", "top_p", "max_output_tokens", "seed"} {
		if in[key] == nil {
			continue
		}
		n, ok := in[key].(json.Number)
		if !ok {
			return nil, ErrBadRequest("Invalid Google Interactions " + key)
		}
		if key == "seed" || key == "max_output_tokens" {
			if value, err := n.Int64(); err != nil || (key == "max_output_tokens" && value <= 0) {
				return nil, ErrBadRequest("Invalid Google Interactions " + key)
			}
		}
		cfg[key] = n
	}
	if stop := in["stop"]; stop != nil {
		if s, ok := stop.(string); ok {
			stop = []any{s}
		}
		sequences, ok := stop.([]any)
		if !ok {
			return nil, ErrBadRequest("stop must be a string or string array")
		}
		for _, sequence := range sequences {
			if _, ok := sequence.(string); !ok {
				return nil, ErrBadRequest("stop must be a string or string array")
			}
		}
		cfg["stop_sequences"] = sequences
	}
	return cfg, nil
}

func googleInteractionsTools(in, cfg map[string]any) ([]any, error) {
	normalizeResponsesFunctionTools(in)
	normalizeResponsesToolChoice(in)
	raw, ok := in["tools"].([]any)
	if !ok && in["tools"] != nil {
		return nil, ErrBadRequest("tools must be an array")
	}
	tools := make([]any, 0, len(raw))
	declared := make(map[string]bool, len(raw))
	for _, item := range raw {
		fn, _ := item.(map[string]any)
		name := firstAntigravityString(fn, "name")
		if !isFunctionTool(fn) || name == "" || declared[name] {
			return nil, ErrBadRequest("Google Interactions requires function tools with unique names")
		}
		declared[name] = true
		tool := map[string]any{"type": "function", "name": name}
		if description, ok := fn["description"].(string); ok {
			tool["description"] = description
		}
		if fn["parameters"] != nil {
			params, ok := fn["parameters"].(map[string]any)
			if !ok {
				return nil, ErrBadRequest("Function parameters must be a JSON schema object")
			}
			tool["parameters"] = params
		}
		tools = append(tools, tool)
	}
	switch choice := in["tool_choice"].(type) {
	case nil:
	case string:
		switch choice {
		case "auto", "none":
			cfg["tool_choice"] = choice
		case "required":
			if len(tools) == 0 {
				return nil, ErrBadRequest("Required tool_choice needs a function tool")
			}
			cfg["tool_choice"] = "any"
		default:
			return nil, ErrBadRequest("Unsupported Google Interactions tool_choice")
		}
	case map[string]any:
		mode, allowed := "any", []any{choice}
		if choice["type"] == "allowed_tools" {
			mode = lowerStringField(choice, "mode")
			if mode == "required" {
				mode = "any"
			}
			allowed, _ = choice["tools"].([]any)
			if (mode != "auto" && mode != "any") || len(allowed) == 0 {
				return nil, ErrBadRequest("Invalid Google Interactions allowed_tools")
			}
		}
		names := make([]string, 0, len(allowed))
		for _, v := range allowed {
			fn, _ := v.(map[string]any)
			name := firstAntigravityString(fn, "name")
			if !isFunctionTool(fn) || !declared[name] {
				return nil, ErrBadRequest("tool_choice must reference a declared function")
			}
			names = append(names, name)
		}
		cfg["tool_choice"] = map[string]any{"allowed_tools": map[string]any{"mode": mode, "tools": names}}
	default:
		return nil, ErrBadRequest("Invalid Google Interactions tool_choice")
	}
	return tools, nil
}

func googleInteractionsSteps(in map[string]any, replay *antigravityToolReplay) ([]map[string]any, string, error) {
	var system []string
	for _, key := range []string{"instructions", "system"} {
		if in[key] != nil {
			parts, err := googleInteractionsContent(in[key], false)
			if err != nil {
				return nil, "", err
			}
			for _, part := range parts {
				system = append(system, part["text"].(string))
			}
		}
	}
	input, _ := in["input"].([]any)
	if text, ok := in["input"].(string); ok {
		input = []any{map[string]any{"role": "user", "content": text}}
	}
	steps := make([]map[string]any, 0, len(input))
	pending := map[string]string{}
	remaining := antigravitySignatureCacheBytes
	for _, raw := range input {
		item, _ := raw.(map[string]any)
		switch lowerStringField(item, "type") {
		case "reasoning":
			summary, err := googleInteractionsContent(item["summary"], false)
			if err != nil {
				return nil, "", err
			}
			if len(summary) > 0 {
				steps = append(steps, map[string]any{"type": "thought", "summary": summary})
			}
		case "function_call":
			id, name := firstAntigravityString(item, "call_id", "id"), firstAntigravityString(item, "name")
			args, _ := item["arguments"].(map[string]any)
			switch value := item["arguments"].(type) {
			case nil:
				args = map[string]any{}
			case string:
				if strings.TrimSpace(value) == "" {
					args = map[string]any{}
				} else {
					args = googleInteractionsObject([]byte(value))
				}
			}
			if args == nil || id == "" || name == "" || pending[id] != "" {
				return nil, "", ErrBadRequest("Google Interactions requires a unique function call ID, name and object arguments")
			}
			pending[id] = name
			call := map[string]any{"type": "function_call", "id": id, "name": name, "arguments": args}
			if sig := replay.lookup(map[string]any{"id": id, "name": name, "args": args}); sig != "" && len(sig) <= remaining {
				call["signature"] = sig
				remaining -= len(sig)
			}
			steps = append(steps, call)
		case "function_call_output", "custom_tool_call_output":
			id := firstAntigravityString(item, "call_id")
			name := pending[id]
			if name == "" {
				return nil, "", ErrBadRequest("Google Interactions requires a matching function call before each output")
			}
			delete(pending, id)
			result := item["output"]
			switch result.(type) {
			case string, map[string]any:
			case []any:
				parts, err := googleInteractionsContent(result, true)
				if err != nil {
					return nil, "", err
				}
				result = parts
			default:
				return nil, "", ErrBadRequest("Unsupported Google Interactions function output")
			}
			steps = append(steps, map[string]any{"type": "function_result", "call_id": id, "name": name, "result": result})
		case "", "message":
			role := lowerStringField(item, "role")
			if role == "" && item != nil {
				role = "user"
			}
			parts, err := googleInteractionsContent(item["content"], role == "user")
			if err != nil {
				return nil, "", err
			}
			switch role {
			case "system", "developer":
				if len(steps) == 0 {
					for _, p := range parts {
						system = append(system, p["text"].(string))
					}
				} else if last := steps[len(steps)-1]; last["type"] == "system_input" {
					last["content"] = append(last["content"].([]map[string]any), parts...)
				} else {
					steps = append(steps, map[string]any{"type": "system_input", "content": parts})
				}
			case "user", "assistant":
				if len(parts) > 0 {
					kind := "user_input"
					if role == "assistant" {
						kind = "model_output"
					}
					steps = append(steps, map[string]any{"type": kind, "content": parts})
				}
			default:
				return nil, "", ErrBadRequest("Unsupported Google Interactions message role")
			}
		default:
			return nil, "", ErrBadRequest("Unsupported Google Interactions input item")
		}
	}
	if len(steps) == 0 {
		return nil, "", ErrBadRequest("Google Interactions requires input")
	}
	if len(pending) != 0 {
		return nil, "", ErrBadRequest("Google Interactions requires an output for each function call")
	}
	// A system update must occur between turns. Never invent user or model
	// messages to force an update into the middle of a tool exchange.
	for i, step := range steps {
		if step["type"] == "system_input" && (i == 0 || steps[i-1]["type"] != "model_output" || i+1 == len(steps) || steps[i+1]["type"] != "user_input") {
			return nil, "", ErrBadRequest("Google Interactions requires mid-conversation instructions between model and user messages")
		}
	}
	return steps, strings.Join(system, "\n\n"), nil
}

func googleInteractionsContent(content any, media bool) ([]map[string]any, error) {
	if content == nil {
		return nil, nil
	}
	if s, ok := content.(string); ok {
		return []map[string]any{{"type": "text", "text": s}}, nil
	}
	items, ok := content.([]any)
	if !ok {
		return nil, ErrBadRequest("Google Interactions requires text or a content array")
	}
	parts := make([]map[string]any, 0, len(items))
	for _, raw := range items {
		p, _ := raw.(map[string]any)
		switch lowerStringField(p, "type") {
		case "text", "input_text", "output_text", "summary_text":
			text, ok := p["text"].(string)
			if !ok {
				return nil, ErrBadRequest("Invalid Google Interactions text content")
			}
			parts = append(parts, map[string]any{"type": "text", "text": text})
		default:
			if !media {
				return nil, ErrBadRequest("Google Interactions requires text in this message")
			}
			part, err := googleInteractionsMedia(p)
			if err != nil {
				return nil, err
			}
			parts = append(parts, part)
		}
	}
	return parts, nil
}

// Only accept inline media. A URL or file ID belongs to a different service
// and must never trigger a fetch or be resolved with the selected API key.
func googleInteractionsMedia(p map[string]any) (map[string]any, error) {
	var kind, uri string
	switch lowerStringField(p, "type") {
	case "input_image", "image_url":
		kind, uri = "image", firstAntigravityString(p, "image_url")
		if nested, ok := p["image_url"].(map[string]any); ok {
			uri = firstAntigravityString(nested, "url")
		}
	case "input_audio":
		kind, uri = "audio", firstAntigravityString(p, "audio_url")
		if audio, ok := p["input_audio"].(map[string]any); ok {
			switch lowerStringField(audio, "format") {
			case "mp3":
				return googleInteractionsInlineMedia(kind, "audio/mpeg", firstAntigravityString(audio, "data"))
			case "wav":
				return googleInteractionsInlineMedia(kind, "audio/wav", firstAntigravityString(audio, "data"))
			default:
				return nil, ErrBadRequest("input_audio format must be wav or mp3")
			}
		}
	case "input_video":
		kind, uri = "video", firstAntigravityString(p, "video_url")
	case "input_file":
		kind, uri = "document", firstAntigravityString(p, "file_data")
	}
	header, data, _ := strings.Cut(uri, ",")
	mime, prefix := strings.CutPrefix(strings.ToLower(header), "data:")
	mime, suffix := strings.CutSuffix(mime, ";base64")
	if !prefix || !suffix || kind == "" || googleInteractionsMediaKind(mime) != kind {
		return nil, ErrBadRequest("Google Interactions requires supported inline base64 media")
	}
	return googleInteractionsInlineMedia(kind, mime, data)
}

func googleInteractionsInlineMedia(kind, mime, data string) (map[string]any, error) {
	if n, err := io.Copy(io.Discard, base64.NewDecoder(base64.StdEncoding.Strict(), strings.NewReader(data))); err != nil || n == 0 {
		return nil, ErrBadRequest("Invalid Google Interactions base64 media")
	}
	return map[string]any{"type": kind, "data": data, "mime_type": mime}, nil
}

func googleInteractionsMediaKind(mime string) string {
	switch mime {
	case "image/jpeg", "image/png", "image/webp", "image/heic", "image/heif":
		return "image"
	case "audio/wav", "audio/mp3", "audio/mpeg", "audio/aiff", "audio/aac", "audio/ogg", "audio/flac":
		return "audio"
	case "video/mp4", "video/webm", "video/quicktime", "video/mpeg", "video/mov", "video/avi", "video/x-flv", "video/wmv", "video/3gpp":
		return "video"
	case "application/pdf", "text/csv", "application/msword", "application/vnd.ms-powerpoint", "application/vnd.ms-excel",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.template",
		"application/vnd.openxmlformats-officedocument.presentationml.presentation",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		"application/vnd.oasis.opendocument.text", "application/vnd.oasis.opendocument.presentation", "application/vnd.oasis.opendocument.spreadsheet":
		return "document"
	}
	return ""
}

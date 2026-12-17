package proxy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/codex2api/api"
	"github.com/codex2api/auth"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// Only the client knows which file it has authorized. Neither the model nor the
// gateway chooses a path or video_id. One reference per stateless conversation.
const (
	videoMetadataFunction = "codex2api_video_metadata"
	videoReadFunction     = "codex2api_video_read"
	videoFrameLimit       = 12
)

type codexClientVideo struct {
	id          string
	invalidCall bool
}

func videoRequestError(reason string) *api.APIError {
	return api.NewAPIError(api.ErrCodeInvalidParameter, "Codex video_read: "+reason, api.ErrorTypeInvalidRequest)
}

// Run after account selection. Native Responses accounts must see the original
// video protocol, including server reads, audio, and opaque replay fields.
func prepareCodexClientVideo(account *auth.Account, raw, prepared []byte) ([]byte, *codexClientVideo, *api.APIError) {
	if !bytes.Contains(prepared, []byte(`"video_read"`)) || account.IsRelayStyle() {
		return prepared, nil, nil
	}
	tool := gjson.GetBytes(raw, `tools.#(type=="video_read")`)
	if !tool.Exists() {
		return prepared, nil, nil
	}
	if tool.Get("execution").String() != "client" {
		return nil, nil, videoRequestError("use execution=client with video_id, or a native OpenAI Responses account for server reads")
	}
	if gjson.GetBytes(raw, "tools.#").Int() != 1 || gjson.GetBytes(raw, "previous_response_id").String() != "" || gjson.GetBytes(raw, "store").Bool() {
		return nil, nil, videoRequestError("send only the video_read tool, store=false and the full input history without previous_response_id")
	}
	if choice := gjson.GetBytes(raw, "tool_choice"); choice.Exists() && choice.Type != gjson.Null && choice.String() != "auto" {
		return nil, nil, videoRequestError("tool_choice must be auto or omitted")
	}

	var body map[string]any
	if err := json.Unmarshal(prepared, &body); err != nil {
		return nil, nil, videoRequestError("invalid request")
	}
	input, _ := body["input"].([]any)
	v := &codexClientVideo{}
	for _, it := range input {
		msg, _ := it.(map[string]any)
		parts, _ := msg["content"].([]any)
		for _, p := range parts {
			part, _ := p.(map[string]any)
			if part["type"] != "input_video_reference" {
				continue
			}
			id, _ := part["video_id"].(string)
			if v.id != "" || msg["role"] != "user" || part["execution"] != "client" || strings.TrimSpace(id) == "" || part["file_id"] != nil {
				return nil, nil, videoRequestError("expected one user input_video_reference with execution=client and video_id")
			}
			v.id = id
			clear(part)
			part["type"] = "input_text"
			part["text"] = "[Attached client video. Inspect metadata and sample frames with the video tools before answering. Only visual frames are available.]"
		}
	}
	if v.id == "" {
		return nil, nil, videoRequestError("missing client input_video_reference")
	}
	converted, next, err := v.replay(input)
	if err != nil {
		return nil, nil, err
	}
	body["input"] = converted
	body["store"] = false
	body["parallel_tool_calls"] = false
	body["tools"] = []any{
		map[string]any{"type": "function", "name": videoMetadataFunction, "strict": true,
			"description": "Get the attached video's duration, frame dimensions and frame rate.",
			"parameters":  map[string]any{"type": "object", "properties": map[string]any{}, "required": []string{}, "additionalProperties": false}},
		map[string]any{"type": "function", "name": videoReadFunction, "strict": true,
			"description": "Sample visual frames in [start_seconds,end_seconds). Use the metadata duration. Choose 0.01 <= fps <= 60 and at most 12 frames per read. Audio is unavailable.",
			"parameters": map[string]any{"type": "object", "additionalProperties": false,
				"properties": map[string]any{"start_seconds": map[string]string{"type": "number"}, "end_seconds": map[string]string{"type": "number"}, "fps": map[string]string{"type": "number"}},
				"required":   []string{"start_seconds", "end_seconds", "fps"}}},
	}
	if next != "" {
		body["tool_choice"] = map[string]string{"type": "function", "name": next}
	}
	// An explicitly empty include still needs encrypted reasoning for replay.
	ensureEncryptedReasoningInclude(body)
	out, marshalErr := json.Marshal(body)
	if marshalErr != nil {
		return nil, nil, videoRequestError("cannot encode video history")
	}
	return out, v, nil
}

type videoInterval struct {
	Start float64 `json:"start_seconds"`
	End   float64 `json:"end_seconds"`
	FPS   float64 `json:"fps"`
}

func videoIntervalFrom(start, end, fps any) (videoInterval, bool) {
	a, aOK := start.(float64)
	b, bOK := end.(float64)
	f, fOK := fps.(float64)
	return videoInterval{a, b, f}, aOK && bOK && fOK && a >= 0 && b > a && b <= 36000 && f >= 0.01 && f <= 60 && math.Ceil((b-a)*f-1e-9) <= videoFrameLimit
}

func validVideoMetadata(meta map[string]any) bool {
	for _, key := range []string{"duration_seconds", "width", "height", "source_fps"} {
		if n, ok := meta[key].(float64); !ok || n <= 0 {
			return false
		}
	}
	_, ok := meta["has_audio"].(bool)
	return ok
}

// The caller sends the entire response.output plus its new results. Rebuild
// ordinary Codex tool pairs, preserving call IDs, encrypted reasoning and order.
func (v *codexClientVideo) replay(input []any) ([]any, string, *api.APIError) {
	out := make([]any, 0, len(input))
	next := videoMetadataFunction
	seen := make(map[string]bool)
	var pendingID, pendingType string
	var window videoInterval
	for _, it := range input {
		item, _ := it.(map[string]any)
		kind, _ := item["type"].(string)
		switch kind {
		case "video_metadata_call", "video_read_call", "video_metadata_call_output", "video_read_call_output":
		default:
			out = append(out, it)
			continue
		}
		id, _ := item["call_id"].(string)
		if strings.TrimSpace(id) == "" || item["execution"] != "client" || item["file_id"] != nil {
			return nil, "", videoRequestError("client video history requires execution=client and call_id")
		}
		if !strings.HasSuffix(kind, "_output") {
			if pendingID != "" || seen[id] || item["video_id"] != v.id {
				return nil, "", videoRequestError("expected a unique call_id and the original video_id")
			}
			seen[id] = true
			pendingID, pendingType = id, kind+"_output"
			name, args := videoMetadataFunction, "{}"
			if kind == "video_read_call" {
				frames, _ := item["frames"].(map[string]any)
				modes, _ := item["modalities"].([]any)
				var ok bool
				window, ok = videoIntervalFrom(item["start_seconds"], item["end_seconds"], frames["fps"])
				if !ok || len(modes) != 1 || modes[0] != "frames" {
					return nil, "", videoRequestError("expected a valid frame-only read of at most 12 frames")
				}
				b, _ := json.Marshal(window)
				name, args = videoReadFunction, string(b)
			}
			out = append(out, map[string]any{"type": "function_call", "name": name, "call_id": id, "arguments": args})
			continue
		}
		if id != pendingID || kind != pendingType {
			return nil, "", videoRequestError("video output does not match the preceding call type and call_id")
		}
		pendingID, pendingType = "", ""
		var text string
		var parts []any
		next = ""
		if diagnostic, ok := item["output"].(string); ok {
			text = diagnostic
		} else if kind == "video_metadata_call_output" {
			meta, ok := item["output"].(map[string]any)
			if !ok || !validVideoMetadata(meta) {
				return nil, "", videoRequestError("expected duration_seconds, width, height, source_fps and has_audio in the metadata output")
			}
			b, _ := json.Marshal(meta)
			text = string(b)
			next = videoReadFunction
		} else {
			result, _ := item["output"].(map[string]any)
			frames, _ := result["frames"].([]any)
			if len(frames) == 0 || len(frames) > videoFrameLimit || result["audio"] != nil {
				return nil, "", videoRequestError("expected 1 to 12 frames without audio")
			}
			last := -1.0
			for _, frame := range frames {
				f, _ := frame.(map[string]any)
				stamp, ok := f["timestamp_seconds"].(float64)
				url, _ := f["image_url"].(string)
				if !ok || stamp <= last || stamp < window.Start || stamp >= window.End || !(strings.HasPrefix(url, "data:image/jpeg;base64,") || strings.HasPrefix(url, "data:image/png;base64,")) {
					return nil, "", videoRequestError("expected inline JPEG/PNG frames in increasing timestamp order within the read interval")
				}
				last = stamp
				parts = append(parts, map[string]any{"type": "input_text", "text": fmt.Sprintf("Video frame at %g seconds:", stamp)}, map[string]any{"type": "input_image", "image_url": url})
			}
			text = fmt.Sprintf("%d timestamped video frames follow.", len(frames))
		}
		out = append(out, map[string]any{"type": "function_call_output", "call_id": id, "output": text})
		if len(parts) > 0 {
			out = append(out, map[string]any{"role": "user", "content": parts})
		}
	}
	if pendingID != "" {
		return nil, "", videoRequestError("missing video call output")
	}
	return out, next, nil
}

// project translates complete items as well as the nested terminal output.
// Function argument fragments are private to this single-tool bridge. An
// invalid call is never sent to the client for execution.
func (v *codexClientVideo) project(event string, data []byte) []byte {
	if v == nil {
		return data
	}
	typ := normalizedUpstreamSSEEventType(event, data)
	switch typ {
	case "response.function_call_arguments.delta", "response.function_call_arguments.done":
		return nil
	case "response.output_item.added", "response.output_item.done":
		item := gjson.GetBytes(data, "item")
		if item.Get("type").String() == "function_call" {
			call := v.clientCall(item, typ == "response.output_item.added")
			if call == nil {
				if typ == "response.output_item.done" {
					v.invalidCall = true
				}
				return nil
			}
			data, _ = sjson.SetBytes(data, "item", call)
		}
		return data
	}
	response := gjson.GetBytes(data, "response")
	if !response.IsObject() || typ == "response.failed" || typ == "error" {
		return data
	}
	if response.Get("tools").Exists() {
		data, _ = sjson.SetRawBytes(data, "response.tools", []byte(`[{"type":"video_read","execution":"client"}]`))
	}
	if response.Get("tool_choice").Exists() {
		data, _ = sjson.SetBytes(data, "response.tool_choice", "auto")
	}
	for i, item := range response.Get("output").Array() {
		if item.Get("type").String() != "function_call" {
			continue
		}
		call := v.clientCall(item, !isResponsesSuccessTerminalEvent(typ))
		if call == nil {
			v.invalidCall = true
			break
		}
		data, _ = sjson.SetBytes(data, fmt.Sprintf("response.output.%d", i), call)
	}
	if v.invalidCall && isResponsesSuccessTerminalEvent(typ) {
		data, _ = sjson.SetBytes(data, "type", "response.failed")
		data, _ = sjson.SetBytes(data, "response.status", "failed")
		data, _ = sjson.SetRawBytes(data, "response.output", []byte("[]"))
		data, _ = sjson.SetRawBytes(data, "response.error", []byte(`{"code":"server_error","message":"Invalid upstream video tool call"}`))
	}
	return data
}

func (v *codexClientVideo) clientCall(item gjson.Result, added bool) map[string]any {
	id := item.Get("call_id").String()
	if item.Get("call_id").Type != gjson.String || strings.TrimSpace(id) == "" {
		return nil
	}
	call := map[string]any{"call_id": id, "execution": "client", "video_id": v.id}
	switch item.Get("name").String() {
	case videoMetadataFunction:
		if !added && (!gjson.Valid(item.Get("arguments").String()) || !gjson.Parse(item.Get("arguments").String()).IsObject()) {
			return nil
		}
		call["type"] = "video_metadata_call"
		call["id"] = "vmc_" + id
	case videoReadFunction:
		call["type"] = "video_read_call"
		call["id"] = "vrc_" + id
		call["status"] = "in_progress"
		if added {
			return call
		}
		args := item.Get("arguments").String()
		if !gjson.Valid(args) {
			return nil
		}
		a := gjson.Parse(args)
		window, ok := videoIntervalFrom(a.Get("start_seconds").Value(), a.Get("end_seconds").Value(), a.Get("fps").Value())
		if !ok || (item.Get("status").Exists() && item.Get("status").String() != "completed") {
			return nil
		}
		call["status"] = "completed"
		call["start_seconds"] = window.Start
		call["end_seconds"] = window.End
		call["modalities"] = []string{"frames"}
		call["frames"] = map[string]float64{"fps": window.FPS}
	default:
		return nil
	}
	return call
}

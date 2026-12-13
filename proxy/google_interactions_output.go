package proxy

import (
	"encoding/json"
	"strings"

	"github.com/tidwall/gjson"
)

// Ordinary tools stream argument fragments immediately. A custom tool's
// freeform input is wrapped inside the JSON and decoded at step.stop.
type googleInteractionOutput struct {
	kind, id string
	index    int
	stopped  bool
	data     strings.Builder
	call     antigravityFunctionCall
	item     map[string]any
}

func (s *googleInteractionResponse) startStep(index int, raw gjson.Result) {
	if len(s.steps) >= 4096 || len(s.output) >= 4096 {
		s.invalid("too many Google Interactions steps")
		return
	}
	step := &googleInteractionOutput{kind: strings.Clone(raw.Get("type").Str), index: -1}
	s.steps[index] = step
	s.dirty = s.dirty || raw.Get("signature").Str != ""
	var parts gjson.Result
	switch step.kind {
	case "model_output":
		parts = raw.Get("content")
	case "thought":
		parts = raw.Get("summary")
	case "function_call":
		id, name := strings.Clone(raw.Get("id").Str), strings.Clone(raw.Get("name").Str)
		args := raw.Get("arguments")
		if strings.TrimSpace(id) == "" || strings.TrimSpace(name) == "" || s.callIDs[id] || (args.Exists() && !args.IsObject()) ||
			!s.reserve(len(id)+len(name)) {
			s.invalid("invalid Google Interactions function call")
			return
		}
		s.dirty = true
		s.pendingCalls++
		s.callIDs[id] = true
		step.id = "fc_ag_" + antigravityRandomHex(12)
		step.call = antigravityFunctionCall{
			ItemID: step.id, CallID: id, Name: name, Custom: s.customTools[name],
		}
		s.setSignature(step, raw.Get("signature").Str)
		s.openStep(step)
		// An empty object in step.start is a placeholder before deltas.
		if args.IsObject() && strings.TrimSpace(args.Raw[1:len(args.Raw)-1]) != "" {
			s.appendFragment(step, args.Raw)
		}
		return
	default:
		s.invalid("unsupported Google Interactions step type")
		return
	}
	if !parts.Exists() {
		return
	}
	if !parts.IsArray() {
		s.invalid("invalid Google Interactions content")
		return
	}
	parts.ForEach(func(_, part gjson.Result) bool {
		s.dirty = true
		if part.Get("type").Str != "text" || part.Get("text").Type != gjson.String {
			s.invalid("unsupported Google Interactions content")
			return false
		}
		s.appendFragment(step, part.Get("text").Str)
		return !s.terminal
	})
}

func (s *googleInteractionResponse) delta(step *googleInteractionOutput, delta gjson.Result) {
	var fragment gjson.Result
	switch delta.Get("type").Str {
	case "text":
		if step.kind == "model_output" {
			fragment = delta.Get("text")
		}
	case "thought_summary":
		if step.kind == "thought" && delta.Get("content.type").Str == "text" {
			fragment = delta.Get("content.text")
		}
	case "arguments_delta":
		if step.kind == "function_call" {
			fragment = delta.Get("arguments")
		}
	case "thought_signature":
		if sig := delta.Get("signature"); sig.Type == gjson.String {
			if step.kind == "function_call" {
				s.setSignature(step, sig.Str)
			}
			return
		}
	case "text_annotation_delta":
		if step.kind == "model_output" {
			return
		}
	}
	if fragment.Type != gjson.String {
		s.invalid("invalid or unsupported Google Interactions delta")
		return
	}
	s.appendFragment(step, fragment.Str)
}

func (s *googleInteractionResponse) reserve(n int) bool {
	if s.totalBytes+n > antigravityResponseBodyLimit {
		return false
	}
	s.totalBytes += n
	return true
}

func (s *googleInteractionResponse) setSignature(step *googleInteractionOutput, signature string) {
	if s.replay == nil {
		return
	}
	s.totalBytes -= len(step.call.signature)
	step.call.signature = ""
	if len(signature) <= antigravitySignatureLimit && s.reserve(len(signature)) {
		step.call.signature = strings.Clone(signature)
	}
}

func (s *googleInteractionResponse) openStep(step *googleInteractionOutput) {
	step.index = len(s.output)
	s.output = append(s.output, step)
	if step.index == s.nextOutputIndex {
		s.beginItem(step)
	}
}

func (s *googleInteractionResponse) beginItem(step *googleInteractionOutput) {
	switch step.kind {
	case "thought":
		step.id = "rs_ag_" + antigravityRandomHex(12)
		step.item = map[string]any{"id": step.id, "type": "reasoning", "summary": []any{}}
	case "model_output":
		step.id = "msg_ag_" + antigravityRandomHex(12)
		step.item = map[string]any{"id": step.id, "type": "message", "role": "assistant", "status": "in_progress", "content": []any{}}
	case "function_call":
		step.item = antigravityFunctionCallItem(step.call, "in_progress", "")
	}
	if !s.stream {
		return
	}
	s.enqueue("response.output_item.added", map[string]any{"output_index": step.index, "item": step.item})
	switch step.kind {
	case "thought":
		s.enqueue("response.reasoning_summary_part.added", step.fields("part", map[string]any{"type": "summary_text", "text": ""}))
	case "model_output":
		s.enqueue("response.content_part.added", step.fields("part", map[string]any{"type": "output_text", "text": "", "annotations": []any{}}))
	}
}

func (step *googleInteractionOutput) fields(key string, value any) map[string]any {
	fields := map[string]any{"item_id": step.id, "output_index": step.index, key: value}
	switch step.kind {
	case "thought":
		fields["summary_index"] = 0
	case "model_output":
		fields["content_index"] = 0
	case "function_call":
		fields["call_id"] = step.call.CallID
	}
	return fields
}

func (s *googleInteractionResponse) appendFragment(step *googleInteractionOutput, fragment string) {
	if fragment == "" || (step.kind == "thought" && !s.exposeThoughts) {
		return
	}
	if !s.reserve(len(fragment)) {
		s.invalid("Google Interactions output exceeded the size limit")
		return
	}
	if step.index < 0 {
		s.openStep(step)
	}
	step.data.WriteString(fragment)
	if step.index == s.nextOutputIndex {
		s.emitFragment(step, fragment)
	}
}

func (s *googleInteractionResponse) emitFragment(step *googleInteractionOutput, fragment string) {
	if !s.stream || step.call.Custom || fragment == "" {
		return
	}
	switch step.kind {
	case "thought":
		s.enqueue("response.reasoning_summary_text.delta", step.fields("delta", fragment))
	case "model_output":
		s.enqueue("response.output_text.delta", step.fields("delta", fragment))
	case "function_call":
		s.enqueue("response.function_call_arguments.delta", step.fields("delta", fragment))
	}
}

func (s *googleInteractionResponse) stopStep(step *googleInteractionOutput) {
	step.stopped = true
	if step.kind == "function_call" {
		s.dirty = true
		s.pendingCalls--
	}
	// Messages and Chat adapters consume one active item at a time. Hold
	// interleaved siblings until the preceding item finishes.
	for step.index == s.nextOutputIndex && step.stopped {
		s.finishItem(step)
		s.nextOutputIndex++
		if s.terminal || s.nextOutputIndex == len(s.output) {
			return
		}
		step = s.output[s.nextOutputIndex]
		s.beginItem(step)
		s.emitFragment(step, step.data.String())
	}
}

func (s *googleInteractionResponse) finishItem(step *googleInteractionOutput) {
	text := step.data.String()
	switch step.kind {
	case "thought":
		part := map[string]any{"type": "summary_text", "text": text}
		step.item["summary"] = []any{part}
		if s.stream {
			s.enqueue("response.reasoning_summary_text.done", step.fields("text", text))
			s.enqueue("response.reasoning_summary_part.done", step.fields("part", part))
		}
	case "model_output":
		s.text.WriteString(text)
		part := map[string]any{"type": "output_text", "text": text, "annotations": []any{}}
		step.item["status"], step.item["content"] = "completed", []any{part}
		if s.stream {
			s.enqueue("response.output_text.done", step.fields("text", text))
			s.enqueue("response.content_part.done", step.fields("part", part))
		}
	case "function_call":
		if text == "" {
			text = "{}"
			s.appendFragment(step, text)
			if s.terminal {
				return
			}
		}
		if !json.Valid([]byte(text)) || !gjson.Parse(text).IsObject() {
			s.invalid("Google Interactions returned invalid tool arguments")
			return
		}
		step.call.Arguments = text
		s.functions = append(s.functions, step.call)
		step.item = antigravityFunctionCallItem(step.call, "completed", text)
		if s.stream && step.call.Custom {
			if step.item["input"] != "" {
				s.enqueue("response.custom_tool_call_input.delta", step.fields("delta", step.item["input"]))
			}
			s.enqueue("response.custom_tool_call_input.done", step.fields("input", step.item["input"]))
		} else if s.stream {
			s.enqueue("response.function_call_arguments.done", step.fields("arguments", text))
		}
	}
	if s.stream {
		s.enqueue("response.output_item.done", map[string]any{"output_index": step.index, "item": step.item})
	}
}

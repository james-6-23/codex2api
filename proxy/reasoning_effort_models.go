package proxy

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/codex2api/security"
)

type ReasoningEffortModel struct {
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

func ReasoningEffortModelAlias(model, effort string) string {
	model = strings.TrimSpace(model)
	effort = normalizeConfiguredReasoningEffort(effort, model)
	if model == "" || effort == "" {
		return ""
	}
	return fmt.Sprintf("%s(%s)", model, effort)
}

func NormalizeReasoningEffortModelsJSON(value string, supportedModels []string) (string, error) {
	entries, err := parseReasoningEffortModelEntries(value, supportedModels, true)
	if err != nil {
		return "", err
	}
	if len(entries) == 0 {
		return "[]", nil
	}
	body, err := json.Marshal(entries)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func parseReasoningEffortModelEntries(value string, supportedModels []string, strict bool) ([]ReasoningEffortModel, error) {
	value = strings.TrimSpace(value)
	if value == "" || value == "[]" {
		return nil, nil
	}

	var raw []ReasoningEffortModel
	dec := json.NewDecoder(strings.NewReader(value))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		if strict {
			return nil, fmt.Errorf("reasoning_effort_models 必须是 JSON 数组: %w", err)
		}
		return nil, nil
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if strict {
			if err == nil {
				return nil, fmt.Errorf("reasoning_effort_models 只能包含一个 JSON 数组")
			}
			return nil, fmt.Errorf("reasoning_effort_models JSON 无效: %w", err)
		}
		return nil, nil
	}

	entries := make([]ReasoningEffortModel, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for i, entry := range raw {
		model := normalizeReasoningEffortBaseModel(entry.Model, supportedModels)
		effort := normalizeConfiguredReasoningEffort(entry.Effort, model)
		if model == "" || effort == "" {
			if strict {
				return nil, fmt.Errorf("reasoning_effort_models[%d] 需要非空 model 和该模型支持的推理强度", i)
			}
			continue
		}
		alias := ReasoningEffortModelAlias(model, effort)
		key := strings.ToLower(alias)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		entries = append(entries, ReasoningEffortModel{Model: model, Effort: effort})
	}
	return entries, nil
}

func normalizeReasoningEffortBaseModel(model string, supportedModels []string) string {
	model = strings.TrimSpace(model)
	if model == "" {
		return ""
	}
	canonical := canonicalizeCodexModel(model, supportedModels)
	if err := security.ValidateModelName(canonical); err != nil {
		return ""
	}
	if canonical != "" {
		return canonical
	}
	return strings.ToLower(model)
}

// normalizeConfiguredReasoningEffort 归一化设置里配置的思考强度档位。
// max 仅 gpt-5.6 起的模型放行,旧模型配置 max 会被钳到 xhigh(上游不接受)。
func normalizeConfiguredReasoningEffort(effort, model string) string {
	if isGPT63AstraModel(model) && !isGPT63FixedReasoningEffort(strings.ToLower(strings.TrimSpace(effort))) {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "none", "minimal", "low", "medium", "high", "xhigh", "ultra":
		return strings.ToLower(strings.TrimSpace(effort))
	case "max":
		if modelSupportsMaxReasoningEffort(model) {
			return "max"
		}
		return "xhigh"
	default:
		return ""
	}
}

// A fixed-effort suffix selects the underlying model before key checks and
// account selection. Keep the date on pinned requests and never reinterpret
// an explicitly declared relay ID or another model's suffix.
func astra63EffortAlias(model string, supported []string) (ReasoningEffortModel, bool) {
	id := strings.ToLower(strings.TrimSpace(model))
	if !strings.HasPrefix(id, astra63Model+"-") {
		return ReasoningEffortModel{}, false
	}
	dash := strings.LastIndexByte(id, '-')
	base, effort := id[:dash], id[dash+1:]
	if !(isGPT63FixedReasoningEffort(effort) || effort == "minimal" || effort == "none") || !isGPT63AstraModel(base) || strings.HasSuffix(base, compactOpenAIModelSuffix) || modelIDInList(id, supported) || !modelIDInList(base, supported) {
		return ReasoningEffortModel{}, false
	}
	return ReasoningEffortModel{Model: base, Effort: effort}, true
}

func resolveReasoningEffortModelAlias(model string, settingsJSON string, supportedModels []string) (ReasoningEffortModel, bool) {
	model = strings.TrimSpace(model)
	if model == "" {
		return ReasoningEffortModel{}, false
	}
	if entry, ok := astra63EffortAlias(model, supportedModels); ok {
		return entry, true
	}
	entries, _ := parseReasoningEffortModelEntries(settingsJSON, supportedModels, false)
	for _, entry := range entries {
		if strings.EqualFold(model, ReasoningEffortModelAlias(entry.Model, entry.Effort)) {
			return entry, true
		}
	}
	return ReasoningEffortModel{}, false
}

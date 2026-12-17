package proxy

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/codex2api/api"
	"github.com/codex2api/auth"
	"github.com/codex2api/database"
)

// An empty choice supplies no selectable level. It must still participate in
// the intersection if the key can route this model to that account.
type modelReasoningChoice struct {
	limits       api.ModelTokenLimits
	levels       []api.ModelReasoningLevel
	defaultLevel string
}

func commonModelReasoning(choices []modelReasoningChoice) ([]api.ModelReasoningLevel, string) {
	if len(choices) == 0 {
		return nil, ""
	}
	levels, defaultLevel := choices[0].levels, choices[0].defaultLevel
	for _, choice := range choices[1:] {
		if len(levels) == 0 || len(choice.levels) == 0 {
			return nil, ""
		}
		levels = intersectCapabilityList(levels, choice.levels, func(level api.ModelReasoningLevel) string {
			return level.Effort
		})
		if defaultLevel != choice.defaultLevel {
			defaultLevel = ""
		}
	}
	if !slices.ContainsFunc(levels, func(level api.ModelReasoningLevel) bool { return level.Effort == defaultLevel }) {
		defaultLevel = ""
	}
	return levels, defaultLevel
}

func accountModelReasoning(account *auth.Account, effectiveModel, target string, snapshots map[int64]database.ModelCapabilitySnapshot) modelReasoningChoice {
	if account.IsGrokAPI() {
		return grokModelReasoning(account, effectiveModel, target)
	}
	if account.IsRelayStyle() {
		return modelReasoningChoice{}
	}
	snapshot, ok := snapshots[account.ID()]
	if !ok || snapshot.CredentialGeneration != account.GetCredentialGeneration() {
		return modelReasoningChoice{}
	}
	levels, defaultLevel := snapshot.ReasoningDeclaration(target)
	choice := codexModelReasoning(effectiveModel, levels, defaultLevel)
	choice.limits = codexTokenLimits(snapshot.Models[strings.ToLower(strings.TrimSpace(target))])
	return choice
}

func codexTokenLimits(fields map[string]json.RawMessage) api.ModelTokenLimits {
	number := func(key string) int64 {
		var n int64
		if json.Unmarshal(fields[key], &n) != nil || n <= 0 || n > 100_000_000 {
			return 0
		}
		return n
	}
	limits := api.ModelTokenLimits{ContextWindow: number("context_window"), MaxContextWindow: number("max_context_window"), MaxOutputTokens: number("max_output_tokens")}
	if limits.MaxContextWindow > 0 && limits.ContextWindow > limits.MaxContextWindow {
		limits.ContextWindow = 0
		limits.MaxContextWindow = 0
	}
	return limits
}

// Unknown limits are zero. Taking the minimum suppresses a field unless
// every eligible route has a validated value for it.
func commonTokenLimits(choices []modelReasoningChoice) api.ModelTokenLimits {
	if len(choices) == 0 {
		return api.ModelTokenLimits{}
	}
	out := choices[0].limits
	for _, c := range choices[1:] {
		out.ContextWindow = min(out.ContextWindow, c.limits.ContextWindow)
		out.MaxContextWindow = min(out.MaxContextWindow, c.limits.MaxContextWindow)
		out.MaxOutputTokens = min(out.MaxOutputTokens, c.limits.MaxOutputTokens)
	}
	return out
}

func codexModelReasoning(model string, levels, defaultLevel json.RawMessage) modelReasoningChoice {
	var entries []json.RawMessage
	if !validCodexCapability("list", levels) || json.Unmarshal(levels, &entries) != nil {
		return modelReasoningChoice{}
	}
	var choice modelReasoningChoice
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		var level api.ModelReasoningLevel
		if json.Unmarshal(entry, &level.Effort) != nil && json.Unmarshal(entry, &level) != nil {
			continue
		}
		level.Effort = strings.ToLower(strings.TrimSpace(level.Effort))
		if isGPT63AstraModel(model) && !isGPT63FixedReasoningEffort(level.Effort) {
			continue
		}
		if level.Effort == "" || seen[level.Effort] || normalizeReasoningEffortForModel(level.Effort, model) != level.Effort {
			continue
		}
		if !validCapabilityListString(level.Description) {
			level.Description = level.Effort
		}
		seen[level.Effort] = true
		choice.levels = append(choice.levels, level)
	}
	var value string
	if json.Unmarshal(defaultLevel, &value) == nil {
		choice.defaultLevel = strings.ToLower(strings.TrimSpace(value))
	}
	return choice
}

func grokModelReasoning(account *auth.Account, effectiveModel, target string) modelReasoningChoice {
	now := time.Now()
	route, ok := account.GetGrokModelRoute(target, auth.GrokProtocolResponses, now)
	if wire := auth.GrokWireModelID(target); !ok && wire != target {
		route, ok = account.GetGrokModelRoute(wire, auth.GrokProtocolResponses, now)
	}
	if !ok {
		return modelReasoningChoice{}
	}
	// The executor can fall back to another model's menu or a version heuristic.
	// Only this target's own wire-level declaration is evidence for discovery.
	choice := modelReasoningChoice{defaultLevel: strings.ToLower(strings.TrimSpace(route.DefaultReasoningEffort))}
	for _, effort := range auth.NormalizeGrokReasoningMenu(route.ReasoningEfforts) {
		// A Chat request bridged to another Grok protocol normalizes effort
		// before applying the account's target mapping.
		if route.Protocol != auth.GrokProtocolChatCompletions && normalizeReasoningEffortForModel(effort, effectiveModel) != effort {
			continue
		}
		choice.levels = append(choice.levels, api.ModelReasoningLevel{Effort: effort, Description: effort})
	}
	return choice
}

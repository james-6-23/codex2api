package proxy

import (
	"slices"
	"strings"

	"github.com/codex2api/api"
	"github.com/codex2api/auth"
)

// Group only the choices already admitted by account and key permissions.
// Both public list formats use this projection; routing retains fixed aliases.
func antigravityModelChoiceGroups(models []api.Model) (map[string]string, map[string][]string) {
	visible := make(map[string]bool, len(models))
	for _, model := range models {
		visible[strings.ToLower(strings.TrimSpace(model.ID))] = true
	}
	return antigravityChoiceGroupsForVariants(func(alias string) bool { return visible[alias] })
}

func antigravityChoiceGroupsForVariants(visible func(string) bool) (map[string]string, map[string][]string) {
	fold := make(map[string]string)
	levels := make(map[string][]string)
	for _, logical := range antigravityLogicalCompatibilityCatalog {
		for _, variant := range logical.variants {
			alias := logical.id + "-" + variant.level
			if visible(alias) {
				fold[alias] = logical.id
				levels[logical.id] = append(levels[logical.id], variant.level)
			}
		}
	}
	return fold, levels
}

func antigravityModelChoiceDefaultLevel(model string, available []string) string {
	// Gemini 4 families default to high, but a scoped key may only allow lower tiers.
	// Keep the existing default selection for older model families.
	if strings.HasPrefix(strings.ToLower(model), "gemini-4-") {
		if logical, ok := antigravityLogicalCompatibilityModel(model); ok {
			for _, level := range available {
				if level == logical.defaultReasoningLevel {
					return level
				}
			}
		}
	}
	if len(available) > 0 {
		return available[0]
	}
	return "none"
}

func collapseAntigravityModelChoices(models []api.Model) []api.Model {
	return collapseScopedAntigravityModelChoices(models, nil)
}

// Both model list formats use the same scoped evidence. A fixed tier from a
// different provider must not become a variant just because its name matches.
func addAntigravityDynamicChoices(fold map[string]string, levels map[string][]string, records map[string]*scopedModelRecord) map[string][]string {
	dynamic := antigravityDynamicChoices(records)
	for base, available := range dynamic {
		levels[base] = available
		for _, level := range available {
			fold[base+"-"+level] = base
		}
	}
	return dynamic
}

func collapseScopedAntigravityModelChoices(models []api.Model, records map[string]*scopedModelRecord) []api.Model {
	var fold map[string]string
	var levels map[string][]string
	if records == nil {
		// The legacy global catalog does not retain account provenance.
		fold, levels = antigravityModelChoiceGroups(models)
	} else {
		fold, levels = antigravityChoiceGroupsForVariants(func(alias string) bool {
			record := records[alias]
			return record != nil && record.backing&modelBackingAntigravity != 0
		})
	}
	dynamic := addAntigravityDynamicChoices(fold, levels, records)
	result := make([]api.Model, 0, len(models))
	seen := make(map[string]bool, len(models))
	for _, model := range models {
		if base, ok := fold[strings.ToLower(model.ID)]; ok {
			model.ID = base
		}
		key := strings.ToLower(model.ID)
		if seen[key] {
			continue
		}
		seen[key] = true
		if available := levels[key]; len(available) > 0 {
			defaultLevel := antigravityModelChoiceDefaultLevel(key, available)
			if dynamic[key] != nil {
				defaultLevel = antigravityDynamicDefault(available)
			} else if records != nil {
				available, defaultLevel = scopedAntigravityEfforts(key, available, defaultLevel, records)
			}
			model.DefaultReasoningLevel = defaultLevel
			model.SupportedReasoningLevels = nil
			for _, effort := range available {
				model.SupportedReasoningLevels = append(model.SupportedReasoningLevels, api.ModelReasoningLevel{Effort: effort, Description: "Antigravity " + effort + " reasoning"})
			}
		}
		result = append(result, model)
	}
	// Folding only the Antigravity variants can move a base behind a relay's
	// independent, unfurled tier (for example relay -high and Antigravity -low).
	if records != nil && len(fold) > 0 {
		slices.SortStableFunc(result, func(a, b api.Model) int {
			return strings.Compare(strings.ToLower(a.ID), strings.ToLower(b.ID))
		})
	}
	return result
}

func scopedAntigravityEfforts(model string, levels []string, defaultLevel string, records map[string]*scopedModelRecord) ([]string, string) {
	// The base or a folded tier can also dispatch to another provider. An
	// Antigravity variant only proves the capability of the Antigravity route.
	mixed := func(id string) bool {
		record := records[id]
		return record != nil && (record.backing != modelBackingAntigravity || record.alias || record.mixedReasoningRoutes)
	}
	if mixed(model) {
		return nil, ""
	}
	for _, effort := range levels {
		if mixed(model + "-" + effort) {
			return nil, ""
		}
	}

	redirect, found := antigravityRedirectedModel(model, nil)
	if !found {
		return levels, defaultLevel
	}
	redirectLevel := strings.TrimPrefix(redirect, model+"-")
	if !slices.Contains(levels, redirectLevel) {
		// The key cannot use the configured default. A forced redirect also
		// prevents the client from selecting any of its usual eligible tiers.
		if auth.AntigravityRedirectOverridesEffort() {
			return nil, ""
		}
		return levels, ""
	}
	if auth.AntigravityRedirectOverridesEffort() {
		return []string{redirectLevel}, redirectLevel
	}
	return levels, redirectLevel
}

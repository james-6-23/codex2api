package auth

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
)

// AntigravityCatalogModel records capability hints independently of quota
// observations. In particular, a missing quotaInfo must not become a zero.
type AntigravityCatalogModel struct {
	ModelID          string          `json:"model_id"`
	DisplayName      string          `json:"display_name,omitempty"`
	SupportsImages   *bool           `json:"supports_images,omitempty"`
	SupportsThinking *bool           `json:"supports_thinking,omitempty"`
	ThinkingBudget   *int            `json:"thinking_budget,omitempty"`
	Recommended      *bool           `json:"recommended,omitempty"`
	MaxTokens        *int            `json:"max_tokens,omitempty"`
	MaxOutputTokens  *int            `json:"max_output_tokens,omitempty"`
	SupportedMIMEs   map[string]bool `json:"supported_mime_types,omitempty"`
	// An explicit group suppresses display-name inference even when the
	// provider did not include this particular suffix in its list.
	GroupDeclared bool   `json:"group_declared,omitempty"`
	ThinkingLevel string `json:"thinking_level,omitempty"`
}

type AntigravityEffortGroup struct {
	ModelID     string
	DisplayName string
	Levels      []string
}

func (q *AntigravityQuotaSnapshot) copyCatalog(src AntigravityQuotaSnapshot) {
	q.CatalogModelIDs = src.CatalogModelIDs
	q.CatalogModels = src.CatalogModels
	q.InternalModelIDs = src.InternalModelIDs
	q.Models = src.Models
	q.ModelForwardingRules = src.ModelForwardingRules
}

var antigravityCatalogLevels = [...]string{"low", "medium", "high", "xhigh"}

// Only accept the fetchAvailableModels shape confirmed by CPA. Unknown
// optional fields cannot make the otherwise usable model list fail to load.
func antigravityDeclaredThinkingLevels(raw json.RawMessage) map[string]map[string]bool {
	groups := gjson.ParseBytes(raw)
	if !groups.IsObject() {
		return nil
	}
	out := make(map[string]map[string]bool)
	groups.ForEach(func(key, group gjson.Result) bool {
		base := key.String()
		if !validAntigravityDiscoveredModelID(base) {
			return true
		}
		levels := make(map[string]bool)
		out[base] = levels
		if declared := group.Get("supportedThinkingLevels"); declared.IsArray() {
			declared.ForEach(func(_, item gjson.Result) bool {
				level := strings.ToLower(item.Get("thinkingSuffix").String())
				if slices.Contains(antigravityCatalogLevels[:], level) {
					levels[level] = true
				}
				return true
			})
		}
		return true
	})
	return out
}

func antigravityTierID(id string) (base, level string, ok bool) {
	at := strings.LastIndexByte(id, '-')
	if at <= 0 || !validAntigravityDiscoveredModelID(id) || id != strings.ToLower(id) ||
		!slices.Contains(antigravityCatalogLevels[:], id[at+1:]) || AntigravityDisabledModel(id) {
		return "", "", false
	}
	return id[:at], id[at+1:], true
}

// AntigravityDisabledModel derives the placeholder status from the current
// ID. It must not outlive a later catalog replacing the disabled model.
func AntigravityDisabledModel(id string) bool {
	id = strings.TrimSpace(id)
	for _, part := range strings.FieldsFunc(id, func(r rune) bool { return r == '-' || r == '_' }) {
		if strings.EqualFold(part, "disabled") {
			return true
		}
	}
	return false
}

// This index is immutable after publication. Model metadata does not grant
// access: the active account model list and key permissions still apply.
type antigravityCatalogIndex struct {
	internal map[string]bool
	models   map[string]AntigravityCatalogModel
	groups   []AntigravityEffortGroup
	efforts  map[string]string // base or wire ID -> base ID
}

func (q AntigravityQuotaSnapshot) catalogIndex() *antigravityCatalogIndex {
	idx := &antigravityCatalogIndex{
		internal: make(map[string]bool, len(q.InternalModelIDs)),
		models:   make(map[string]AntigravityCatalogModel, len(q.CatalogModels)),
	}
	for _, id := range q.InternalModelIDs {
		idx.internal[strings.ToLower(strings.TrimSpace(id))] = true
	}
	// Old snapshots kept metadata only for models with quotaInfo.
	for _, m := range q.Models {
		idx.models[strings.ToLower(strings.TrimSpace(m.ModelID))] = AntigravityCatalogModel{
			ModelID: m.ModelID, DisplayName: m.DisplayName,
			SupportsImages: m.SupportsImages, SupportsThinking: m.SupportsThinking,
			ThinkingBudget: m.ThinkingBudget, Recommended: m.Recommended,
			MaxTokens: m.MaxTokens, MaxOutputTokens: m.MaxOutputTokens, SupportedMIMEs: m.SupportedMIMEs,
		}
	}
	for _, m := range q.CatalogModels {
		idx.models[strings.ToLower(m.ModelID)] = m
	}
	for _, id := range q.CatalogModelIDs {
		if _, ok := idx.models[strings.ToLower(id)]; !ok {
			idx.models[strings.ToLower(id)] = AntigravityCatalogModel{ModelID: id}
		}
	}
	idx.buildGroups()
	return idx
}

func (idx *antigravityCatalogIndex) buildGroups() {
	type candidate struct {
		declared bool
		name     string
		conflict bool
		levels   map[string]bool
	}
	bases := make(map[string]*candidate)
	for id, m := range idx.models {
		base, level, ok := antigravityTierID(m.ModelID)
		if !ok || idx.internal[id] || (m.SupportsThinking != nil && !*m.SupportsThinking) {
			continue
		}
		if _, exists := idx.models[strings.ToLower(base)]; exists {
			continue // Never replace a real base model with an inferred alias.
		}
		name := strings.TrimSpace(m.DisplayName)
		suffix := " (" + level + ")"
		matched := strings.HasSuffix(strings.ToLower(name), suffix) && len(name) > len(suffix)
		if matched {
			name = strings.TrimSpace(name[:len(name)-len(suffix)])
		}
		declared := m.GroupDeclared || m.ThinkingLevel != ""
		if declared {
			if m.ThinkingLevel != level {
				continue
			}
		} else if !matched || name == "" {
			continue
		}
		group := bases[base]
		// If a persisted catalog contains both kinds of evidence, only
		// explicitly declared members may participate in this group.
		if group == nil || (declared && !group.declared) {
			group = &candidate{declared: declared, name: name, levels: make(map[string]bool)}
			bases[base] = group
		}
		if group.declared && !declared {
			continue
		}
		if group.name != name {
			group.conflict = true
		}
		group.levels[level] = true
	}
	for _, base := range slices.Sorted(maps.Keys(bases)) {
		group := bases[base]
		if len(group.levels) < 2 || (group.conflict && !group.declared) {
			continue
		}
		name := group.name
		if name == "" || group.conflict {
			name = base
		}
		result := AntigravityEffortGroup{ModelID: base, DisplayName: name}
		if idx.efforts == nil {
			idx.efforts = make(map[string]string)
		}
		idx.efforts[base] = base
		for _, level := range antigravityCatalogLevels {
			if group.levels[level] {
				result.Levels = append(result.Levels, level)
				idx.efforts[base+"-"+level] = base
			}
		}
		idx.groups = append(idx.groups, result)
	}
}

// EffortGroups returns validated groups from a durable or freshly fetched snapshot.
func (q AntigravityQuotaSnapshot) EffortGroups() []AntigravityEffortGroup {
	return q.catalogIndex().groups
}

var emptyAntigravityCatalog = &antigravityCatalogIndex{}

func (a *Account) antigravityCatalogLocked() *antigravityCatalogIndex {
	if a.antigravityCatalog != nil {
		return a.antigravityCatalog
	}
	// Standalone accounts may be constructed directly from a snapshot.
	q := &a.AntigravityQuota
	if len(q.CatalogModels)+len(q.Models)+len(q.CatalogModelIDs)+len(q.InternalModelIDs) == 0 {
		return emptyAntigravityCatalog
	}
	return q.catalogIndex()
}

// AntigravityEffortGroups returns a copy. The caller projects the groups
// onto the models visible to the current account and downstream key.
func (a *Account) AntigravityEffortGroups() []AntigravityEffortGroup {
	if a == nil {
		return nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if !a.isAntigravityAPILocked() || strings.TrimSpace(a.APIKey) != "" {
		return nil
	}
	groups := slices.Clone(a.antigravityCatalogLocked().groups)
	for i := range groups {
		groups[i].Levels = slices.Clone(groups[i].Levels)
	}
	return groups
}

func (a *Account) antigravityEffortBase(id string) string {
	if a == nil {
		return ""
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if !a.isAntigravityAPILocked() || strings.TrimSpace(a.APIKey) != "" {
		return ""
	}
	return a.antigravityCatalogLocked().efforts[id]
}

// HasAntigravityEffortModel checks for either a base model or a fixed tier
// in a confirmed group. It does not authorize a request for that model.
func (a *Account) HasAntigravityEffortModel(modelID string) bool {
	return a.antigravityEffortBase(strings.ToLower(strings.TrimSpace(modelID))) != ""
}

// AntigravityModelEffort looks up one wire tier without scanning the catalog.
func (a *Account) AntigravityModelEffort(modelID string) (baseID, level string, ok bool) {
	id := strings.ToLower(strings.TrimSpace(modelID))
	base := a.antigravityEffortBase(id)
	if base == "" || base == id {
		return "", "", false
	}
	return base, id[len(base)+1:], true
}

// AntigravityCatalogModel returns detached capabilities, including those of
// models with no quota information. Internal models are never exposed.
func (a *Account) AntigravityCatalogModel(modelID string) (AntigravityCatalogModel, bool) {
	if a == nil {
		return AntigravityCatalogModel{}, false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	idx := a.antigravityCatalogLocked()
	id := strings.ToLower(strings.TrimSpace(modelID))
	m, ok := idx.models[id]
	if !ok || idx.internal[id] || !a.isAntigravityAPILocked() || strings.TrimSpace(a.APIKey) != "" {
		return AntigravityCatalogModel{}, false
	}
	m.SupportsImages = cloneBoolPtr(m.SupportsImages)
	m.SupportsThinking = cloneBoolPtr(m.SupportsThinking)
	m.ThinkingBudget = cloneIntPtr(m.ThinkingBudget)
	m.Recommended = cloneBoolPtr(m.Recommended)
	m.MaxTokens = cloneIntPtr(m.MaxTokens)
	m.MaxOutputTokens = cloneIntPtr(m.MaxOutputTokens)
	m.SupportedMIMEs = maps.Clone(m.SupportedMIMEs)
	return m, true
}

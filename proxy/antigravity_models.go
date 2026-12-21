package proxy

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/codex2api/api"
	"github.com/codex2api/auth"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func (h *Handler) antigravityAcceptedModels() []string {
	ids := antigravityAcceptedModelIDs()
	if h != nil && h.store != nil {
		for _, account := range h.store.Accounts() {
			if account.IsAntigravityAPI() && account.AntigravityDispatchEnabled() {
				ids = append(ids, antigravityPublicModelsForAccount(account)...)
			}
		}
	}
	return ids
}

type antigravityReasoningVariant struct {
	level          string
	wireModel      string
	thinkingBudget int
}

type antigravityPublicModelDefinition struct {
	id                    string
	wireModel             string
	reasoningLevels       []string
	defaultReasoningLevel string
	variants              []antigravityReasoningVariant
}

// antigravityPublicModelCatalog is the exact fixed-tier surface advertised to
// downstream clients. The native Codex manifest folds known variants into one
// base model with separate reasoning controls; these IDs remain callable.
var antigravityPublicModelCatalog = []antigravityPublicModelDefinition{
	{
		id: "gemini-3.6-flash-low", wireModel: "gemini-3.6-flash-low",
		variants: []antigravityReasoningVariant{{level: "low", wireModel: "gemini-3.6-flash-low", thinkingBudget: 4096}},
	},
	{id: "gemini-3.6-flash-medium", wireModel: "gemini-3.6-flash-medium", variants: []antigravityReasoningVariant{{level: "medium", wireModel: "gemini-3.6-flash-medium", thinkingBudget: 8192}}},
	{id: "gemini-3.6-flash-high", wireModel: "gemini-3.6-flash-high", variants: []antigravityReasoningVariant{{level: "high", wireModel: "gemini-3.6-flash-high", thinkingBudget: 24576}}},
	{id: "gemini-3.7-flash-low", wireModel: "gemini-3.7-flash-tiered", variants: []antigravityReasoningVariant{{level: "low", wireModel: "gemini-3.7-flash-tiered", thinkingBudget: 4096}}},
	{id: "gemini-3.7-flash-medium", wireModel: "gemini-3.7-flash-tiered", variants: []antigravityReasoningVariant{{level: "medium", wireModel: "gemini-3.7-flash-tiered", thinkingBudget: 8192}}},
	{id: "gemini-3.7-flash-high", wireModel: "gemini-3.7-flash-tiered", variants: []antigravityReasoningVariant{{level: "high", wireModel: "gemini-3.7-flash-tiered", thinkingBudget: 24576}}},
	{id: "gemini-3.8-flash-low", wireModel: "gemini-3.8-flash-tiered", variants: []antigravityReasoningVariant{{level: "low", wireModel: "gemini-3.8-flash-tiered"}}},
	{id: "gemini-3.8-flash-medium", wireModel: "gemini-3.8-flash-tiered", variants: []antigravityReasoningVariant{{level: "medium", wireModel: "gemini-3.8-flash-tiered"}}},
	{id: "gemini-3.8-flash-high", wireModel: "gemini-3.8-flash-tiered", variants: []antigravityReasoningVariant{{level: "high", wireModel: "gemini-3.8-flash-tiered"}}},
	// Argon exposes named thinking levels on one discovered upstream backing.
	// The low/medium IDs are gateway choices, not additional upstream models.
	{id: "gemini-4-argon-low", wireModel: "gemini-4-argon-high", variants: []antigravityReasoningVariant{{level: "low", wireModel: "gemini-4-argon-high"}}},
	{id: "gemini-4-argon-medium", wireModel: "gemini-4-argon-high", variants: []antigravityReasoningVariant{{level: "medium", wireModel: "gemini-4-argon-high"}}},
	{id: "gemini-4-argon-high", wireModel: "gemini-4-argon-high", variants: []antigravityReasoningVariant{{level: "high", wireModel: "gemini-4-argon-high"}}},
	// Neon, Carbon and Hydrogen list one backing per tier, but the backing ID
	// alone does not set the depth: each request also names its thinkingLevel.
	{id: "gemini-4-neon-low", wireModel: "gemini-4-neon-low", variants: []antigravityReasoningVariant{{level: "low", wireModel: "gemini-4-neon-low"}}},
	{id: "gemini-4-neon-medium", wireModel: "gemini-4-neon-medium", variants: []antigravityReasoningVariant{{level: "medium", wireModel: "gemini-4-neon-medium"}}},
	{id: "gemini-4-neon-high", wireModel: "gemini-4-neon-high", variants: []antigravityReasoningVariant{{level: "high", wireModel: "gemini-4-neon-high"}}},
	{id: "gemini-4-neon-xhigh", wireModel: "gemini-4-neon-xhigh", variants: []antigravityReasoningVariant{{level: "xhigh", wireModel: "gemini-4-neon-xhigh"}}},
	{id: "gemini-4-carbon-low", wireModel: "gemini-4-carbon-low", variants: []antigravityReasoningVariant{{level: "low", wireModel: "gemini-4-carbon-low"}}},
	{id: "gemini-4-carbon-medium", wireModel: "gemini-4-carbon-medium", variants: []antigravityReasoningVariant{{level: "medium", wireModel: "gemini-4-carbon-medium"}}},
	{id: "gemini-4-carbon-high", wireModel: "gemini-4-carbon-high", variants: []antigravityReasoningVariant{{level: "high", wireModel: "gemini-4-carbon-high"}}},
	{id: "gemini-4-hydrogen-low", wireModel: "gemini-4-hydrogen-low", variants: []antigravityReasoningVariant{{level: "low", wireModel: "gemini-4-hydrogen-low"}}},
	{id: "gemini-4-hydrogen-medium", wireModel: "gemini-4-hydrogen-medium", variants: []antigravityReasoningVariant{{level: "medium", wireModel: "gemini-4-hydrogen-medium"}}},
	{id: "gemini-4-hydrogen-high", wireModel: "gemini-4-hydrogen-high", variants: []antigravityReasoningVariant{{level: "high", wireModel: "gemini-4-hydrogen-high"}}},
	{id: "gemini-4-hydrogen-xhigh", wireModel: "gemini-4-hydrogen-xhigh", variants: []antigravityReasoningVariant{{level: "xhigh", wireModel: "gemini-4-hydrogen-xhigh"}}},
	{id: "gemini-3.1-pro-low", wireModel: "gemini-3.1-pro-low", variants: []antigravityReasoningVariant{{level: "low", wireModel: "gemini-3.1-pro-low", thinkingBudget: 1001}}},
	{id: "gemini-3.1-pro-high", wireModel: "gemini-pro-agent", variants: []antigravityReasoningVariant{{level: "high", wireModel: "gemini-pro-agent", thinkingBudget: 10001}}},
	// Claude 5.5 encodes effort in the model ID; each tier is its own backing and
	// carries no thinking budget. Accounts still on 4.6 do not list them.
	{id: "claude-opus-5-5-low", wireModel: "claude-opus-5-5-low", variants: []antigravityReasoningVariant{{level: "low", wireModel: "claude-opus-5-5-low"}}},
	{id: "claude-opus-5-5-medium", wireModel: "claude-opus-5-5-medium", variants: []antigravityReasoningVariant{{level: "medium", wireModel: "claude-opus-5-5-medium"}}},
	{id: "claude-opus-5-5-high", wireModel: "claude-opus-5-5-high", variants: []antigravityReasoningVariant{{level: "high", wireModel: "claude-opus-5-5-high"}}},
	{id: "claude-sonnet-5-5-low", wireModel: "claude-sonnet-5-5-low", variants: []antigravityReasoningVariant{{level: "low", wireModel: "claude-sonnet-5-5-low"}}},
	{id: "claude-sonnet-5-5-medium", wireModel: "claude-sonnet-5-5-medium", variants: []antigravityReasoningVariant{{level: "medium", wireModel: "claude-sonnet-5-5-medium"}}},
	{id: "claude-sonnet-5-5-high", wireModel: "claude-sonnet-5-5-high", variants: []antigravityReasoningVariant{{level: "high", wireModel: "claude-sonnet-5-5-high"}}},
	{id: "claude-opus-4-6-thinking", wireModel: "claude-opus-4-6-thinking"},
	{id: "claude-sonnet-4-6", wireModel: "claude-sonnet-4-6"},
	{id: "gpt-oss-120b-medium", wireModel: "gpt-oss-120b-medium"},
}

// antigravityLogicalCompatibilityCatalog keeps the former logical model names
// callable for existing clients and supplies the native Codex base model names.
var antigravityLogicalCompatibilityCatalog = []antigravityPublicModelDefinition{
	{id: "gemini-3.6-flash", defaultReasoningLevel: "medium", variants: []antigravityReasoningVariant{
		{level: "low", wireModel: "gemini-3.6-flash-low", thinkingBudget: 4096},
		{level: "medium", wireModel: "gemini-3.6-flash-medium", thinkingBudget: 8192},
		{level: "high", wireModel: "gemini-3.6-flash-high", thinkingBudget: 24576},
	}},
	{id: "gemini-3.7-flash", defaultReasoningLevel: "medium", variants: []antigravityReasoningVariant{
		{level: "low", wireModel: "gemini-3.7-flash-tiered", thinkingBudget: 4096},
		{level: "medium", wireModel: "gemini-3.7-flash-tiered", thinkingBudget: 8192},
		{level: "high", wireModel: "gemini-3.7-flash-tiered", thinkingBudget: 24576},
	}},
	{id: "gemini-3.8-flash", defaultReasoningLevel: "low", variants: []antigravityReasoningVariant{
		{level: "low", wireModel: "gemini-3.8-flash-tiered"},
		{level: "medium", wireModel: "gemini-3.8-flash-tiered"},
		{level: "high", wireModel: "gemini-3.8-flash-tiered"},
	}},
	{id: "gemini-4-argon", defaultReasoningLevel: "high", variants: []antigravityReasoningVariant{
		{level: "low", wireModel: "gemini-4-argon-high"},
		{level: "medium", wireModel: "gemini-4-argon-high"},
		{level: "high", wireModel: "gemini-4-argon-high"},
	}},
	{id: "gemini-4-neon", defaultReasoningLevel: "high", variants: []antigravityReasoningVariant{
		{level: "low", wireModel: "gemini-4-neon-low"},
		{level: "medium", wireModel: "gemini-4-neon-medium"},
		{level: "high", wireModel: "gemini-4-neon-high"},
		{level: "xhigh", wireModel: "gemini-4-neon-xhigh"},
	}},
	{id: "gemini-4-carbon", defaultReasoningLevel: "high", variants: []antigravityReasoningVariant{
		{level: "low", wireModel: "gemini-4-carbon-low"},
		{level: "medium", wireModel: "gemini-4-carbon-medium"},
		{level: "high", wireModel: "gemini-4-carbon-high"},
	}},
	{id: "gemini-4-hydrogen", defaultReasoningLevel: "high", variants: []antigravityReasoningVariant{
		{level: "low", wireModel: "gemini-4-hydrogen-low"},
		{level: "medium", wireModel: "gemini-4-hydrogen-medium"},
		{level: "high", wireModel: "gemini-4-hydrogen-high"},
		{level: "xhigh", wireModel: "gemini-4-hydrogen-xhigh"},
	}},
	{id: "gemini-3.1-pro", defaultReasoningLevel: "high", variants: []antigravityReasoningVariant{
		{level: "low", wireModel: "gemini-3.1-pro-low", thinkingBudget: 1001},
		{level: "high", wireModel: "gemini-pro-agent", thinkingBudget: 10001},
	}},
	{id: "claude-opus-5-5", defaultReasoningLevel: "high", variants: []antigravityReasoningVariant{
		{level: "low", wireModel: "claude-opus-5-5-low"},
		{level: "medium", wireModel: "claude-opus-5-5-medium"},
		{level: "high", wireModel: "claude-opus-5-5-high"},
	}},
	{id: "claude-sonnet-5-5", defaultReasoningLevel: "high", variants: []antigravityReasoningVariant{
		{level: "low", wireModel: "claude-sonnet-5-5-low"},
		{level: "medium", wireModel: "claude-sonnet-5-5-medium"},
		{level: "high", wireModel: "claude-sonnet-5-5-high"},
	}},
}

// antigravityRetiredModels are still listed by the upstream catalog but no
// longer serve requests: every Gemini 3.5 Flash backing answers with a plain
// "no longer available" text and no finish reason, and gemini-2.5-pro returns
// "No capacity available". Former public IDs are listed too so they can never
// re-enter through raw pass-through. They are neither published nor routed.
var antigravityRetiredModels = map[string]struct{}{
	"gemini-3.5-flash":           {},
	"gemini-3.5-flash-extra-low": {},
	"gemini-3.5-flash-low":       {},
	"gemini-3.5-flash-medium":    {},
	"gemini-3.5-flash-high":      {},
	"gemini-3-flash-agent":       {},
	"gemini-2.5-pro":             {},
}

// antigravityDelistedModels are Flash models the Antigravity model picker no
// longer offers on personal plans, although the Cloud Code catalog may still
// return them. The 2.5 IDs are old names for a Flash Lite backing. They are
// dropped from the lists built for OAuth accounts only: the definitions stay,
// because Google API-key accounts share them and still offer Flash.
var antigravityDelistedModels = map[string]struct{}{
	"gemini-3.8-flash":          {},
	"gemini-3.7-flash":          {},
	"gemini-3.6-flash":          {},
	"gemini-3.5-flash-lite":     {},
	"gemini-3.1-flash-lite":     {},
	"gemini-3-flash":            {},
	"gemini-2.5-flash":          {},
	"gemini-2.5-flash-lite":     {},
	"gemini-2.5-flash-thinking": {},
}

// antigravityDelistedModel also matches the fixed tiers of a delisted family.
func antigravityDelistedModel(model string) bool {
	name := strings.ToLower(strings.TrimSpace(model))
	if _, delisted := antigravityDelistedModels[name]; delisted {
		return true
	}
	at := strings.LastIndexByte(name, '-')
	if at <= 0 || !slices.Contains(antigravityDynamicLevels[:], name[at+1:]) {
		return false
	}
	_, delisted := antigravityDelistedModels[name[:at]]
	return delisted
}

func antigravityRetiredModel(model string) bool {
	_, retired := antigravityRetiredModels[strings.ToLower(strings.TrimSpace(model))]
	return retired
}

func antigravityPublicModel(model string) (antigravityPublicModelDefinition, bool) {
	name := strings.ToLower(strings.TrimSpace(model))
	if name == "" {
		return antigravityPublicModelDefinition{}, false
	}
	for _, definition := range antigravityPublicModelCatalog {
		if definition.id == name {
			return definition, true
		}
	}
	return antigravityPublicModelDefinition{}, false
}

func antigravityLogicalCompatibilityModel(model string) (antigravityPublicModelDefinition, bool) {
	name := strings.ToLower(strings.TrimSpace(model))
	for _, definition := range antigravityLogicalCompatibilityCatalog {
		if definition.id == name {
			return definition, true
		}
	}
	return antigravityPublicModelDefinition{}, false
}

// antigravityCompatibilityAlias is retained for internal/test compatibility
// with older callers that treated fixed-tier IDs as aliases. They are now
// first-class public IDs, but still resolve to the same fixed variant.
func antigravityCompatibilityAlias(model string) (antigravityReasoningVariant, bool) {
	definition, ok := antigravityPublicModel(model)
	if !ok || len(definition.variants) != 1 {
		return antigravityReasoningVariant{}, false
	}
	return definition.variants[0], true
}

func antigravityPublicModelIDs() []string {
	models := make([]string, 0, len(antigravityPublicModelCatalog))
	for _, definition := range antigravityPublicModelCatalog {
		models = append(models, definition.id)
	}
	return models
}

func antigravityAcceptedModelIDs() []string {
	models := antigravityPublicModelIDs()
	for _, definition := range antigravityLogicalCompatibilityCatalog {
		models = append(models, definition.id)
	}
	// An API-key account that still offers Flash adds it back through its own
	// published list.
	return slices.DeleteFunc(models, antigravityDelistedModel)
}

func antigravityPublicModelWireID(model string) (string, bool) {
	definition, ok := antigravityPublicModel(model)
	if !ok {
		if logical, logicalOK := antigravityLogicalCompatibilityModel(model); logicalOK {
			variant, variantOK := antigravityVariantForDefinition(logical, nil)
			return variant.wireModel, variantOK
		}
		return "", false
	}
	if definition.wireModel != "" {
		return definition.wireModel, true
	}
	variant, ok := antigravityVariantForDefinition(definition, nil)
	return variant.wireModel, ok
}

// AntigravityWireModelID returns the default backing for a logical model and
// the fixed backing for a compatibility alias.
func AntigravityWireModelID(model string) (string, bool) {
	return antigravityPublicModelWireID(model)
}

// AntigravityWireModelIDs returns every physical backing required to serve all
// advertised reasoning levels of a logical model. Admin persistence uses this
// to avoid creating an account that advertises tiers it cannot route.
func AntigravityWireModelIDs(model string) []string {
	definition, ok := antigravityPublicModel(model)
	if !ok {
		definition, ok = antigravityLogicalCompatibilityModel(model)
		if !ok {
			return nil
		}
	}
	if definition.wireModel != "" {
		return []string{definition.wireModel}
	}
	seen := make(map[string]struct{}, len(definition.variants))
	wires := make([]string, 0, len(definition.variants))
	for _, variant := range definition.variants {
		if _, exists := seen[variant.wireModel]; exists {
			continue
		}
		seen[variant.wireModel] = struct{}{}
		wires = append(wires, variant.wireModel)
	}
	return wires
}

// AntigravityPublishedModelIDs projects a synchronized raw/wire catalog into
// fixed-tier downstream model IDs. Multiple public tiers may intentionally use
// one wire model with different thinking budgets (Gemini 3.7).
func AntigravityPublishedModelIDs(rawModels []string) []string {
	return antigravityProjectedModelIDs(rawModels, false)
}

// AntigravityAdminModelIDs retains disabled catalog placeholders for management
// display and explicit connection tests without advertising them for dispatch.
func AntigravityAdminModelIDs(rawModels []string) []string {
	return antigravityProjectedModelIDs(rawModels, true)
}

// AntigravityDisabledModel derives availability from the latest provider ID,
// rather than storing a disabled flag that could outlive a catalog refresh.
func AntigravityDisabledModel(model string) bool {
	return auth.AntigravityDisabledModel(model)
}

func antigravityProjectedModelIDs(rawModels []string, includeDisabled bool) []string {
	available := make(map[string]struct{}, len(rawModels))
	for _, model := range rawModels {
		name := strings.ToLower(strings.TrimSpace(model))
		if name != "" {
			available[name] = struct{}{}
		}
	}
	models := make([]string, 0, len(antigravityPublicModelCatalog))
	for _, definition := range antigravityPublicModelCatalog {
		if antigravityDelistedModel(definition.id) {
			continue
		}
		wires := AntigravityWireModelIDs(definition.id)
		if len(wires) == 0 {
			continue
		}
		complete := true
		for _, wire := range wires {
			if _, ok := available[wire]; !ok {
				complete = false
				break
			}
		}
		if complete {
			models = append(models, definition.id)
		}
	}
	// Unrecognized models keep their actual upstream ID. Do not infer thinking
	// tiers, aliases, or modality support from a future version number.
	var discovered []string
	seenDiscovered := make(map[string]bool)
	for _, rawModel := range rawModels {
		model := strings.TrimSpace(rawModel)
		name := strings.ToLower(model)
		// The Argon logical name cannot substitute for its verified backing or
		// create a duplicate alongside the fixed tiers projected above.
		if name == "gemini-4-argon" {
			continue
		}
		// Provider-internal chat placeholders, IDE tab completions, and role
		// backings of a known base are not extra chat models.
		if name == "chat_20706" || name == "chat_23310" || strings.HasPrefix(name, "tab_") || antigravityRetiredModel(name) || antigravityRoleBacking(name, available) {
			continue
		}
		if antigravityDelistedModel(name) {
			continue
		}
		disabledPlaceholder := includeDisabled && AntigravityDisabledModel(model) &&
			len(model) <= 200 && !strings.ContainsAny(model, "\r\n\t ") && antigravityTextCompatibleModel(model)
		if !antigravityKnownWireModel(model) && (antigravityResponsesTextModel(model) || disabledPlaceholder) {
			if _, known := antigravityPublicModel(model); !known && !seenDiscovered[model] {
				discovered = append(discovered, model)
				seenDiscovered[model] = true
			}
		}
	}
	sort.Strings(discovered)
	models = append(models, discovered...)
	return models
}

// antigravityRoleBacking reports Antigravity's role backings: the
// tieredModelIds flash/pro slots (-tiered, -tiered-high, -tiered-xhigh) and
// the -sonar monitor model. The IDE never offers them as chat choices. The
// base counts as known when it is built in, or when the same catalog lists a
// regular tier for it, so families discovered at runtime are covered too. A
// role ID with no regular sibling stays visible as the only way to its model.
func antigravityRoleBacking(name string, available map[string]struct{}) bool {
	for _, marker := range []string{"-tiered", "-sonar"} {
		base, rest, found := strings.Cut(name, marker)
		if !found || (rest != "" && !strings.HasPrefix(rest, "-")) {
			continue
		}
		if _, known := antigravityLogicalCompatibilityModel(base); known {
			return true
		}
		for _, level := range antigravityDynamicLevels {
			if _, listed := available[base+"-"+level]; listed {
				return true
			}
		}
	}
	return false
}

func antigravityKnownWireModel(model string) bool {
	for _, definition := range antigravityPublicModelCatalog {
		for _, wire := range AntigravityWireModelIDs(definition.id) {
			if strings.EqualFold(model, wire) {
				return true
			}
		}
	}
	return false
}

// AntigravityAccountModelIDs projects the account's public choices without
// enabling customer dispatch. Admin tests can inspect an experimental key.
func AntigravityAccountModelIDs(account *auth.Account) []string {
	return antigravityPublicModelsForAccount(account)
}

func antigravityPublicModelsForAccount(account *auth.Account) []string {
	if account == nil {
		return nil
	}
	if account.AntigravityAuthKind() == auth.AntigravityAuthKindAPIKey {
		return googleInteractionsCatalogForAccount(account).publishedIDs()
	}
	return AntigravityPublishedModelIDs(account.AntigravityModels())
}

func antigravityAccountSupportsPublicModel(account *auth.Account, model string) bool {
	_, ok := antigravityResolvePublicModelForAccount(account, model)
	return ok
}

// antigravityResolvePublicModelForAccount accepts both logical models and old
// aliases, while requiring the physical backing(s) needed by that contract.
func antigravityResolvePublicModelForAccount(account *auth.Account, model string) (string, bool) {
	if account == nil {
		return "", false
	}
	if account.AntigravityAuthKind() == auth.AntigravityAuthKindAPIKey {
		wire, _, err := googleInteractionsCatalogForAccount(account).resolve(model, "")
		return wire, err == nil
	}
	if antigravityRetiredModel(model) {
		return "", false
	}
	wires := AntigravityWireModelIDs(model)
	if len(wires) == 0 {
		if !antigravityKnownWireModel(model) && antigravityResponsesTextModel(model) {
			for _, actual := range account.AntigravityModels() {
				if strings.EqualFold(strings.TrimSpace(actual), strings.TrimSpace(model)) {
					return strings.TrimSpace(actual), true
				}
			}
		}
		return "", false
	}
	available := make(map[string]struct{}, len(account.AntigravityModels()))
	for _, item := range account.AntigravityModels() {
		available[strings.ToLower(strings.TrimSpace(item))] = struct{}{}
	}
	for _, wire := range wires {
		if _, ok := available[wire]; !ok {
			return "", false
		}
	}
	defaultWire, ok := antigravityPublicModelWireID(model)
	return defaultWire, ok
}

// antigravityResponsesTextModel is a transport compatibility guard, not an
// advertising source. Raw backing IDs remain callable internally.
func antigravityResponsesTextModel(model string) bool {
	return !AntigravityDisabledModel(model) && antigravityTextCompatibleModel(model)
}

func antigravityTextCompatibleModel(model string) bool {
	name := strings.ToLower(strings.TrimSpace(model))
	if name == "" {
		return false
	}
	return !strings.HasPrefix(name, "imagen") &&
		!strings.Contains(name, "-image") &&
		!strings.Contains(name, "image-")
}

func antigravityCodexReasoningLevels(model string) []string {
	definition, ok := antigravityPublicModel(model)
	if !ok || len(definition.reasoningLevels) == 0 {
		return nil
	}
	return append([]string(nil), definition.reasoningLevels...)
}

func antigravityVariantForDefinition(definition antigravityPublicModelDefinition, reasoning map[string]any) (antigravityReasoningVariant, bool) {
	if len(definition.variants) == 0 {
		return antigravityReasoningVariant{}, false
	}
	if len(definition.variants) == 1 {
		return definition.variants[0], true
	}
	level := definition.defaultReasoningLevel
	if len(reasoning) > 0 {
		level = antigravityGeminiReasoningTier(reasoning)
		// Families with an xhigh tier keep xhigh/max/ultra there; others fold them into high.
		if level == "high" && lowerStringField(reasoning, "effort") != "high" {
			for _, variant := range definition.variants {
				if variant.level == "xhigh" {
					level = "xhigh"
				}
			}
		}
	}
	for _, variant := range definition.variants {
		if variant.level == level {
			return variant, true
		}
	}
	// Pro exposes only low/high; medium and unknown values use its documented
	// default rather than inventing a third tier.
	for _, variant := range definition.variants {
		if variant.level == definition.defaultReasoningLevel {
			return variant, true
		}
	}
	return antigravityReasoningVariant{}, false
}

func antigravityResolvedVariant(model string, reasoning map[string]any) (antigravityReasoningVariant, bool) {
	// A configured redirect turns a bare logical model into a fixed tier before
	// the usual effort-based selection; fixed tiers are never redirected.
	if target, ok := antigravityRedirectedModel(model, reasoning); ok {
		model = target
	}
	definition, ok := antigravityPublicModel(model)
	if !ok {
		definition, ok = antigravityLogicalCompatibilityModel(model)
		if !ok {
			return antigravityReasoningVariant{}, false
		}
	}
	return antigravityVariantForDefinition(definition, reasoning)
}

// AntigravityRedirectChoice describes one bare logical model and the fixed
// public tiers an operator may redirect it to.
type AntigravityRedirectChoice struct {
	Model        string   `json:"model"`
	DefaultLevel string   `json:"default_level"`
	Tiers        []string `json:"tiers"`
}

// AntigravityLogicalModelIDs returns the bare logical model IDs from
// antigravityLogicalCompatibilityCatalog (such as gemini-4-hydrogen). A
// delisted family is included only when published names one of its tiers,
// which happens for Google API-key accounts.
func AntigravityLogicalModelIDs(published []string) []string {
	ids := make([]string, 0, len(antigravityLogicalCompatibilityCatalog))
	for _, logical := range antigravityLogicalCompatibilityCatalog {
		if antigravityDelistedModel(logical.id) && !slices.ContainsFunc(logical.variants, func(variant antigravityReasoningVariant) bool {
			return slices.Contains(published, logical.id+"-"+variant.level)
		}) {
			continue
		}
		ids = append(ids, logical.id)
	}
	return ids
}

// AntigravityRedirectChoices lists every logical model that can carry a
// redirect, in catalog order, with its tier IDs (`<model>-<level>`). Delisted
// families appear only while a saved redirect still names them, so an operator
// can review or clear it.
func AntigravityRedirectChoices() []AntigravityRedirectChoice {
	choices := make([]AntigravityRedirectChoice, 0, len(antigravityLogicalCompatibilityCatalog))
	for _, logical := range antigravityLogicalCompatibilityCatalog {
		if antigravityDelistedModel(logical.id) && auth.AntigravityModelRedirect(logical.id) == "" {
			continue
		}
		tiers := make([]string, 0, len(logical.variants))
		for _, variant := range logical.variants {
			tier := logical.id + "-" + variant.level
			if _, ok := antigravityPublicModel(tier); ok {
				tiers = append(tiers, tier)
			}
		}
		choices = append(choices, AntigravityRedirectChoice{Model: logical.id, DefaultLevel: logical.defaultReasoningLevel, Tiers: tiers})
	}
	return choices
}

// ValidateAntigravityModelRedirects checks that every redirect maps a bare
// logical model to one of its own fixed tiers. Anything else (a tier as the
// key, a tier of a different model, a raw wire ID) is rejected so the
// settings page cannot persist a rule the adapter would silently ignore.
func ValidateAntigravityModelRedirects(redirects map[string]string) error {
	for model, target := range redirects {
		logical, ok := antigravityLogicalCompatibilityModel(model)
		if !ok {
			return fmt.Errorf("model %q is not a redirectable logical model", model)
		}
		valid := false
		for _, variant := range logical.variants {
			if strings.EqualFold(strings.TrimSpace(target), logical.id+"-"+variant.level) {
				valid = true
				break
			}
		}
		if !valid {
			return fmt.Errorf("model %q cannot be redirected to %q", model, target)
		}
	}
	return nil
}

// antigravityRedirectedModel resolves the configured fixed tier for a bare
// logical model. By default the redirect only fills in a missing
// reasoning.effort; with the override flag it also replaces an explicit one.
func antigravityRedirectedModel(model string, reasoning map[string]any) (string, bool) {
	logical, ok := antigravityLogicalCompatibilityModel(model)
	if !ok {
		return "", false
	}
	target := auth.AntigravityModelRedirect(logical.id)
	if target == "" {
		return "", false
	}
	if _, known := antigravityPublicModel(target); !known {
		return "", false
	}
	if lowerStringField(reasoning, "effort") != "" && !auth.AntigravityRedirectOverridesEffort() {
		return "", false
	}
	return target, true
}

// antigravityFoldLogicalModel rewrites a bare logical model in a Responses
// body into the fixed tier it will actually run as: the configured redirect
// first, otherwise the request's reasoning.effort (bare requests use the
// model's default tier, the same one the settings page shows). It returns the rewritten body and the tier ID, or an API error for an
// effort the model does not offer.
func antigravityFoldLogicalModel(rawBody []byte, requestModel string) ([]byte, string, *api.APIError) {
	return antigravityFoldLogicalModelWithEffort(rawBody, requestModel, gjson.GetBytes(rawBody, "reasoning.effort").String())
}

func antigravityFoldLogicalModelWithEffort(rawBody []byte, requestModel, effort string) ([]byte, string, *api.APIError) {
	logical, known := antigravityLogicalCompatibilityModel(requestModel)
	if !known {
		return rawBody, requestModel, nil
	}
	effort = strings.ToLower(strings.TrimSpace(effort))
	reasoning := map[string]any{}
	if effort != "" {
		reasoning["effort"] = effort
	}
	if target, ok := antigravityRedirectedModel(logical.id, reasoning); ok {
		rawBody, _ = sjson.SetBytes(rawBody, "model", target)
		return rawBody, target, nil
	}
	if effort == "" {
		effort = logical.defaultReasoningLevel
	}
	allowedEfforts := make([]string, 0, len(logical.variants))
	validEffort := false
	for _, option := range logical.variants {
		allowedEfforts = append(allowedEfforts, option.level)
		validEffort = validEffort || effort == option.level
	}
	if !validEffort {
		return rawBody, requestModel, api.NewAPIError(api.ErrCodeInvalidParameter, "Model "+logical.id+" supports reasoning.effort: "+strings.Join(allowedEfforts, ", "), api.ErrorTypeInvalidRequest)
	}
	variant, ok := antigravityVariantForDefinition(logical, map[string]any{"effort": effort})
	if !ok {
		return rawBody, requestModel, nil
	}
	mapped := logical.id + "-" + variant.level
	rawBody, _ = sjson.SetBytes(rawBody, "model", mapped)
	return rawBody, mapped, nil
}

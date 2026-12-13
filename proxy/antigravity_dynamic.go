package proxy

import (
	"slices"
	"strings"
	"time"

	"github.com/codex2api/api"
	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/codex2api/security"
	"github.com/gin-gonic/gin"
)

var antigravityDynamicLevels = [...]string{"low", "medium", "high", "xhigh"}

// Only published chat families can acquire a logical name. In particular,
// an IDE role backing, a retired alias or a known budget-based model must
// never acquire a second interpretation from its display label.
func antigravityCanGroup(base string) bool {
	if !strings.HasPrefix(base, "gemini-") && !strings.HasPrefix(base, "claude-") {
		return false
	}
	if _, known := antigravityLogicalCompatibilityModel(base); known {
		return false
	}
	if _, known := antigravityPublicModel(base); known {
		return false
	}
	return !antigravityRetiredModel(base) && !antigravityKnownWireModel(base) &&
		!strings.Contains(base, "-tiered") && !strings.Contains(base, "-sonar") &&
		antigravityResponsesTextModel(base) && security.ValidateModelName(base) == nil
}

// Group evidence belongs to one OAuth account. Do not synthesize a new
// family from suffixes seen on unrelated accounts. The active model list
// can further narrow a confirmed group, including down to a single tier.
func addAntigravityCatalogRecords(records map[string]*scopedModelRecord, account *auth.Account, models []string) {
	groups := make(map[string]auth.AntigravityEffortGroup)
	for _, group := range account.AntigravityEffortGroups() {
		if antigravityCanGroup(group.ModelID) {
			for _, level := range group.Levels {
				groups[group.ModelID+"-"+level] = group
			}
		}
	}
	native := account.AntigravityAuthKind() == auth.AntigravityAuthKindOAuth
	for _, id := range models {
		key := strings.ToLower(id)
		previous := records[key]
		seen := previous != nil && previous.backing&modelBackingAntigravity != 0
		addScopedModel(records, id, modelBackingAntigravity, time.Time{}, false)
		record := records[key]
		record.nativeGemini = record.nativeGemini || native
		group, ok := groups[id]
		if !ok || (seen && previous.dynamicBase != group.ModelID) {
			// A second route for this ID cannot prove the same grouping.
			record.dynamicBase = ""
			continue
		}
		contextWindow := 0
		if meta, found := account.AntigravityCatalogModel(id); found && meta.MaxTokens != nil && *meta.MaxTokens > 0 {
			contextWindow = *meta.MaxTokens
		}
		if seen {
			record.dynamicContext = min(record.dynamicContext, contextWindow)
			if record.dynamicName != group.DisplayName {
				record.dynamicName = group.ModelID
			}
			continue
		}
		record.dynamicBase = group.ModelID
		record.dynamicName = group.DisplayName
		record.dynamicLevel = strings.TrimPrefix(id, group.ModelID+"-")
		record.dynamicContext = contextWindow
	}
}

// Keep exact models and mapping rules authoritative. A dynamically admitted
// base must not grant access to a same-named model on a different channel.
func (h *Handler) checkAntigravityDynamicRoutes(records map[string]*scopedModelRecord, accounts []*auth.Account, row *database.APIKeyRow, now time.Time) {
	var rules []modelMappingRule
	var mappings []scopedAccountMapping
	prepared := false
	for id, r := range records {
		base := r.dynamicBase
		if base == "" {
			continue
		}
		if records[base] != nil || r.backing != modelBackingAntigravity || r.alias {
			r.dynamicBase = ""
			continue
		}
		if row.Limits.ResolveUpstreamChannel() == database.UpstreamChannelAntigravity {
			continue
		}
		if !prepared {
			prepared = true
			rules = append(parseModelMappingRules(h.store.GetCodexModelMapping()), parseModelMappingRules(h.store.GetModelMapping())...)
			for _, acc := range accounts {
				if acc == nil || !acc.IsRelayStyle() || acc.IsAntigravityAPI() || !h.accountVisibleToAPIKey(acc, row.ID, now) {
					continue
				}
				if local := parseModelMappingRules(acc.OpenAIResponsesModelMapping()); len(local) > 0 {
					mappings = append(mappings, scopedAccountMapping{local, accountModelMappingTargetModels(acc)})
				}
			}
		}
		for _, source := range []string{base, id} {
			if target, mapped := resolveModelMappingFromRules(source, rules, nil); mapped && !strings.EqualFold(source, target) {
				r.dynamicBase = ""
			}
		}
		for _, mapping := range mappings {
			if _, ok := mapping.resolve(base, id); ok {
				r.dynamicBase = ""
				break
			}
		}
	}
}

func antigravityDynamicChoices(records map[string]*scopedModelRecord) map[string][]string {
	groups := make(map[string][]string)
	for _, r := range records {
		if r.dynamicBase == "" || r.backing != modelBackingAntigravity || r.alias || r.mixedReasoningRoutes || records[r.dynamicBase] != nil {
			continue
		}
		groups[r.dynamicBase] = append(groups[r.dynamicBase], r.dynamicLevel)
	}
	for _, levels := range groups {
		slices.SortFunc(levels, func(a, b string) int {
			return slices.Index(antigravityDynamicLevels[:], a) - slices.Index(antigravityDynamicLevels[:], b)
		})
	}
	return groups
}

func antigravityDynamicDefault(levels []string) string {
	if slices.Contains(levels, "high") {
		return "high"
	}
	if len(levels) > 0 {
		return levels[0]
	}
	return ""
}

const dynamicAntigravityRouteKey = "codex2api_antigravity_tier"

type antigravityDynamicRoute struct {
	base  string
	level string
}

func (r antigravityDynamicRoute) id() string { return r.base + "-" + r.level }

func antigravityDynamicRequestBase(c *gin.Context, model string) string {
	if c != nil {
		if value, ok := c.Get(dynamicAntigravityRouteKey); ok {
			if route, ok := value.(antigravityDynamicRoute); ok && route.id() == model {
				return route.base
			}
		}
	}
	return ""
}

// Look up only a catalog-proven family. Suffixes alone never establish
// eligibility. The static catalog (including virtual levels) takes priority.
func (h *Handler) resolveAntigravityDynamicTier(c *gin.Context, model, effort string, catalog *ModelCatalog) (antigravityDynamicRoute, *api.APIError) {
	var route antigravityDynamicRoute
	name := strings.ToLower(strings.TrimSpace(model))
	channel := requestUpstreamChannel(c)
	if h == nil || h.store == nil || (channel != database.UpstreamChannelAuto && channel != database.UpstreamChannelAntigravity) || !antigravityCanGroup(name) {
		return route, nil
	}
	// Fixed tiers remain callable even if the account's selected models
	// expose only one member of an upstream group.
	if !slices.ContainsFunc(h.store.Accounts(), func(a *auth.Account) bool { return a.HasAntigravityEffortModel(name) }) {
		return route, nil
	}
	var row database.APIKeyRow
	if key := apiKeyRowFromContext(c); key != nil {
		row = *key
	} else if requestAPIKeyID(c) != 0 {
		// Never replace the scheduler policy with a partially loaded key.
		return route, nil
	}
	limits := row.Limits
	// Keep the actual model permission check at the ordinary enforcement
	// point. This distinguishes a denied tier (403) from a nonexistent one.
	row.Limits.ModelAllow = nil
	row.Limits.ModelDeny = nil
	records := h.collectScopedModelRecords(c.Request.Context(), &row, nil, nil, catalog)
	if fixed := records[name]; fixed != nil && fixed.dynamicBase != "" {
		route = antigravityDynamicRoute{fixed.dynamicBase, fixed.dynamicLevel}
	} else {
		levels := antigravityDynamicChoices(records)[name]
		if len(levels) == 0 {
			return route, nil
		}
		effort = strings.ToLower(strings.TrimSpace(effort))
		if effort == "" {
			visible := make([]string, 0, len(levels))
			for _, level := range levels {
				if checkAPIKeyModelWithBase(name+"-"+level, name, limits) == "" {
					visible = append(visible, level)
				}
			}
			// With no permitted tier the ordinary key check still returns 403.
			if len(visible) == 0 {
				visible = levels
			}
			effort = antigravityDynamicDefault(visible)
		}
		if !slices.Contains(levels, effort) {
			return route, api.NewAPIError(api.ErrCodeInvalidParameter, "Unsupported reasoning effort for model "+name, api.ErrorTypeInvalidRequest)
		}
		route = antigravityDynamicRoute{name, effort}
	}
	c.Set(dynamicAntigravityRouteKey, route)
	return route, nil
}

package proxy

import (
	"context"
	"slices"
	"strings"

	"github.com/codex2api/api"
	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

// These inputs are collected during ordinary model discovery, after the key's
// account, group, plan and channel gates. The Codex manifest does not use them.
type scopedReasoningRoutes struct {
	accounts      []*auth.Account
	catalog       ModelCatalog
	grokTargets   map[*auth.Account]map[string]struct{}
	nonSelectable map[string]bool

	registered      map[string]bool
	mappings        []modelMappingRule
	mappingTargets  []string
	accountMappings map[*auth.Account]scopedAccountMapping
	snapshots       map[int64]database.ModelCapabilitySnapshot
}

type scopedAccountMapping struct {
	rules   []modelMappingRule
	targets []string
}

func (m scopedAccountMapping) resolve(names ...string) (string, bool) {
	if len(m.rules) == 0 {
		return "", false
	}
	for _, name := range names {
		if mapped, ok := resolveAccountMappingFromRules(name, m.rules, m.targets); ok {
			return mapped, true
		}
	}
	return "", false
}

// For Grok, the catalog already enforced the account's model, protocol and
// billing gates. A channel-pinned key also restricts the effective model
// before any mapping of the client's original alias (see grokChannelAccountFilterWithGate).
func (m scopedAccountMapping) admitsGrok(targets map[string]struct{}, target, effective string, pinnedChannel bool) bool {
	if _, ok := targets[strings.ToLower(target)]; !ok {
		return false
	}
	if !pinnedChannel {
		return true
	}
	if mapped, ok := m.resolve(effective); ok {
		effective = mapped
	}
	_, ok := targets[strings.ToLower(effective)]
	return ok
}

func (h *Handler) scopedModelChoices(c *gin.Context, ctx context.Context, row *database.APIKeyRow) []api.Model {
	if row.ID == 0 {
		records := h.scopedModelRecords(ctx, row, nil)
		return collapseScopedAntigravityModelChoices(scopedModelsFromRecords(records), records)
	}

	var routes scopedReasoningRoutes
	records := h.collectScopedModelRecords(ctx, row, nil, &routes, nil)
	models := scopedModelsFromRecords(records)
	channel := row.Limits.ResolveUpstreamChannel()
	if len(models) == 0 || channel == database.UpstreamChannelAntigravity {
		return collapseScopedAntigravityModelChoices(models, records)
	}

	routes.prepare(h, ctx)
	// A logical Antigravity ID can be synthesized only after this pass. Include
	// the base as an account-mapping candidate even if only its tiers are listed.
	fold, _ := antigravityModelChoiceGroups(models)
	for i := range models {
		model := &models[i]
		id := model.ID
		record := records[strings.ToLower(id)]
		if routes.fixedModel(id) || record.backing&modelBackingClaude != 0 {
			continue
		}

		// Shared with the inference mapping rules. Fixed aliases are handled
		// above: their configured override does not expose a selectable ladder.
		effective, _ := resolveModelMappingFromRules(id, routes.mappings, routes.mappingTargets)
		if record.backing&modelBackingAntigravity != 0 && !strings.EqualFold(effective, id) {
			record.mixedReasoningRoutes = true
		}
		if routes.fixedModel(effective) || checkAPIKeyModel(effective, row.Limits) != "" {
			continue
		}
		sources := []string{id, effective}
		if base := fold[strings.ToLower(id)]; base != "" && record.backing&modelBackingAntigravity != 0 {
			sources = append(sources, base)
			// Chat can map the public base before resolving its fixed tier.
			mappedBase, ok := resolveModelMappingFromRules(base, routes.mappings, routes.mappingTargets)
			if ok && !strings.EqualFold(mappedBase, base) {
				record.mixedReasoningRoutes = true
			}
		}
		mapping := func(account *auth.Account) (string, bool) { return routes.accountMappings[account].resolve(sources...) }
		filter := accountFilterForResponsesModelResolver(effective, routes.registered[strings.ToLower(effective)], mapping, ignoreModelRateLimits)
		filter = h.applyUpstreamChannelFilterWithGate(c, effective, filter, ignoreModelRateLimits)
		var choices []modelReasoningChoice
		for _, account := range routes.accounts {
			target := effective
			if mapped, ok := mapping(account); ok {
				target = mapped
			}
			if targets, grok := routes.grokTargets[account]; grok {
				if !routes.accountMappings[account].admitsGrok(targets, target, effective, channel == database.UpstreamChannelGrok) {
					continue
				}
			} else if account.IsClaudeOAuth() || !filter(account) {
				continue
			}
			if record.backing&modelBackingAntigravity != 0 {
				if !account.IsAntigravityAPI() {
					record.mixedReasoningRoutes = true
				}
				continue
			}
			if routes.fixedModel(target) {
				choices = append(choices, modelReasoningChoice{})
				break
			}
			choice := accountModelReasoning(account, effective, target, routes.snapshots)
			choices = append(choices, choice)
			if len(choice.levels) == 0 && choice.limits == (api.ModelTokenLimits{}) {
				// Every candidate must declare the ladder. Looking at additional
				// accounts cannot restore one once a route is unknown.
				break
			}
		}
		model.ModelTokenLimits = commonTokenLimits(choices)
		model.SupportedReasoningLevels, model.DefaultReasoningLevel = commonModelReasoning(choices)
	}
	return collapseScopedAntigravityModelChoices(models, records)
}

func (routes *scopedReasoningRoutes) prepare(h *Handler, ctx context.Context) {
	var codexIDs []int64
	routes.accountMappings = make(map[*auth.Account]scopedAccountMapping)
	for _, account := range routes.accounts {
		if !account.IsRelayStyle() {
			codexIDs = append(codexIDs, account.ID())
		} else if rules := parseModelMappingRules(account.OpenAIResponsesModelMapping()); len(rules) > 0 {
			routes.accountMappings[account] = scopedAccountMapping{rules, accountModelMappingTargetModels(account)}
		}
	}
	if h.db != nil && len(codexIDs) > 0 {
		// Missing evidence leaves the affected rows unenriched. The model list
		// itself remains available even when the capability store is offline.
		routes.snapshots, _ = h.db.ListModelCapabilities(ctx, codexIDs)
	}

	routes.mappings = parseModelMappingRules(h.store.GetCodexModelMapping())
	routes.mappingTargets = routes.catalog.Models
	if len(routes.mappings) != 0 {
		// Inference resolves global mapping spelling against all registered
		// and account models. This determines the name, never its visibility.
		routes.mappingTargets = h.supportedModelIDsWithAccounts(slices.Clone(routes.mappingTargets))
	}
	routes.registered = make(map[string]bool, len(routes.catalog.Models))
	for _, id := range routes.catalog.Models {
		routes.registered[strings.ToLower(id)] = true
	}
	for _, model := range routes.catalog.Items {
		if isImageModelInfo(model) {
			routes.nonSelectable[strings.ToLower(model.ID)] = true
		}
	}
}

func (routes *scopedReasoningRoutes) fixedModel(id string) bool {
	id = strings.ToLower(id)
	_, program := auth.ParseDaybreakAlias(id)
	return program != "" || routes.nonSelectable[id] || isLiveModelName(id) || isMediaOnlyModel(id)
}

package auth

import (
	"maps"
	"slices"
	"sync/atomic"
)

// Accounts share an immutable map from their Store. Changing the rules does
// not rewrite account credentials, and a plan change takes effect on the next lookup.
type codexPlanModelPolicy struct {
	byPlan atomic.Value // map[string][]string
}

func (p *codexPlanModelPolicy) rules() map[string][]string {
	if p == nil {
		return nil
	}
	rules, _ := p.byPlan.Load().(map[string][]string)
	return rules
}

func (s *Store) SetCodexPlanModelAllowlists(rules map[string][]string) {
	normalized := make(map[string][]string, len(rules))
	for plan, models := range rules {
		plan = lowerTrimPlan(plan)
		models = NormalizeAccountModels(models)
		if plan != "" && len(models) > 0 {
			normalized[plan] = models
		}
	}
	if maps.EqualFunc(s.codexPlanModels.rules(), normalized, slices.Equal[[]string]) {
		return
	}
	s.codexPlanModels.byPlan.Store(normalized)
	s.notifySchedulerAvailability()
}

func (s *Store) GetCodexPlanModelAllowlists() map[string][]string {
	rules := s.codexPlanModels.rules()
	result := make(map[string][]string, len(rules))
	for plan, models := range rules {
		result[plan] = slices.Clone(models)
	}
	return result
}

func (s *Store) HasCodexPlanModelRules() bool {
	return s != nil && len(s.codexPlanModels.rules()) != 0
}

const (
	CodexModelAutoSyncOff  = "off"
	CodexModelAutoSyncFree = "free"
	CodexModelAutoSyncAll  = "all"
)

func ValidCodexModelAutoSyncMode(mode string) bool {
	return mode == CodexModelAutoSyncOff || mode == CodexModelAutoSyncFree || mode == CodexModelAutoSyncAll
}

func (s *Store) SetCodexModelAutoSyncMode(mode string) {
	if !ValidCodexModelAutoSyncMode(mode) {
		mode = CodexModelAutoSyncOff
	}
	s.codexModelAutoSyncMode.Store(mode)
}

func (s *Store) GetCodexModelAutoSyncMode() string {
	mode, ok := s.codexModelAutoSyncMode.Load().(string)
	if !ok {
		return CodexModelAutoSyncOff
	}
	return mode
}

func (s *Store) ShouldAutoSyncCodexModels(plan string) bool {
	mode := s.GetCodexModelAutoSyncMode()
	return mode == CodexModelAutoSyncAll || (mode == CodexModelAutoSyncFree && lowerTrimPlan(plan) == "free")
}

func (a *Account) effectiveCodexModelsLocked() []string {
	if len(a.Models) > 0 {
		return a.Models
	}
	models := a.codexPlanModels.rules()[lowerTrimPlan(a.PlanType)]
	if len(models) == 0 || a.isRelayStyleLocked() {
		return nil
	}
	return models
}

func (a *Account) HasCodexModelAllowlist() bool {
	if a == nil {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return len(a.effectiveCodexModelsLocked()) != 0
}

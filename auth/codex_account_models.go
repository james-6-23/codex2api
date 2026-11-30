package auth

import (
	"context"
	"slices"

	"github.com/codex2api/database"
)

// CodexModelObservation captures the account revision before fetching its manifest.
func (a *Account) CodexModelObservation() database.CodexAccountModelState {
	a.mu.RLock()
	defer a.mu.RUnlock()
	source := a.codexModelsSource
	if source == "" && len(a.Models) > 0 {
		source = database.CodexModelsManual
	}
	return database.CodexAccountModelState{Generation: a.CredentialGeneration, Revision: a.codexModelsRevision, Source: source}
}

func (s *Store) ApplyCodexAccountModelState(id int64, state database.CodexAccountModelState) {
	acc := s.FindByID(id)
	if acc == nil {
		return
	}
	acc.mu.Lock()
	if state.Generation != acc.CredentialGeneration || state.Revision < acc.codexModelsRevision ||
		(state.Revision == acc.codexModelsRevision && state.Source == acc.codexModelsSource && slices.Equal(state.Models, acc.Models)) {
		acc.mu.Unlock()
		return
	}
	acc.Models = slices.Clone(state.Models)
	acc.codexModelsSource, acc.codexModelsRevision = state.Source, state.Revision
	acc.mu.Unlock()
	s.notifySchedulerAvailability()
}

// Imports already fetch the manifest after identity reconciliation and usage sampling.
type codexModelWarmupContextKey struct{}

func WithScheduledCodexModelWarmup(ctx context.Context, id int64) context.Context {
	return context.WithValue(ctx, codexModelWarmupContextKey{}, id)
}

func (s *Store) SetCodexModelRefreshHook(fn func(*Account)) {
	s.usageProbeMu.Lock()
	defer s.usageProbeMu.Unlock()
	s.codexModelRefreshHook = fn
}

func (s *Store) scheduleModelsAfterCredentialRefresh(acc *Account, importID int64) {
	if acc.ID() == importID || !s.ShouldAutoSyncCodexModels(acc.GetPlanType()) {
		return
	}
	s.usageProbeMu.RLock()
	queue := s.codexModelRefreshHook
	s.usageProbeMu.RUnlock()
	if queue != nil {
		queue(acc)
	}
}

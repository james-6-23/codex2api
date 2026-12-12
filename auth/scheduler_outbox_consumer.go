package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/codex2api/database"
)

const (
	schedulerOutboxPollInterval = 250 * time.Millisecond
	schedulerOutboxBatchSize    = 500
	schedulerOutboxMaxBatches   = 4
	schedulerOutboxRetention    = 7 * 24 * time.Hour
	// schedulerOutboxHoleGrace bounds how long a watermark hole is re-polled.
	// BIGSERIAL ids are assigned at INSERT but become visible at COMMIT, so an
	// id can surface after the watermark passed it. The grace must cover the
	// longest realistic writing transaction (bulk imports run minutes); holes
	// left by rolled-back inserts simply expire.
	schedulerOutboxHoleGrace = 10 * time.Minute
	schedulerOutboxMaxHoles  = 10000
	// schedulerOutboxReconcileEvery is the belt-and-braces full reconcile: it
	// repairs anything the event stream missed (skipped hole past its grace, a
	// consumer bug) without putting scans back on the request path.
	schedulerOutboxReconcileEvery = 5 * time.Minute
	schedulerOutboxCleanupLoops   = 20
)

type schedulerOutboxKey struct {
	entityType string
	entityID   int64
}

// schedulerOutboxCursor is owned by the consumer goroutine; no locking.
type schedulerOutboxCursor struct {
	watermark int64
	holes     map[int64]time.Time // id -> re-poll deadline
}

// noteSchedulerOutboxHoles records ids in (watermark, lastID] absent from the
// batch so late-committing transactions are not skipped forever.
func (c *schedulerOutboxCursor) noteHoles(events []database.SchedulerOutboxEvent, now time.Time) {
	prev := c.watermark
	deadline := now.Add(schedulerOutboxHoleGrace)
	for _, event := range events {
		for id := prev + 1; id < event.ID; id++ {
			if len(c.holes) >= schedulerOutboxMaxHoles {
				return
			}
			c.holes[id] = deadline
		}
		prev = event.ID
	}
}

func (c *schedulerOutboxCursor) dueHoleIDs(now time.Time) []int64 {
	if len(c.holes) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(c.holes))
	for id, deadline := range c.holes {
		if now.After(deadline) {
			delete(c.holes, id)
			continue
		}
		ids = append(ids, id)
		if len(ids) >= schedulerOutboxBatchSize {
			break
		}
	}
	return ids
}

// startSchedulerOutboxConsumer starts after the initial account snapshot has
// loaded. startWatermark is captured before that load, so changes committed by
// another process during startup are replayed and cannot be lost.
func (s *Store) startSchedulerOutboxConsumer(startWatermark int64) {
	if s == nil || s.db == nil || !s.schedulerOutboxStarted.CompareAndSwap(false, true) {
		return
	}
	if s.schedulerMetrics != nil {
		s.schedulerMetrics.outboxWatermark.Store(startWatermark)
		s.schedulerMetrics.outboxHighWatermark.Store(startWatermark)
	}
	ctx := s.backgroundCtx
	if ctx == nil {
		ctx = context.Background()
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer s.schedulerOutboxStarted.Store(false)
		poll := time.NewTicker(schedulerOutboxPollInterval)
		cleanup := time.NewTicker(time.Hour)
		reconcile := time.NewTicker(schedulerOutboxReconcileEvery)
		defer poll.Stop()
		defer cleanup.Stop()
		defer reconcile.Stop()

		cursor := &schedulerOutboxCursor{watermark: startWatermark, holes: make(map[int64]time.Time)}
		errStreak := 0
		var retryNotBefore time.Time
		handle := func(err error) bool {
			if err == nil {
				errStreak = 0
				return true
			}
			if isSchedulerOutboxTerminalError(ctx, err) {
				return false
			}
			// 瞬时错误退避重试:错误连击越多,跳过的 poll tick 越多,封顶 5s。
			errStreak++
			backoff := time.Duration(min(errStreak, 20)) * schedulerOutboxPollInterval
			retryNotBefore = time.Now().Add(backoff)
			return true
		}

		// Do not wait one poll interval for mutations committed during startup.
		if !handle(s.consumeSchedulerOutbox(ctx, cursor)) {
			return
		}
		for {
			select {
			case <-poll.C:
				if time.Now().Before(retryNotBefore) {
					continue
				}
				if !handle(s.consumeSchedulerOutbox(ctx, cursor)) {
					return
				}
			case <-reconcile.C:
				// 事件流之外的兜底:低频全量对账修复任何被漏掉的状态。
				s.TriggerDispatchStateReconcileAsync()
			case <-cleanup.C:
				cutoff := time.Now().Add(-schedulerOutboxRetention)
				for i := 0; i < schedulerOutboxCleanupLoops; i++ {
					deleted, err := s.db.CleanupSchedulerOutboxThrough(ctx, cutoff, cursor.watermark, 10000)
					if err != nil {
						if isSchedulerOutboxTerminalError(ctx, err) {
							return
						}
						if !errors.Is(err, context.Canceled) {
							log.Printf("清理调度 outbox 失败: %v", err)
						}
						break
					}
					if deleted < 10000 {
						break
					}
				}
			case <-ctx.Done():
				return
			}
		}
	}()
}

func (s *Store) consumeSchedulerOutbox(ctx context.Context, cursor *schedulerOutboxCursor) error {
	if s == nil || s.db == nil || ctx.Err() != nil {
		return ctx.Err()
	}

	// Re-poll watermark holes first: late-committed events carry ids the
	// watermark already passed, so the regular id>watermark query misses them.
	if holeIDs := cursor.dueHoleIDs(time.Now()); len(holeIDs) > 0 {
		events, err := s.db.ListSchedulerOutboxEventsByIDs(ctx, holeIDs)
		if err != nil {
			s.recordSchedulerOutboxError(err)
			return err
		}
		if len(events) > 0 {
			if err := s.applySchedulerOutboxBatch(ctx, events); err != nil {
				return err
			}
			for _, event := range events {
				delete(cursor.holes, event.ID)
			}
			if s.schedulerMetrics != nil {
				s.schedulerMetrics.outboxEvents.Add(uint64(len(events)))
			}
		}
	}

	for batch := 0; batch < schedulerOutboxMaxBatches; batch++ {
		events, err := s.db.ListSchedulerOutboxEventsAfter(ctx, cursor.watermark, schedulerOutboxBatchSize)
		if err != nil {
			s.recordSchedulerOutboxError(err)
			return err
		}
		if len(events) == 0 {
			if s.schedulerMetrics != nil {
				s.schedulerMetrics.outboxHighWatermark.Store(cursor.watermark)
				s.schedulerMetrics.outboxLagNS.Store(0)
			}
			return nil
		}

		cursor.noteHoles(events, time.Now())
		if err := s.applySchedulerOutboxBatch(ctx, events); err != nil {
			return err
		}

		cursor.watermark = events[len(events)-1].ID
		if s.schedulerMetrics != nil {
			metrics := s.schedulerMetrics
			metrics.outboxWatermark.Store(cursor.watermark)
			metrics.outboxHighWatermark.Store(cursor.watermark)
			metrics.outboxEvents.Add(uint64(len(events)))
			metrics.outboxBatches.Add(1)
			metrics.outboxLastAppliedNS.Store(time.Now().UnixNano())
			if createdAt := events[len(events)-1].CreatedAt; !createdAt.IsZero() {
				lag := time.Since(createdAt)
				if lag < 0 {
					lag = 0
				}
				metrics.outboxLagNS.Store(int64(lag))
			}
		}
		if len(events) < schedulerOutboxBatchSize {
			return nil
		}
	}

	// A full drain was deliberately bounded. Expose the actual high watermark
	// so operators can see backlog while later ticks continue processing it.
	if high, err := s.db.SchedulerOutboxHighWatermark(ctx); err == nil && s.schedulerMetrics != nil {
		s.schedulerMetrics.outboxHighWatermark.Store(high)
	} else if err != nil {
		return err
	}
	return nil
}

func (s *Store) applySchedulerOutboxBatch(ctx context.Context, events []database.SchedulerOutboxEvent) error {
	// Collapse repeated changes to the same projection row within a batch.
	// Sorting by the last event id preserves dependency order between the
	// remaining distinct entities.
	latest := make(map[schedulerOutboxKey]database.SchedulerOutboxEvent, len(events))
	for _, event := range events {
		event.EntityType = strings.ToLower(strings.TrimSpace(event.EntityType))
		entityID := event.EntityID
		// Proxy and settings projections are reloaded as a whole. Multiple
		// row events in one poll therefore collapse to one reload instead of
		// repeating identical database work for every changed row.
		if event.EntityType == database.SchedulerEntityProxy || event.EntityType == database.SchedulerEntitySettings {
			entityID = 0
		}
		key := schedulerOutboxKey{entityType: event.EntityType, entityID: entityID}
		latest[key] = event
	}
	coalesced := make([]database.SchedulerOutboxEvent, 0, len(latest))
	for _, event := range latest {
		coalesced = append(coalesced, event)
	}
	sort.Slice(coalesced, func(i, j int) bool { return coalesced[i].ID < coalesced[j].ID })

	accountIDs := make([]int64, 0, len(coalesced))
	for _, event := range coalesced {
		if event.EntityType == database.SchedulerEntityAccount {
			accountIDs = append(accountIDs, event.EntityID)
			continue
		}
		if err := s.applySchedulerOutboxEvent(ctx, event); err != nil {
			wrapped := fmt.Errorf("event %d %s/%d: %w", event.ID, event.EntityType, event.EntityID, err)
			s.recordSchedulerOutboxError(wrapped)
			return wrapped
		}
	}
	// Account events are projections of final database state and can be
	// fetched together after group/settings changes have been applied. This
	// turns up to 500 * (account + cooldown + membership) base queries into
	// three bounded queries, which is essential during large cross-instance
	// imports. Provider-specific rich state is loaded only for providers that
	// need it.
	if err := s.reloadDispatchAccountsByIDs(ctx, accountIDs); err != nil {
		wrapped := fmt.Errorf("account projection batch through event %d: %w", events[len(events)-1].ID, err)
		s.recordSchedulerOutboxError(wrapped)
		return wrapped
	}
	return nil
}

// isSchedulerOutboxTerminalError intentionally treats almost nothing as
// terminal: the consumer is the only cross-instance propagation path for
// authorization-relevant state, so a transient timeout (e.g. ReloadProxyPool's
// internal 5s budget returning DeadlineExceeded) must never kill it. Terminal
// means our own context ended or the database handle is gone for good.
func isSchedulerOutboxTerminalError(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		return true
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "database is closed") || strings.Contains(message, "closed database")
}

func (s *Store) recordSchedulerOutboxError(err error) {
	if s != nil && s.schedulerMetrics != nil {
		s.schedulerMetrics.outboxErrors.Add(1)
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("同步调度 outbox 失败: %v", err)
	}
}

func (s *Store) applySchedulerOutboxEvent(ctx context.Context, event database.SchedulerOutboxEvent) error {
	switch strings.ToLower(strings.TrimSpace(event.EntityType)) {
	case database.SchedulerEntityAccount:
		return s.reloadDispatchAccountByID(ctx, event.EntityID)
	case database.SchedulerEntityAPIKey:
		return s.reloadAPIKeyRoutingByID(ctx, event.EntityID)
	case database.SchedulerEntityGroup:
		return s.reloadAccountGroupRoutingByID(ctx, event.EntityID)
	case database.SchedulerEntityProxy:
		return s.ReloadProxyPool()
	case database.SchedulerEntitySettings:
		settingsErr := s.reloadSchedulerSettings(ctx)
		// 同一张 system_settings 行上的 antigravity_config 只能经这条路径跨实例生效
		// （Spec §8.2）。两者互不依赖，任一失败都必须上报但不得吞掉另一个。
		return errors.Join(settingsErr, s.reloadAntigravityConfig(ctx))
	default:
		return nil
	}
}

func (s *Store) reloadDispatchAccountByID(ctx context.Context, accountID int64) error {
	return s.reloadDispatchAccountsByIDs(ctx, []int64{accountID})
}

func (s *Store) reloadDispatchAccountsByIDs(ctx context.Context, accountIDs []int64) error {
	if s == nil || s.db == nil || len(accountIDs) == 0 {
		return nil
	}
	seen := make(map[int64]struct{}, len(accountIDs))
	ids := make([]int64, 0, len(accountIDs))
	for _, accountID := range accountIDs {
		if accountID <= 0 {
			continue
		}
		if _, duplicate := seen[accountID]; duplicate {
			continue
		}
		seen[accountID] = struct{}{}
		ids = append(ids, accountID)
	}
	if len(ids) == 0 {
		return nil
	}

	var pauseErr error
	ctx, pauseErr = s.withIntelligencePauses(ctx)
	if pauseErr != nil {
		return pauseErr
	}
	rows, err := s.db.ListActiveByIDs(ctx, ids)
	if err != nil {
		return err
	}
	cooldownRows, err := s.db.ListActiveModelCooldownsForAccounts(ctx, ids)
	if err != nil {
		return err
	}
	memberships, err := s.db.ListAccountGroupMembershipsByAccountIDs(ctx, ids)
	if err != nil {
		return err
	}
	cooldownsByAccount := make(map[int64][]*database.AccountModelCooldownRow)
	for _, cooldown := range cooldownRows {
		cooldownsByAccount[cooldown.AccountID] = append(cooldownsByAccount[cooldown.AccountID], cooldown)
	}

	loaded := make(map[int64]struct{}, len(rows))
	removed := make([]int64, 0)
	added := make([]*Account, 0)
	for _, row := range rows {
		loaded[row.ID] = struct{}{}
		fresh := s.buildAccountFromRow(ctx, row, cooldownsByAccount)
		if fresh == nil {
			// A credential-less row must not remain dispatchable merely because
			// an older process still has its previous credentials in memory.
			if s.FindByID(row.ID) != nil {
				removed = append(removed, row.ID)
			}
			continue
		}
		fresh.mu.Lock()
		fresh.GroupIDs = cloneInt64Slice(memberships[row.ID])
		fresh.recomputeEffectiveAutoPause(s)
		fresh.recomputeEffectiveGroupBaseConcurrency(s)
		fresh.mu.Unlock()

		current := s.FindByID(row.ID)
		if current == nil {
			added = append(added, fresh)
			continue
		}
		s.applyPersistentAccountSnapshot(current, fresh, row.Enabled)
	}
	for _, accountID := range ids {
		if _, ok := loaded[accountID]; !ok && s.FindByID(accountID) != nil {
			removed = append(removed, accountID)
		}
	}
	if len(removed) > 0 {
		s.RemoveAccounts(removed)
	}
	if len(added) > 0 {
		s.AddAccounts(added)
	}
	return nil
}

func cloneBoolPtr(value *bool) *bool {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cloneStringPtr(value *string) *string {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cloneIntPtr(value *int) *int {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cloneModelCooldownMap(values map[string]ModelCooldown) map[string]ModelCooldown {
	if len(values) == 0 {
		return nil
	}
	copy := make(map[string]ModelCooldown, len(values))
	for key, value := range values {
		copy[key] = value
	}
	return copy
}

// applyPersistentAccountSnapshot updates only database-backed fields. Live
// request counters, EWMA/failure history, reservations, and mutexes remain on
// the existing object, so an outbox update cannot invalidate an in-flight
// request's Release call or reset runtime pressure.
func (s *Store) applyPersistentAccountSnapshot(dst, src *Account, enabled bool) {
	if s == nil || dst == nil || src == nil {
		return
	}

	dst.mu.Lock()
	identityChanged := dst.CredentialGeneration != src.CredentialGeneration
	// Routing sub-pools only need invalidation when membership-relevant fields
	// move; status/cooldown/usage churn stays live through the shared Account
	// pointers (retainUnavailable). Without this gate, every 429-driven
	// cooldown event would wipe the whole per-key cache each poll tick.
	routingChanged := dst.PlanType != src.PlanType ||
		dst.AntigravityPlanKey != src.AntigravityPlanKey ||
		dst.UpstreamType != src.UpstreamType ||
		dst.GrokLivePlan != src.GrokLivePlan ||
		!slices.Equal(dst.GroupIDs, src.GroupIDs) ||
		!slices.Equal(dst.AllowedAPIKeyIDs, src.AllowedAPIKeyIDs)
	dst.RefreshToken = src.RefreshToken
	dst.UpstreamRequestIDHeader = src.UpstreamRequestIDHeader
	dst.SessionToken = src.SessionToken
	dst.AccessToken = src.AccessToken
	dst.ExpiresAt = src.ExpiresAt
	dst.AccountID = src.AccountID
	dst.Email = src.Email
	dst.PlanType = src.PlanType
	dst.AntigravityPlanKey = src.AntigravityPlanKey
	dst.ProxyURL = src.ProxyURL
	dst.CustomHeaders = cloneStringMap(src.CustomHeaders)
	dst.UpstreamType = src.UpstreamType
	dst.BaseURL = src.BaseURL
	dst.APIKey = src.APIKey
	if src.CredentialGeneration > dst.CredentialGeneration || (src.CredentialGeneration == dst.CredentialGeneration && src.codexModelsRevision >= dst.codexModelsRevision) {
		dst.Models = cloneStringSlice(src.Models)
		dst.codexModelsSource, dst.codexModelsRevision = src.codexModelsSource, src.codexModelsRevision
	}
	dst.ModelMapping = src.ModelMapping
	dst.ResponsesIdentityMode = src.ResponsesIdentityMode
	dst.IgnoreDefaultTier = src.IgnoreDefaultTier
	dst.CodexClientMetadataMode = src.CodexClientMetadataMode
	dst.CodexPassthroughMode = src.CodexPassthroughMode
	dst.CodexFingerprintMode = src.CodexFingerprintMode
	dst.Timezone = src.Timezone
	dst.ClaudeFingerprintMode = src.ClaudeFingerprintMode
	dst.claudeSessionWindow = src.claudeSessionWindow
	dst.CodexAuthMode = src.CodexAuthMode
	dst.AgentRuntimeID = src.AgentRuntimeID
	dst.AgentPrivateKey = src.AgentPrivateKey
	dst.AgentTaskID = src.AgentTaskID
	dst.GrokClientID = src.GrokClientID
	dst.GrokTokenEndpoint = src.GrokTokenEndpoint
	dst.GrokOIDCIssuer = src.GrokOIDCIssuer
	dst.GrokPrincipalType = src.GrokPrincipalType
	dst.GrokPrincipalID = src.GrokPrincipalID
	dst.CredentialGeneration = src.CredentialGeneration
	dst.CredentialFamilyID = src.CredentialFamilyID
	dst.GrokLivePlan = src.GrokLivePlan
	dst.GrokLivePlanObservedAt = src.GrokLivePlanObservedAt
	dst.GrokLivePlanExpiresAt = src.GrokLivePlanExpiresAt
	dst.GrokLivePlanKnown = src.GrokLivePlanKnown
	dst.GrokDisplayPlan = src.GrokDisplayPlan
	dst.GrokDisplayPlanExpiresAt = src.GrokDisplayPlanExpiresAt
	dst.GrokAccessAllowed = cloneBoolPtr(src.GrokAccessAllowed)
	dst.GrokAccessExpiresAt = src.GrokAccessExpiresAt
	dst.GrokBillingExhausted = src.GrokBillingExhausted
	dst.GrokBillingExpiresAt = src.GrokBillingExpiresAt
	dst.GrokFactsGeneration = src.GrokFactsGeneration
	dst.grokRouting = src.grokRouting
	dst.grokRuntimeSink = s
	dst.grokRateLimit = src.grokRateLimit
	dst.grokFreeQuota = src.grokFreeQuota
	dst.Status = src.Status
	dst.CooldownUtil = src.CooldownUtil
	dst.CooldownReason = src.CooldownReason
	dst.ErrorMsg = src.ErrorMsg
	// A WS frame can update the runtime snapshot between two persisted
	// observations; the outbox row then still carries the older DB value. Do
	// not let that reload roll usage back unless the row is newer, or the
	// credential identity changed and usage belongs to a new account.
	useRuntime5h := identityChanged || !src.UsageUpdatedAt5h.Before(dst.UsageUpdatedAt5h)
	if useRuntime5h {
		dst.UsagePercent5h = src.UsagePercent5h
		dst.UsagePercent5hValid = src.UsagePercent5hValid
		dst.Reset5hAt = src.Reset5hAt
		dst.UsageUpdatedAt5h = src.UsageUpdatedAt5h
	}
	useRuntime7d := identityChanged || !src.UsageUpdatedAt.Before(dst.UsageUpdatedAt)
	if useRuntime7d {
		dst.UsagePercent7d = src.UsagePercent7d
		dst.UsagePercent7dValid = src.UsagePercent7dValid
		dst.Reset7dAt = src.Reset7dAt
		dst.Window7dSeconds = src.Window7dSeconds
		dst.UsageUpdatedAt = src.UsageUpdatedAt
	}
	if src.usageObservedAt.After(dst.usageObservedAt) {
		dst.usageObservedAt = src.usageObservedAt
	}
	dst.UsagePercentSpark = src.UsagePercentSpark
	dst.UsagePercentSparkValid = src.UsagePercentSparkValid
	dst.ResetSparkAt = src.ResetSparkAt
	dst.UsageUpdatedAtSpark = src.UsageUpdatedAtSpark
	dst.AutoPause5hThreshold = src.AutoPause5hThreshold
	dst.AutoPause7dThreshold = src.AutoPause7dThreshold
	dst.AutoPause5hDisabled = src.AutoPause5hDisabled
	dst.AutoPause7dDisabled = src.AutoPause7dDisabled
	dst.DispatchCountLimit = src.DispatchCountLimit
	dst.SchedulerPriority = src.SchedulerPriority
	dst.ScoreBiasOverride = cloneInt64Ptr(src.ScoreBiasOverride)
	dst.BaseConcurrencyOverride = cloneInt64Ptr(src.BaseConcurrencyOverride)
	dst.CreditEnabled = src.CreditEnabled
	dst.CreditSkipUsageWindow = src.CreditSkipUsageWindow
	dst.IgnoreUsageLimitStatusOverride = cloneBoolPtr(src.IgnoreUsageLimitStatusOverride)
	dst.SkipWarmTier = src.SkipWarmTier
	dst.KeepConcurrencyOnDegrade = src.KeepConcurrencyOnDegrade
	dst.AllowedAPIKeyIDs = cloneInt64Slice(src.AllowedAPIKeyIDs)
	dst.setAllowedAPIKeyIDsLocked(src.AllowedAPIKeyIDs)
	dst.Tags = cloneStringSlice(src.Tags)
	dst.GroupIDs = cloneInt64Slice(src.GroupIDs)
	dst.ModelCooldowns = cloneModelCooldownMap(src.ModelCooldowns)
	dst.ModelCooldownModeOverride = cloneStringPtr(src.ModelCooldownModeOverride)
	dst.ModelCooldownSecondsOverride = cloneIntPtr(src.ModelCooldownSecondsOverride)
	dst.ModelCooldownBackoffOverride = cloneBoolPtr(src.ModelCooldownBackoffOverride)
	dst.SubscriptionExpiresAt = src.SubscriptionExpiresAt
	// Antigravity 配额事实与失效纪元按 Spec §4.3 原位单调合并：只有事实和门禁派生键
	// 按 epoch/applied_seq 判定后更新，Account 指针、在途计数与请求绑定保持不变。
	dst.mergeAntigravityQuotaProjectionLocked(src, identityChanged)
	if identityChanged {
		dst.HealthTier = src.HealthTier
		dst.SuccessStreak = 0
		dst.FailureStreak = 0
		dst.PermanentRefreshFailures = 0
		dst.LastFailureKind = ""
	}
	dst.recomputeEffectiveIgnoreUsageLimitStatus(s.IgnoreUsageLimitStatus())
	dst.recomputeEffectiveGroupBaseConcurrency(s)
	dst.recomputeEffectiveAutoPause(s)
	dst.recomputeSchedulerLocked(s.maxConcurrency.Load())
	dst.mu.Unlock()

	if src.Locked != 0 {
		atomic.StoreInt32(&dst.Locked, 1)
	} else {
		atomic.StoreInt32(&dst.Locked, 0)
	}
	atomic.StoreInt32(&dst.IntelligencePaused, atomic.LoadInt32(&src.IntelligencePaused))
	if enabled {
		atomic.StoreInt32(&dst.DispatchPaused, 0)
	} else {
		atomic.StoreInt32(&dst.DispatchPaused, 1)
	}
	if routingChanged {
		s.invalidateRoutingSchedulers()
	}
	s.fastSchedulerUpdate(dst)
	s.notifySchedulerAvailability()
}

func (s *Store) reloadAPIKeyRoutingByID(ctx context.Context, apiKeyID int64) error {
	if apiKeyID <= 0 {
		return nil
	}
	row, err := s.db.GetAPIKeyByID(ctx, apiKeyID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	s.apiKeyGroupsMu.Lock()
	delete(s.apiKeyAllowedGroups, apiKeyID)
	delete(s.apiKeyAllowedGroupSets, apiKeyID)
	delete(s.apiKeyNoAffinityGroups, apiKeyID)
	delete(s.apiKeyNoAffinityGroupSets, apiKeyID)
	delete(s.apiKeyAllowedPlans, apiKeyID)
	delete(s.apiKeyAllowedPlanSets, apiKeyID)
	delete(s.apiKeyUpstreamChannels, apiKeyID)
	if row != nil {
		groups := normalizeAllowedGroupIDs(row.AllowedGroupIDs)
		if len(groups) > 0 {
			s.apiKeyAllowedGroups[apiKeyID] = cloneInt64Slice(groups)
			s.apiKeyAllowedGroupSets[apiKeyID] = int64Set(groups)
		}
		noAffinity := normalizeAllowedGroupIDs(row.Limits.NoAffinityGroupIDs)
		if len(noAffinity) > 0 {
			s.apiKeyNoAffinityGroups[apiKeyID] = cloneInt64Slice(noAffinity)
			s.apiKeyNoAffinityGroupSets[apiKeyID] = int64Set(noAffinity)
		}
		plans := normalizeAllowedPlans(row.Limits.PlanAllow)
		if len(plans) > 0 {
			s.apiKeyAllowedPlans[apiKeyID] = append([]string(nil), plans...)
			s.apiKeyAllowedPlanSets[apiKeyID] = stringSet(plans)
		}
		if channel := row.Limits.ResolveUpstreamChannel(); channel != "" {
			s.apiKeyUpstreamChannels[apiKeyID] = channel
		}
	}
	s.apiKeyGroupsMu.Unlock()
	// 全局索引的内容与 api_key 行无关(组/plan/渠道限制在取号时经
	// groupCheck 实时校验),这里只需丢弃按 key 缓存的子池。
	s.invalidateRoutingSchedulers()
	s.notifySchedulerAvailability()
	return nil
}

func (s *Store) reloadAccountGroupRoutingByID(ctx context.Context, groupID int64) error {
	if groupID <= 0 {
		return nil
	}
	groups, err := s.db.ListAccountGroups(ctx)
	if err != nil {
		return err
	}
	var found *database.AccountGroup
	for i := range groups {
		if groups[i].ID == groupID {
			found = &groups[i]
			break
		}
	}
	if found == nil {
		s.groupAutoPauseThresholds.Delete(groupID)
		s.groupBaseConcurrencyOverrides.Delete(groupID)
		s.groupProxyURLs.Delete(groupID)
		s.groupNames.Delete(groupID)
		return nil
	}
	if found.AutoPause5hThreshold > 0 || found.AutoPause7dThreshold > 0 {
		s.groupAutoPauseThresholds.Store(groupID, [2]float64{found.AutoPause5hThreshold, found.AutoPause7dThreshold})
	} else {
		s.groupAutoPauseThresholds.Delete(groupID)
	}
	if found.BaseConcurrencyOverride.Valid {
		s.groupBaseConcurrencyOverrides.Store(groupID, found.BaseConcurrencyOverride.Int64)
	} else {
		s.groupBaseConcurrencyOverrides.Delete(groupID)
	}
	s.SetGroupProxyURLs(groupID, found.ProxyURLs)
	s.groupNames.Store(groupID, strings.TrimSpace(found.Name))

	accountIDs, err := s.db.ListAccountIDsInGroups(ctx, []int64{groupID})
	if err != nil {
		return err
	}
	for _, accountID := range accountIDs {
		if acc := s.FindByID(accountID); acc != nil {
			acc.mu.Lock()
			acc.recomputeEffectiveGroupBaseConcurrency(s)
			acc.recomputeEffectiveAutoPause(s)
			acc.recomputeSchedulerLocked(s.maxConcurrency.Load())
			acc.mu.Unlock()
			s.fastSchedulerUpdate(acc)
		}
	}
	s.notifySchedulerAvailability()
	return nil
}

// reloadAntigravityConfig 从 DB 重新载入 antigravity_config 并按 revision 单调应用
// （Spec §8.2：跨实例的渠道设置只能通过这条路径生效）。
//
// revision 回退的检测与基线重建由 ApplyConfiguredAntigravitySettings 负责；这里额外
// 承担 Task 4 的回写义务：混布窗口的旧写侧会把整包覆盖成不含 quota_* 字段的形态，
// 而缺失即默认 true 会无痕掩盖止血开关，因此本机仍显式持有的字段必须以 CAS 合并回写。
func (s *Store) reloadAntigravityConfig(ctx context.Context) error {
	if s == nil || s.db == nil {
		return nil
	}
	raw, err := s.db.GetAntigravityConfigRaw(ctx)
	if err != nil {
		return err
	}
	next, err := ParseAntigravitySettings(raw)
	if err != nil {
		// 库里是不可解析的历史内容：保持本机已生效配置，等下一次合法写入。
		log.Printf("antigravity_config 解析失败，保持本机已生效配置: %v", err)
		return nil
	}
	// 本机仍显式持有但 DB 已丢失的 quota_* 字段先补回内存：缺失即默认 true 会当场
	// 掩盖止血开关，不能等回写事件绕一圈才恢复。
	lost := AntigravityQuotaFieldsLost(next, ConfiguredAntigravitySettings())
	if !lost.Empty() {
		next.QuotaRefreshEnabled = cloneOptionalBool(lost.QuotaRefreshEnabled)
		next.QuotaRefreshIntervalMinutes = cloneOptionalInt(lost.QuotaRefreshIntervalMinutes)
		next.QuotaGateEnabled = cloneOptionalBool(lost.QuotaGateEnabled)
	}
	if outcome := ApplyConfiguredAntigravitySettings(next); outcome == AntigravityApplyRevisionRollback && !lost.Empty() {
		if err := s.writeBackAntigravityConfig(ctx, raw, next); err != nil {
			log.Printf("antigravity_config quota_* 字段回写失败: %v", err)
		}
	}
	// 重定向与门禁止血开关可能已变化，唤醒本地调度器立即按新配置重新求值。
	s.notifySchedulerAvailability()
	// quota_refresh_enabled / interval 可能已变化：唤醒配额巡检调度器立即按新配置重算槽位。
	s.WakeAntigravityQuotaScheduler()
	return nil
}

// writeBackAntigravityQuotaFields 把本机仍显式持有但 DB 已丢失的 quota_* 字段以整
// JSON CAS 合并回 antigravity_config（与 admin 写侧同一把乐观锁）。revision 抬到
// max(DB, 本机已应用) + 1，保证回写既不会被自己的 consumer 拒旧，也不会让旧副本的
// 版本序列重新生效。CAS 未命中说明库已被更新的写入推进，交给下一轮事件收敛。
func (s *Store) writeBackAntigravityConfig(ctx context.Context, raw string, merged AntigravitySettings) error {
	revision := merged.ConfigRevision
	if local := AppliedAntigravityConfigRevision(); local > revision {
		revision = local
	}
	merged.ConfigRevision = revision + 1
	encoded, err := EncodeAntigravitySettings(merged)
	if err != nil {
		return err
	}
	applied, err := s.db.SaveAntigravityConfigCAS(ctx, raw, encoded)
	if err != nil {
		return err
	}
	if applied {
		log.Printf("antigravity_config_revision_rollback: DB 配置缺失本机仍生效的 quota_* 字段（疑似混布窗口旧版本整包覆盖），已以 CAS 基准合并回写 revision=%d", merged.ConfigRevision)
		raiseConfiguredAntigravityRevision(merged.ConfigRevision)
	}
	return nil
}

func (s *Store) reloadSchedulerSettings(ctx context.Context) error {
	settings, err := s.db.GetSchedulerRuntimeSettings(ctx)
	if err != nil || settings == nil {
		return err
	}
	s.SetCodexPlanModelAllowlists(settings.CodexPlanModelAllowlists)
	s.SetCodexModelAutoSyncMode(settings.CodexModelAutoSyncMode)
	if strings.TrimSpace(os.Getenv("CODEX_SCHEDULER_ENGINE")) == "" {
		s.SetSchedulerEngine(settings.SchedulerEngine)
	}
	return nil
}

package auth

import (
	"log"
	"math"
	"strings"
	"time"
)

// AntigravityCooldownRecheckAfter is how long a quota cooldown is kept even
// when the quota snapshot disagrees with it. Upstream can name a reset days
// away, so a longer cooldown is dropped after this if a newer snapshot shows
// quota again (a plan upgrade or an early reset). At worst, a snapshot that
// disagrees with the 429 costs one retry per period.
const AntigravityCooldownRecheckAfter = 30 * time.Minute

const antigravityQuotaFamilyCooldownPrefix = "antigravity:quota-family:"

// antigravityQuotaAvailableLocked reports whether a trusted snapshot taken
// after since shows usable quota in every window that applies to model. A
// missing, stale or unknown value is not evidence. The caller holds a.mu.
func (a *Account) antigravityQuotaAvailableLocked(model string, since, now time.Time) bool {
	snap := &a.AntigravityQuota
	if snap.SchemaVersion != 2 || snap.Forbidden || !antigravityQuotaGroupsMetaTrusted(snap, now) {
		return false
	}
	scope, known := antigravityQuotaScopeForModel(snap, model, true)
	if !known {
		return false
	}
	found := false
	for _, group := range snap.Groups {
		for _, bucket := range group.Buckets {
			if _, ok := NormalizeAntigravityWindow(bucket.Window); !ok || !scope(bucket) {
				continue
			}
			if !bucket.FractionPresent || bucket.RemainingFraction == nil || !bucket.ObservedAt.After(since) ||
				now.After(bucket.ObservedAt.Add(time.Duration(bucket.TTLSeconds)*time.Second)) {
				return false
			}
			if v := *bucket.RemainingFraction; math.IsNaN(v) || v < antigravityExpiryMinRemaining || v > 1 {
				return false
			}
			found = true
		}
	}
	return found
}

// releaseRecoveredAntigravityCooldowns drops long quota cooldowns that the
// current quota snapshot shows to be over. Call it after publishing a snapshot.
func (s *Store) releaseRecoveredAntigravityCooldowns(account *Account) int {
	if s == nil || account == nil || account.AntigravityAuthKind() != AntigravityAuthKindOAuth {
		return 0
	}
	now := time.Now()
	released := 0
	for _, cooldown := range account.ActiveModelCooldowns() {
		if cooldown.Reason != "quota_exhausted" && cooldown.Reason != "rate_limited_model" {
			continue
		}
		if cooldown.UpdatedAt.IsZero() || now.Sub(cooldown.UpdatedAt) < AntigravityCooldownRecheckAfter {
			continue
		}
		model := strings.TrimPrefix(cooldown.Model, antigravityQuotaFamilyCooldownPrefix)
		account.mu.RLock()
		available := account.antigravityQuotaAvailableLocked(model, cooldown.UpdatedAt, now)
		account.mu.RUnlock()
		if available {
			s.ClearModelCooldown(account, cooldown.Model)
			released++
		}
	}
	if released > 0 {
		log.Printf("[账号 %d] Antigravity 配额已恢复，提前解除 %d 条模型冷却", account.ID(), released)
	}
	return released
}

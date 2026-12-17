package admin

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/codex2api/internal/i18n"
	"github.com/codex2api/security"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func (h *Handler) keyUsagePermissions(ctx context.Context, keyID int64) (database.KeyUsageAccountPermissions, error) {
	global, err := h.db.GetKeyUsageAccountPermissions(ctx, 0)
	if err != nil {
		return global, err
	}
	key, err := h.db.GetKeyUsageAccountPermissions(ctx, keyID)
	if err != nil {
		return key, err
	}
	return database.KeyUsageAccountPermissions{ViewEnabled: global.ViewEnabled && key.ViewEnabled, ResetEnabled: global.ViewEnabled && global.ResetEnabled && key.ViewEnabled && key.ResetEnabled}, nil
}

func (h *Handler) keyUsagePermissionID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id < 0 {
		writeError(c, http.StatusBadRequest, "无效的 API Key ID")
		return 0, false
	}
	if id != 0 {
		if _, err := h.db.GetAPIKeyByID(c.Request.Context(), id); errors.Is(err, sql.ErrNoRows) {
			writeError(c, http.StatusNotFound, "API Key 不存在")
			return 0, false
		} else if err != nil {
			writeInternalError(c, err)
			return 0, false
		}
	}
	return id, true
}

func (h *Handler) GetKeyUsageAccountPermissions(c *gin.Context) {
	id, ok := h.keyUsagePermissionID(c)
	if !ok {
		return
	}
	p, err := h.db.GetKeyUsageAccountPermissions(c.Request.Context(), id)
	if err != nil {
		writeInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, p)
}

func (h *Handler) SetKeyUsageAccountPermissions(c *gin.Context) {
	id, ok := h.keyUsagePermissionID(c)
	if !ok {
		return
	}
	var req struct {
		ViewEnabled  *bool `json:"view_enabled"`
		ResetEnabled *bool `json:"reset_enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.ViewEnabled == nil || req.ResetEnabled == nil {
		writeError(c, http.StatusBadRequest, "需要 view_enabled 和 reset_enabled")
		return
	}
	p := database.KeyUsageAccountPermissions{ViewEnabled: *req.ViewEnabled, ResetEnabled: *req.ResetEnabled}
	if err := h.db.SetKeyUsageAccountPermissions(c.Request.Context(), id, p); err != nil {
		writeInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, p)
}

// keyUsageAccountAllowed checks both account-side reverse authorization and
// the scheduler's group/channel/plan restrictions. The fresh key row's group
// restrictions are also checked so stale scheduler state cannot widen access.
func (h *Handler) keyUsageAccountAllowed(row *database.APIKeyRow, account *auth.Account, groups, allowedKeys []int64) bool {
	if row == nil || account == nil || h.store == nil || !auth.APIKeyRowAllowsAccount(row, account) || !keyUsageAccountScopeAllowed(row, groups, allowedKeys) {
		return false
	}
	return true
}

// Keep the public list and scoped actions on the same visibility policy.
func (h *Handler) keyUsageAccountVisible(key *database.APIKeyRow, row database.KeyUsageAccountAccess, account *auth.Account, groups []int64) bool {
	if account == nil {
		return keyUsageUnloadedAccountAllowed(key, row, groups)
	}
	return h.keyUsageAccountAllowed(key, account, groups, row.AllowedAPIKeyIDs)
}

func keyUsageAccountScopeAllowed(row *database.APIKeyRow, groups, allowedKeys []int64) bool {
	if row == nil {
		return false
	}
	if len(allowedKeys) > 0 {
		allowed := false
		for _, keyID := range allowedKeys {
			if keyID == row.ID {
				allowed = true
				break
			}
		}
		if !allowed {
			return false
		}
	}
	if len(row.AllowedGroupIDs) > 0 {
		allowed := false
		for _, group := range groups {
			for _, candidate := range row.AllowedGroupIDs {
				if group == candidate {
					allowed = true
					break
				}
			}
			for _, candidate := range row.Limits.NoAffinityGroupIDs {
				if group == candidate {
					allowed = true
					break
				}
			}
		}
		if !allowed {
			return false
		}
	}
	return true
}

// An account can exist in an allowed group without being loaded in the pool
// (for example, a missing credential). Return its safe metadata while failing
// closed when its channel or plan cannot be established from persisted data.
func keyUsageUnloadedAccountAllowed(row *database.APIKeyRow, account database.KeyUsageAccountAccess, groups []int64) bool {
	if !keyUsageAccountScopeAllowed(row, groups, account.AllowedAPIKeyIDs) {
		return false
	}
	upstream := strings.ToLower(strings.TrimSpace(account.UpstreamType))
	switch row.Limits.ResolveUpstreamChannel() {
	case database.UpstreamChannelCodex:
		if upstream == "grok" || upstream == "antigravity" || upstream == "claude" || upstream == "kiro" || upstream == "opencode" {
			return false
		}
	case database.UpstreamChannelGrok, database.UpstreamChannelAntigravity, database.UpstreamChannelClaude, database.UpstreamChannelKiro, database.UpstreamChannelOpenCode:
		if upstream != row.Limits.ResolveUpstreamChannel() {
			return false
		}
	}
	if len(row.Limits.PlanAllow) > 0 {
		if upstream == "grok" || upstream == "antigravity" {
			return false
		}
		matched := false
		accountPlan := account.PlanType
		if upstream == "kiro" {
			accountPlan = auth.KiroPlanKey(account.PlanType)
		}
		for _, plan := range row.Limits.PlanAllow {
			if strings.EqualFold(strings.TrimSpace(plan), strings.TrimSpace(accountPlan)) && strings.TrimSpace(plan) != "" {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func (h *Handler) GetPublicKeyUsageAccounts(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), publicAPIKeyUsageTimeout)
	defer cancel()
	row := h.publicAPIKeyUsageRow(c, ctx)
	if row == nil {
		return
	}
	p, err := h.keyUsagePermissions(ctx, row.ID)
	if err != nil {
		writePublicKeyUsageInternalError(c, err)
		return
	}
	if !p.ViewEnabled {
		writeError(c, http.StatusNotFound, "账号用量查询未启用")
		return
	}
	if h.store == nil {
		writeError(c, http.StatusServiceUnavailable, "账号池未就绪")
		return
	}
	rowsByID, err := h.db.ListKeyUsageAccountAccess(ctx)
	if err != nil {
		writePublicKeyUsageInternalError(c, err)
		return
	}
	memberships, err := h.db.ListAccountGroupMemberships(ctx)
	if err != nil {
		writePublicKeyUsageInternalError(c, err)
		return
	}
	groupRows, err := h.db.ListAccountGroups(ctx)
	if err != nil {
		writePublicKeyUsageInternalError(c, err)
		return
	}
	// Use the caller's rolling usage, not the admin account-wide costs or counters.
	usage5h, err := h.db.GetAPIKeyAccountWindowUsage(ctx, row.ID, 5*time.Hour)
	if err != nil {
		writePublicKeyUsageInternalError(c, err)
		return
	}
	usage7d, err := h.db.GetAPIKeyAccountWindowUsage(ctx, row.ID, 7*24*time.Hour)
	if err != nil {
		writePublicKeyUsageInternalError(c, err)
		return
	}
	visibleGroups := make(map[int64]bool)
	items := make([]gin.H, 0)
	runtime := make(map[int64]*auth.Account)
	for _, account := range h.store.Accounts() {
		if account != nil {
			runtime[account.DBID] = account
		}
	}
	ids := make([]int64, 0, len(rowsByID))
	for id := range rowsByID {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		accountRow, account := rowsByID[id], runtime[id]
		if !h.keyUsageAccountVisible(row, accountRow, account, memberships[id]) {
			continue
		}
		groups := make([]int64, 0)
		for _, groupID := range memberships[id] {
			if len(row.AllowedGroupIDs) == 0 {
				groups = append(groups, groupID)
				continue
			}
			for _, allowed := range append(append([]int64(nil), row.AllowedGroupIDs...), row.Limits.NoAffinityGroupIDs...) {
				if groupID == allowed {
					groups = append(groups, groupID)
					break
				}
			}
		}
		for _, groupID := range groups {
			visibleGroups[groupID] = true
		}
		item := gin.H{"id": id, "name": accountRow.Name, "email": accountRow.Email, "plan_type": accountRow.PlanType, "status": "unavailable", "group_ids": groups, "reauth_allowed": !row.IsExpired(time.Now()) && scopedIdentity(accountRow).valid(), "reset_allowed": false, "usage_percent_5h": nil, "usage_percent_7d": nil}
		item["requests_5h"], item["requests_7d"] = usage5h[id].Requests, usage7d[id].Requests
		item["user_billed_5h"], item["user_billed_7d"] = usage5h[id].UserBilled, usage7d[id].UserBilled
		if !accountRow.CreatedAt.IsZero() {
			item["created_at"] = accountRow.CreatedAt
		}
		if !accountRow.UpdatedAt.IsZero() {
			item["updated_at"] = accountRow.UpdatedAt
		}
		if account == nil {
			items = append(items, item)
			continue
		}
		u := account.GetAccountLiveUsageSnapshot()
		canReset := p.ResetEnabled && !row.IsExpired(time.Now()) && isKeyUsageResetEligible(account)
		now := time.Now()
		item["plan_type"], item["status"] = u.PlanType, publicAccountStatus(u.Status)
		item["using_credits"] = u.UsingCredits
		if sub := account.SubscriptionStatusView(now); sub != nil {
			item["subscription"] = publicAccountSubscription(sub)
		}
		if u.UsagePercentSparkValid {
			item["usage_percent_spark"] = u.UsagePercentSpark
			if !u.ResetSparkAt.IsZero() {
				item["reset_spark_at"] = u.ResetSparkAt
			}
			if !u.UsageUpdatedAtSpark.IsZero() {
				item["usage_updated_at_spark"] = u.UsageUpdatedAtSpark
			}
		}
		if reason, recovery := publicAccountLimit(u, now); reason != "" {
			item["limit_reason"] = reason
			if recovery.After(now) {
				item["recovery_at"] = recovery
			}
		}
		item["reset_allowed"] = canReset
		item["health_tier"] = account.GetHealthTier()
		if lastUsed := account.GetLastUsedAt(); !lastUsed.IsZero() {
			item["last_used_at"] = lastUsed
		}
		item["credits_valid"] = u.CreditsValid
		if u.CreditsValid {
			item["credits_balance"] = u.Credits.Balance
			item["credits_has_credits"], item["credits_unlimited"] = u.Credits.HasCredits, u.Credits.Unlimited
		}
		item["active_requests"], item["dynamic_concurrency_limit"] = account.GetActiveRequests(), account.GetDynamicConcurrencyLimit()
		item["long_window_seconds"] = u.Window7dSeconds
		if u.UsagePercent5hValid {
			item["usage_percent_5h"] = u.UsagePercent5h
		}
		if u.UsagePercent7dValid {
			item["usage_percent_7d"] = u.UsagePercent7d
		}
		if !u.Reset5hAt.IsZero() {
			item["reset_5h_at"] = u.Reset5hAt
		}
		if !u.Reset7dAt.IsZero() {
			item["reset_7d_at"] = u.Reset7dAt
		}
		if !u.UsageUpdatedAt5h.IsZero() {
			item["usage_updated_at_5h"] = u.UsageUpdatedAt5h
		}
		if !u.UsageUpdatedAt.IsZero() {
			item["usage_updated_at_7d"] = u.UsageUpdatedAt
		}
		if count, ok := account.GetRateLimitResetCredits(); ok {
			item["reset_credits"] = count
		}
		items = append(items, item)
	}
	groups := make([]gin.H, 0)
	for _, group := range groupRows {
		if visibleGroups[group.ID] {
			groups = append(groups, gin.H{"id": group.ID, "name": group.Name})
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"accounts": items, "groups": groups, "reset_enabled": p.ResetEnabled})
}

// Keep an explicit allowlist: the admin view contains upstream error text, and
// persisted sync/last-known values need not actually be enum members.
type publicSubscription struct {
	BusinessStatus    string `json:"business_status"`
	Plan              string `json:"plan,omitempty"`
	ExpiresAt         string `json:"expires_at,omitempty"`
	DaysRemaining     int    `json:"days_remaining"`
	DaysOverdue       int    `json:"days_overdue"`
	LastKnownStatus   string `json:"last_known_status,omitempty"`
	AutoRenew         string `json:"auto_renew"`
	GraceUntil        string `json:"grace_until,omitempty"`
	LastCheckedAt     string `json:"last_checked_at,omitempty"`
	SyncState         string `json:"sync_state"`
	RenewalDetectedAt string `json:"renewal_detected_at,omitempty"`
	Timezone          string `json:"timezone"`
}

func publicAccountSubscription(v *auth.SubscriptionStatusView) publicSubscription {
	out := publicSubscription{
		BusinessStatus: v.BusinessStatus, Plan: v.Plan, ExpiresAt: v.ExpiresAt,
		DaysRemaining: v.DaysRemaining, DaysOverdue: v.DaysOverdue, AutoRenew: v.AutoRenew,
		GraceUntil: v.GraceUntil, LastCheckedAt: v.LastCheckedAt, RenewalDetectedAt: v.RenewalDetectedAt,
		Timezone: v.Timezone, SyncState: auth.SubscriptionSyncUnknown,
	}
	switch v.SyncState {
	case auth.SubscriptionSyncConfirmed, auth.SubscriptionSyncPending, auth.SubscriptionSyncFailed, auth.SubscriptionSyncUnsupported:
		out.SyncState = v.SyncState
	}
	switch v.LastKnownStatus {
	case auth.SubscriptionStatusActive, auth.SubscriptionStatusExpiringToday, auth.SubscriptionStatusExpired, auth.SubscriptionStatusGracePeriod, auth.SubscriptionStatusUnknown:
		out.LastKnownStatus = v.LastKnownStatus
	}
	return out
}

// RuntimeStatus can contain the raw cooldown reason. Never echo unknown text.
func publicAccountStatus(status string) string {
	switch status {
	case "active", "refreshing", "error", "unauthorized", "forbidden", "cooldown", "quota_paused", "usage_exhausted", "rate_limited", "rate_limited_5h", "rate_limited_7d", "responses_rate_limited", "usage_limit", "usage_limited", "upstream_429":
		return status
	default:
		return "cooldown"
	}
}

func publicAccountLimit(u auth.AccountLiveUsageSnapshot, now time.Time) (string, time.Time) {
	var reason string
	var reset time.Time
	switch publicAccountStatus(u.Status) {
	case "quota_paused":
		reason = "quota_paused"
		switch u.QuotaPauseWindow {
		case "5h":
			reason, reset = "quota_paused_5h", u.Reset5hAt
		case "7d":
			reason, reset = "quota_paused_7d", u.Reset7dAt
		}
	case "rate_limited_5h":
		reason, reset = "window_5h", u.Reset5hAt
	case "rate_limited_7d", "usage_exhausted":
		reason, reset = "window_7d", u.Reset7dAt
	case "rate_limited":
		reason = "rate_limited"
		considerWindow := func(exhausted bool, until time.Time, window string) {
			if !exhausted {
				return
			}
			if until.After(now) && until.After(reset) {
				reason, reset = window, until
			} else if until.IsZero() && reason == "rate_limited" {
				reason = window
			}
		}
		considerWindow(u.UsagePercent5hValid && u.UsagePercent5h >= 100, u.Reset5hAt, "window_5h")
		considerWindow(u.UsagePercent7dValid && u.UsagePercent7d >= 100, u.Reset7dAt, "window_7d")
		// A cooldown deadline alone cannot predict when an exhausted quota resets.
		if reason != "rate_limited" && reset.IsZero() {
			return reason, reset
		}
	case "responses_rate_limited", "usage_limit", "usage_limited", "upstream_429":
		reason = "rate_limited"
	case "cooldown":
		reason = "cooldown"
	default:
		return "", time.Time{}
	}
	if u.CooldownUntil.After(reset) {
		reset = u.CooldownUntil
	}
	return reason, reset
}

func isKeyUsageResetEligible(account *auth.Account) bool {
	return account != nil && !account.IsGrokAPI() && !account.IsAntigravityAPI() && !account.IsClaudeOAuth() && !account.IsKiro() && !account.IsOpenAIResponsesAPI() && account.GetAccessToken() != ""
}

func (h *Handler) ResetPublicKeyUsageAccountCredits(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), publicAPIKeyUsageTimeout)
	defer cancel()
	row := h.publicAPIKeyUsageRow(c, ctx)
	if row == nil {
		return
	}
	if row.IsExpired(time.Now()) {
		writeError(c, http.StatusForbidden, "API Key 已过期")
		return
	}
	p, err := h.keyUsagePermissions(ctx, row.ID)
	if err != nil {
		writePublicKeyUsageInternalError(c, err)
		return
	}
	if !p.ResetEnabled {
		writeError(c, http.StatusForbidden, "使用重置卡未启用")
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(c, http.StatusBadRequest, "无效的账号 ID")
		return
	}
	if h.store == nil {
		writeError(c, http.StatusServiceUnavailable, "账号池未就绪")
		return
	}
	account := h.store.FindByID(id)
	if account == nil {
		writeError(c, http.StatusNotFound, "账号不存在或无权访问")
		return
	}
	lock := h.resetCreditLock(account)
	lock.Lock()
	defer lock.Unlock()
	// Re-read the key and policy after waiting for the workspace lock.
	pageEnabled, err := h.PublicAPIKeyUsagePageEnabled(ctx)
	if err != nil {
		writePublicKeyUsageInternalError(c, err)
		return
	}
	if !pageEnabled {
		writeError(c, http.StatusForbidden, "API Key 自助用量页未启用")
		return
	}
	row, err = h.db.GetAPIKeyByID(ctx, row.ID)
	if err != nil || !row.Enabled || row.IsExpired(time.Now()) {
		writeError(c, http.StatusForbidden, "账号授权已变更")
		return
	}
	if !allowPublicAPIKeyIP(c, row) {
		return
	}
	accountRow, err := h.db.GetAccountByID(ctx, id)
	if err != nil {
		writeError(c, http.StatusNotFound, "账号不存在或无权访问")
		return
	}
	groups, err := h.db.GetAccountGroupIDs(ctx, id)
	if err != nil {
		writePublicKeyUsageInternalError(c, err)
		return
	}
	if !h.keyUsageAccountAllowed(row, account, groups, accountRow.GetCredentialInt64Slice("allowed_api_key_ids")) {
		writeError(c, http.StatusNotFound, "账号不存在或无权访问")
		return
	}
	if !isKeyUsageResetEligible(account) {
		writeError(c, http.StatusConflict, "该账号不支持使用重置卡")
		return
	}
	p, err = h.keyUsagePermissions(ctx, row.ID)
	if err != nil {
		writePublicKeyUsageInternalError(c, err)
		return
	}
	if !p.ResetEnabled {
		writeError(c, http.StatusForbidden, "使用重置卡未启用")
		return
	}
	if count, ok := account.GetRateLimitResetCredits(); ok && count <= 0 {
		writeError(c, http.StatusConflict, "该账号没有可用的主动重置次数")
		return
	}
	requestID, err := uuid.Parse(c.GetHeader("Idempotency-Key"))
	if err != nil || requestID == uuid.Nil {
		writeError(c, http.StatusBadRequest, "需要有效的 Idempotency-Key UUID")
		return
	}
	consumeCtx, stop := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 30*time.Second)
	defer stop()
	security.SecurityAuditLog("KEY_USAGE_RESET_CREDIT", fmt.Sprintf("key_id=%d account_id=%d ip=%s", row.ID, id, security.SanitizeLog(c.ClientIP())))
	outcome, failure := h.consumeResetCreditLocked(consumeCtx, account, requestID.String(), fmt.Sprintf("key_usage:key_id=%d", row.ID))
	if failure != nil {
		log.Printf("[key-usage] reset failed: key_id=%d account_id=%d upstream_status=%d request_error_type=%T refresh_error_type=%T", row.ID, id, failure.Status, failure.RequestErr, failure.RefreshErr)
		writeError(c, http.StatusBadGateway, "使用重置卡失败，请稍后重试或联系管理员")
		return
	}
	if outcome.InProgress {
		writeError(c, http.StatusConflict, "该工作区正在执行额度重置，请稍后重试")
		return
	}
	if outcome.AlreadyHandled {
		writeError(c, http.StatusConflict, "该工作区暂时不能重复提交，请稍后重试")
		return
	}
	refreshed := waitUsageRefreshAfterReset(outcome.UsageRefreshed)
	c.JSON(http.StatusOK, gin.H{"message": i18n.ForRequest(c.Request, "已重置额度"), "usage_refreshed": refreshed, "remaining": outcome.Remaining, "windows_reset": outcome.WindowsReset})
}

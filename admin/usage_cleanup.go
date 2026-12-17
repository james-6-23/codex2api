package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/codex2api/database"
	"github.com/gin-gonic/gin"
)

// Both actions reuse the paged log filters. A misspelled or ambiguous selector
// must fail rather than silently broadening a destructive operation.
func cleanupFilter(c *gin.Context) (database.UsageLogFilter, bool) {
	q, err := url.ParseQuery(c.Request.URL.RawQuery)
	bad := func() (database.UsageLogFilter, bool) {
		writeError(c, http.StatusBadRequest, "日志清理范围无效，请检查时间和筛选条件")
		return database.UsageLogFilter{}, false
	}
	if err != nil {
		return bad()
	}
	for key, values := range q {
		if len(values) != 1 || strings.TrimSpace(values[0]) == "" {
			return bad()
		}
		switch key {
		case "start", "end", "q", "model", "endpoint", "api_key_id", "account_id", "status", "error_kind":
		case "channel":
			if parseUsageChannel(c) == "" {
				return bad()
			}
		case "fast", "ultra", "upstream_model_mismatch", "stream", "compact", "has_compaction_history", "error_only", "retry", "via_websocket", "include_canceled":
			if values[0] != "true" && values[0] != "false" {
				return bad()
			}
		default:
			return bad()
		}
	}
	start, e1 := time.Parse(time.RFC3339, q.Get("start"))
	end, e2 := time.Parse(time.RFC3339, q.Get("end"))
	if e1 != nil || e2 != nil || !start.Before(end) {
		return bad()
	}
	return parseUsageLogsFilter(c, start, end)
}

func (h *Handler) PreviewUsageCleanup(c *gin.Context) {
	filter, ok := cleanupFilter(c)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	preview, err := h.db.PreviewUsageCleanup(ctx, filter)
	if err != nil {
		writeInternalError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, preview)
}
func (h *Handler) CleanupUsageLogs(c *gin.Context) {
	filter, ok := cleanupFilter(c)
	if !ok {
		return
	}
	var req struct {
		Fingerprint string `json:"fingerprint"`
	}
	if c.ShouldBindJSON(&req) != nil || len(req.Fingerprint) != 64 {
		writeError(c, http.StatusBadRequest, "请先预览清理范围")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
	defer cancel()
	n, err := h.db.CleanupUsageLogs(ctx, filter, req.Fingerprint)
	if errors.Is(err, database.ErrUsageCleanupChanged) {
		writeError(c, http.StatusConflict, "日志范围已变化，请重新预览")
		return
	}
	if err != nil {
		writeInternalError(c, err)
		return
	}
	h.invalidateClearedUsage(ctx)
	c.JSON(http.StatusOK, gin.H{"deleted": n})
}

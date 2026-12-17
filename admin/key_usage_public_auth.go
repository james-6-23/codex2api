package admin

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"

	"github.com/codex2api/database"
	"github.com/codex2api/security"
	"github.com/gin-gonic/gin"
)

func writePublicKeyUsageInternalError(c *gin.Context, err error) {
	log.Printf("[key-usage] backend failure type=%T", err)
	writeError(c, http.StatusInternalServerError, "服务内部错误，请联系管理员")
}

func (h *Handler) publicAPIKeyUsageRow(c *gin.Context, ctx context.Context) *database.APIKeyRow {
	if h == nil || h.db == nil {
		writeError(c, http.StatusServiceUnavailable, "服务未就绪")
		return nil
	}
	enabled, err := h.PublicAPIKeyUsagePageEnabled(ctx)
	if err != nil {
		writePublicKeyUsageInternalError(c, err)
		return nil
	}
	if !enabled {
		writeError(c, http.StatusNotFound, "API Key 自助用量页未启用")
		return nil
	}
	key := extractPublicAPIKey(c)
	if key == "" {
		writeError(c, http.StatusUnauthorized, "缺少 Authorization Bearer API Key")
		return nil
	}
	row, err := h.db.GetAPIKeyByValue(ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		security.SecurityAuditLog("KEY_USAGE_AUTH_FAILED", "ip="+security.SanitizeLog(c.ClientIP())+" key="+security.MaskAPIKey(key))
		writeError(c, http.StatusUnauthorized, "API Key 无效或不存在")
		return nil
	}
	if err != nil {
		writePublicKeyUsageInternalError(c, err)
		return nil
	}
	// 过期或额度用尽仍可查询，管理员停用的凭据直接拒绝。
	if !row.Enabled {
		security.SecurityAuditLog("KEY_USAGE_AUTH_FAILED_DISABLED_KEY", "ip="+security.SanitizeLog(c.ClientIP())+" key="+security.MaskAPIKey(key))
		writeError(c, http.StatusUnauthorized, "API Key 已停用")
		return nil
	}
	if !allowPublicAPIKeyIP(c, row) {
		return nil
	}
	return row
}

// 公共用量页和生图门户的独立鉴权也必须遵循代理相同的可信代理策略。
func allowPublicAPIKeyIP(c *gin.Context, row *database.APIKeyRow) bool {
	if row.Limits.AllowsIP(c.ClientIP()) {
		return true
	}
	writeError(c, http.StatusForbidden, "当前 IP 无权使用此 API Key")
	c.Abort()
	return false
}

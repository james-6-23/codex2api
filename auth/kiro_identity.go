package auth

import (
	"encoding/base64"
	"encoding/json"
	"strings"
)

// kiroIdTokenEmailClaims 是 idToken payload 中可能承载邮箱的 claim，按优先级排列。
//
// AWS SSO OIDC 的 idToken 在 Builder ID 场景下常以 email 提供；
// preferred_username / upn 作为其他 IdP 形态的兜底。
var kiroIdTokenEmailClaims = []string{"email", "preferred_username", "upn"}

// KiroEmailFromIdToken 从 JWT idToken 的 payload 中提取邮箱（小写归一化）。
//
// 用于账号展示，并经 resolveKiroEmail 参与 Kiro 账号判重（凭据 + 邮箱）；不参与任何
// 鉴权决策，因此不验签。调用方可能传入导入请求体里的 idToken，其 payload 可被任意构造，
// 提取结果只能视为「调用方自述」：判重命中只会拒绝建号（409），不会放行或覆盖既有账号。
// 解析失败、claim 缺失或不含 "@" 一律返回空串，由调用方按「无邮箱」处理。
func KiroEmailFromIdToken(jwt string) string {
	parts := strings.Split(jwt, ".")
	if len(parts) < 2 {
		return ""
	}
	decoded, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var payload map[string]any
	if err := json.Unmarshal(decoded, &payload); err != nil {
		return ""
	}
	for _, claim := range kiroIdTokenEmailClaims {
		raw, ok := payload[claim].(string)
		if !ok {
			continue
		}
		email := strings.ToLower(strings.TrimSpace(raw))
		if email != "" && strings.Contains(email, "@") {
			return email
		}
	}
	return ""
}

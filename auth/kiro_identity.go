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
// 仅用于账号展示与去重，不参与任何鉴权决策，因此不验签
// （token 直接来自上游 token 端点，来源可信）。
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

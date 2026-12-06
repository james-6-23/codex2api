package wsrelay

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/codex2api/proxy"
)

func websocketClientIdentity(headers http.Header) string {
	parts := []string{
		headers.Get("User-Agent"),
		headers.Get("Version"),
		headers.Get("Originator"),
		proxy.CodexExcludeHeaderValue(headers),
		proxy.CodexExcludeStreamFieldsHeaderValue(headers),
	}
	// 只有客户端自己发了安装标识头才会出现在握手里；为空时保持原有哈希不变。
	if installationID := headers.Get(proxy.CodexInstallationIDHeader); installationID != "" {
		parts = append(parts, installationID)
	}
	hash := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(hash[:])
}

// 握手头固定到连接；客户端版本、X-Codex-Exclude、X-Codex-Exclude-Stream-Fields 或
// x-codex-installation-id 变化后须使用对应连接池。
func websocketClientPoolKey(key string, headers http.Header) string {
	if key == "" {
		return key
	}
	return key + "|client:" + websocketClientIdentity(headers)
}

type websocketContinuation struct {
	responseID string
	accountID  int64
	apiKey     string
	identity   string
	model      string
	url        string
	proxyURL   string
}

func (e *Executor) acquireClientContinuation(input websocketContinuation) (*WsConnection, *PendingRequest, string) {
	connection, pending, key := e.manager.AcquirePreferredConnection(input.responseID, input.accountID, input.apiKey)
	if connection == nil || connection.upstreamClientIdentity == input.identity {
		return connection, pending, key
	}
	if !connection.cancelUnsentReadLease(pending.RequestID) {
		e.manager.DiscardConnection(connection)
	}
	connection.session.RemovePendingRequest(pending.RequestID)
	return nil, nil, ""
}

package proxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/codex2api/auth"
)

func TestSyncAntigravityClientVersion(t *testing.T) {
	status, body := http.StatusOK, "version: 2.1.0\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()
	previous := antigravityHubManifestURL
	antigravityHubManifestURL = server.URL
	t.Cleanup(func() { antigravityHubManifestURL = previous })

	if raised, err := SyncAntigravityClientVersion(context.Background(), ""); err != nil || raised {
		t.Fatalf("older manifest: raised=%v err=%v", raised, err)
	}
	body = "<html>login</html>"
	if _, err := SyncAntigravityClientVersion(context.Background(), ""); err == nil {
		t.Fatal("an invalid manifest must fail")
	}
	status = http.StatusBadGateway
	if _, err := SyncAntigravityClientVersion(context.Background(), ""); err == nil {
		t.Fatal("an HTTP error must fail")
	}
	if got := auth.EffectiveAntigravityClientVersion(); got != auth.BuiltinAntigravityClientVersion {
		t.Fatalf("effective version = %q after failed syncs", got)
	}
}

func TestAntigravityVersionSyncDisabled(t *testing.T) {
	t.Setenv("ANTIGRAVITY_USER_AGENT", "")
	t.Setenv("ANTIGRAVITY_DISABLE_VERSION_SYNC", "")
	if AntigravityVersionSyncDisabled() {
		t.Fatal("sync must be on by default")
	}
	t.Setenv("ANTIGRAVITY_DISABLE_VERSION_SYNC", "true")
	if !AntigravityVersionSyncDisabled() {
		t.Fatal("the switch must turn sync off")
	}
	t.Setenv("ANTIGRAVITY_DISABLE_VERSION_SYNC", "")
	t.Setenv("ANTIGRAVITY_USER_AGENT", "custom/1")
	if !AntigravityVersionSyncDisabled() {
		t.Fatal("a fixed user agent makes the lookup pointless")
	}
}

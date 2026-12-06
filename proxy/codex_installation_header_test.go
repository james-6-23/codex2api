package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/codex2api/auth"
	"github.com/tidwall/gjson"
)

const installationHeaderPin = "11111111-1111-4111-8111-111111111111"

// captureCodexInstallationWire sends one request through the real executor and
// returns the upstream request headers and body after every header/body stage.
func captureCodexInstallationWire(t *testing.T, account *auth.Account, body []byte, downstream http.Header, compact bool) (http.Header, []byte) {
	t.Helper()
	var gotBody []byte
	var gotHeaders http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, gotHeaders = readUpstreamRequestBody(r), r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{}`)
	}))
	defer server.Close()
	previous := resinCfg.Load()
	t.Cleanup(func() { SetResinConfig(previous) })
	SetResinConfig(&ResinConfig{BaseURL: server.URL, PlatformName: "test"})
	clientPool.Delete(fmt.Sprintf("resin|%d", account.ID()))
	var resp *http.Response
	var err error
	if compact {
		resp, err = ExecuteCompactRequest(context.Background(), account, body, "cache", "", "mock-key", nil, downstream)
	} else {
		resp, err = ExecuteRequest(context.Background(), account, body, "cache", "", "mock-key", nil, downstream, false)
	}
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return gotHeaders, gotBody
}

func installationWireBody(t *testing.T, installationID string) []byte {
	t.Helper()
	metadata := map[string]string{"session_id": "thread-one", "thread_id": "thread-one"}
	if installationID != "" {
		metadata["x-codex-installation-id"] = installationID
	}
	body, err := json.Marshal(map[string]any{"model": "gpt-5.4", "input": []any{}, "client_metadata": metadata})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// Codex rust-v0.176 sends x-codex-installation-id on authenticated Responses
// requests for OpenAI endpoints (openai/codex#65183). The upstream header must
// carry the same value as the outbound body's client_metadata.
func TestCodexInstallationIDHeaderMatchesOutboundBody(t *testing.T) {
	t.Setenv("CODEX_DISABLE_GENERATED_ATTESTATION", "true")
	t.Setenv("CODEX_SESSION_HEADER_MODE", "native")
	t.Setenv("CODEX_ACCOUNT_INSTALLATION_IDS", `{"3":"`+installationHeaderPin+`"}`)
	newClient := http.Header{
		"User-Agent":              {"codex-tui/0.176.0 (Mac OS 15.5.0; arm64) iTerm.app/3.5.10 (codex-tui; 0.176.0)"},
		"Originator":              {"codex-tui"},
		"X-Codex-Installation-Id": {"client-device"},
	}
	oldClient := http.Header{
		"User-Agent": {"codex-tui/0.174.0 (Mac OS 15.5.0; arm64) iTerm.app/3.5.10 (codex-tui; 0.174.0)"},
		"Originator": {"codex-tui"},
	}
	cases := []struct {
		name       string
		account    *auth.Account
		downstream http.Header
		bodyID     string
		wantHeader func(body []byte) string
	}{
		{
			name:       "fingerprint off forwards the client value",
			account:    &auth.Account{DBID: 1, AccessToken: "mock-token"},
			downstream: newClient,
			bodyID:     "client-device",
			wantHeader: func([]byte) string { return "client-device" },
		},
		{
			name:       "device convergence follows the rewritten body",
			account:    &auth.Account{DBID: 2, AccessToken: "mock-token", CodexFingerprintMode: auth.CodexFingerprintModeDevice},
			downstream: newClient,
			bodyID:     "client-device",
			wantHeader: func(body []byte) string {
				return gjson.GetBytes(body, "client_metadata.x-codex-installation-id").String()
			},
		},
		{
			name: "pinned installation survives identity finalization",
			account: &auth.Account{DBID: 3, AccessToken: "mock-token", CodexFingerprintMode: auth.CodexFingerprintModeSingleMachineMultiWindow,
				CustomHeaders: map[string]string{"X-Codex-Installation-Id": "stale-header-pin"}},
			downstream: newClient,
			bodyID:     "client-device",
			wantHeader: func([]byte) string { return installationHeaderPin },
		},
		{
			name:       "older client gains no header",
			account:    &auth.Account{DBID: 4, AccessToken: "mock-token"},
			downstream: oldClient,
			bodyID:     "client-device",
			wantHeader: func([]byte) string { return "" },
		},
		{
			name:       "body without installation ID omits the header",
			account:    &auth.Account{DBID: 5, AccessToken: "mock-token"},
			downstream: newClient,
			bodyID:     "",
			wantHeader: func([]byte) string { return "" },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			headers, body := captureCodexInstallationWire(t, tc.account, installationWireBody(t, tc.bodyID), tc.downstream.Clone(), false)
			want := tc.wantHeader(body)
			if got := headers.Get("X-Codex-Installation-Id"); got != want {
				t.Fatalf("header = %q, want %q (body=%s)", got, want, body)
			}
			if want != "" && want != gjson.GetBytes(body, "client_metadata.x-codex-installation-id").String() {
				t.Fatalf("header %q differs from body %s", want, body)
			}
			if values := headers.Values("X-Codex-Installation-Id"); len(values) > 1 {
				t.Fatalf("duplicate header values: %v", values)
			}
		})
	}
}

// The official client attaches the header only to Responses HTTP and WebSocket
// requests; compact keeps its previous shape.
func TestCodexInstallationIDHeaderNotAddedToCompact(t *testing.T) {
	t.Setenv("CODEX_DISABLE_GENERATED_ATTESTATION", "true")
	account := &auth.Account{DBID: 6, AccessToken: "mock-token"}
	downstream := http.Header{"X-Codex-Installation-Id": {"client-device"}}
	headers, _ := captureCodexInstallationWire(t, account, installationWireBody(t, "client-device"), downstream, true)
	if got := headers.Get("X-Codex-Installation-Id"); got != "" {
		t.Fatalf("compact header = %q", got)
	}
}

func TestSyncCodexInstallationIDHeaderRejectsUnsafeValues(t *testing.T) {
	downstream := http.Header{"X-Codex-Installation-Id": {"client-device"}}
	for _, value := range []string{"bad\r\nX-Injected: 1", string(make([]byte, maxCodexInstallationIDHeaderLen+1))} {
		outbound := http.Header{"X-Codex-Installation-Id": {"previous"}}
		SyncCodexInstallationIDHeader(outbound, downstream, value)
		if got := outbound.Get("X-Codex-Installation-Id"); got != "" {
			t.Fatalf("unsafe value produced header %q", got)
		}
	}
	outbound := http.Header{"X-Codex-Installation-Id": {"custom"}}
	SyncCodexInstallationIDHeader(outbound, http.Header{}, "client-device")
	if got := outbound.Get("X-Codex-Installation-Id"); got != "custom" {
		t.Fatalf("header changed for a client that did not send it: %q", got)
	}
}

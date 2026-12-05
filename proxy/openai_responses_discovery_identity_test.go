package proxy

import (
	"net/http"
	"testing"

	"github.com/codex2api/auth"
)

func TestOpenAIResponsesDiscoveryUsesSelectedModeAfterLiveEdit(t *testing.T) {
	for _, selectedMode := range []string{auth.ResponsesIdentityModeAPI, auth.ResponsesIdentityModeCodex} {
		t.Run(selectedMode, func(t *testing.T) {
			account := &auth.Account{
				UpstreamType: auth.UpstreamOpenAIResponses, BaseURL: "https://relay.example",
				APIKey: "test-key", ResponsesIdentityMode: selectedMode,
				CustomHeaders: map[string]string{"User-Agent": "saved-client/1.0", "Originator": "saved-originator"},
			}
			selected := account.OpenAIResponsesIdentityMode()
			// Deterministically reproduce a live edit after the request selected its mode.
			if selected == auth.ResponsesIdentityModeAPI {
				account.ResponsesIdentityMode = auth.ResponsesIdentityModeCodex
			} else {
				account.ResponsesIdentityMode = auth.ResponsesIdentityModeAPI
			}
			headers := http.Header{"Authorization": {"Bearer test-key"}}
			if err := ApplyOpenAIResponsesModelDiscoveryHeaders(headers, account, account.BaseURL, account.APIKey, selected); err != nil {
				t.Fatal(err)
			}
			if headers.Get("User-Agent") != "saved-client/1.0" || headers.Get("Originator") != "saved-originator" {
				t.Fatal("discovery dropped the live account's other identity settings")
			}
			wantCodex := selected == auth.ResponsesIdentityModeCodex
			if got := headers.Get("X-Codex-Installation-Id"); (got != "") != wantCodex {
				t.Errorf("installation ID present = %v, want %v for selected mode %q", got != "", wantCodex, selected)
			}
			if got := headers.Get("Version"); (got != "") != wantCodex {
				t.Errorf("generated version present = %v, want %v for selected mode %q", got != "", wantCodex, selected)
			}
			if got := headers.Get("Authorization"); got != "Bearer test-key" {
				t.Errorf("Authorization = %q, want request credential", got)
			}
		})
	}
}

package proxy

import (
	"fmt"
	"testing"
)

func TestCodexInstallationPinsAccountIDs(t *testing.T) {
	const installationID = "11111111-1111-4111-8111-111111111111"
	tests := []struct {
		name    string
		id      string
		wantErr bool
	}{
		{name: "canonical", id: "1"},
		{name: "max_int64", id: "9223372036854775807"},
		{name: "leading_zero", id: "01", wantErr: true},
		{name: "explicit_plus", id: "+1", wantErr: true},
		{name: "whitespace", id: " 1", wantErr: true},
		{name: "zero", id: "0", wantErr: true},
		{name: "negative", id: "-1", wantErr: true},
		{name: "overflow", id: "9223372036854775808", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CODEX_ACCOUNT_INSTALLATION_IDS", fmt.Sprintf(`{%q:%q}`, tt.id, installationID))
			pins, err := codexInstallationPins()
			if (err != nil) != tt.wantErr {
				t.Fatalf("account ID %q: error = %v, want error = %v", tt.id, err, tt.wantErr)
			}
			if !tt.wantErr && pins[tt.id] != installationID {
				t.Fatal("valid account configuration was not preserved")
			}
		})
	}
}

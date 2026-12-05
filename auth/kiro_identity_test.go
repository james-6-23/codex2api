package auth

import (
	"testing"
	"time"
)

func TestKiroEmailFromIdToken(t *testing.T) {
	cases := []struct {
		name  string
		token string
		want  string
	}{
		{
			name:  "email claim",
			token: makeTestJWT(map[string]any{"email": "User@Example.com", "sub": "x"}),
			want:  "user@example.com",
		},
		{
			name:  "preferred_username fallback",
			token: makeTestJWT(map[string]any{"preferred_username": "a@b.com"}),
			want:  "a@b.com",
		},
		{
			name:  "upn fallback",
			token: makeTestJWT(map[string]any{"upn": "c@d.com"}),
			want:  "c@d.com",
		},
		{
			name:  "value without at sign is rejected",
			token: makeTestJWT(map[string]any{"email": "not-an-email"}),
			want:  "",
		},
		{
			name:  "no email claim",
			token: makeTestJWT(map[string]any{"sub": "abc", "aud": "kiro"}),
			want:  "",
		},
		{name: "malformed token", token: "not-a-jwt", want: ""},
		{name: "invalid base64 payload", token: "header.!!!invalid!!!.sig", want: ""},
		{name: "empty token", token: "", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := KiroEmailFromIdToken(tc.token); got != tc.want {
				t.Fatalf("KiroEmailFromIdToken() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseKiroUsageExtractsUserInfoEmail(t *testing.T) {
	raw := []byte(`{
		"userInfo": {"email": "user@example.com", "userId": "d-9067c98495-abc"},
		"subscriptionInfo": {"subscriptionTitle": "KIRO STUDENT", "type": "Q_DEVELOPER_STANDALONE"},
		"usageBreakdownList": []
	}`)
	snap, err := ParseKiroUsage(raw, time.Now())
	if err != nil {
		t.Fatalf("ParseKiroUsage: %v", err)
	}
	if snap.Email != "user@example.com" {
		t.Fatalf("Email = %q, want user@example.com", snap.Email)
	}
}

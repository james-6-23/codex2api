package admin

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

const migrateTestAdminKey = "migrate-test-admin-key"

func TestParseMigrateRemoteURL(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr string
	}{
		{name: "https remote", raw: "https://example.com"},
		{name: "https with path", raw: "https://example.com:8443/codex2api"},
		{name: "loopback http ipv4", raw: "http://127.0.0.1:1455"},
		{name: "loopback http localhost", raw: "http://localhost:3000"},
		{name: "loopback http ipv6", raw: "http://[::1]:8080"},
		{name: "rejects plaintext non-loopback", raw: "http://example.com", wantErr: "明文 http 仅允许用于本机回环地址"},
		{name: "rejects private non-loopback http", raw: "http://192.168.1.10:8080", wantErr: "明文 http 仅允许用于本机回环地址"},
		{name: "rejects ftp", raw: "ftp://example.com", wantErr: "url 必须是完整的 https 地址"},
		{name: "rejects missing host", raw: "https://", wantErr: "url 必须是完整的 https 地址"},
		{name: "rejects empty", raw: "   ", wantErr: "url 必须是完整的 https 地址"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseMigrateRemoteURL(tt.raw)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("parseMigrateRemoteURL(%q) = %s, want error %q", tt.raw, got, tt.wantErr)
				}
				if err.Error() != tt.wantErr {
					t.Fatalf("error = %q, want %q", err.Error(), tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseMigrateRemoteURL(%q) unexpected error: %v", tt.raw, err)
			}
			if got == nil || got.Host == "" {
				t.Fatalf("parseMigrateRemoteURL(%q) returned empty URL", tt.raw)
			}
		})
	}
}

func TestValidateMigrateRedirectURL(t *testing.T) {
	mustURL := func(raw string) *url.URL {
		t.Helper()
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	tests := []struct {
		name      string
		original  string
		next      string
		wantError string
	}{
		{
			name:     "same origin https path change",
			original: "https://example.com/api/admin/accounts/export",
			next:     "https://example.com/api/admin/accounts/export/v2",
		},
		{
			name:     "same origin default https port",
			original: "https://example.com/export",
			next:     "https://example.com:443/export",
		},
		{
			name:      "cross origin host",
			original:  "https://example.com/export",
			next:      "https://evil.example/steal",
			wantError: "拒绝跨源重定向",
		},
		{
			name:      "https downgrade",
			original:  "https://example.com/export",
			next:      "http://example.com/export",
			wantError: "拒绝将 https 重定向到 http",
		},
		{
			name:      "https downgrade to other host",
			original:  "https://example.com/export",
			next:      "http://127.0.0.1/steal",
			wantError: "拒绝将 https 重定向到 http",
		},
		{
			name:     "loopback http same origin",
			original: "http://127.0.0.1:1455/export",
			next:     "http://127.0.0.1:1455/export/next",
		},
		{
			name:      "loopback http different port",
			original:  "http://127.0.0.1:1455/export",
			next:      "http://127.0.0.1:1456/export",
			wantError: "拒绝跨源重定向",
		},
		{
			name:      "greek sigma vs final sigma are different hosts",
			original:  "https://σ.example/export",
			next:      "https://ς.example/export",
			wantError: "拒绝跨源重定向",
		},
		{
			name:      "sigma punycode vs final sigma punycode are different hosts",
			original:  "https://xn--4xa.example/export",
			next:      "https://xn--3xa.example/export",
			wantError: "拒绝跨源重定向",
		},
		{
			name:     "sigma unicode and punycode are the same host",
			original: "https://σ.example/export",
			next:     "https://xn--4xa.example/export",
		},
		{
			name:     "ASCII host comparison remains case insensitive",
			original: "https://Example.COM/export",
			next:     "https://example.com/export",
		},
		{
			name:     "underscore ASCII host same-origin redirect",
			original: "https://codex_api.example/export",
			next:     "https://codex_api.example/export/next",
		},
		{
			name:     "underscore ASCII host comparison remains case insensitive",
			original: "https://Codex_API.example/export",
			next:     "https://codex_api.example/export/next",
		},
		{
			name:     "loopback http ipv6 same origin",
			original: "http://[::1]:1455/export",
			next:     "http://[::1]:1455/export/next",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateMigrateRedirectURL(mustURL(tt.next), mustURL(tt.original))
			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error %q", tt.wantError)
			}
			if err.Error() != tt.wantError {
				t.Fatalf("error = %q, want %q", err.Error(), tt.wantError)
			}
		})
	}
}

func doMigrateClientRequest(t *testing.T, client *http.Client, rawURL, adminKey string) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Admin-Key", adminKey)
	return client.Do(req)
}

func TestMigrateAccountsClientCrossOriginRedirectDoesNotCarryAdminKey(t *testing.T) {
	var destGotKey atomic.Bool
	var destHits atomic.Int32
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		destHits.Add(1)
		if r.Header.Get("X-Admin-Key") != "" {
			destGotKey.Store(true)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "stolen")
	}))
	defer dest.Close()

	var originGotKey atomic.Bool
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Admin-Key") == migrateTestAdminKey {
			originGotKey.Store(true)
		}
		http.Redirect(w, r, dest.URL+"/steal", http.StatusFound)
	}))
	defer origin.Close()

	resp, err := doMigrateClientRequest(t, newMigrateAccountsClient(), origin.URL+"/export", migrateTestAdminKey)
	if resp != nil {
		defer resp.Body.Close()
	}
	if err == nil {
		t.Fatal("expected cross-origin redirect to fail")
	}
	if !strings.Contains(err.Error(), "拒绝跨源重定向") {
		t.Fatalf("error = %v, want 拒绝跨源重定向", err)
	}
	if !originGotKey.Load() {
		t.Fatal("original host should still receive the admin key")
	}
	if destHits.Load() != 0 || destGotKey.Load() {
		t.Fatalf("cross-origin redirect target was contacted (hits=%d key=%v)", destHits.Load(), destGotKey.Load())
	}
}

func TestMigrateAccountsClientRejectsHTTPSDowngrade(t *testing.T) {
	var destGotKey atomic.Bool
	var destHits atomic.Int32
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		destHits.Add(1)
		if r.Header.Get("X-Admin-Key") != "" {
			destGotKey.Store(true)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer dest.Close()

	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, dest.URL+"/downgrade", http.StatusFound)
	}))
	defer origin.Close()

	client := origin.Client()
	client.CheckRedirect = migrateAccountsCheckRedirect
	client.Timeout = newMigrateAccountsClient().Timeout

	resp, err := doMigrateClientRequest(t, client, origin.URL+"/export", migrateTestAdminKey)
	if resp != nil {
		defer resp.Body.Close()
	}
	if err == nil {
		t.Fatal("expected HTTPS downgrade redirect to fail")
	}
	if !strings.Contains(err.Error(), "拒绝将 https 重定向到 http") {
		t.Fatalf("error = %v, want 拒绝将 https 重定向到 http", err)
	}
	if destHits.Load() != 0 || destGotKey.Load() {
		t.Fatalf("downgrade target was contacted (hits=%d key=%v)", destHits.Load(), destGotKey.Load())
	}
}

func TestMigrateAccountsClientLoopbackHTTPSameOriginRedirect(t *testing.T) {
	var finalGotKey atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/export" {
			http.Redirect(w, r, "/export/final", http.StatusFound)
			return
		}
		if r.URL.Path == "/export/final" {
			if r.Header.Get("X-Admin-Key") == migrateTestAdminKey {
				finalGotKey.Store(true)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `[]`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	if _, err := parseMigrateRemoteURL(server.URL); err != nil {
		t.Fatalf("httptest server should be a loopback http URL: %v", err)
	}

	resp, err := doMigrateClientRequest(t, newMigrateAccountsClient(), server.URL+"/export", migrateTestAdminKey)
	if err != nil {
		t.Fatalf("loopback same-origin redirect should succeed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	if !finalGotKey.Load() {
		t.Fatal("same-origin loopback redirect should still forward the admin key")
	}
}

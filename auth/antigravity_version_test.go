package auth

import (
	"strings"
	"testing"
)

func resetAntigravitySyncedVersion(t *testing.T) {
	t.Helper()
	antigravitySyncedClientVersion.Store("")
	t.Cleanup(func() { antigravitySyncedClientVersion.Store("") })
}

func TestAntigravitySyncedVersionOnlyRaises(t *testing.T) {
	resetAntigravitySyncedVersion(t)
	t.Setenv(antigravityUserAgentEnv, "")
	if got, want := AntigravityUserAgent(), "antigravity/hub/2.40.0 (aidev_client; os_type=darwin; arch=arm64; cl=1042482837)"; got != want {
		t.Fatalf("builtin user agent = %q, want %q", got, want)
	}
	for _, version := range []string{"", "2.19.1", "2.40.0", "2.9.0", "2.42", "2.42.0-beta", "v2.42.0", "2.42.0.1", "2.+42.0", "9999999.0.0"} {
		if SetAntigravitySyncedClientVersion(version) {
			t.Errorf("version %q must not raise the effective version", version)
		}
	}
	if !SetAntigravitySyncedClientVersion("2.42.0") || SetAntigravitySyncedClientVersion("2.42.0") {
		t.Fatal("a newer version must take effect exactly once")
	}
	// No changelist is known for this release, so none may be claimed.
	if got, want := AntigravityUserAgent(), "antigravity/hub/2.42.0 (aidev_client; os_type=darwin; arch=arm64)"; got != want {
		t.Fatalf("synced user agent = %q, want %q", got, want)
	}
	if got := antigravityVersionFromUserAgent(AntigravityUserAgent()); got != "2.42.0" {
		t.Fatalf("ide_version = %q", got)
	}
}

func TestParseAntigravityHubManifestVersion(t *testing.T) {
	for manifest, want := range map[string]string{
		"version: 2.42.0\nfiles:\n  - url: x\n": "2.42.0",
		"version: '2.42.0' # current\r\n":       "2.42.0",
		"files:\n  version: 9.9.9\n":            "",
		"version: latest\n":                     "",
		"<html>":                                "",
	} {
		got, ok := ParseAntigravityHubManifestVersion(manifest)
		if ok != (want != "") || (ok && got != want) {
			t.Errorf("manifest %q = %q, %v; want %q", strings.TrimSpace(manifest), got, ok, want)
		}
	}
}

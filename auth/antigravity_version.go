package auth

import (
	"strconv"
	"strings"
	"sync/atomic"
)

const (
	// BuiltinAntigravityClientVersion is the lowest Antigravity Hub release
	// reported to Cloud Code, which can withhold models from outdated clients.
	// The effective version is the larger of this and the version read from the
	// Hub update manifest, so a bad manifest can never downgrade it.
	BuiltinAntigravityClientVersion = "2.40.0"

	antigravityHubPlatform = "os_type=darwin; arch=arm64"
)

// antigravityHubChangelists maps Hub releases to the build changelist their
// User-Agent carries. Releases without a known changelist omit the field
// instead of borrowing another build's.
var antigravityHubChangelists = map[string]string{
	"2.38.0": "1035709027",
	"2.39.0": "1038497264",
	"2.40.0": "1042482837",
}

var antigravitySyncedClientVersion atomic.Value // string

// parseAntigravityClientVersion accepts only a plain major.minor.patch.
func parseAntigravityClientVersion(version string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(version, ".")
	if len(parts) != len(out) {
		return out, false
	}
	for i, part := range parts {
		if part == "" || len(part) > 6 || strings.Trim(part, "0123456789") != "" {
			return out, false
		}
		out[i], _ = strconv.Atoi(part)
	}
	return out, true
}

func antigravityClientVersionNewer(a, b string) bool {
	left, ok := parseAntigravityClientVersion(a)
	if !ok {
		return false
	}
	right, ok := parseAntigravityClientVersion(b)
	if !ok {
		return true
	}
	for i := range left {
		if left[i] != right[i] {
			return left[i] > right[i]
		}
	}
	return false
}

// SetAntigravitySyncedClientVersion publishes a version read from the update
// manifest and reports whether it raised the effective version. An invalid or
// older version is ignored.
func SetAntigravitySyncedClientVersion(version string) bool {
	version = strings.TrimSpace(version)
	if !antigravityClientVersionNewer(version, EffectiveAntigravityClientVersion()) {
		return false
	}
	antigravitySyncedClientVersion.Store(version)
	return true
}

// EffectiveAntigravityClientVersion is max(builtin, synced).
func EffectiveAntigravityClientVersion() string {
	if synced, ok := antigravitySyncedClientVersion.Load().(string); ok && antigravityClientVersionNewer(synced, BuiltinAntigravityClientVersion) {
		return synced
	}
	return BuiltinAntigravityClientVersion
}

func antigravityHubUserAgent(version string) string {
	metadata := "aidev_client; " + antigravityHubPlatform
	if changelist := antigravityHubChangelists[version]; changelist != "" {
		metadata += "; cl=" + changelist
	}
	return "antigravity/hub/" + version + " (" + metadata + ")"
}

// ParseAntigravityHubManifestVersion reads the top-level version of an
// electron-builder update manifest. Indented keys belong to individual files.
func ParseAntigravityHubManifestVersion(manifest string) (string, bool) {
	for _, line := range strings.Split(manifest, "\n") {
		value, ok := strings.CutPrefix(line, "version:")
		if !ok {
			continue
		}
		value, _, _ = strings.Cut(value, " #")
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		_, valid := parseAntigravityClientVersion(value)
		return value, valid
	}
	return "", false
}

package proxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
)

const (
	antigravityVersionSyncInterval = 6 * time.Hour
	antigravityManifestLimit       = 16 << 10
)

// antigravityHubManifestURL is the update feed of the official desktop client.
// A variable so tests can point it at a local server.
var antigravityHubManifestURL = "https://antigravity-hub-auto-updater-974169037036.us-central1.run.app/manifest/latest-arm64-mac.yml"

// AntigravityVersionSyncDisabled reports whether the manifest lookup is off:
// explicitly, or because ANTIGRAVITY_USER_AGENT already fixes the identity.
func AntigravityVersionSyncDisabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ANTIGRAVITY_DISABLE_VERSION_SYNC"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return auth.AntigravityUserAgentOverridden()
}

func fetchAntigravityHubVersion(ctx context.Context, proxyURL string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, antigravityHubManifestURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "codex2api")
	req.Header.Set("Cache-Control", "no-cache")
	client, closeClient := newVersionSyncClient(antigravityHubManifestURL, proxyURL, 20*time.Second)
	defer closeClient()
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, antigravityManifestLimit))
	if err != nil {
		return "", err
	}
	version, ok := auth.ParseAntigravityHubManifestVersion(string(body))
	if !ok {
		return "", errors.New("no valid version in the update manifest")
	}
	return version, nil
}

// SyncAntigravityClientVersion reads the current Hub release and reports
// whether it raised the version sent to Cloud Code.
func SyncAntigravityClientVersion(ctx context.Context, proxyURL string) (bool, error) {
	version, err := fetchAntigravityHubVersion(ctx, proxyURL)
	if err != nil {
		return false, err
	}
	return auth.SetAntigravitySyncedClientVersion(version), nil
}

// StartAntigravityVersionSync checks the Hub release at startup and then every
// few hours. A failure keeps the current version. onRaised runs after a newer
// version takes effect, since it can unlock models in the account catalogs.
func StartAntigravityVersionSync(ctx context.Context, db *database.DB, proxyResolver func() string, onRaised func()) {
	if db == nil || AntigravityVersionSyncDisabled() {
		return
	}
	db.RunBackgroundTask(func(lifecycle context.Context) {
		taskCtx, cancel := context.WithCancel(lifecycle)
		defer cancel()
		defer context.AfterFunc(ctx, cancel)()
		ticker := time.NewTicker(antigravityVersionSyncInterval)
		defer ticker.Stop()
		for {
			proxyURL := ""
			if proxyResolver != nil {
				proxyURL = proxyResolver()
			}
			raised, err := SyncAntigravityClientVersion(taskCtx, proxyURL)
			switch {
			case taskCtx.Err() != nil:
				return
			case err != nil:
				log.Printf("[antigravity-version-sync] 同步失败，继续使用 %s: %v", auth.EffectiveAntigravityClientVersion(), err)
			case raised:
				log.Printf("[antigravity-version-sync] 生效版本 %s", auth.EffectiveAntigravityClientVersion())
				if onRaised != nil {
					onRaised()
				}
			}
			select {
			case <-taskCtx.Done():
				return
			case <-ticker.C:
			}
		}
	})
}

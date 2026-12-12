package auth

import (
	"net/url"
	"strings"
)

const IgnoreDefaultTierKey = "ignore_default_tier_downgrade"

// CustomResponsesRelay excludes OpenAI's public and regional API endpoints,
// regardless of the configured scheme, path, port or hostname casing.
func CustomResponsesRelay(baseURL string) bool {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := strings.ToLower(strings.TrimRight(u.Hostname(), "."))
	return host != "" && host != "openai.com" && !strings.HasSuffix(host, ".openai.com") && host != "chatgpt.com" && !strings.HasSuffix(host, ".chatgpt.com")
}

// IgnoreDefaultTierDowngrade is sampled once for each dispatch attempt.
func (a *Account) IgnoreDefaultTierDowngrade() bool {
	if a == nil {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.IgnoreDefaultTier && a.isOpenAIResponsesAPILocked() && CustomResponsesRelay(a.BaseURL)
}

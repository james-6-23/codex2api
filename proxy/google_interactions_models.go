package proxy

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/codex2api/auth"
	"github.com/codex2api/database"
	"github.com/codex2api/security"
	"github.com/gin-gonic/gin"
)

// API-key Interactions accepts Google AI Studio model names. Cloud Code
// role IDs, disabled placeholders and non-text endpoints have no such route.
var googleInteractionsID = regexp.MustCompile(`^gemini-[a-z0-9][a-z0-9.-]*$`)

func googleInteractionsTextModel(id string) bool {
	if !googleInteractionsID.MatchString(id) || security.ValidateModelName(id) != nil || !antigravityResponsesTextModel(id) {
		return false
	}
	for _, part := range strings.Split(id, "-") {
		switch part {
		case "tiered", "internal", "orchestrator", "agent", "sonar", "live", "tts", "embedding", "banana", "audio", "image":
			return false
		}
	}
	if at := strings.LastIndexByte(id, '-'); at > 0 {
		if _, known := antigravityLogicalCompatibilityModel(id[:at]); known && slices.Contains(antigravityDynamicLevels[:], id[at+1:]) {
			_, valid := antigravityCompatibilityAlias(id)
			return valid
		}
	}
	return true
}

// GoogleInteractionsModelIDs normalizes declarations for storage and display.
// Older admin forms persisted some API-key choices as Cloud Code backing
// names. Decode only those known aliases, never send them to Google AI Studio.
func GoogleInteractionsModelIDs(models []string) []string {
	out := make([]string, 0, len(models))
	for _, id := range models {
		id = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(id)), "models/")
		switch id {
		case "gemini-3.7-flash-tiered", "gemini-3.8-flash-tiered":
			id = strings.TrimSuffix(id, "-tiered")
		case "gemini-pro-agent":
			id = "gemini-3.1-pro-high"
		}
		if googleInteractionsTextModel(id) {
			out = append(out, id)
		}
	}
	return auth.NormalizeAccountModels(out)
}

// GoogleInteractionsPublicModelIDs expands a declared logical model into
// fixed IDs for key filtering. A single fixed ID never grants its siblings.
func GoogleInteractionsPublicModelIDs(models []string) []string {
	var out []string
	for _, id := range GoogleInteractionsModelIDs(models) {
		if logical, known := antigravityLogicalCompatibilityModel(id); known {
			for _, variant := range logical.variants {
				out = append(out, id+"-"+variant.level)
			}
		} else {
			out = append(out, id)
		}
	}
	return orderGoogleInteractionsIDs(out)
}

// Admin probes select the first model. Keep lower effort choices first
// within each family, including when individual tiers were declared.
func orderGoogleInteractionsIDs(ids []string) []string {
	ids = auth.NormalizeAccountModels(ids)
	slices.SortStableFunc(ids, func(a, b string) int {
		left, l := googleInteractionsFixedTier(a)
		right, r := googleInteractionsFixedTier(b)
		if left != right {
			return strings.Compare(left, right)
		}
		return slices.Index(antigravityDynamicLevels[:], l) - slices.Index(antigravityDynamicLevels[:], r)
	})
	return ids
}

type googleInteractionsCatalog struct {
	models []string
	rules  []modelMappingRule
}

func googleInteractionsCatalogForAccount(account *auth.Account) googleInteractionsCatalog {
	return googleInteractionsCatalog{
		models: GoogleInteractionsModelIDs(account.AntigravityModels()),
		rules:  parseModelMappingRules(account.OpenAIResponsesModelMapping()),
	}
}

func (cat googleInteractionsCatalog) publishedIDs() []string {
	models := GoogleInteractionsPublicModelIDs(cat.models)
	if len(cat.rules) == 0 {
		return models
	}
	for _, rule := range cat.rules {
		if !rule.Wildcard {
			models = append(models, rule.From)
		}
	}
	available := models[:0]
	for _, id := range models {
		if _, _, err := cat.resolve(id, ""); err == nil {
			available = append(available, id)
		}
	}
	return orderGoogleInteractionsIDs(available)
}

func googleInteractionsModelError(message string) error {
	return &Error{Code: "unsupported_model", Type: ErrorTypeInvalidRequest, HTTPStatus: http.StatusBadRequest, Message: message}
}

// Aliases like "fast" are allowed only when explicitly named. Wildcards
// must not make another provider's namespace eligible for this channel.
func (cat googleInteractionsCatalog) permitsSource(id string) bool {
	if strings.HasPrefix(id, "gemini-") {
		return googleInteractionsTextModel(id)
	}
	if id == "" || security.ValidateModelName(id) != nil || AntigravityDisabledModel(id) {
		return false
	}
	for _, prefix := range []string{"claude-", "gpt-", "grok-", "chat_", "tab_", "imagen-", "models/"} {
		if strings.HasPrefix(id, prefix) {
			return false
		}
	}
	return slices.ContainsFunc(cat.rules, func(rule modelMappingRule) bool { return !rule.Wildcard && strings.EqualFold(rule.From, id) })
}

// Resolve account mappings before checking entitlement. The selector for
// Interactions is always a public model and a separate thinking_level.
func (cat googleInteractionsCatalog) resolve(model, effort string) (string, string, error) {
	id := strings.ToLower(strings.TrimSpace(model))
	if !cat.permitsSource(id) {
		return "", "", googleInteractionsModelError("Google Interactions requires a public Gemini text model")
	}
	source, fixed := googleInteractionsFixedTier(id)
	target, mapped := resolveModelMappingFromRules(id, cat.rules, cat.models)
	if !mapped && fixed != "" {
		if mappedBase, ok := resolveModelMappingFromRules(source, cat.rules, cat.models); ok {
			target = mappedBase
		}
	}
	target = strings.ToLower(strings.TrimSpace(target))
	if !googleInteractionsTextModel(target) {
		return "", "", googleInteractionsModelError("Google Interactions mapping requires a public Gemini text target")
	}

	base, level := googleInteractionsFixedTier(target)
	if level == "" {
		if fixed != "" {
			effort = fixed
		}
		effort = strings.ToLower(strings.TrimSpace(effort))
		switch effort {
		case "", "low", "medium", "high", "minimal", "none", "xhigh", "max", "ultra":
		default:
			return "", "", googleInteractionsModelError("Unsupported reasoning effort for Gemini")
		}
		if logical, known := antigravityLogicalCompatibilityModel(base); known {
			reasoning := map[string]any{}
			if effort != "" {
				reasoning["effort"] = effort
			}
			variant, _ := antigravityResolvedVariant(logical.id, reasoning)
			level = variant.level
		} else if !strings.HasPrefix(base, "gemini-2.") {
			switch effort {
			case "max", "ultra":
				level = "high"
			case "none":
				level = ""
			case "xhigh":
				return "", "", googleInteractionsModelError("Unsupported reasoning effort for Gemini")
			default:
				level = effort
			}
		}
	}

	// Recheck at the transport boundary in case the catalog changed after
	// scheduling. An explicit list with no usable targets must fail closed.
	if !slices.Contains(cat.models, base) && (level == "" || !slices.Contains(cat.models, base+"-"+level)) {
		return "", "", googleInteractionsModelError("Google Interactions model is unavailable on this account")
	}
	if base == "gemini-3.1-pro" {
		base = "gemini-3.1-pro-preview"
	}
	return base, level, nil
}

func googleInteractionsFixedTier(id string) (base, level string) {
	if fixed, ok := antigravityCompatibilityAlias(id); ok && strings.HasPrefix(id, "gemini-") {
		return strings.TrimSuffix(id, "-"+fixed.level), fixed.level
	}
	return id, ""
}

func googleInteractionsModel(account *auth.Account, model string, body []byte) (wireModel, level string, err error) {
	if account == nil || account.AntigravityAuthKind() != auth.AntigravityAuthKindAPIKey {
		return "", "", googleInteractionsModelError("Google Interactions requires a Gemini API key account")
	}
	return googleInteractionsCatalogForAccount(account).resolve(model, extractReasoningEffort(body))
}

func (h *Handler) shouldFoldGoogleInteractionsChat(c *gin.Context, model string) bool {
	logical, known := antigravityLogicalCompatibilityModel(model)
	if !known || h == nil || h.store == nil || !strings.HasPrefix(logical.id, "gemini-") || !auth.AntigravityExperimentalInteractionsEnabled() {
		return false
	}
	channel := requestUpstreamChannel(c)
	if channel != database.UpstreamChannelAuto && channel != database.UpstreamChannelAntigravity {
		return false
	}
	keyID, now, found := requestAPIKeyID(c), time.Now(), false
	pinnedID, pinned := pinnedAccountIDFromContext(c)
	for _, account := range h.store.Accounts() {
		if !h.accountVisibleToAPIKey(account, keyID, now) || (pinned && account.ID() != pinnedID) {
			continue
		}
		if account.AntigravityAuthKind() == auth.AntigravityAuthKindAPIKey {
			catalog := googleInteractionsCatalogForAccount(account)
			for _, variant := range logical.variants {
				if _, _, err := catalog.resolve(logical.id+"-"+variant.level, ""); err == nil {
					found = true
					break
				}
			}
			continue
		}
		if channel == database.UpstreamChannelAuto && !account.IsAntigravityAPI() && accountServesModelDirectly(account, model) {
			return false // Preserve a real bare route on another channel.
		}
	}
	return found
}

// An auto key can address an ordinary relay and Interactions by the same
// bare name. Preserve that name on the relay but independently authorize
// the tier Interactions would run, including after a retry or failover.
func googleInteractionsChatTierFilter(c *gin.Context, model string, body []byte, filter auth.AccountFilter) auth.AccountFilter {
	row := apiKeyRowFromContext(c)
	if row == nil || len(row.Limits.ModelDeny) == 0 || requestUpstreamChannel(c) != database.UpstreamChannelAuto {
		return filter
	}
	logical, known := antigravityLogicalCompatibilityModel(model)
	if !known || !strings.HasPrefix(logical.id, "gemini-") || !auth.AntigravityExperimentalInteractionsEnabled() {
		return filter
	}
	_, tier, err := antigravityFoldLogicalModelWithEffort(body, model, extractReasoningEffort(body))
	if err == nil && checkAPIKeyModel(tier, row.Limits) == "" {
		return filter
	}
	return func(account *auth.Account) bool {
		return account.AntigravityAuthKind() != auth.AntigravityAuthKindAPIKey && filter(account)
	}
}

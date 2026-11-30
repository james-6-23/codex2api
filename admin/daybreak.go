package admin

import (
	"context"
	"log"

	"github.com/codex2api/proxy"
	"github.com/codex2api/security"
)

func (h *Handler) refreshImportedDaybreak(ctx context.Context, id int64) {
	account := h.store.FindByID(id)
	if account == nil || !isCodexOAuthAccount(account) || account.IsCodexAgentIdentity() {
		return
	}
	if _, _, err := h.syncCodexModels(ctx, account, false); err != nil {
		log.Printf("[账号 %d] Codex 模型和能力预热失败，保留已有结果: %s", id, security.SanitizeLog(err.Error()))
	}
}

func (h *Handler) codexPricingModelIDs(ctx context.Context) []string {
	models := proxy.SupportedModelIDs(ctx, h.db)
	if h.store != nil {
		models = append(models, proxy.DaybreakModelIDs(h.store.Accounts(), models)...)
	}
	return models
}

func (h *Handler) addDaybreakCatalogModels(catalog *proxy.ModelCatalog) {
	if h.store == nil || catalog == nil {
		return
	}
	aliases := proxy.DaybreakModelIDs(h.store.Accounts(), catalog.Models)
	known := make(map[string]bool, len(catalog.Items))
	for _, item := range catalog.Items {
		known[item.ID] = true
	}
	for _, alias := range aliases {
		if known[alias] {
			continue
		}
		catalog.Models = append(catalog.Models, alias)
		catalog.Items = append(catalog.Items, proxy.ModelInfo{
			ID: alias, Enabled: true, Category: "codex", Source: "daybreak",
		})
	}
}

package proxy

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/codex2api/api"
	"github.com/codex2api/auth"
	"github.com/codex2api/database"
)

// CatalogObservation describes the actual Codex declarations seen by this
// instance. API key discovery separately checks every eligible route.
type CatalogObservation struct {
	api.ModelTokenLimits
	Reasoning  []api.ModelReasoningLevel `json:"supported_reasoning_levels,omitempty"`
	ImageInput *bool                     `json:"image_input,omitempty"`
	LastSeen   time.Time                 `json:"observed_at"`
	Accounts   int                       `json:"accounts"`
}

func CatalogObservations(ctx context.Context, db *database.DB, accounts []*auth.Account) (map[string]*CatalogObservation, error) {
	result := make(map[string]*CatalogObservation)
	for batch := range slices.Chunk(accounts, 512) {
		candidates := make(map[int64]*auth.Account)
		var ids []int64
		for _, a := range batch {
			if a == nil || a.IsRelayStyle() {
				continue
			}
			ids = append(ids, a.ID())
			candidates[a.ID()] = a
		}
		snapshots, err := db.ListModelCapabilities(ctx, ids)
		if err != nil {
			return nil, err
		}
		for id, snapshot := range snapshots {
			a := candidates[id]
			if a == nil || a.GetCredentialGeneration() != snapshot.CredentialGeneration {
				continue
			}
			for slug, fields := range snapshot.Models {
				if !a.SupportsCodexModel(slug) {
					continue
				}
				choice := accountModelReasoning(a, slug, slug, snapshots)
				var image *bool
				if raw := fields["input_modalities"]; validCodexCapability("modalities", raw) {
					var modes []string
					if json.Unmarshal(raw, &modes) == nil && len(modes) > 0 {
						v := slices.Contains(modes, "image")
						image = &v
					}
				}
				key := strings.ToLower(slug)
				when := time.Unix(0, snapshot.ObservedAt).UTC()
				if item := result[key]; item != nil {
					choices := []modelReasoningChoice{{limits: item.ModelTokenLimits, levels: item.Reasoning}, choice}
					item.ModelTokenLimits = commonTokenLimits(choices)
					item.Reasoning, _ = commonModelReasoning(choices)
					if item.ImageInput == nil || image == nil || *image != *item.ImageInput {
						item.ImageInput = nil
					}
					if when.After(item.LastSeen) {
						item.LastSeen = when
					}
					item.Accounts++
				} else {
					result[key] = &CatalogObservation{ModelTokenLimits: choice.limits, Reasoning: choice.levels, ImageInput: image, LastSeen: when, Accounts: 1}
				}
			}
		}
	}
	return result, nil
}

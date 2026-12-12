package proxy

import (
	"encoding/json"
	"net/http"

	"github.com/codex2api/api"
	"github.com/codex2api/auth"
	"github.com/tidwall/gjson"
)

// Persistent HTTP turns need a full, account-bound snapshot. Keep them out of
// the portable HTTP tool cache and out of every WebSocket lane. The shared
// native cache already enforces credential generation, size and TTL limits.
const persistentHTTPPrefix = nativeWSCachePrefix + "http-persistent:"

// As on native WS, the budget applies to the whole reconstructed turn. A
// cached prefix that fit by itself must not make an oversized replay possible.
func persistentHTTPReplayFits(history []json.RawMessage, input gjson.Result) bool {
	config := GetResponseCacheAppliedConfig()
	count, size := len(history), responseContextLogicalBytes(history)
	if input.Type == gjson.String {
		count++
		size += int64(len(input.Raw) + len(`{"role":"user","content":}`))
	} else if input.IsArray() {
		input.ForEach(func(_, item gjson.Result) bool {
			count++
			size += int64(len(item.Raw))
			return count <= config.MaxItems && size <= config.ReconstructMaxBytes
		})
	}
	return count <= config.MaxItems && size <= config.ReconstructMaxBytes
}

func lookupCodexHTTPHistory(owner, persistentOwner, responseID string) responseCacheLookupResult {
	if persistentOwner == "" {
		return getResponseCacheForReplay(owner, responseID)
	}
	history := nativeWSContextLookup(persistentOwner, responseID)
	if history.Kind == responseCacheLookupMiss {
		return getResponseCacheForReplay(owner, responseID)
	}
	if history.Kind == responseCacheLookupHit {
		if history.nativeProvenance == nil || history.nativeProvenance.accountID <= 0 {
			history = responseCacheLookupResult{Kind: responseCacheLookupBackendCorrupt}
		} else {
			for i, item := range history.Items {
				raw, err := nativeWSReplayItemChecked(gjson.ParseBytes(item), true)
				if err != nil {
					history = responseCacheLookupResult{Kind: responseCacheLookupBackendCorrupt}
					break
				}
				history.Items[i] = raw
			}
		}
	}
	recordResponseCacheLookup(owner, history)
	return history
}

func persistentReplayAccountFilter(filter auth.AccountFilter, previous *nativeWSReplayProvenance) auth.AccountFilter {
	return func(account *auth.Account) bool {
		return account != nil && account.ID() == previous.accountID &&
			previous.matches(nativeWSAccountProvenance(account)) && (filter == nil || filter(account))
	}
}

func hasPersistentTimingItems(items []json.RawMessage) bool {
	for _, item := range items {
		switch gjson.GetBytes(item, "type").String() {
		case "reasoning_deadline", "current_time_reminder", "clock_call", "clock_call_output":
			return true
		}
	}
	return false
}

// Only cache a complete response after the client-facing commit. The ordinary
// HTTP write policy still applies, including on-demand owners and size bounds.
func cacheCodexHTTPHistory(owner string, snapshot nativeWSCompletedContext, overflow bool) {
	if snapshot.owner == "" {
		cacheCompletedResponseWithOutputItems(owner, []byte(snapshot.input), snapshot.completed, snapshot.outputs)
		return
	}
	if overflow || snapshot.provenance == nil || skipResponseCacheWrite(owner) {
		return
	}
	cacheNativeWSContext(snapshot)
}

func persistentWSHistoryError(previous *responseCacheLookupResult, account *auth.Account) *api.APIError {
	if previous == nil || !hasPersistentTimingItems(previous.Items) {
		return nil
	}
	if !previous.nativeProvenance.matches(nativeWSAccountProvenance(account)) {
		return nativeResponsesWSContextError(responsesWSContextUnavailable(http.StatusConflict, "incompatible_persistent_context"))
	}
	return nil
}

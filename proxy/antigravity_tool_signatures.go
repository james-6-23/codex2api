package proxy

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/codex2api/auth"
)

// Responses, Chat and Messages have no common signature field. Keep opaque
// signatures local to this process, never in client-visible call IDs or the
// shared conversation store. A miss keeps the legacy compatibility fallback.
const (
	antigravitySignatureTTL          = 30 * time.Minute
	antigravitySignatureLimit        = 64 << 10
	antigravitySignatureCacheBytes   = 8 << 20
	antigravitySignatureCacheEntries = 4096
)

type antigravityToolSessionKey struct{}

type antigravityToolSession struct {
	owner              int64
	explicit, affinity string
}

func withAntigravityToolSession(ctx context.Context, apiKeyID int64, identity requestSessionIdentity) context.Context {
	// Never correlate by a prompt-derived seed, a shared anonymous identity
	// or the implicit API-key-wide session.
	if apiKeyID <= 0 || (identity.explicitUpstreamID == "" && !identity.hasDownstreamAffinity) {
		return ctx
	}
	return context.WithValue(ctx, antigravityToolSessionKey{}, antigravityToolSession{apiKeyID, identity.explicitUpstreamID, identity.affinityID})
}

type antigravityToolReplay struct {
	scope [sha256.Size]byte
	cache *antigravitySignatureCache
}

var antigravitySignatures antigravitySignatureCache

func newAntigravityToolReplay(ctx context.Context, account *auth.Account, generation int64, project, model, wireModel, cloudSession string) *antigravityToolReplay {
	session, ok := ctx.Value(antigravityToolSessionKey{}).(antigravityToolSession)
	if !ok || cloudSession == "" || account.ID() <= 0 || generation != account.GetCredentialGeneration() || !antigravityGeminiNeedsToolSignature(wireModel) {
		return nil
	}
	// A local affinity can span multiple upstream conversations. Require the
	// actual Cloud Code session selected for this request to match as well.
	scope, err := json.Marshal([]any{session.owner, session.explicit, session.affinity, cloudSession, account.ID(), generation, project, model, wireModel})
	if err != nil {
		return nil
	}
	return &antigravityToolReplay{scope: sha256.Sum256(scope), cache: &antigravitySignatures}
}

// Marshal decoded arguments on both paths so JSON object order and spacing
// don't affect a match. A changed tool, call ID or value must not match.
func (r *antigravityToolReplay) key(id, name string, args any) ([sha256.Size]byte, bool) {
	h := sha256.New()
	h.Write(r.scope[:])
	if id == "" || name == "" || json.NewEncoder(h).Encode([]any{id, name, args}) != nil {
		return [sha256.Size]byte{}, false
	}
	return [sha256.Size]byte(h.Sum(nil)), true
}

func (r *antigravityToolReplay) remember(calls []antigravityFunctionCall) {
	if r == nil {
		return
	}
	for _, call := range calls {
		// A large integer must not match the signature of a neighboring ID.
		var args any = map[string]any{}
		if strings.TrimSpace(call.Arguments) != "" {
			raw := []byte(call.Arguments)
			if !json.Valid(raw) || decodeGrokJSONPreservingNumbers(raw, &args) != nil {
				continue
			}
		}
		if key, ok := r.key(call.CallID, call.Name, args); ok {
			r.cache.put(key, call.signature, time.Now())
		}
	}
}

func (r *antigravityToolReplay) lookup(call map[string]any) string {
	if r == nil {
		return ""
	}
	id, _ := call["id"].(string)
	name, _ := call["name"].(string)
	key, ok := r.key(id, name, call["args"])
	if !ok {
		return ""
	}
	return r.cache.get(key, time.Now())
}

type antigravitySignatureEntry struct {
	key     [sha256.Size]byte
	value   string
	expires time.Time
}

type antigravitySignatureCache struct {
	mu      sync.Mutex
	entries map[[sha256.Size]byte]*list.Element
	order   list.List // Oldest writes expire first. Reads never extend retention.
	bytes   int
}

func (c *antigravitySignatureCache) remove(e *list.Element) {
	entry := c.order.Remove(e).(antigravitySignatureEntry)
	delete(c.entries, entry.key)
	c.bytes -= len(entry.value)
}

func (c *antigravitySignatureCache) get(key [sha256.Size]byte, now time.Time) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[key]; e != nil {
		entry := e.Value.(antigravitySignatureEntry)
		if now.Before(entry.expires) {
			return entry.value
		}
		c.remove(e)
	}
	return ""
}

func (c *antigravitySignatureCache) put(key [sha256.Size]byte, signature string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// A completed call supersedes any previous call with the same identity,
	// even if its new signature cannot be retained.
	if e := c.entries[key]; e != nil {
		c.remove(e)
	}
	if len(signature) > antigravitySignatureLimit || signature == "" || signature == antigravityGeminiSkipThoughtSignature {
		return
	}
	if c.entries == nil {
		c.entries = make(map[[sha256.Size]byte]*list.Element)
	}
	for e := c.order.Front(); e != nil; e = c.order.Front() {
		if len(c.entries) < antigravitySignatureCacheEntries && c.bytes+len(signature) <= antigravitySignatureCacheBytes && now.Before(e.Value.(antigravitySignatureEntry).expires) {
			break
		}
		c.remove(e)
	}
	c.entries[key] = c.order.PushBack(antigravitySignatureEntry{key, strings.Clone(signature), now.Add(antigravitySignatureTTL)})
	c.bytes += len(signature)
}

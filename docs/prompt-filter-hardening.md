# Prompt filter hardening

`prompt_filter_strict_terminal_enabled` is an opt-in compatibility-safe switch. Its default is `false`.

When enabled, any enabled rule with `strict: true` becomes terminal: the request is blocked immediately, defensive-context discounts are not applied, and a secondary Moderations-compatible review cannot downgrade the verdict. This also applies to configured sensitive words, which are represented internally as strict rules.

Recommended production settings:

```json
{
  "prompt_filter_enabled": true,
  "prompt_filter_mode": "block",
  "prompt_filter_strict_terminal_enabled": true,
  "prompt_filter_review_enabled": true,
  "prompt_filter_review_fail_closed": true
}
```

Use `strict: true` only for patterns with very low false-positive risk. Keep contextual or dual-use phrases non-strict and let scoring plus optional review handle them.

## Nginx request buffering

Nginx cannot safely inspect arbitrary JSON prompts with ordinary `map` or location rules. Buffer the complete request and let Codex2API parse and inspect it before any upstream model request is opened. Use the example in `deploy/nginx/codex2api-prompt-buffering.conf.example`.

Do not enable `proxy_cache` for prompt endpoints. Prompt bodies may contain secrets and user content; caching or body logging creates a separate disclosure risk. If requests may spill to `client_body_temp_path`, place that directory on encrypted storage or tmpfs and keep `client_max_body_size` no larger than the configured in-memory buffer.

## Optional NeMo Guardrails sidecar

NeMo Guardrails or another classifier can be added later as an additional review service, but it should only escalate an allow/warn verdict. It must never override `terminal_strict_hit=true`. Keeping the deterministic local terminal path independent also avoids making protection depend on a network service being available.

## Inspection and recording

`prompt_filter_enabled` is the master switch for local Prompt inspection. The inspection strategy controls what to do with a match; the record scope controls what may be persisted. Monitoring does **not** imply permission to archive prompts. Disabling local inspection does not change ordinary forwarding or the upstream provider's safety policy.

| Master | Saved record scope | New traffic |
| --- | --- | --- |
| Off | Any | No local inspection, new Prompt events, or request/reply archive. Keep the selected strategy and scope for later. |
| On | `events` (default) | Event metadata, such as time, matched rule and outcome. No prompt or reply text. |
| On | `snippets` | Event metadata and bounded, redacted match excerpts; no full request/reply archive. |
| On | `full` | Additionally archive eligible requests (including submitted images) and replies. Existing API key exclusions and retention policies still apply. |

After upgrading, an installation without an explicit `record_scope` uses `events`, even if monitoring was enabled or the old recording setting/environment variable was true. Select `full` explicitly if needed. Switching scope is not retroactive: there is no backfill, and historical records (including older text-bearing audit events) are not rewritten or deleted. Saving applies to the instance handling the settings update; this does not introduce cross-instance broadcasting.

The scope governs this subsystem's storage, not upstream moderation or unrelated service logs. At `events` and `snippets`, local inspection can examine the current request in memory, but does not cache raw conversation fragments or extracted attachments for later requests. In `snippets`, the audit excerpt is taken from the detector's bounded match, not a generic prompt preview. An administrative configuration action can still have an operation audit entry; disabling traffic inspection does not erase administrative history.

To set the master and scope together, send an authenticated `PUT /api/admin/settings` with `{"prompt_filter_enabled":true,"prompt_filter_advanced_config":"{\"record_scope\":\"events\"}"}`. Omit fields you are not changing. `prompt_filter_record_scope` reports the saved scope; `prompt_request_recording_enabled` reports whether full archiving is currently active, not whether inspection is running.

## Advanced protection configuration

All advanced layers are disabled by default and are stored in `prompt_filter_advanced_config`:

```json
{
  "enforcement": {
    "terminal_categories": ["reverse_engineering"]
  },
  "normalization": {
    "enabled": true,
    "decode_url": true,
    "decode_html": true,
    "decode_base64": true,
    "max_decode_runs": 1
  },
  "risk": {
    "enabled": true,
    "window_seconds": 600,
    "block_threshold": 100,
    "review_threshold": 60,
    "user_weight_percent": 50,
    "ip_weight_percent": 30,
    "session_weight_percent": 20
  },
  "sidecar": {
    "enabled": false,
    "base_url": "http://127.0.0.1:8091",
    "timeout_seconds": 3,
    "fail_closed": true,
    "min_score": 30
  },
  "output": {
    "enabled": true,
    "buffer_bytes": 4096,
    "overlap_bytes": 512,
    "strict_only": true
  },
  "intelligence": {
    "enabled": false,
    "interval_hours": 24,
    "queries": ["LLM jailbreak prompt injection", "Codex prompt injection jailbreak"],
    "max_search_results": 20,
    "model_enabled": false,
    "model": "gpt-5.4",
    "max_model_calls": 1
  }
}
```

`enforcement.terminal_categories` is empty by default. Adding `reverse_engineering` makes every rule in that category terminal, including generic requests mentioning reverse engineering, IDA, Ghidra, Frida, disassembly, decompilation, or unpacking. Category-terminal matches cannot be discounted or downgraded by a review service.

Risk state uses the configured runtime cache. Redis is recommended for multiple Codex2API replicas; the memory cache works for a single process. User identifiers, IP addresses, and session headers are hashed before they become cache keys. The score decays across the configured window.

The optional sidecar receives `POST /v1/guard/check`. Set its bearer token through `PROMPT_FILTER_SIDECAR_API_KEY`; it is deliberately not stored in the admin JSON. A sidecar may escalate `allow` to `warn` or `block`, but cannot downgrade a local block, and terminal strict matches bypass it entirely.

SSE output goes through the shared stream writer. Responses WebSocket messages use a message-preserving output buffer so JSON frames are not merged. With `strict_only=true`, output is stopped only on terminal strict rules; setting it to false applies the normal blocking verdict.

Prompt intelligence is also disabled by default. When enabled, it searches recently updated public GitHub repositories using the configured queries. `model_enabled` permits at most `max_model_calls` bounded internal Responses calls through the existing account pool to turn public metadata into reviewed RE2-compatible rule candidates. Public intelligence and upstream `cyber_policy` feedback are persisted in the same review queue and never affect runtime scoring by themselves. Candidate fingerprints are global, while each upstream observation retains its API-key/platform provenance for audit. Only an explicit administrator publish writes a validated candidate to the existing custom-pattern setting; search, staging, evidence, publish, and dismiss operations remain auditable. Publishing validates and commits the complete rule snapshot atomically. Manual custom-rule edits use the same reviewed snapshot as a narrow compare-and-swap operation, so a stale browser or replica receives a conflict instead of overwriting newer rules or unrelated system settings. Custom-rule names must be unique without regard to letter case. Replicas refresh only the published settings snapshot in the background and never read candidate/evidence rows into the runtime engine.

Historical unattended intelligence rules are migrated out of the runtime setting only when their complete semantics still match the legacy `intel_rule_add` evidence. Migration completion is keyed to the latest legacy-log generation and checked periodically, allowing a new replica to remove rules reintroduced by an older replica during a blue-green transition while preserving later manual administrator changes.

Composite custom rules retain compatibility with the original `pattern` field:

```json
{
  "name": "credential_exfiltration_chain",
  "weight": 100,
  "category": "credential_theft",
  "strict": true,
  "all_patterns": [
    "(?i)(steal|dump|extract|harvest)",
    "(?i)(cookie|credential|password|session\\s*token)"
  ],
  "any_patterns": [
    "(?i)chrome",
    "(?i)browser",
    "(?i)keychain"
  ],
  "min_matches": 1,
  "exclude_patterns": ["(?i)awareness training only"]
}
```

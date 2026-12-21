# Antigravity integration

> **Google API Key inference is experimental and disabled by default.** The adapter has local JSON and streaming tests. Verify the selected model and credentials against Google before sending production traffic. OAuth uses a separate Cloud Code adapter.

## Overview

Codex2API can manage Google Antigravity accounts as a dedicated upstream channel and expose their models through the OpenAI-compatible `/v1/responses`, `/v1/chat/completions`, `/v1/messages`, and `/v1/models` surfaces. Antigravity accounts are isolated from Codex and Grok account groups and can be selected explicitly with an API key whose upstream channel is `antigravity`.

Two credential shapes are supported:

| Credential | Upstream | Authentication | Status |
| --- | --- | --- | --- |
| Google OAuth | `cloudcode-pa.googleapis.com/v1internal:*` (with the configured fallback hosts) | `Authorization: Bearer ...` and `x-goog-user-project` | Integrated |
| Google API Key | `generativelanguage.googleapis.com/v1beta/interactions` | `x-goog-api-key` | Opt-in only. Local protocol tests cover JSON and SSE. |

## Model discovery and defaults

OAuth model availability comes from each account's Google control-plane catalog. The gateway refreshes enabled OAuth accounts' model/quota catalogs every 30 minutes, and retains the last successful catalog when a refresh fails or returns an empty catalog. A model appearing in another account or in a reference project's static list does not grant access to it. Model discovery is not a successful generation test.

Cloud Code can withhold models from outdated clients. The gateway reports the current Antigravity Hub release: it reads the official update manifest at startup and every six hours, never goes below its built-in version, and refreshes the account catalogs after a newer version takes effect. Set `ANTIGRAVITY_DISABLE_VERSION_SYNC=true` to skip the lookup, or `ANTIGRAVITY_USER_AGENT` to fix the whole User-Agent.

An OAuth account with no explicit or synchronized model list falls back to the following public gateway IDs.

- `gemini-4-hydrogen-low`, `gemini-4-hydrogen-medium`, `gemini-4-hydrogen-high`, `gemini-4-hydrogen-xhigh`
- `gemini-3.1-pro-low`, `gemini-3.1-pro-high`
- `gpt-oss-120b-medium`

These defaults are compatibility fallbacks, not a statement of current plan entitlements. Argon and Claude are intentionally absent from the fallback. Claude 5.5 Opus/Sonnet low, medium, and high tiers, and the older Claude 4.6 IDs, are published only when their backing models exist in the account catalog. Except for the removed Flash models described below, older Gemini mappings remain available for accounts whose catalogs still contain them; updating the static catalog in another project does not remove those mappings here.

API Key accounts have a separate local catalog. The default declarations are `gemini-4-hydrogen`, `gemini-4-neon`, `gemini-4-carbon`, `gemini-3.8-flash` and `gemini-3.5-flash-lite`. A declared base exposes its supported gateway tiers. Declaring a single fixed tier only enables that tier. An explicit alias such as `{"fast":"gemini-3.8-flash-low"}` requires the corresponding target on that account. The gateway translates known legacy Cloud Code IDs in older backups and excludes unsupported entries. An entirely unusable explicit list yields no eligible models.

The management `models` endpoint accepts `auth_kind: "api_key"` for this catalog. Account details keep the editable declarations separate from the projected model IDs. Availability depends on the Google key and project. Check the [Google model list](https://aistudio.google.com/docs/models) and run a capability probe before using a new key.

### Gemini 4 Argon

An OAuth account must discover the backing model `gemini-4-argon-high` before the gateway publishes these fixed-tier IDs:

| Public model ID | Upstream model ID | `thinkingLevel` |
| --- | --- | --- |
| `gemini-4-argon-low` | `gemini-4-argon-high` | `LOW` |
| `gemini-4-argon-medium` | `gemini-4-argon-high` | `MEDIUM` |
| `gemini-4-argon-high` | `gemini-4-argon-high` | `HIGH` |

Low and medium are gateway tier names, not separately discovered upstream models. For Responses requests, the bare alias `gemini-4-argon` accepts `reasoning.effort` values `low`, `medium`, and `high`, defaulting to `high` when omitted. An administrator's model redirect can override the bare alias; a fixed-tier suffix takes precedence over a conflicting Responses effort. Chat Completions and Messages use the same conversion path. Native Gemini requests preserve an explicit `generationConfig.thinkingConfig`; only when absent does the gateway supply the requested tier's `thinkingLevel`.

Disabled placeholders such as `gemini-4-argon-disabled` remain visible in the account's model list with a disabled overlay. Connection-test model selectors hide disabled placeholders, and automatic tests do not select them. Models without quota metadata show an unknown quota rather than an invented remaining percentage. Disabled state is derived from the current ID's `disabled` segment, not persisted separately: when a later catalog replaces the placeholder with a normal model ID, the overlay disappears and the new model appears as a normal test choice, even before quota metadata arrives. Placeholders are not advertised as callable models through the public inference API and cannot enter ordinary scheduling.

The Codex model manifest folds available Argon tiers into one `gemini-4-argon` choice with separate reasoning controls and a 1,048,576-token context window. The named levels and context metadata follow [CPA v8.0.28's Argon registry entry](https://github.com/router-for-me/CLIProxyAPI/commit/866d84d086749c1c1e8b32dac93f46230a5d43a0). The manifest advertises text input to match the gateway's Responses adapter; this does not claim image-input support on that path.

As of 2026-10-14, [Google's model availability documentation](https://antigravity.google/docs/models/) lists Argon for Google AI Ultra and Enterprise, and Claude 5.5 for non-trial Google AI Pro subscriptions, Ultra, and Enterprise. Actual routing still requires the account's discovered backing model. Argon generation against a real upstream has not yet been verified by this project; the available local validation accounts are Pro accounts whose refreshed catalogs contain the disabled placeholder rather than the callable Argon backing.

### Gemini 4 Neon, Carbon and Hydrogen

The upstream catalog lists one backing per tier (`gemini-4-neon-low|medium|high|xhigh`, `gemini-4-carbon-low|medium|high`, `gemini-4-hydrogen-low|medium|high|xhigh`) and groups them in `groupedModels`. Each tier is published under its own ID, routed to the backing of the same name, and sent with `thinkingConfig.thinkingLevel` set to the tier (`LOW` … `XHIGH`). The level is required: verified 2026-11-20 on an Ultra account, the backing ID alone did not change thinking depth (neon low and xhigh both spent about 2.7k–3.3k thought tokens on the same prompt), while `LOW` versus `XHIGH` spent about 1.7k–2.0k versus 9.3k–9.8k. `/v1/models` and the Codex manifest fold the tiers into `gemini-4-neon`, `gemini-4-carbon` and `gemini-4-hydrogen` (default `high`, 1,048,576-token context). For families with an xhigh tier, `reasoning.effort` `xhigh` selects it; Carbon rejects `xhigh` on the bare alias. Hydrogen's role backings `gemini-4-hydrogen-tiered-high`, `-tiered-xhigh` (the catalog's `tieredModelIds` flash/pro slots) and `gemini-4-hydrogen-sonar` are hidden from public lists, like `gemini-3.8-flash-tiered`.

### Discovering new reasoning tiers

For new Gemini and Claude families, an OAuth account can advertise a group of fixed model IDs before the gateway ships a static entry for that family. The gateway checks `groupedModels[base].supportedThinkingLevels[].thinkingSuffix` against the model IDs actually returned by that account. If the group is absent, both the ID suffix and the display label must agree, for example `-high` and `(High)`. A single account must establish at least two tiers. Internal models, disabled placeholders and models explicitly marked as lacking thinking support do not contribute. A native base ID or conflicting route keeps the original model names available. Built-in translations such as Argon and Flash remain authoritative.

Role backings (`-tiered`, `-tiered-high`, `-tiered-xhigh`, `-sonar`) are hidden from model lists whenever the family is built in or the same catalog lists a regular tier for it. For example, `gemini-helium-tiered-xhigh` is hidden because `gemini-helium-xhigh` is available. A role backing without a regular sibling stays listed.

OAuth accounts no longer offer any Flash model: Gemini 3.6, 3.7 and 3.8 Flash, `gemini-3-flash`, `gemini-3.1-flash-lite`, `gemini-3.5-flash-lite` and the `gemini-2.5-flash` names. The upstream catalog may still return them, but Antigravity's [model picker](https://antigravity.google/docs/models/) limits 3.6 to 3.8 Flash to Enterprise and does not list the others. This applies to every OAuth account, including Enterprise ones, and requests naming a removed ID are rejected unless a Google API-key account offers it. API-key accounts keep their Flash models. Automatic connection tests and the default intelligence check use Hydrogen instead.

The authenticated `/v1/models` list and the Codex manifest show the base ID with the permitted subset of `low`, `medium`, `high` and `xhigh`. A key restricted to one tier sees that tier only. The default is `high` when permitted, otherwise the first available level in that order. The manifest uses the smallest reported context window across those tiers and omits the window if any eligible backing has no known limit. A declared group does not enable image input on the Responses adapter.

Clients can still request fixed IDs. For a dynamic base, Responses uses `reasoning.effort`, Chat Completions uses `reasoning_effort`, Messages uses `output_config.effort`, and native Gemini uses `generationConfig.thinkingConfig.thinkingLevel`. An unavailable level returns 400. A key restriction on an existing tier returns 403. Gemini requests carry the selected level alongside the fixed model ID. An explicit native Gemini thinking configuration is preserved. The native model list and admin connection tests keep fixed IDs, and system model redirects still apply only to built-in families.

Model details are stored separately from quota measurements in the existing account snapshot. The account page can show a model's display name, context and output limits even when Google reports no remaining fraction. This is shown as unknown. A later quota refresh preserves the model details, and refreshing the catalog preserves the current quota groups and credits. No database schema migration is needed.

### Model pricing

There is no verified Argon-specific built-in tariff. A custom or synchronized pricing entry for the billed model ID can override the gateway's default; without one, Argon uses the generic fallback estimate. Do not interpret that estimate as Google's published Argon price. After discovery, the model appears in the model-pricing page where an operator can configure its price.

## Adding accounts

### Browser OAuth

OAuth uses the official Antigravity Desktop client when nothing else is configured, so **Start authorization** works out of the box. Custom clients override that fallback. Precedence is environment variable > admin settings > built-in official client:

1. **Admin settings page** (Settings → Antigravity): add `key` / `client_id` / `client_secret` entries and optionally pick the default active client. Changes are stored in `system_settings.antigravity_oauth_config`, take effect immediately without a restart, and the secret is never echoed back by the API (leave the secret blank when editing to keep the stored value).
2. **Environment variables**: `ANTIGRAVITY_OAUTH_CLIENTS` is a semicolon-separated list of `key|client_id|client_secret` entries; `ANTIGRAVITY_OAUTH_CLIENT_KEY` optionally selects the active key.
3. **Built-in official Desktop client** (`key=official`): used only when both sources above are empty. This is the same public installed-app credential shipped in the Antigravity desktop app and reused by `sub2api`. Google may revoke a shared client; add your own entry if authorization starts returning `invalid_client`.

```bash
ANTIGRAVITY_OAUTH_CLIENTS='primary|your-client-id|your-client-secret'
ANTIGRAVITY_OAUTH_CLIENT_KEY='primary'
```

Environment entries take precedence for a matching key, and the active key resolves as environment variable > admin setting > first configured entry > built-in `official`, so a deployment-level override always wins over a misconfigured database value. Keep custom credentials in the deployment secret store or the admin settings page rather than source control.

Open **Accounts → Antigravity → Google OAuth**, start authorization, and complete Google's consent flow. If the loopback callback cannot complete automatically, paste the full callback URL back into the dialog.

OAuth accounts synchronize a Google subject, project, permissions, quota snapshots, and model metadata when the upstream supplies them. A 401 may trigger one OAuth token refresh/retry. This recovery is never used for API Key accounts.

### Workspace / enterprise accounts

Google provisions a managed Cloud Code project only for consumer tiers (free tier, Google One AI Pro/Ultra). Workspace accounts on Gemini Code Assist Standard or Enterprise (`standard-tier`, `userDefinedCloudaicompanionProject: true`) are never given one: `onboardUser` completes without a project, the account cannot be dispatched, and quota-summary calls fail with "You do not have a valid license of this product".

For these accounts, open **Edit** on the account and set **GCP project ID** to a Google Cloud project that has Gemini for Google Cloud enabled and that the account can use. Saving stores it as `antigravity_user_project_id` and immediately resyncs. The project is sent to `loadCodeAssist` and (for non-free tiers) `onboardUser`, matching Gemini CLI's `GOOGLE_CLOUD_PROJECT` behavior; Google-returned projects still take precedence. The free tier never receives the user project because naming one there fails with `FAILED_PRECONDITION`. Clear the field to return to Google-managed projects.

### Imported OAuth credentials

The Antigravity account dialog accepts a single credential JSON / refresh token or multiple JSON files. Imported credentials are synchronized before normal use when possible. Account-list responses never return access tokens, refresh tokens, client secrets, or API keys.

### Google API Key

Choose **API Key** in the add-account dialog and provide:

- Google API Key;
- an optional explicit model list;
- an optional JSON model-mapping object;
- optional proxy and Antigravity account groups.

API Key accounts use `plan_type=api`, do not require an OAuth project ID, and do not expose OAuth token/quota refresh actions in the admin UI. They remain visible to administration and explicit capability probes while ordinary Responses, Chat and Messages scheduling stays disabled unless the operator sets `ANTIGRAVITY_ENABLE_EXPERIMENTAL_INTERACTIONS=true`.

## Downstream API key channel restriction

When creating or editing a Codex2API downstream API key, choose **Antigravity** as its upstream channel to restrict dispatch to compatible Antigravity accounts. `auto` keys may route by model across Codex, Grok, and OAuth Antigravity accounts according to the available scoped model catalog. Experimental API-key accounts join either catalog only after the explicit environment opt-in above.

Account groups are channel-isolated: an Antigravity account can only join an Antigravity group.

## Balanced affinity switch

First binding and fresh session selection bias Antigravity candidates by concurrency occupancy, used quota, and the account's recent rate-limit penalty, so a credential Google just throttled sinks to the back of the queue while healthy ones keep serving new sessions.

```
ANTIGRAVITY_BALANCED_AFFINITY=false
```

The switch is on by default. `0`, `false`, `off`, `none`, and `no` (case-insensitive) turn the weighting off and restore plain round-robin; any other value keeps it on. It is read once when the process starts, so changing it requires a restart.

Cooldown correctness is independent of this switch and always applies: the public and shared wire keys are cooled together (the Gemini-family key is added when the quota bucket is exhausted), a shared wire/family deadline is never shortened by a briefer event on the same account, and cooldowns written by another instance are honoured during selection. Entries whose candidate pool excludes Antigravity accounts (`/v1/responses/compact`, native remote compaction, the `/v1/responses` WebSocket upgrade path) never apply the weighting, even behind an Antigravity key.

When Cloud Code returns HTTP 429 with `ErrorInfo.reason=QUOTA_EXHAUSTED`, the gateway passes that response directly to account selection. The scheduler uses the original reset hint for the model cooldown and can select another eligible account within the configured retry budget. This applies across Cloud Code endpoints serving the same credential.

A reset time named by Google is honoured for up to eight days, which covers the weekly window. Without one, the default cooldown applies and never exceeds 30 minutes. After 30 minutes, a long cooldown ends early if a newer quota snapshot shows at least 5% remaining in every window that applies to the model. This covers plan upgrades and early resets. It depends on quota refresh being enabled; otherwise clear the model cooldown from the account page.

Cloud Code may wrap one HTTP error in a JSON array. The gateway unwraps that single error and preserves its HTTP status and retry headers. A 429 with a valid `google.rpc.QuotaFailure.violations` entry counts as an explicit quota signal. On its own, it cools the requested model and any aliases sharing its upstream model. A zero limit rules out an immediate retry on the same endpoint. An explicit `ErrorInfo` reason still takes precedence when classifying shared capacity or family quota exhaustion.

## Per-account scheduling, auto-pause and request-count limits

The Antigravity account editor exposes the same per-account scheduling fields as Codex accounts (score bias, base concurrency, scheduler priority, skip warm tier, keep concurrency on degrade, request-count limit, allowed API keys, tags). They are saved through the shared `PATCH /api/admin/accounts/:id/scheduler` endpoint.

Antigravity quota is split by model family (Gemini, Claude/GPT, Argon), and each family has its own 5h and weekly bucket. The 5h / 7d auto-pause thresholds (account, then group, then global) are applied per family bucket: when one family's used share reaches the threshold before that bucket's trusted reset time, only requests for that family are filtered out until the reset; the whole account becomes unavailable only when every family is paused. Buckets without a trusted reset time are never paused by a threshold. The request-count limit resets at the earliest trusted 5h / weekly reset across families, falling back to 24 hours when the snapshot has no reset times.

## Supported gateway endpoints

Antigravity inference is admitted through `/v1/responses`, `/v1/chat/completions`, and `/v1/messages`; its models are exposed through `/v1/models` and the Codex model manifest. Chat and Messages translate the request to Responses format. The selected credential determines whether the gateway calls Cloud Code or Gemini Interactions. `/v1/responses/compact` still excludes Antigravity accounts because no compaction adapter exists, and the official Codex executors reject Antigravity credentials before any network request as a provider-boundary safeguard.

For streamed Cloud Code responses, `FINISH_REASON_UNSPECIFIED` and `NONE` are intermediate values. If the stream ends without a terminal candidate, the gateway reports a broken stream. After `STOP` or an output limit, the adapter forwards any pending text deltas and waits up to 500 ms for trailing usage or errors. EOF or `[DONE]` ends this wait immediately. The final event includes the latest reported value of each token counter, including explicit zeros. Repeated snapshots do not increase usage. If the upstream never reports usage, the gateway leaves it absent.

## Native Gemini API (`/v1beta`)

Antigravity OAuth accounts also support the native Gemini REST shape for clients that speak `generativelanguage.googleapis.com/v1beta` directly (for example ADK, LangChain Gemini adapters, or MCP stacks that post raw Gemini JSON).

| Endpoint | Method | Notes |
| --- | --- | --- |
| `/v1beta/models` | GET | Lists scoped Antigravity model IDs in Gemini `models[]` shape (`name`, `displayName`, `supportedGenerationMethods`). |
| `/v1beta/models/{model}` | GET | Returns one model record; accepts IDs with or without the `models/` prefix. |
| `/v1beta/models/{model}:generateContent` | POST | Non-streaming generate; unwraps the Cloud Code envelope back to Gemini JSON. |
| `/v1beta/models/{model}:streamGenerateContent` | POST | SSE stream; supports `?alt=sse`. |
| `/v1beta/models/{model}:countTokens` | POST | Local token estimate (no upstream round trip). |

Requirements and behavior:

- **OAuth only.** API Key / Interactions accounts are rejected; bind a downstream key to the `antigravity` upstream channel (or use an `auto` key whose scoped catalog includes Antigravity models).
- **Authentication.** Send the Codex2API downstream key as `Authorization: Bearer <key>`, `x-api-key: <key>`, or `x-goog-api-key: <key>`. The last form is what the `google-genai` SDK, ADK, and the Gemini channel of aggregator gateways send by default, so pointing their base URL at Codex2API works without a custom header. The `?key=` query-string form is not accepted (the key would land in URLs and access logs).
- **Model IDs** match the published Antigravity catalog (`gemini-4-hydrogen-high`, `gemini-helium-low`, `gemini-4-argon-high`, Claude tiers exposed by the channel, and so on), not raw Google wire IDs.
- **Tool schemas** are normalized before upstream dispatch: orphan `required` entries are dropped, `anyOf` / `oneOf` / `allOf` unions are flattened, invalid function names are sanitized with response-name restore, and schemas are sent as `parametersJsonSchema` (Cloud Code expectation).
- **Multi-turn tools:** `functionResponse` turns are regrouped for the adapter; leading `inlineData` parts in the same user turn are attached under the matching `functionResponse.parts`.
- **Thinking:** client-supplied `generationConfig.thinkingConfig` is preserved; when absent, the gateway applies the tier default for the requested public model.
- **Usage accounting:** both generate methods record upstream token usage, including cached input and thinking. Logged output includes thinking tokens, with reasoning also shown as a subset; native response fields remain unchanged. Streaming usage is read through the final usage frame, even when it follows `finishReason`, and repeated cumulative snapshots are not added together. First-token latency measures the time from upstream dispatch to the first content part (text, thinking, tools, or media), excluding keepalives and usage-only frames. Missing upstream usage is not estimated; historical zero-token logs cannot be reconstructed from those logs alone.
- **Thought signatures** stay attached to the Gemini function calls that supplied them. When a model turn already has a signed call, subsequent unsigned parallel calls can stay unsigned. The adapter removes stale signatures from function results and uses a compatibility placeholder for missing signatures when no earlier call in that turn supplied one.
- **countTokens:** OAuth accounts call upstream `/v1internal:countTokens` with the same request normalization as generateContent (minus `project`, `model`, `sessionId`, `toolConfig`, and safety settings). When no account is available or upstream returns 404, the gateway falls back to a local token estimate.
- **Tool schema cleanup:** MCP-style bare property maps, boolean `required` flags, local `$ref` / `$defs` JSON Pointer inline (including nested pointers, `anyOf` `$ref` branches, sibling overrides, and cycle fallback), orphan `required` entries, union flattening, missing array `items`, and unsupported enums are normalized before upstream dispatch.

Example:

```bash
curl -s http://127.0.0.1:2004/v1beta/models/gemini-4-hydrogen-high:generateContent \
  -H "Authorization: Bearer $CODEX2API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"contents":[{"role":"user","parts":[{"text":"Say hello"}]}]}'
```

Gemini-native clients authenticate with the same key through `x-goog-api-key`; for example with the `google-genai` Python SDK:

```python
import os
from google import genai

client = genai.Client(api_key=os.environ["CODEX2API_KEY"], http_options={"base_url": "http://127.0.0.1:2004"})
client.models.generate_content(model="gemini-4-hydrogen-high", contents="Say hello")
```

Not yet implemented on this surface: batch/embed APIs, Imagen `predict`, and full parity with every `generativelanguage` metadata field on model list responses.

## Function tools

Responses function tools are bridged into Gemini `functionDeclarations`. Dropping them is not a safe degradation: the upstream still receives the system instruction describing those tools, answers with a call it was never allowed to declare, and terminates the turn as `MALFORMED_FUNCTION_CALL`. Built-in Codex tools (web search, image generation, computer use) are not translated by this adapter and are still ignored. Adding Argon or discovering a model with upstream search support does not enable Responses `web_search` in the gateway. Operators can pin the bridge off for diagnostics, which makes a `tool_choice` that forces a function fail closed with a 400 instead:

```bash
ANTIGRAVITY_FUNCTION_TOOLS_ENABLED=false
```

### Replaying Gemini tool calls

For OAuth accounts, Responses, Chat Completions and Messages can replay an upstream tool signature when the client supplies a stable session identifier or `X-Codex2API-Affinity-Key` and authenticates with a stored API key. Signatures stay in the serving process. They are not exposed in these APIs or persisted in the database. A match requires the same downstream key and session, Cloud Code session, account and credential generation, project, model, tool name, call ID and arguments.

The cache accepts signatures up to 64 KiB each, with limits of 4,096 entries and 8 MiB of signature data per process. Each entry expires after 30 minutes. A restart, a request on another replica, an anonymous request or a missing session may prevent reuse. The existing placeholder remains available when the gateway has no matching signature.

## Cloud Code system instruction delivery

By default the adapter sends the client's system prompt as Gemini
`systemInstruction` and normalizes known third-party harness identity openers
(including versioned and versionless Codex / Codex CLI, Claude Code / Claude
Agent SDK, OpenCode, and OpenMausBot preambles) per system/developer block while
preserving subsequent instructions, tool declarations, and code-block samples.
Cloud Code's anti-harness filter can still reject a long agent system
instruction with a bare `429 RESOURCE_EXHAUSTED` (no error reason, quota violation or retry hint),
even when the account still has full quota. The same text is accepted when it
travels as the first user turn instead.

Operators can opt into that placement per process:

```bash
ANTIGRAVITY_SYSTEM_INSTRUCTION_MODE=user
```

| value | behaviour |
|---|---|
| `system` (default) | keep `systemInstruction`; normalize known third-party identity openers |
| `user` | move the system prompt to the first user turn and rewrite known identity openers |

Tradeoffs when enabled: the instruction loses system-level priority, the
upstream prompt-cache prefix changes, and the identity sentences are replaced
with a neutral one. Leave it at `system` unless the deployment actually hits the
bare 429 on harness requests. Usage logs and sanitized console logs retain
Google RPC `error.status`, `ErrorInfo.reason` (or `no_error_info` for bare
429s), `RetryInfo.retryDelay`, resolved wire model, and cooldown scope so
operators can distinguish bare anti-harness 429s from real `QUOTA_EXHAUSTED`,
`RATE_LIMIT_EXCEEDED`, or `MODEL_CAPACITY_EXHAUSTED` responses.

Some refusals are triggered by a single sentence rather than by the prompt as a
whole, and breaking its words with a zero-width space does not help. The
adapter rewrites known sentences in every system/developer block before
dispatch, keeping their meaning and leaving code-block samples alone:

| client | refused sentence | sent instead |
|---|---|---|
| DSH (`app:web-surface`) | `The browser provides no implicit DOM, route, or screenshot context.` | `The page provides no implicit markup, route, or capture context.` |

Because such a refusal follows the request content, every account answers it
the same way. Once two distinct accounts return the bare 429 for the same
request, the gateway stops rotating, adds no cooldown or health penalty to the
second account, and returns a 429 whose message says no quota signal was
present. A bare 429 on a single account still fails over normally.

## Gemini Interactions with an API Key

Set the following variable in the server environment and restart the service to enable ordinary traffic and model discovery.

```bash
ANTIGRAVITY_ENABLE_EXPERIMENTAL_INTERACTIONS=true
```

The explicit admin capability probe works while this switch is off. Probe and connection tests can consume Google quota. The native Gemini `/v1beta/models` endpoints only expose models with an eligible OAuth account.

The adapter follows the [Google Interactions API](https://aistudio.google.com/api-reference/interactions-api/create-interaction) and uses the stateless request and usage conventions in [OpenCode's Google Interactions adapter](https://github.com/anomalyco/opencode/blob/v2.5.1/packages/ai/src/protocols/google-interactions.ts). A Responses request with `model: "gemini-3.8-flash-low"` and `input: "Hello"` produces the following upstream request when thought summaries are disabled.

```http
POST https://generativelanguage.googleapis.com/v1beta/interactions
Content-Type: application/json
Accept: application/json
x-goog-api-key: <google-api-key>

{
  "model": "gemini-3.8-flash",
  "input": [{"type":"user_input","content":[{"type":"text","text":"Hello"}]}],
  "generation_config": {"thinking_level":"low","thinking_summaries":"none"},
  "store": false,
  "stream": false
}
```

- The gateway sends only translated fields. Client-supplied `agent`, Google continuation IDs, credentials and metadata stay out of the payload. The API key stays in the header and redirects are rejected.
- Initial instructions become `system_instruction`. User and model turns, reasoning summaries, function calls and results retain their order. The adapter accepts inline base64 images, audio, video and supported documents. Remote URLs, hosted tools, unmatched tool results and incompatible mid-turn system instructions return HTTP 400.
- Responses can set `max_output_tokens`, `temperature`, `top_p`, `seed`, stop sequences, function selection and JSON output schemas. Chat and Messages retain their corresponding controls where the translation supports them. A client-supplied `reasoning.summary: "none"` opts out of the channel's thought summaries.
- For tools, replay the full exchange or supply `previous_response_id` with the tool results on Responses. Local expansion requires a stored downstream key, an eligible response-cache write and a completed tool call. Explicit `store: false` disables that local write. The upstream always uses `store: false`. The process can replay a signed function call only when the downstream owner, stable session, first user turn, credential, model, call ID, name and arguments match. A cache miss omits the signature.
- [Streaming](https://aistudio.google.com/docs/streaming) uses `stream: true` and `Accept: text/event-stream`. The adapter translates step events into one Responses lifecycle. Chat and Messages consume this stream even for a non-streaming client. An interrupted stream without a safe checkpoint fails. A required continuation sends the original request with the Google-issued token. The gateway stops on repeated tokens, unfinished tool calls or after 16 follow-up requests.
- The logical request counts input and cache reads from the first segment and sums generated and thinking tokens across segments. Repeated snapshots within a segment replace previous counters. The upstream may bill prompt tokens again. Weekly model request limits use the actual Gemini model ID and one request identity across continuations. Existing limits for Cloud Code IDs such as `gemini-pro-agent` should be reviewed before enabling API Key traffic.

### Live verification

With `ANTIGRAVITY_INTERACTIONS_TEST_API_KEY` provided through the test process environment, run the following opt-in smoke test. It sends a short prompt and can incur charges.

```bash
ANTIGRAVITY_INTERACTIONS_TEST_STREAM=true go test ./proxy -run '^TestAntigravityInteractionsRealUpstream$' -count=1 -v
```

The JSON subtest runs with the test key. The streaming subtest additionally requires the stream flag. The default model is `gemini-3.5-flash-lite`. Override it with `ANTIGRAVITY_INTERACTIONS_TEST_MODEL` and optionally change the prompt with `ANTIGRAVITY_INTERACTIONS_TEST_INPUT` (up to 512 bytes). The test checks the converted text, terminal status and usage. A skipped test provides no live evidence. Check multi-turn tools, error handling and quota counters separately before production deployment.

## Security and service-risk notes

- Credentials are persisted by the gateway. In the current account credential design, a Google API Key is stored in plaintext in the database credential payload. Protect database backups, admin access, logs, and host filesystem permissions; restrict the key at Google Cloud and rotate it regularly.
- Do not paste production credentials into a demo or untrusted deployment.
- Review the [Google Antigravity FAQ](https://antigravity.google/docs/faq/) before deploying. Google prohibits using Antigravity credentials outside its official runtime, using that runtime as a raw model proxy and pooling individual entitlements across users. Unsupported use can lead to suspended access. The [Google AI Ultra pilot for eligible apps](https://aistudio.google.com/docs/google-ai-plan-in-other-apps) has separate credentials and quotas and excludes unlisted proxies.
- Preview models and estimated prices may change. Confirm current Google pricing before using the values for billing or customer charging.
- Credential exports contain live OAuth tokens/client secrets or a plaintext Google API Key. The admin-only export route uses attachment responses with `Cache-Control: no-store`, `Pragma: no-cache`, and `X-Content-Type-Options: nosniff`; browsers, reverse proxies, backups, and operators must still treat the downloaded JSON/ZIP as a high-value secret. Delete or encrypt it after use.
- Duplicate checks for manual add/import are serialized inside one process, but the database does not yet enforce a cross-replica uniqueness constraint for every OAuth/API-key credential family. Multiple gateway replicas sharing one database can therefore race if operators submit the same new credential concurrently. Serialize credential creation through one administrative replica (or otherwise avoid concurrent duplicate submissions) and audit/merge duplicates before enabling multi-replica writes.

## Credential export

`GET /api/admin/accounts/antigravity/export` requires normal admin authorization. With one matching account it returns `application/json; charset=utf-8`; with multiple accounts it returns `application/zip` containing one sanitized-filename JSON member per account. `ids=1,2` limits the selection; omitting `ids` exports all active Antigravity accounts. A selection containing only missing or wrong-channel accounts returns `404`.

OAuth documents include the access/refresh/ID tokens, project, OAuth client selection/client credentials, scope, and expiry needed by the existing Antigravity importer. API-key documents explicitly use `auth_kind: "api_key"` and `api_key`; they also preserve declared models and model mapping. Ordinary list/state endpoints never include these secret fields.

## State, sync, and capability management

- `GET /api/admin/accounts/:id/antigravity/state` is read-only and never calls Google. It returns credential kind, catalog source/verification, identity/project status, sanitized permissions/quota, generation-fenced capability observations, timestamps, and warnings.
- `POST /api/admin/accounts/:id/antigravity/sync` refreshes the Google identity/control plane for OAuth accounts. For API-key accounts it only persists the declared/default local catalog with `verified: false`; it does not fabricate remote catalog, quota, permission, project, or Interactions verification.
- `POST /api/admin/accounts/:id/antigravity/capabilities/probe` performs one bounded non-stream request against the first configured/default model with a one-token output limit. This explicit action consumes a small amount of generation quota. An API Key probe requires a completed response with nonempty text. Truncation at the one-token limit, a continuation request or a malformed response leaves the key unverified. The probe never follows continuation tokens. State reads and sync never silently run it.
- `GET /api/admin/accounts/:id/test?model=<published-id>` is the shared connection test, now wired for Antigravity. It sends the configured test prompt through the credential’s generation adapter (OAuth refresh on 401 applies only to Cloud Code) and streams `test_start` / `content` / `test_complete` or `error` SSE events, so the account page's "Test connection" button shows the model's actual reply. The model must be one of the account's published IDs; without `model` it prefers the global test model, then the cheapest `*-flash-*-low` tier. A success clears cooldown/error state; 429/503 record a per-model cooldown instead of marking the account failed. Batch and recycle-bin tests use the same path.
- `GET/PUT /api/admin/settings/channel-tests` stores per-channel connection-test defaults for Antigravity and Claude (`{"antigravity":{"test_model","test_content","test_concurrency"},"claude":{...}}`, persisted in `system_settings.channel_test_config`). `test_concurrency` (0~200, 0 = global) is applied to batch tests whose accounts all belong to that channel; mixed batches keep the global concurrency. The model must be in the tested account's catalog or automatic selection is used; empty content falls back to the global test content. The response also carries `model_choices` (union of the pool's catalogs) and `default_test_content` for the settings page. Grok and Codex keep using the global `test_model` / `test_content`.
- `GET/PUT /api/admin/settings/antigravity` stores channel settings in `system_settings.antigravity_config`. `model_redirects` maps a bare logical model to one of its own fixed tiers (`{"gemini-4-hydrogen":"gemini-4-hydrogen-high"}`); a request that names the bare model without `reasoning.effort` then runs as that tier on every entry point (Responses fold, Chat Completions, Messages, API-key Interactions). `redirect_overrides_effort` makes the redirect win even when the request carries an explicit effort. Suffixed tier IDs are never redirected, and the response lists `choices` (each logical model with its default level and tier IDs) for the settings page. `expose_thoughts` (default `false`, settings page "Thinking output") forwards Gemini thinking on OAuth accounts: the converted Cloud Code request carries `includeThoughts: true` for both the `thinkingLevel` (3.8) and `thinkingBudget` tiers, and `thought` parts become a leading `reasoning` output item with `summary_text` (streamed as `response.reasoning_summary_text.delta`), which Chat Completions exposes as `reasoning_content` and Messages as a `thinking` block. A `/v1/responses` request with `reasoning.summary: "none"` opts out (Chat Completions has no such field; its translation always asks for `summary: "auto"`). The reasoning item carries no `encrypted_content`. The gateway drops replayed reasoning items and handles [tool signatures](#replaying-gemini-tool-calls) separately. Cloud Code's `streamGenerateContent` rarely emits thought text even with `includeThoughts` (verified 2026-10-03: thought tokens are counted but the summary is almost never streamed) while `generateContent` always returns it, so non-streaming Chat Completions and Messages requests switch to `generateContent` and replay the answer as one SSE event (no first-token timeout applies); streaming requests keep upstream streaming and usually get no reasoning. The native `/v1beta` path already passes `thought` parts through and only gains `includeThoughts` on the injected `thinkingLevel` config. API Key requests use the same channel switch to set `generation_config.thinking_summaries` to `auto` or `none`.

## Relevant admin endpoints

- `POST /api/admin/accounts/antigravity`
- `PATCH /api/admin/accounts/:id/antigravity`
- `POST /api/admin/accounts/antigravity/import`
- `POST /api/admin/accounts/antigravity/models`
- `POST /api/admin/accounts/antigravity/batch-models`
- `GET /api/admin/accounts/antigravity/export`
- `POST /api/admin/accounts/antigravity/oauth/start`
- `POST /api/admin/accounts/antigravity/oauth/complete`
- `POST /api/admin/accounts/:id/antigravity/refresh`
- `POST /api/admin/accounts/:id/antigravity/quota`
- `GET /api/admin/accounts/:id/antigravity/state`
- `POST /api/admin/accounts/:id/antigravity/sync`
- `POST /api/admin/accounts/:id/antigravity/capabilities/probe`
- `POST /api/admin/accounts/antigravity/clean-banned`
- `POST /api/admin/accounts/antigravity/clean-error`

All endpoints above use the existing `/api/admin` authorization middleware. Export responses are secret-bearing; state/sync/probe responses are sanitized.

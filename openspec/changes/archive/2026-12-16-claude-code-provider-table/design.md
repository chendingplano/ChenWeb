## Context

The Claude Code gateway (`gateways/claude-code`) is a Bun service. ChenWeb's Go host talks to it over harness front-end protocol v1. It runs the real Claude Code through the Agent SDK. One Claude Code process serves one session. The process environment is built once at gateway start (`claudeCodeEnv`), which removes `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` and every secret-looking variable so the subscription login is used.

Claude Code takes its endpoint, credentials and model aliases from environment variables (`ANTHROPIC_BASE_URL`, `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_MODEL`, `ANTHROPIC_DEFAULT_{OPUS,SONNET,HAIKU}_MODEL`, `CLAUDE_CODE_SUBAGENT_MODEL`). The bundled Claude Code of SDK 0.3.304 contains all of them. Because the environment is read per process, a gateway can give each session its own.

Provider facts below come from each provider's documentation as found in November 2026. Model IDs change often; the table is where they live, and every one is checked live before it is enabled.

| Provider | Anthropic-compatible base URL | Notes |
| --- | --- | --- |
| DeepSeek | `https://api.deepseek.com/anthropic` | Models `deepseek-flash`, `deepseek-v4-pro`. `cache_control`, MCP fields and `budget_tokens` are ignored. Thinking blocks must be passed back whole. |
| Qwen (Alibaba Model Studio) | Singapore `https://dashscope-intl.aliyuncs.com/apps/anthropic`; Beijing `https://dashscope.aliyuncs.com/apps/anthropic` | Key must match the region. Coding Plan keys use a different host (`coding[-intl].dashscope.aliyuncs.com/apps/anthropic`). One community report claims format incompatibilities; unconfirmed. |
| Kimi (Moonshot) | `https://api.moonshot.ai/anthropic` (`.cn` for mainland) | Kimi Code subscription uses `https://api.kimi.com/coding/` and a different key. Model IDs differ between guides. |
| Z.ai | `https://api.z.ai/api/anthropic` | Needs `API_TIMEOUT_MS=3000000`. Coding Plan key bills against plan quota; a pay-as-you-go key works but bills separately. Some third-party guides give a different URL; the provider's own page is authoritative. |

## Goals / Non-Goals

**Goals:**
- Pick any configured third-party model in Chat and get real Claude Code on it.
- Anthropic path byte-for-byte as today: subscription login, no base URL, no provider key.
- Adding a provider is a table entry plus a key, not code.
- Provider keys reach only that provider's Claude Code process.

**Non-Goals:**
- Translating non-Anthropic APIs (OpenAI-style only providers). A translating router can later be configured as a provider's base URL, but none ships here.
- Moving a live session between providers, or resuming a transcript on another provider.
- Replacing `switch-models` for VS Code and terminal use.
- Cost or usage accounting per provider.
- Routing based on task type; the user picks the model.

## Decisions

**D1. One gateway, per-session environment, not one gateway per provider.**
A session's Claude Code process is created per session, so its environment can be too. One service, one port, one secret; a new provider needs no new process. Alternatives: a gateway per provider (more processes and ports, no functional gain); one gateway behind a routing proxy (puts the subscription's OAuth traffic through a proxy and adds translation risk on the main path). A second gateway process only for third-party traffic stays possible later because the table is the only switch.

**D2. Provider table in ChenWeb's database, pushed to the gateway; keys in a separate file written through the gateway.**
Definitions (providers, plans, models) are data, so they live in ChenWeb's database and are edited on an admin page (`harness-provider-admin`), seeded with the providers named in the proposal, disabled. ChenWeb sends the table to the gateway (`PUT /v1/providers`) when it connects and after each edit; the gateway validates it and keeps the last valid copy in its state folder, so the gateway does not depend on the database and stays independently buildable. Keys never enter the database: the admin page sends a key to the gateway (`PUT /v1/providers/:id/plans/:plan/key`), which writes it to the owner-only key file `~/.config/chenweb/provider-keys.env` (`PROVIDER_<ID>_<PLAN>_KEY=`; overridable by `CLAUDE_CODE_PROVIDER_KEYS_FILE`). Keys are write-only: the gateway reports only set or unset. The gateway refuses a key file readable by others and keeps stripping secret-like variables from the inherited environment. Alternatives: a TOML file in git (rejected: data belongs in the database, and every added model would be a commit); keys in `mise.local.toml` (the stripping would delete them and they would sit in every child's environment); keys in the database (a second copy of secrets).

**D2a. Plans.** A provider has ordered plans; each has base URL, key name, billing kind, optional model list and extra environment. The active plan is the first with a key present, subscription before pay-as-you-go. That is how "configure my subscription key and it is used, otherwise pay-as-you-go" works, with no mode switch. Examples: `qwen` has plans `coding` (subscription host) and `intl` (pay-as-you-go host); `kimi` has `kimi-code` and `platform`.

**D3. Model values are namespaced aliases, `<provider>:<alias>`.**
For example `deepseek:flash`, `inkling:default`. The alias is a stable picker value; the upstream model ID (which may contain `/` or `[1m]`) is in the table. ChenWeb's model pattern (`^[A-Za-z0-9._:\[\]-]{1,128}$`) already accepts this, so the Go side needs no change. Anthropic models keep their present unprefixed values. A value with a prefix that matches no provider is an error, never a silent fall back to Anthropic.

**D4. Environment assembled per session from the provider entry.**
For a provider session: start from the gateway's stripped base environment, then set `ANTHROPIC_BASE_URL`, `ANTHROPIC_AUTH_TOKEN` (the provider key), `ANTHROPIC_MODEL`, the three `ANTHROPIC_DEFAULT_*_MODEL` values and `CLAUDE_CODE_SUBAGENT_MODEL` from the entry's tier mapping (defaulting every tier to the chosen model so Claude Code never asks the provider for a `claude-*` name), and the entry's extra environment. `CLAUDE_CODE_GATEWAY_USE_API_KEY` is irrelevant to provider sessions. The key is placed only in that process's `env`.

**D5. Session binding recorded in a small state file.**
The gateway keeps `sessionId → providerId` in a JSON file beside its other state, written when a session id first appears. Resume uses it; a missing entry means Anthropic. A turn naming another provider's model on a bound session returns 409 before anything is sent. Within a provider, `setModel` works as today. Alternative: infer the provider from the transcript's model names — fragile when aliases change.

**D6. Transcripts stay in Claude Code's usual folder.**
Provider sessions write to `~/.claude/projects` like any other, so the session list and history routes keep working unchanged and one list shows all sessions. The cost: a third-party transcript opened in VS Code on an Anthropic model is not expected to work (thinking blocks). The binding file and the 409 protect the Chat path; VS Code use of those sessions is the user's responsibility and is noted in the README. Alternative: a `CLAUDE_CONFIG_DIR` per provider — splits history and would need the session routes to search several folders.

**D7. Model list is the union, with a provider field.**
`/v1/models` returns Claude Code's own list, then provider models (`value`, `displayName`, `provider`, `description`). If the Anthropic listing fails, provider models are still returned and the Anthropic part is flagged unavailable, so one failure does not hide the rest. The 10-minute cache applies to the Anthropic part only; provider models come from the table.

**D8. Errors name the provider and never carry secrets.**
Upstream failures arrive through Claude Code's own error events. The gateway adds the provider ID, and scrubs the key and authorization header from any text before it is relayed or logged. The gateway logs the provider ID and model alias per turn, never the key.

**D10. Settings precedence: flag layer plus a fail-loud check.**
Provider sessions pass `ANTHROPIC_BASE_URL`, the key, `ANTHROPIC_MODEL`, the tier variables and `CLAUDE_CODE_SUBAGENT_MODEL` in the SDK `settings` option (flag settings), which is applied after user, project and local settings, so a stale `env` block there cannot redirect the session. Anthropic sessions cannot unset a variable through that layer, so instead the gateway reads `~/.claude/settings.json`, the workspace `.claude/settings.json` and `.claude/settings.local.json` before starting an Anthropic session; if any `env` entry names one of the managed variables (`ANTHROPIC_*`, `CLAUDE_CODE_SUBAGENT_MODEL`, `CLAUDE_CODE_USE_BEDROCK`/`VERTEX`/`FOUNDRY`) the session is refused with the file and variable named. The check is part of session start, not of the model list. Alternative: drop the user settings source (loses the user's permissions and skills, breaking "exactly as in VS Code").

**D10 result (tested 2026-11-28, SDK 0.3.304, throwaway keys, copied config folder, local stub endpoints).** With `settings.json` `env` naming a stale base URL and key: (A) the same variables in the SDK `settings` option won, and every request went to the flag-settings endpoint with the flag-settings key; (B) the same variables in the process environment lost, and every request went to the stale endpoint with the stale key. So flag settings are the only reliable layer for provider sessions, and a process-environment-only Anthropic session is overridden by a stale block, which the pre-start check catches.

**D10 correction: the flag-settings layer is a file, not inline JSON (tested 2026-11-28).** Passing the settings as an object makes the SDK put them, key included, on the Claude Code command line, where any local user can read them with `ps`. Passing a file path does not (checked by looking at the process arguments while a request was in flight; routing still reached the provider). So a provider session's flag settings are written to an owner-only (0600) file in an owner-only (0700) folder under the gateway state folder, named by a random ID, and deleted when the session closes and at gateway start. D4's "key only in that process's `env`" becomes "key only in that session's owner-only settings file".

**D9. Enablement by live check.**
`live-check.ts` gains `--provider <id>`: one model listing, one tool-using turn (read a file, answer from it), and, for a provider that offers it, an image-free long-ish prompt to catch compaction problems. A provider is marked enabled in the table only after this passes, and the admin page shows the date and findings.

## Risks / Trade-offs

- **Machine settings override the provider environment.** The gateway loads all setting sources, and Claude Code applies a settings `env` block over the process environment (the retired `switch-models` scripts wrote one). → Decided (D10): provider variables ride in the SDK's flag-settings layer, which outranks user, project and local settings; for an Anthropic session the gateway checks the user, project and local settings files for the variables it manages and **refuses to start the session with an error naming the file** rather than silently talking to another provider. Tests cover both.
- **Provider endpoints are not fully Anthropic-compatible.** Features such as prompt caching, MCP tool blocks, forced tool choice and redacted thinking differ or are missing. → Live check per provider; limits recorded in the README; failures surface as provider-named errors. Heavier tool-using work may behave worse than on Anthropic models; that is the model, not the gateway.
- **Model IDs drift.** → IDs live only in the table; the live check lists the provider's models where it offers a listing.
- **Region and plan keys.** Qwen keys are region-bound; Kimi, Qwen and Z.ai each have a subscription product with a different host and key. → One provider entry per (host, key) pair, e.g. `qwen-intl` and `qwen-coding`; the README says which key goes with which.
- **Key exposure.** → Owner-only key file, per-process environment, scrubbing, and the unchanged stripping of the inherited environment. Gateway stays on loopback behind its secret.
- **Data leaves the machine to more parties.** Each provider receives the workspace content Claude Code sends. → Listed in the README; the picker labels third-party models; only configured providers appear.
- **Providers added later by hand (for example Inkling, a beta endpoint).** → The admin page's live check is the gate; a provider that fails stays disabled.

## Live check results

Run 2026-11-28 through the gateway on the real Claude Code (SDK 0.3.304), one tool-using turn each (read the first line of a file, answer from it) and one model listing. All passed: a `Read` tool call, a correct answer, result `completed`.

| Provider | Base URL | Plan | Model alias → provider model ID | Notes |
| --- | --- | --- | --- | --- |
| DeepSeek | `https://api.deepseek.com/anthropic` | pay-as-you-go | `flash` → `deepseek-flash`; `pro` → `deepseek-v4-pro` | About 4-6 s for the turn. |
| Qwen | `https://dashscope.aliyuncs.com/apps/anthropic` (Beijing; the key is a Beijing key) | pay-as-you-go | `max` → `qwen3.8-max` | About 21 s for the turn (thinking enabled). The cost Claude Code prints is its estimate at Anthropic prices, not the provider's bill, for every provider. |

Kimi and Z.ai: no key yet, not checked, not in the table. Limits seen: none beyond the above. Not yet tested: long sessions that trigger compaction, image input, MCP tools.

## Migration Plan

1. Land the gateway change with an empty provider table; nothing changes for Anthropic sessions.
2. Add one provider at a time (DeepSeek first, as its endpoint is the best documented), run its live check, record the result, set `enabled = true`.
3. Rollback: empty the table or remove the key file; the gateway then lists and starts Anthropic sessions only. No data migration.

## Open Questions

- Confirm by test that the flag layer outranks a user-settings `env` block (task 1.1); if it does not, fall back to refusing provider sessions when the conflict exists.
- Do the SDK's `supportedModels()` and `/model` picker inside a provider session show the provider's names or Anthropic aliases? Affects only display inside Claude Code.
- Should Chat group the picker by provider? Defer until the list is long enough to need it.
- None of Kimi, Z.ai or Qwen has a subscription yet, so they start with pay-as-you-go plans only; a subscription plan is added when a plan is bought.

## Reused modules

Searched the catalogue (all capabilities; words: provider, model, endpoint, harness, gateway, env, secrets) and the code (`ANTHROPIC_BASE_URL`, provider table, models toml). No catalogued module applies. Nearest code, and why it is not extended:
- `server/api/decisionmodel/provider.go` and the `.models.toml` profiles: configure direct LLM calls from Go (an HTTP client per profile). This change configures the environment of a Claude Code process in a Bun service. Different runtime, different fields.
- `server/cmd/switch-models`: rewrites global Claude Code settings and needs a restart; the opposite of per-session routing.
- `gateways/deepseek-harness`: a different harness (dsh over ACP), not Claude Code.

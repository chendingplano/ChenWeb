## Context

The Codex gateway (`gateways/codex`) is a Bun service. ChenWeb's Go host talks to it over harness front-end protocol v1. It connects to Codex through `codex app-server` (JSON-RPC over stdio). **One app-server process serves every thread**, started on first use. That is the difference from Claude Code, where each session is its own process, so the Claude Code change can set a different environment per session and this one cannot.

What the installed Codex (0.163.0) offers, from its app-server JSON schema: `thread/start` accepts `model`, `modelProvider` and a free-form `config` object; the thread record carries `modelProvider`. Codex custom providers are `model_providers.<id>` entries (`base_url`, `env_key`, `wire_api`) and Codex now supports only `wire_api = "responses"`; the older chat-completions wire is removed. So a provider works with Codex only if it offers the OpenAI **Responses** API.

Hazard seen on this machine: the `switch-models` Codex scripts overwrite `~/.codex/config.toml` with `model_provider = "custom"` and a DeepSeek base URL. A gateway that trusts the config file's default provider would silently send OpenAI-model turns to DeepSeek after such a switch (the Codex mirror of the settings-`env` hazard in the Claude Code change).

Provider facts (documentation as found in November 2026; model IDs change, the live check verifies them):

| Provider | Responses API | Notes |
| --- | --- | --- |
| DeepSeek | Yes, `https://api.deepseek.com`, documented | `deepseek-flash` confirmed. `deepseek-v4-pro` was announced for August 2026; not confirmed. `store` is fixed false and `previous_response_id` null, so Codex must replay history, which it does. |
| Qwen (Alibaba Model Studio) | Yes for qwen3.6/3.7 models, `…/compatible-mode/v1` (Singapore `dashscope-intl`, Beijing `dashscope`) | Docs conflict on the exact Responses path and on `chat` vs `responses` for some models. Key must match region; Coding Plan and Token Plan use other hosts. Older chat-only models are out. |
| Kimi (Moonshot) | Yes: Kimi Code `https://api.kimi.com/coding/v1`; Open Platform `https://api.moonshot.ai/v1` | Different keys per product. |
| Z.ai | Yes, per its Codex guide (`wire_api = "responses"`) | Copy the base URL from the provider's Codex page at implementation; Coding Plan key bills against plan quota. |
| Inkling (Tinker) | No evidence | Tinker documents OpenAI Completions and Anthropic Messages endpoints only. Not included. |

## Goals / Non-Goals

**Goals:**
- Pick a configured third-party model in Chat and get real Codex on it.
- OpenAI path unchanged in behaviour and independent of the config file's default provider.
- Adding a provider is a table entry and a key.
- Each provider's key reaches only that provider's Codex process.

**Non-Goals:**
- Translating Chat Completions or Anthropic APIs to Responses (no proxy ships).
- Moving a thread between providers.
- Editing `~/.codex/config.toml` or replacing `switch-models`.
- Usage or cost accounting per provider.

## Decisions

**D1. One app-server process per provider, started lazily.**
Per-thread environment is impossible inside one process, and `env_key` is read from the process environment. Putting every key in one process would let any thread's tools see them, so keys would not be isolated. Per-provider processes give the same isolation as the Claude Code design at the cost of a few extra processes. Alternatives: one process with all keys (simple, weak isolation); per-thread process (heavy, and breaks Codex's shared thread store usage); a Responses proxy holding the keys (a new moving part on the main path).

**D2. Provider defined by command-line overrides, not by editing `config.toml`.**
A provider's process starts as `codex app-server -c model_providers.<id>.name=… -c model_providers.<id>.base_url=… -c model_providers.<id>.env_key=… -c model_providers.<id>.wire_api="responses"` plus `-c model_catalog_json=<generated file>`. `~/.codex/config.toml` is never written, so VS Code and terminal Codex are unaffected. Confirmed on 2026-11-26 with Codex 0.163.0 (a temporary `CODEX_HOME`, no turn run): `config/read` shows a provider given with `-c model_providers.<id>.*`.

**D2a. Provider table in ChenWeb's database, pushed to the gateway; plans; keys written through the gateway.**
Same as the Claude Code change (its D2 and D2a): definitions (providers, plans, models) live in ChenWeb's database and are edited on the admin page of `harness-provider-admin`; ChenWeb sends the table to the gateway (`PUT /v1/providers`) and the gateway keeps the last valid copy on disk. Each provider has ordered plans (base URL, key name, billing kind, optional model list); the active plan is the first with a key present, subscription before pay-as-you-go. Keys are sent to the gateway (`PUT /v1/providers/:id/plans/:plan/key`), written to the owner-only key file, and never read back. The process for a provider is configured from its active plan when it starts; a changed table or key creates a new process configuration for new threads; previous configurations remain only until their loaded threads drain.

**D3. Model values are `<provider>:<alias>`; OpenAI models keep Codex's own values.**
Same convention as the Claude Code change; the Go model pattern already accepts it. An unknown prefix is an error, never a fall back to OpenAI.

**D4. Every thread names its provider and model.**
`thread/start` always sends `modelProvider` and `model`: for OpenAI, `modelProvider = "openai"` and the chosen (or default) model. This removes the dependence on `model_provider` in the config file and fixes the `switch-models` hazard for the Chat path. Confirmed on 2026-11-26 with Codex 0.163.0: with `model_provider = "custom"` in `config.toml`, `thread/start` with `modelProvider = "openai"` produced an OpenAI thread, and with `modelProvider = "extra"` a thread on the override-defined provider, so the explicit value wins.

**D5. Binding comes from Codex's thread record.**
The thread's `modelProvider` (present in thread list and read results) says which provider a thread belongs to, so the gateway needs no sidecar file. Resume goes to that provider's process. Switching models inside a provider uses the existing per-turn model switch. A turn naming another provider returns 409 before sending.

**D6. Generated model catalogue per provider.**
Codex warns, and may assume defaults, for models it does not know. The gateway writes `~/.local/state/…`-style gateway state files (`catalog-<provider>.json`) from the table (slug, display name, context window, no reasoning levels unless the table says so) and points the provider's process at it. Format is taken from Codex's own catalogue in the spike.

**D7. Model list is the union with a `provider` field.**
Codex's own `model/list` from the OpenAI process, then table models. An OpenAI listing failure marks that part unavailable but keeps provider models. The 10-minute cache applies to the OpenAI part only.

**D8. Keys: shared key file and loader with the Claude Code gateway.**
Same owner-only file and `PROVIDER_<ID>_<PLAN>_KEY` names, so a provider's key is stored once (written through the gateway; see D2a). The table parser and key-file loader move to `gateways/common/` and both gateways import them; if the Claude Code change has not landed yet, this change creates the module and that one adopts it. Gateways stay otherwise independent. Codex's own shell environment policy (default: drop names containing KEY, SECRET or TOKEN from model-run commands) is checked in task 1.2 and set explicitly in the override if needed.

**D9. Errors name the provider; secrets scrubbed.**
Provider failures come through Codex's error items; the gateway adds the provider ID and removes the key and authorization header from relayed text and logs.

**D10. Enablement by live check.**
`live-check.ts --provider <id>`: model listing, then a read turn, then a write turn that Codex asks about and the check approves. A provider is marked enabled only after a pass; the admin page shows the findings.

## Risks / Trade-offs

- **Config file default overrides the thread's provider.** → Tested: it does not when `modelProvider` is sent (D4). The user also plans to retire `switch-models`, the writer of that default. Spec scenario "Machine config names another provider" keeps the guarantee under test.
- **Responses API support is partial and moves.** Missing tool types, `store` false, reasoning items, streaming differences can break Codex's agent loop. → Live check per provider; limits in README; a provider whose check fails stays disabled. Quality on third-party models may be below OpenAI's for agent work; that is the model.
- **Doc conflicts (Qwen path and wire; Z.ai base URL; DeepSeek pro).** → Values in the table are copied from the provider's current Codex page during task 5 and checked live, not from this document.
- **More processes.** One per provider in use, all on loopback, idle-closed with their threads. → Same idle timer; cheap.
- **Model catalogue format changes between Codex releases.** → Spike reads the format from the installed version; README says to rerun the live check after a Codex upgrade.
- **Region and plan keys (Qwen, Kimi, Z.ai).** → One entry per (host, key) pair, e.g. `qwen-intl`, `qwen-coding`.
- **Workspace content goes to more parties.** → README lists them; third-party models are labelled in the picker; only configured providers appear.
- **Providers without Responses (Inkling).** → Left out; the admin page rejects a non-Responses wire; revisit if Tinker adds Responses or a translating proxy is accepted.

## Migration Plan

1. Land with an empty table; the OpenAI path changes only by sending `modelProvider = "openai"` on thread start.
2. Enable providers one at a time after their live check, DeepSeek first.
3. Rollback: empty the table or remove the key file; only the OpenAI process remains.

## Open Questions

- Resolved 2026-11-28: Codex 0.163.0 honours `model_catalog_json`; synthetic catalogue entries appear in `model/list`, and `thread/read` reports the chosen provider.
- Resolved 2026-11-28: the gateway explicitly sets core environment inheritance, secret-name exclusions and an empty explicit-set map. Both provider live checks confirmed that the key is absent from model-run shell commands.
- None of Qwen, Kimi or Z.ai has a subscription yet, so they start with pay-as-you-go plans; a subscription plan is added when one is bought.

## Reused modules

Searched the catalogue (all capabilities; words: provider, model, endpoint, harness, gateway, env, secrets) and the code. No catalogued module applies. Not extended: `decisionmodel/provider.go` and `.models.toml` (direct LLM calls from Go); `server/cmd/switch-models` (global file switch, the source of the hazard above); `gateways/deepseek-harness` and `gateways/pi` (different harnesses). The key-file loader in `gateways/common/` (shared with the Claude Code gateway, decided) is new; registered if reusable (task 7.2).


## Implementation findings (2026-11-28)

The catalogue parser requires `support_verbosity`, `experimental_supported_tools` and either `base_instructions` or `model_messages.instructions_template`. Empty instructions would discard the harness instructions. The gateway instead copies Codex’s own instruction metadata from its local model cache, selected by `CODEX_PROVIDER_CATALOG_SOURCE` or the normal `CODEX_HOME` cache path. The generated metadata uses shell commands, text input and no reasoning levels unless configured. An absent instruction cache fails with a configuration message. No harness prompt or model name is embedded in gateway code.

The shared key-file loader now reloads before reads and writes. Sequential edits through either gateway preserve the other gateway’s keys. The table validator, disk store, plan choice and provider routes moved into `gateways/common/`, registered as Harness Provider Configuration (`20261128-01`). Claude Code keeps its existing imports through re-exports. Simultaneous key-file writes from separate processes still need serialization by the future admin service.

A saved thread’s provider is read through the native app-server’s local `thread/read`; resume goes to that provider’s process without a model override when the client omits the model. The resumed upstream model is checked against the active plan before a turn starts. Session events restore the namespaced picker value. Model changes inside a provider preserve the thread. Process failure unloads only that provider’s threads. Table/key edits create a new provider process configuration for new threads; loaded threads retain their original process, plan, key and model definitions. Older process configurations close when their loaded threads unload. History is scrubbed using the current key file and retained live-thread keys before it is returned.

Live results on Codex 0.163.0:

| Provider | Model checked | Endpoint | Result |
|---|---|---|---|
| DeepSeek | `deepseek-flash` | `https://api.deepseek.com` | Listing, read, shell key absence, approved write passed; read/write about 6/9 seconds |
| Qwen | `qwen3.8-max` | `https://dashscope.aliyuncs.com/compatible-mode/v1` | Same checks passed; read/write about 60/28 seconds |
| OpenAI | Native picker default | Machine’s normal login | Same checks passed; read/write about 7/5 seconds |
| Kimi, Z.ai | None | Not configured | No keys present; not offered; checks pending |

The operator table records each provider result and enables DeepSeek and Qwen. The additional DeepSeek model is listed but has not had its own tool check. The admin page remains in `harness-provider-admin`. Long sessions, compaction, images and MCP remain unverified for third-party providers. Endpoint definitions were checked against [DeepSeek’s Codex guide](https://api-docs.deepseek.com/quick_start/agent_integrations/codex/) and [Model Studio’s Responses guide](https://help.aliyun.com/en/model-studio/compatibility-with-openai-responses-api). The old global switch scripts and manual are deleted after the successful live checks.

Review follow-up: provider process generations are necessary when configuration changes while threads remain loaded. A provider may temporarily have an old and a new process; this preserves existing sessions while ensuring new sessions use the plan advertised by the picker. Regression tests cover plan changes, provider/key removal, startup uses and history redaction after restart.

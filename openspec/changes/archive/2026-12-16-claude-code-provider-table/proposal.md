## Why

ChenWeb's Claude Code gateway can only run Claude Code against Anthropic models with the machine's subscription login. Claude Code itself can drive other models through any Anthropic-compatible endpoint, and several providers offer one. Today the only way to use them is the global `switch-models` scripts, which rewrite `~/.claude/settings.json` for every Claude Code on the machine (VS Code included) and need a restart. We want to pick a non-Anthropic model in `development, Chat` and still get real Claude Code (its prompt, tools, skills, compaction), with Anthropic models unchanged.

## What Changes

- The Claude Code gateway uses a **provider table** that ChenWeb sends it (change `harness-provider-admin`; stored in ChenWeb's database, edited on an admin page). Each provider has one or more **plans** (subscription or pay-as-you-go), each with its Anthropic-compatible base URL, key name and optional extra environment, and a list of models (picker value, display name, upstream model ID, tier mapping). The gateway keeps the last table it received on disk.
- Each Claude Code session is started with the environment of the provider chosen by its first model. Anthropic models keep today's environment: subscription login, no base URL, no provider key.
- `GET /v1/models` returns Claude Code's own list plus every configured provider model, so ChenWeb's picker shows both. Third-party values are namespaced `<provider>:<alias>`.
- A session belongs to one provider. Changing model inside a provider works as today. Naming a model of another provider on an existing session is refused with a clear error; the UI starts a new session.
- Provider keys come from a separate mode-600 file outside the repository, written through the gateway by the admin page and never read back, never from the inherited environment, which the gateway keeps stripping. A session uses the first plan whose key is present: your subscription key if you have set one, otherwise the pay-as-you-go key.
- Seed providers (disabled until checked): DeepSeek, Qwen (Alibaba Model Studio), Kimi (Moonshot) and Z.ai. Inkling is left out for now; any further provider or model, Inkling included, is added on the admin page without code. A provider is enabled only after its live check passes.
- No **BREAKING** change: with no provider table, or no provider key, the gateway behaves exactly as today.

## Capabilities

### New Capabilities
- `claude-code-provider-routing`: choosing the model provider of a Claude Code session through the gateway: provider table, per-session environment, model list, session/provider binding, key handling.

### Modified Capabilities

(none: the harness front-end protocol v1 is unchanged; model values are already free text matching ChenWeb's existing pattern)

## Impact

- `ChenWeb/gateways/claude-code/` (`server.ts`, `session.ts`, new provider module, tests, README). The table itself and its admin page belong to `harness-provider-admin`.
- `ChenWeb/mise.toml`: pass the provider-key file location to the gateway task.
- `ChenWeb/server/api/harnessfrontend/`: expected to need no change (its model pattern already allows `:`, `.`, `-` and brackets). Verified in the tasks.
- `web/` Chat page: the model picker already lists what `/v1/models` returns; showing the provider as a group label is a small follow-up if the list is unclear.
- Docs: gateway README, `docs` entry for the provider table, and a note in the `switch-models` manual that the gateway no longer needs it.
- Reusable modules: searched the catalogue (capabilities and the words provider, model, endpoint, harness, gateway, env, secrets) and the code. Nothing fits. `decisionmodel/provider.go` and the `.models.toml` profiles configure direct LLM calls from Go, not Claude Code's environment. `switch-models` is a global file switch. No catalogued module is reused. The provider-table loader is gateway-specific, so it is not registered as reusable.
- No new IDs or database tables.

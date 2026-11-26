## Why

ChenWeb's Codex gateway runs Codex only against OpenAI models, using the machine's Codex login. Codex can drive other providers through custom model providers, and several providers now offer the OpenAI Responses API that Codex requires. Today the only way to use them is the global `switch-models` scripts, which rewrite `~/.codex/config.toml` for every Codex on the machine and need a restart. We want to pick a non-OpenAI model in `development, Chat` and get real Codex (its instructions, tools, sandbox, skills), with OpenAI models unchanged. This is the Codex counterpart of the `claude-code-provider-table` change.

## What Changes

- The Codex gateway uses a **provider table** that ChenWeb sends it (change `harness-provider-admin`; stored in ChenWeb's database, edited on an admin page). Each provider has one or more **plans** (subscription or pay-as-you-go), each with its Responses-API base URL and key name, and a list of models (picker alias, display name, upstream model ID, context window). The gateway keeps the last table it received on disk.
- The gateway starts **one Codex app-server process per provider**, on first use. A provider's process receives that provider's definition as command-line config overrides and that provider's key in its environment only. The existing OpenAI process is unchanged.
- Each thread is started on a provider with `thread/start` `modelProvider` and `model`, so a thread never depends on which provider `~/.codex/config.toml` names as its default.
- `GET /v1/models` returns Codex's own list plus every configured provider model, values namespaced `<provider>:<alias>`.
- A thread belongs to one provider. The provider is read from Codex's own thread record. A turn naming a model of another provider on an existing thread is refused with a clear error.
- Provider keys come from the same owner-only key file as the Claude Code provider change, written through the gateway by the admin page and never read back, never from the inherited environment. A thread uses the first plan whose key is present: your subscription key if you have set one, otherwise the pay-as-you-go key.
- Seed providers (disabled until checked): DeepSeek, Qwen (Alibaba Model Studio), Kimi (Moonshot) and Z.ai. **Inkling is left out**: Tinker documents OpenAI Completions and Anthropic Messages endpoints but, as far as its documentation shows, no Responses API, so Codex cannot use it without a translating proxy (out of scope). Other providers that offer the Responses API can be added on the admin page without code.
- No **BREAKING** change: with no provider table or key, the gateway behaves as today.

## Capabilities

### New Capabilities
- `codex-provider-routing`: choosing the model provider of a Codex thread through the gateway: provider table, per-provider app-server process, thread/provider binding, model list, key handling.

### Modified Capabilities

(none: protocol v1 is unchanged; model values already match ChenWeb's model pattern)

## Impact

- `ChenWeb/gateways/codex/` (`server.ts`, `appserver.ts`, `harness.ts`, new provider module, tests, README). The table and its admin page belong to `harness-provider-admin`.
- Shared key-file and table loader with `gateways/claude-code` (see design).
- `ChenWeb/mise.toml`: pass the key-file location to the gateway task.
- `ChenWeb/server/api/harnessfrontend/`: expected to need no change; verified in tasks.
- Docs: Codex gateway README; note in the `switch-models` manual.
- Pi and DeepSeek Harness gateways: no change. Pi already lists models as `<provider>:<id>` from its own `models.json` and login; dsh offers `<provider>:<model>` from its profiles.
- Reusable modules: searched the catalogue (all capabilities; words provider, model, endpoint, harness, gateway, env, secrets) and the code. Nothing fits; same finding as the Claude Code change. The loader shared between the two gateways is registered if it becomes a module (task 7.2).
- No new IDs or database tables.

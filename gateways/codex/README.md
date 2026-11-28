# Codex gateway

A private Bun service that lets ChenWeb act as a front end to **Codex**, the way the Codex VS Code extension is. Codex runs as itself and keeps everything it normally owns:
- its instructions (`AGENTS.md`), agent loop, tools and MCP servers;
- `~/.codex/config.toml`, project trust, sandbox and approval rules;
- skills, memories and thread history.

The gateway passes the user's messages in, streams Codex's events out, and relays approvals. ChenWeb (`server/api/harnessfrontend`) is its only client. It speaks the same harness front-end protocol v1 as `gateways/claude-code`.

It connects to Codex through `codex app-server`, the JSON-RPC interface the Codex IDE extension uses, over stdio. A separate app-server process serves each provider. Processes start on first use and restart after an exit. Every thread explicitly selects its provider, so a different default in the machine configuration cannot redirect an OpenAI thread.

## Login

Codex signs in exactly as it does in a terminal or VS Code, using this machine's Codex login (`~/.codex/auth.json`). The gateway removes these variables before starting Codex:
- the gateway secret;
- variables whose names contain `SECRET`, `PASSWORD`, `API_KEY`, `TOKEN`, `ENCRYPTION`, `CREDENTIAL` or `DATABASE_URL`, or end in `_KEY` or `_DSN` (which includes `OPENAI_API_KEY` and `CODEX_API_KEY`), so ChenWeb's own secrets (present when started through mise) do not reach the agent.

## Sessions

- A session is a Codex thread. Each new message starts a turn on it, as if typed into Codex.
- One turn runs at a time per session.
- After `CODEX_SESSION_IDLE_MINUTES` (default 30) without a turn, the thread is unloaded (`thread/unsubscribe`). The next message resumes it from Codex's own history (`~/.codex/sessions`).
- Sessions are confined to `CODEX_WORKSPACE`. Only threads Codex recorded for that folder can be read or resumed, which includes threads started in VS Code or a terminal in the same folder. The list shows threads from the CLI, VS Code and app-server clients; `codex exec` runs and subagent threads are left out.
- If the client disconnects (ChenWeb restarting, a dropped connection), the turn keeps running. The client picks it up again with `GET /v1/sessions/:id/events?after=N`, which replays the events after number `N` (-1 for all) of the current or last turn and then follows it live; events are numbered from 0 in each turn. A turn that no client follows for `CODEX_DETACH_MINUTES` (default 10) is interrupted, so none runs unattended for good. Stopping a turn on purpose goes through `POST /v1/sessions/:id/interrupt`.

## Models

`GET /v1/models` returns Codex's own model list (`model/list`, hidden models left out), with Codex's default first. A turn that names a model starts the thread on it, or switches a running thread to it for this and later turns, as Codex's model picker does. A new turn without a model selects the first model in Codex’s native list and explicitly selects `openai`. A resumed thread without a model restores its saved model. Provider models use `<provider>:<alias>` values; their `provider` and active `plan` are included in the list. A native listing failure returns provider models with `openai: "unavailable"`. Only the native list is cached.

## Permissions

Codex's own sandbox and approval rules apply first. What Codex would ask about in its own UI becomes a `permission_request` event:

| Codex request | `toolName` | Allow / Deny sends Codex |
| --- | --- | --- |
| `item/commandExecution/requestApproval` | `Shell` | `accept` / `decline` |
| `item/fileChange/requestApproval` | `Edit` | `accept` / `decline` |
| `item/permissions/requestApproval` | `Permissions` | the requested permissions for this turn / none |
| `item/tool/requestUserInput` | `AskUserQuestion` | the chosen option per question / no answers |

Codex's questions are shown in the same shape as Claude Code's `AskUserQuestion`, so ChenWeb's option buttons work for both; the allow decision's `updatedInput.answers` (keyed by question text) is turned into Codex's answers (keyed by question ID). MCP elicitations (forms and links an MCP server asks for) are declined, because ChenWeb cannot show them yet.

Permission modes map to Codex's sandbox:
- `default` leaves Codex's configuration in charge;
- `acceptEdits` uses `workspace-write`;
- `plan` uses `read-only`.

`bypassPermissions` is refused. On macOS, Codex's `workspace-write` sandbox can also write to temporary folders such as `/tmp` without asking.

## Protocol v1

All routes require `Authorization: Bearer $CODEX_GATEWAY_SECRET`.

| Route | Purpose |
| --- | --- |
| `GET /health` | Liveness and workspace folder |
| `GET /v1/models` | Models Codex offers this account (cached 10 minutes; no message is sent) |
| `GET /v1/sessions?limit&offset` | Codex's threads in the workspace, most recently updated first |
| `GET /v1/sessions/:id/messages?limit&offset` | A thread's history from Codex (reasoning omitted) |
| `POST /v1/turns` `{sessionId?, message, permissionMode?, model?}` | Runs a turn; NDJSON events: `session`, `text`, `tool_use`, `tool_result`, `permission_request`, `status`, `result`, `error` |
| `POST /v1/sessions/:id/interrupt` | Interrupts the running turn |
| `POST /v1/sessions/:id/permissions/:requestId` `{behavior, updatedInput?, message?}` | Answers a permission request |

Codex items appear as these tools: commands as `Shell`, file changes as `Edit`, MCP calls as `mcp__<server>__<tool>`, web searches as `WebSearch`, subagent calls as `Agent`, image views as `ViewImage`. A `result` event's `costUsd` is always 0, since Codex reports tokens, not cost.

## Run

```bash
mise dev-codex-gateway   # from ChenWeb; or, from this folder:
CODEX_GATEWAY_SECRET=... CODEX_WORKSPACE=/Users/cding/Workspace bun run gateway
```

| Variable | Default | Purpose |
| --- | --- | --- |
| `CODEX_GATEWAY_SECRET` | required | Shared with ChenWeb |
| `CODEX_WORKSPACE` | required | Folder Codex works in |
| `CODEX_GATEWAY_HOST` / `_PORT` | `127.0.0.1` / `4319` | Listen address; keep it on loopback |
| `CODEX_SESSION_IDLE_MINUTES` | `30` | Idle time before a thread is unloaded |
| `CODEX_DETACH_MINUTES` | `10` | How long a running turn waits for a client to attach again before it is stopped |
| `CODEX_BIN` | `codex` | The Codex executable |
| `CODEX_GATEWAY_STATE_DIR` | `~/.config/chenweb/codex-gateway` | Last valid table and generated catalogues |
| `CODEX_PROVIDER_KEYS_FILE` | `~/.config/chenweb/provider-keys.env` | Shared owner-only key file |
| `CODEX_PROVIDER_CATALOG_SOURCE` | `$CODEX_HOME/models_cache.json`, or `~/.codex/models_cache.json` | Codex’s local catalogue supplies its agent instructions |

In ChenWeb, set `CODEX_GATEWAY_URL=http://127.0.0.1:4319` and the same `CODEX_GATEWAY_SECRET`. The routes under `/api/v1/harness-frontend/codex/...` are admin-only, because Codex has shell and file access as this machine's user.

## Test

- `bun test` and `bun run check` use a scripted stand-in for the app-server.
- `CODEX_WORKSPACE=... bun run live-check.ts` checks listing, a synthetic-file read, shell key isolation and an approved disposable write.


## Third-party providers

ChenWeb pushes definitions through the authenticated provider routes. Until the provider admin page is built, an operator can maintain the gateway’s `providers.json` outside the repository. Each entry has `id`, `name`, `enabled`, `api: "responses"`, `plans` and `models`. Plans have `id`, `label`, `billing`, HTTPS `baseUrl`, optional numeric `priority`, optional non-secret `env` and optional model aliases. Models have `alias`, `displayName`, upstream `modelId`, optional `description`, `contextWindow` and `reasoningLevels`. IDs and aliases must be unique within their scope. The native `openai` ID is reserved.

| Route | Body / response |
|---|---|
| `GET /v1/providers` | Definitions plus each plan’s `keySet`, optional `keySetAt` and `active`; `api: "responses"` |
| `PUT /v1/providers` | `{providers: [...]}`; rejects invalid entries and keeps the previous table |
| `PUT /v1/providers/:id/plans/:plan/key` | `{key: "..."}`; returns presence and set time |
| `DELETE /v1/providers/:id/plans/:plan/key` | Removes the key; returns `{keySet: false}` |

Use `PROVIDER_<PROVIDER>_<PLAN>_KEY` names in the key file. The gateway refuses files accessible to group or others. Keys are never returned by a route. Both gateways reload the shared file before reads and writes. Subscription plans rank first unless explicit priorities change the order. The selected plan must cover the selected alias.

A provider process receives only its own selected key. Its shell policy inherits the core environment, excludes key/token/secret/password/credential names and clears explicit environment additions from user configuration. All streamed fields, saved history and provider stderr are scrubbed. Saved history uses currently configured keys and any live session’s retained key. A removed or rotated key can only be redacted from old saved text while it remains known to the gateway; authorization headers are always removed. Errors identify the provider; authentication errors identify a rejected key. Command-line overrides contain endpoints, model metadata and a key variable name. The key itself is in the child environment.

Codex requires catalogue entries to carry instructions. The generated catalogue copies Codex’s own instruction metadata from its local cache, adds the table’s model metadata and uses ordinary shell tools. A missing instruction cache reports how to populate it or set `CODEX_PROVIDER_CATALOG_SOURCE`. No agent prompt is embedded in gateway source. Changes to a table or key start a new process configuration for new threads. Existing loaded threads keep their original plan, key and model definitions, even if a key or provider is subsequently removed. Previous process configurations close after their remaining threads unload. This may briefly run two processes for one provider while old sessions drain. Existing threads retain their provider, read from Codex’s `modelProvider` record. Changing provider returns HTTP 409; the Chat page opens a new tab when it already knows the binding.

Workspace text and tool results go to the provider selected in the picker. Enable only providers appropriate for that work. Inkling is omitted because Responses API compatibility has not been established. Long-context compaction, images, MCP interoperability and sustained workloads require separate checks.

### Live checks

```bash
CODEX_WORKSPACE=/path/to/disposable/folder bun run live-check.ts --provider <id> --enable
```

The check temporarily admits a disabled candidate in its own process, lists models, reads a synthetic file, verifies the key is absent from model-run shell commands and approves a write to a disposable file outside the workspace. It cleans up both files and records the endpoint, model ID, date and result. A failed check disables the candidate. `--enable` enables only after success. `--model <alias>` checks another configured model. Omit `--provider` to check the native login. The default timeout is 180 seconds (`CODEX_LIVE_CHECK_TIMEOUT_MS`). Live-check prompts are selected by `CODEX_LIVE_READ_PROMPT_FILE` and `CODEX_LIVE_WRITE_PROMPT_FILE`, defaulting to the two `prompt-codex-provider-live-*-v1.md` files in `prompts/`.

On 2026-11-28, Codex 0.163.0 passed listing, read, shell-key-isolation and approved-write checks with DeepSeek and Qwen. The read/write turns took about 6/9 seconds for DeepSeek and 60/28 seconds for Qwen. The exact models, endpoints and check results are in the operator’s table. Kimi and Z.ai have no configured keys and are not offered. The global `switch-models` scripts and their manual were retired after these checks.

Provider endpoint references: [DeepSeek Codex integration](https://api-docs.deepseek.com/quick_start/agent_integrations/codex/) and [Model Studio Responses API](https://help.aliyun.com/en/model-studio/compatibility-with-openai-responses-api). These define API compatibility; the live check establishes what passed on this installation.

The provider administration check route runs the existing `live-check.ts` against
a disposable copy of the candidate table in a synthetic workspace. It checks a
disabled provider without rewriting the live table, suppresses subprocess output,
and has a 180-second deadline. A pass is bound to the definition and active
credential; pushed `lastCheck` fields cannot enable a provider. Key and definition
edits invalidate the check. Previously working enabled tables remain available
when loaded unchanged at startup.

# Claude Code gateway

A private Bun service that lets ChenWeb act as a front end to **Claude Code**, the way VS Code is. Claude Code runs as itself and keeps everything it normally owns:
- its system prompt and agent loop;
- its built-in tools and MCP servers;
- skills, `CLAUDE.md`, user/project/local settings and memory;
- compaction, model fallback and session history.

The gateway passes the user's messages in, streams Claude Code's events out, and relays permission decisions. ChenWeb (`server/api/harnessfrontend`) is its only client.

It uses the Claude Agent SDK only as the connection to Claude Code. The SDK starts the same Claude Code program, configured as in a terminal or IDE: `systemPrompt` and `tools` use the `claude_code` preset, and all setting sources are loaded.

## Login

Claude Code signs in exactly as it does in a terminal or VS Code, using this machine's Claude Code login. The gateway removes these variables before starting Claude Code:
- `ANTHROPIC_API_KEY` and `ANTHROPIC_AUTH_TOKEN`, which would otherwise take precedence over the login. Set `CLAUDE_CODE_GATEWAY_USE_API_KEY=1` to keep them.
- variables whose names contain `SECRET`, `PASSWORD`, `API_KEY`, `TOKEN`, `ENCRYPTION`, `CREDENTIAL` or `DATABASE_URL`, or end in `_KEY` or `_DSN`, so ChenWeb's own secrets (present when started through mise) do not reach the agent;
- the gateway secret.

## Sessions

- Each session is one long-lived Claude Code process. Each new message is pushed into it, as if typed into a terminal.
- One turn runs at a time per session.
- After `CLAUDE_CODE_SESSION_IDLE_MINUTES` (default 30) without a turn, the process is closed. The next message resumes the session from Claude Code's own transcript (`~/.claude/projects`).
- Sessions are confined to `CLAUDE_CODE_WORKSPACE`. Only sessions Claude Code lists for that folder can be read or resumed, which includes sessions started in VS Code or a terminal in the same folder.
- If the client disconnects (ChenWeb restarting, a dropped connection), the turn keeps running. The client picks it up again with `GET /v1/sessions/:id/events?after=N`, which replays the events after number `N` (-1 for all) of the current or last turn and then follows it live. Events are numbered from 0 in each turn. A turn that no client follows for `CLAUDE_CODE_DETACH_MINUTES` (default 10) is interrupted, so none runs unattended for good. Stopping a turn on purpose goes through `POST /v1/sessions/:id/interrupt`.

## Third-party providers

Besides Anthropic models on the machine's Claude Code login, the gateway can run real Claude Code on a third-party provider that speaks Anthropic's Messages API (DeepSeek, Qwen, Kimi, Z.ai and others). Picking such a model in Chat starts a Claude Code process whose endpoint, key and model come from that provider's entry. Anthropic sessions are unchanged.

**The table.** ChenWeb owns the provider definitions and pushes them with `PUT /v1/providers`. The gateway checks them (https base URL, unique IDs and aliases, no secrets) and keeps the last valid copy in its state folder, so it works while ChenWeb is down. Without a table it behaves as before. A provider has one or more **plans** (subscription or pay-as-you-go, each with a base URL) and **models** (a picker alias, a display name, the provider's own model ID and optional tier mapping). A model's picker value is `<provider>:<alias>`, for example `acme:fast`.

**Keys.** Keys are never in the table, the database or any response. They live in one owner-only file (`CLAUDE_CODE_PROVIDER_KEYS_FILE`, default `~/.config/chenweb/provider-keys.env`), one `PROVIDER_<PROVIDER>_<PLAN>_KEY=value` per line. The gateway refuses to start if the file is readable by group or others (`chmod 600`). Keys are set and removed through `PUT` and `DELETE /v1/providers/:id/plans/:plan/key`; `GET /v1/providers` reports only whether a key is set and since when.

**Plans.** A session uses the first plan, in order, that has a key; subscription plans come before pay-as-you-go unless a plan sets `priority`. So a subscription key, once set, is used; otherwise pay-as-you-go. A provider with no key is not offered. If the active plan lists the models it covers, another model is refused with an error naming the plan.

**Per-session environment.** A new session whose model has a provider prefix starts Claude Code with that provider's base URL, key, upstream model ID and tier mapping (every tier defaults to the chosen model, so Claude Code never asks the provider for a `claude-*` name). These go in the session's **flag-settings file**, an owner-only file in `<state folder>/sessions/` that is deleted when the session closes and at gateway start. A file rather than inline settings: inline settings put the key on the Claude Code command line, readable with `ps`. Flag settings outrank `~/.claude/settings.json`, so a stale `env` block there cannot redirect a provider session. An unknown provider prefix is an error, never a fall back to Anthropic.

**Anthropic sessions and stale settings.** Claude Code applies a settings `env` block over the process environment, and an Anthropic session cannot unset a variable through flag settings. So before starting an Anthropic session the gateway reads the user, project and local settings files; if an `env` entry names `ANTHROPIC_*`, `CLAUDE_CODE_SUBAGENT_MODEL` or `CLAUDE_CODE_USE_BEDROCK/VERTEX/FOUNDRY`, the turn is refused (HTTP 422) naming the file and the variable. Remove the entry; an old model switcher may have written it.

**Binding.** A session keeps the provider it started with, recorded in `<state folder>/bindings.json` so a resumed session restarts the same way. A model change inside the provider works. A model of another provider (or Anthropic) on an existing session is refused with HTTP 409 before anything is sent; Chat then starts a new session. Provider sessions are written to `~/.claude/projects` like any other and appear in the same list, but a third-party transcript opened in VS Code on an Anthropic model is not expected to work (thinking blocks); that use is yours to manage.

**Model list.** `GET /v1/models` returns Claude Code's own models, then the provider models you can use now (`provider` and `plan` fields), plus `anthropic: "ok" | "unavailable"`. If Claude Code cannot list its own models, provider models are still returned.

**Errors.** Provider failures reach Chat as `error` events that name the provider (`provider` field) and say when the key was rejected. The key is removed from every relayed text.

**Data leaves this machine.** Claude Code sends the workspace content it works with to the provider you pick. Pick a third-party model only for work you are willing to send there.

**Not enabled until checked.** Run `bun run live-check.ts --provider <id>` (one model listing, one tool-using turn); a provider is enabled in ChenWeb only after it passes.

## Permissions

Claude Code's own permission rules apply first. Calls it would prompt for in a terminal become `permission_request` events. ChenWeb answers with allow or deny, and an allow can include `updatedInput`, which is how answers to `AskUserQuestion` are returned. Modes `default`, `acceptEdits` and `plan` are accepted; `bypassPermissions` is refused.

## Protocol v1

All routes require `Authorization: Bearer $CLAUDE_CODE_GATEWAY_SECRET`.

| Route | Purpose |
| --- | --- |
| `GET /health` | Liveness and workspace folder |
| `GET /v1/models` | Models Claude Code offers this account, as its `/model` picker lists them (cached 10 minutes; no message is sent), then usable provider models |
| `GET /v1/providers`, `PUT /v1/providers` | Read or replace the provider table (only when provider support is on, which the gateway always does) |
| `PUT` / `DELETE /v1/providers/:id/plans/:plan/key` | Set or remove a key (write-only) |
| `GET /v1/sessions?limit&offset` | Claude Code's sessions in the workspace |
| `GET /v1/sessions/:id/messages?limit&offset` | A session's history from Claude Code's transcript (thinking omitted) |
| `POST /v1/turns` `{sessionId?, message, permissionMode?, model?, image?}` | Runs a turn; NDJSON events: `session`, `text`, `tool_use`, `tool_result`, `permission_request`, `page_action`, `status`, `result`, `error`. `image` is `{mediaType: image/jpeg or image/png, data: base64}`, at most 3 MiB of base64, sent to Claude Code before the text (`/send-page`) |
| `POST /v1/sessions/:id/interrupt` | Interrupts the running turn |
| `POST /v1/sessions/:id/permissions/:requestId` `{behavior, updatedInput?, message?}` | Answers a permission request |
| `POST /v1/sessions/:id/page-actions/:requestId` `{ok, message}` | The browser tab's answer to a `page_action` event; Claude Code gets `message` as the tool's result. A tab that does not answer in 15 seconds fails the action |

## Run

```bash
mise dev-claude-code-gateway   # from ChenWeb; or, from this folder:
CLAUDE_CODE_GATEWAY_SECRET=... CLAUDE_CODE_WORKSPACE=/Users/cding/Workspace bun run gateway
```

| Variable | Default | Purpose |
| --- | --- | --- |
| `CLAUDE_CODE_GATEWAY_SECRET` | required | Shared with ChenWeb |
| `CLAUDE_CODE_WORKSPACE` | required | Folder Claude Code works in |
| `CLAUDE_CODE_GATEWAY_HOST` / `_PORT` | `127.0.0.1` / `4318` | Listen address; keep it on loopback |
| `CLAUDE_CODE_SESSION_IDLE_MINUTES` | `30` | Idle time before a session's process is closed |
| `CLAUDE_CODE_DETACH_MINUTES` | `10` | How long a running turn waits for a client to attach again before it is interrupted |
| `CLAUDE_CODE_GATEWAY_USE_API_KEY` | unset | `1` uses `ANTHROPIC_API_KEY` instead of the Claude Code login |
| `CLAUDE_CODE_STATE_DIR` | `~/.config/chenweb/claude-code-gateway` | Provider table, session bindings, session settings files |
| `CLAUDE_CODE_PROVIDER_KEYS_FILE` | `~/.config/chenweb/provider-keys.env` | Provider keys, owner-only |
| `PAGE_ACTIONS_PROMPT_FILE` | `prompts/prompt-page-actions-v1.md` | Instructions and descriptions of the page-action tools (`open_agent_doc`, `open_page`, `highlight`, `reload_page`); read at start, which fails if a section is missing |

In ChenWeb, set `CLAUDE_CODE_GATEWAY_URL=http://127.0.0.1:4318` and the same `CLAUDE_CODE_GATEWAY_SECRET`. The routes under `/api/v1/harness-frontend/claude-code/...` are admin-only, because Claude Code has shell and file access as this machine's user.

## Test

- `bun test` and `bun run check` use a scripted stand-in for Claude Code.
- `CLAUDE_CODE_WORKSPACE=... bun run live-check.ts` runs two real turns; add `--provider <id> [--model <alias>]` to check a third-party provider.
- The Go test `go test -tags live -run TestLive ./api/harnessfrontend/` checks the whole chain through ChenWeb against a running gateway, including a real permission prompt.

The provider administration check route runs `live-check.ts` against a disposable
copy of the candidate table in a synthetic workspace. Disabled candidates can be
checked without enabling them in the live gateway. The subprocess output is never
returned, and the check has a 180-second deadline. Successful results are bound to
the definition and active credential; arbitrary pushed `lastCheck` values cannot
enable a provider. Key and definition edits invalidate the check. Previously
working enabled tables are preserved when loaded unchanged at startup.

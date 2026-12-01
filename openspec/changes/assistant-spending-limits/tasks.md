## 1. Data and configuration

- [x] 1.1 Goose migration (db-migration skill) for `kb.assistant_turns`, `kb.assistant_limits` and `kb.assistant_limit_defaults`, with the rolling-window index; naming per ChenWeb CLAUDE.md section 6
- [x] 1.2 `[assistant_prices]` configuration section (assistant, model, input, cached-input, output, optional cache-write price per million tokens), loaded at start; no model name or price in code; document it in `config.toml` comments without real values
- [x] 1.3 Package `server/api/harnessspending/`: store (record a turn, sum a window for a scope, oldest-spend query, limits get and set), `CreateDefaultLogger`, message IDs

## 2. Recording

- [x] 2.1 Cost working-out: reported cost, else price table, else unpriced with a once-per-model warning; unit tests for the three paths and for cache tokens
- [x] 2.2 `harnessfrontend.relay`: record on the `result` event of a turn started by `Turn` only; keep reading the stream after the browser disconnects until the result; never record in `Events`; tests including a disconnect and a re-attach

## 3. Limits

- [x] 3.1 Limit evaluation: effective shared-key limits (override else default), own limits, rolling sums, the time a turn can run again; unit tests for window edges, overrides, no limit set, and own versus shared scope
- [x] 3.2 Check in `harnessfrontend.Turn` after the account is resolved and before the gateway call: 429 with a code and the message, ending with a message ID; no fallback; a missing setting never blocks; tests

## 4. Routes

- [x] 4.1 User routes under `/api/v1/harness-accounts/spending`: read spending and limits, set or clear own limits; tests that a user cannot set a shared-key limit
- [x] 4.2 Administrator routes under `/api/v1/system-admin/assistant-spending`: list users with spending, limits and unpriced counts; edit the default and per-user overrides; role check (Role Access Check module); each change logged with the administrator's ID; tests for a non-administrator

## 5. Web

- [x] 5.1 Settings → Accounts: a Spending block (shared key read-only, own limits editable, unpriced and notional notes); English and Chinese messages; component IDs
- [x] 5.2 System Admin page "Assistant spending" (users table, default and override editing) added as a System Admin menu entry (`nav-rail.svelte`, `content-panel.svelte`; no `kb.page_config` row is needed); English and Chinese messages; component IDs
- [x] 5.3 Unit tests for the API client and the number formatting; `bun run check`

## 6. Verify and document

- [x] 6.1 Go, gateway and web tests green; message IDs renumbered after edits
- [ ] 6.2 Live check on the Mac: run a Claude Code and a Codex turn on the system account, see the records and the Codex price applied, set a low limit, see the stop message and the time, raise it as an administrator
- [ ] 6.3 Chat Explorer devdoc (accounts section: limits; limitations: remove the spending-limit item), the hand-off, a release item, and sync the specs to `openspec/specs` when archiving

## 1. Data and configuration

- [x] 1.1 Goose migration (db-migration skill) for `kb.assistant_turns`, `kb.assistant_limits` and `kb.assistant_limit_defaults`, with the rolling-window index; naming per ChenWeb CLAUDE.md section 6
- [x] 1.2 Assistant prices on the Price Management data: migration adding `assistant` and `model` to `price_defs` (one per assistant and model) and a cache-write value; validation; a reader of the assistant prices (a first version used a `[[assistant_prices]]` configuration table, removed in favour of the existing page)
- [x] 1.3 Package `server/api/harnessspending/`: store (record a turn, sum a window for a scope, oldest-spend query, limits get and set), `CreateDefaultLogger`, message IDs

## 2. Recording

- [x] 2.1 Cost working-out: the defined price, else the reported cost, else unpriced with a once-per-model warning; a live price table that reloads every minute and survives a failed read; unit tests for the paths, for Codex and Claude cache-token semantics, and for the reload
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
- [x] 5.4 Price Management page: Assistant and Model on a definition, starter items, a cache-write value, USD suggestion, the assistant shown in the list; the Model is a dropdown of the models Chat lists for the assistant (fetched from its gateway; kept when no longer listed); English and Chinese messages; client tests
- [x] 5.3 Unit tests for the API client and the number formatting; `bun run check`

## 6. Verify and document

- [x] 6.1 Go, gateway and web tests green; message IDs renumbered after edits
- [ ] 6.2 Live check on the Mac: define a Codex and a Claude Code model price on Price Management, run a Claude Code and a Codex turn on the system account, see the records and the prices applied, set a low limit, see the stop message and the time, raise it as an administrator — **deferred**: archived 2026-12-02 at the owner's request before this check; the owner will run it later
- [x] 6.3 Chat Explorer devdoc (accounts section: limits; limitations: remove the spending-limit item), the hand-off, a release item, and sync the specs to `openspec/specs` when archiving

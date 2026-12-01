## 1. Spikes (Mac)

- [x] 1.1 Confirm Claude Code's SDK runs on a `claude setup-token` token, and whether usage can be read before the first turn; record the finding in design.md
- [x] 1.2 Confirm Codex runs with a per-user Codex home holding a sign-in, and read its rate limits through the app-server; record the finding in design.md

## 2. Server

- [x] 2.1 Migration for `kb.assistant_account_modes` and `kb.assistant_credentials` (goose, db-migration skill)
- [x] 2.2 `harnessaccounts` package: modes, encrypted credentials (shared AES-GCM), endpoints that never return secrets, logging with message IDs
- [x] 2.3 Account resolution in `harnessfrontend` (order, refusal messages, default system, system API key from the provider table only) and forwarding the account to the gateway
- [x] 2.4 A session is bound to the account it started on; a turn on another account restarts it (the gateway compares an account fingerprint), so a changed mode or credential takes effect on the next turn
- [x] 2.5 Usage route `GET /api/v1/harness-frontend/:harness/usage` for the caller's own account (no gateway call for API keys). The pre-turn limit check was dropped: the assistant's own rejection stops the turn, which cannot be stale

## 3. Gateways

- [x] 3.1 Claude Code gateway: take the account per session (token or key), bind it to the session, report usage from rate-limit events, stop at `rejected`
- [x] 3.2 Codex gateway, API keys: a home of its own per account key with the shared history linked, a harness per account, release and resume on an account change, system key from `CODEX_SYSTEM_API_KEY`
- [x] 3.4 Codex subscriptions: a ChatGPT sign-in saved in a per-user home (device-code sign-in from Settings), the usage meter from the app-server's rate-limits read, and the limit stop
- [x] 3.5 Claude Code subscription sign-in: per-account `CLAUDE_CONFIG_DIR` home, start and finish `claude auth login` (address out, code in), status, sessions and usage on that home; tests with a fake login process
- [x] 3.3 Common account and usage types in `gateways/common/accounts.ts`; tests in `gateways/claude-code/accounts.test.ts`

## 4. Web

- [x] 4.1 Settings tab "Accounts": mode per assistant, own subscription and API key fields (write-only), i18n in English and Chinese
- [x] 4.2 Usage meter next to the harness label in Chat with reset times on hover; refusals and limit messages arrive as the server's text with its message ID
- [x] 4.4 Usage meter Refresh button (↻) that re-reads usage and says when no reading is available
- [x] 4.5 Settings → Accounts: Sign in with Claude (address, code field, state). The pasted-token field is gone; a token saved earlier still runs turns (no meter) until a sign-in replaces it
- [x] 4.3 Unit tests, i18n check, component-ID check

## 5. Verify and document

- [x] 5.1 Go and gateway tests: order, default, no fallback, privacy, two users
- [x] 5.2 Live check on the Mac with the owner's subscriptions under own account and a system API key (Codex meter confirmed 2026-12-01; Claude meter confirmed after the Claude sign-in, 2026-12-01)
- [x] 5.3 Chat Explorer devdoc and handoff updated. No reusable module registered: the account service, panel and meter serve this feature only (searched; the AES-GCM helpers and provider table are reused, not extended)
- [ ] 5.4 Keep per-user spending control on the to-do list (the devdoc's limitations and the handoff's next steps; no separate to-do list exists): design, usage recording, limit setting

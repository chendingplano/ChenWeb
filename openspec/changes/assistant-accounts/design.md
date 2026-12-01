## Context

Chat reaches four assistants through gateways. The server relay (`harnessfrontend`) forwards each turn with a workspace folder. Claude Code and Codex currently use the machine's subscription sign-in (macOS Keychain and `~/.codex`). The provider table already holds pay-as-you-go keys with their plans (`claude-code-provider-table`, `codex-provider-table`), and gateways keep keys in a mode-600 file.

Decisions already made (2026-12-01): default mode is system; system account means API key only; subscriptions are personal; limit reached means warn and abort, never switch; usage display is important; per-user spending limits are a later to-do; Mac first, containers only on Linux later.

Findings from checking the tools: the Claude Agent SDK emits `rate_limit_event` messages with status (`allowed`, `allowed_warning`, `rejected`), the window (`five_hour`, `seven_day`, ...), utilization and reset time. Codex's app-server has an account rate-limits read and an update notification, with several windows and reset times. Antigravity is not a SemOS assistant and is out of scope.

## Goals / Non-Goals

**Goals:**
- Per-user, per-assistant account mode, defaulting to system.
- Encrypted per-user credentials; one user's account never reaches another's session.
- Usage figures per account in Chat, and a hard stop at the limit.
- Extensible: a new assistant joins by declaring which account kinds it supports.

**Non-Goals:**
- Per-user spending limits (to-do, see below).
- Containers, Linux credential setup, and Pi or DeepSeek Harness account choice.
- Billing reports.

## Decisions

**1. Where the choice lives.** New table `kb.assistant_account_modes` (user, assistant, mode) and `kb.assistant_credentials` (user, assistant, kind `subscription` or `api_key`, encrypted value, last four characters for display, created, updated). No row means system. *Alternative:* a column on the user table; rejected because assistants are added over time.

**2. System account is the provider table's pay-as-you-go plan.** The relay resolves it from the table and the gateway uses the key it already holds. A subscription plan in the table is never used for the system account, even if it is enabled. *Alternative:* keep "subscription first" for the system; rejected, as the subscriptions are the owner's.

**3. Resolution order, done once by the relay.** For a turn: own mode → the user's subscription, else the user's API key, else refuse. System mode → the provider table's pay-as-you-go key, else refuse. The relay, not the gateway, decides, so gateways stay simple and the refusal is one message in one place. The relay forwards an *account* to the gateway: kind, and a reference or secret (see 4).

**4. How a session gets the account.** Per session environment, set when the harness process starts:
- Claude Code: subscription token (from `claude setup-token`) in the sign-in variable, or the API key in the key variable; the gateway already strips inherited variables, so nothing leaks from the server's own sign-in.
- Codex: a private per-user Codex home folder holding that user's sign-in, or an API key variable.
A session is bound to its account when it starts (as sessions are already bound to a provider). A change of mode or credentials restarts that user's sessions for that assistant. Secrets travel relay → gateway only over the existing secret-protected route and are not logged. *Spike first:* confirm that a setup-token works from Claude Code's SDK and that a per-user Codex home can hold a sign-in, on the Mac.

**5. Usage comes from the assistants themselves.** Claude Code: read `rate_limit_event` from the SDK stream, plus a read when Settings opens so the meter shows before the first turn (spike: if the SDK offers no direct read, use the usage lookup that the tool's own status line uses, or show usage after the first turn only). Codex: the app-server's rate-limits read, refreshed on its update notification. The gateway exposes `GET /v1/usage` for its own account; the relay merges it per user and account. Only subscription accounts have a usage meter; API-key accounts show the key's last four characters instead.

**6. Warn and abort.** The gateway stops a turn when the account is `rejected`, and the relay also checks the last known usage before a turn (a stale reading never blocks; only a `rejected` or 100 % reading that has not reset does). The turn result is an error with a clear message and the reset time; nothing else is tried. A warning (`allowed_warning`) shows in the meter without stopping.

**7. Credential storage.** Encrypted with the shared AES-GCM helpers, key from server configuration, never returned by any endpoint (only "set" and the last four characters), never logged. Each request to read or change credentials is logged with user and assistant, not value. Administrators cannot read user credentials.

**8. UI.** Settings tab gets an "Accounts" group: one row per assistant with the mode choice, a subscription field and an API key field (for own), and the usage meter. The Chat header shows the meter of the assistant in use, showing the 5-hour and weekly percentages and the reset time on hover.

## Spike findings (2026-12-01, Mac)

- **Codex usage works.** The app-server's account rate-limits read returned the live figures (5-hour window 0 %, weekly 91 %, with reset times and plan type), matching VS Code's bar. With an empty private Codex home the same call is refused ("authentication required"), so a per-user Codex home isolates sign-ins. Its login call accepts an API key, ChatGPT tokens, or a device-code flow; so an own Codex *subscription* is entered through a sign-in flow, not a pasted token (a later refinement: first version accepts an API key, or a ChatGPT sign-in done once in that user's Codex home).
- **Claude Code usage works without a turn.** The SDK reads `CLAUDE_CODE_OAUTH_TOKEN`, and its query object has an experimental usage call returning the 5-hour and 7-day windows (percent and reset time), null for API-key sessions. It is marked unstable, so it sits behind one adapter, with the rate-limit event from the turn stream as the fallback.
- Not tested live: an actual `claude setup-token` token (needs an interactive browser sign-in by the owner); covered by task 5.2.
- **Live finding (2026-12-01): a `claude setup-token` token cannot read usage.** It is inference-only; Claude Code answers `rate_limits_available: false`, so the gateway has no windows and the meter stays hidden (the same probe on a full sign-in returns 5-hour and weekly figures). The turn's rate-limit event is not a substitute: it is sent mainly near a limit. So an always-on meter needs a full sign-in; see *Claude Code subscription sign-in* below. The pasted token keeps working for turns and the limit stop.

## Built so far (2026-12-01)

- **Server:** `harnessaccounts` (modes, encrypted credentials, resolution, routes under `/api/v1/harness-accounts`; key from `ASSISTANT_CREDENTIALS_KEY`), the relay forwards the account on turns and answers usage; migration `20261201000001`.
- **Claude Code gateway:** the system account's key is `CLAUDE_CODE_SYSTEM_API_KEY` in the gateway's environment (never the machine's sign-in); an own subscription is passed as the session's sign-in token, an own API key as its key. Each session records an account fingerprint; a turn on another fingerprint closes the session and resumes it on the new account. A rejected rate-limit event ends the turn with the limit message. `POST /v1/usage` reads usage with Claude Code's experimental usage call, cached for a minute.
- **Out of scope for now:** third-party providers in the provider table may have subscription plans; they still follow the table's plan order, not the account mode. Restricting the system account to pay-as-you-go plans there is a follow-up.

## Codex

Findings from running Codex's app-server (2026-12-01): a ChatGPT sign-in saved in the Codex home wins over an API key in the environment, and forcing API login signs the app-server out instead of using the environment key. What works: a home folder of its own whose sign-in file holds the key (the app-server then reports an API-key account), with the shared home's `sessions` folder and `config.toml` linked in, so the session list still shows all existing threads. The device-code sign-in also starts in a fresh home: it returns a web address and a one-time code.

- **API keys.** Each account with an API key gets its own home under the gateway's state folder, named by the account's fingerprint (a changed key gets a new home), and its own harness per folder. The system account is the same with `CODEX_SYSTEM_API_KEY`. A session started on another account is released from the harness that holds it and resumed on the new one.
- **Own subscription.** The "credential" ChenWeb stores for it is only a random name for the sign-in's home (made on first use, encrypted like any credential). Settings → Sign in with ChatGPT asks the gateway to start Codex's device-code sign-in in that home; the user opens the address and enters the code; Codex saves its tokens in the home itself, so SemOS never sees them. The gateway keeps the app-server that started the sign-in running until Codex reports the end. Settings polls the state (signed in, email, plan). A turn on a home with no sign-in is refused (409) with a message to sign in first.
- **Usage and limit.** For a signed-in subscription the gateway reads Codex's rate limits (5-hour and weekly windows) in the account's home, cached for 15 seconds. Before each turn it checks them: a used-up window ends the turn at once with the limit message and the reset time (429), and nothing is tried on another account. An unreadable meter does not block a turn.
- **Known limits:** each account home keeps its own small index of sessions, rebuilt from the shared `sessions` folder when the app-server starts. Removing a subscription leaves its home folder on the gateway. Not tried live: the browser sign-in itself (it needs the owner's ChatGPT approval); the fake app-server tests cover the flow around it.

## Claude Code subscription sign-in

Replaces the pasted token as the way to enter an own Claude subscription, as the Codex sign-in does for Codex. Checked on the Mac (Claude Code 2.1.304): `claude auth login` prints an authorize address (scopes include `user:profile` and `user:inference`) whose page shows a code, and waits at "Paste code here if prompted". The sign-in is saved in the config folder named by `CLAUDE_CONFIG_DIR`. Not yet tried to completion.

- **Flow.** Settings → *Sign in with Claude* asks the gateway to start `claude auth login` with `CLAUDE_CONFIG_DIR` set to a home of this account's own (under the gateway's state folder, named by a random name stored encrypted like Codex's). The gateway returns the address; the user opens it, signs in and pastes the code into Settings; the gateway writes it to the login process and waits for it to end. Settings polls the state (signed in, email, plan) through `claude auth status --json`.
- **Sessions and usage** on such an account run with that `CLAUDE_CONFIG_DIR` and no `CLAUDE_CODE_OAUTH_TOKEN`, so the usage call and the meter work as on the Mac. SemOS never sees the tokens.
- **Open to check while building:** where the sign-in is stored on macOS (the Keychain, keyed by the folder) and on Linux (a file in the folder); that a second account's home does not share it; ~~whether the pasted-token field stays~~ — decided while building: it does not. Signing in replaces a token saved earlier (the gateway tells them apart: a sign-in's credential is 32 hex characters, a token starts `sk-ant-`), and a saved token keeps running turns, without a meter, until then. Built: the gateway's `login.ts`, routes `/v1/login/{start,state,code}`, the relay route `POST /:harness/account/login/code`, and the Settings code field. Checked with the real `claude` up to the address; the full browser sign-in is the owner's check (task 5.2).

## Risks / Trade-offs

- [The tools' usage readings are not documented contracts and may change] → one small adapter per assistant, tolerant parsing, and the meter hides rather than lies when a reading is missing.
- [A setup-token may behave differently from the interactive sign-in] → spike first; if it fails for the owner's use, fall back to a per-user Claude config folder.
- [Per-user env means more harness processes] → already one per folder; add the account to the key, same as providers.
- [A stale usage reading] → show its age; never block on a stale reading.
- [Own credentials stored on the server] → encrypted, write-only, removable, restart sessions on removal.

## Migration Plan

1. Apply the migration (no rows: everyone is on the system account).
2. Owner enters their Claude Code and Codex subscriptions under *Use own account* and chooses it.
3. Confirm the provider table has pay-as-you-go keys for the system account.
Rollback: delete the rows; sessions return to the system account.

## Open Questions

- **To-do: per-user spending control.** Needs usage recording per user (tokens and cost from each turn's result) and a limit setting. Not designed here.
- Does Claude Code's SDK allow a usage read before the first turn, or only the event stream?
- Should the owner's account be able to apply to several named users (a team plan)? Not now.

## Reused modules

- AES-GCM helpers (`shared/go/api/security`): encrypt credentials.
- Provider table and plans (`harness-provider-admin`, `claude-code-provider-table`, `codex-provider-table`): the system API key.
- Considered and not extended: the gateway key file, which holds gateway-wide provider keys rather than per-user secrets.

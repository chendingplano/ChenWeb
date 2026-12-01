## Why

Today every Chat session runs on whatever account the server machine is signed in to, which is the developer's own Claude and Codex subscriptions. Before anyone else uses Chat, someone must decide who pays for each session, and the developer's personal subscriptions must stay the developer's. Chat must also tell users how much of a subscription is left, as VS Code does, and must stop cleanly when a limit is reached.

## What Changes

- **Account mode, per user and per assistant.** For each assistant (Claude Code and Codex today; more later) a user picks **Use system account** or **Use own account**. Without a choice, the mode is **Use system account**.
- **System account = pay-as-you-go API key only.** SemOS never uses a subscription for the system account. The key comes from the existing provider table (change `harness-provider-admin`). Subscriptions belong to individuals.
- **Own account = the user's own subscription or API key.** Users enter them in Settings. They are stored encrypted, never shown again, never logged. The owner of this installation configures their subscriptions here.
- **One order, both modes:** subscription first, otherwise the API key, otherwise the turn is refused with a message saying what is missing.
- **Limit reached = warn and abort.** When a subscription's limit is reached, the turn stops with a clear message and the reset time. SemOS never switches to another account or key on its own.
- **Usage display.** The Chat page shows each assistant's subscription usage (5-hour and weekly windows, with reset times) for the account in use, as the VS Code status bar does. The same numbers decide the limit check. This is a core part of the change, not an extra.
- **Per-session credentials.** The gateway gives each session's assistant the user's account when the session starts, through its environment or a private per-user folder. One user's account never serves another user's session. Changing mode or credentials restarts that user's sessions for the assistant.
- **Not in this change (to-do list):** a per-user spending limit. Recorded in the design under [Open Questions](design.md); the usage figures stored here are built so that a limit can be added.
- **Mac first.** Built and tested on the development Mac, where sessions are not walled off. Linux and containers (step 2c) reuse it later.
- No **BREAKING** change for existing sessions in effect: the owner configures their own subscriptions under *Use own account* before turning the system account to API keys only.

## Capabilities

### New Capabilities
- `assistant-accounts`: the per-user, per-assistant account mode, credential storage, the choice order, refusal messages, and handing the account to a session.
- `assistant-usage`: reading subscription usage from each assistant, showing it in Chat, and stopping a turn at the limit.

### Modified Capabilities

(none: the harness front-end protocol gains optional fields only; no existing spec's requirements change)

## Impact

- `ChenWeb/server/api/harnessfrontend/` (resolves the account per turn and forwards it), a new `ChenWeb/server/api/harnessaccounts/` package (settings, credentials, usage endpoints), a migration for the new tables.
- `ChenWeb/gateways/claude-code/`, `gateways/codex/`, `gateways/common/` (take the account per session; report usage; stop at the limit). Pi and DeepSeek Harness: system account only, unchanged until they get an account setting.
- `ChenWeb/web/` Chat page Settings tab (mode choice, own credentials) and a usage meter.
- Docs: Chat Explorer devdoc and its handoff (already updated for this change).
- Reusable modules: searched the catalogue and the code for credentials, secrets, encryption and provider keys. Reused: the AES-GCM helpers in `shared/go/api/security` for encrypting credentials; the provider table and plans from `harness-provider-admin` and `claude-code-provider-table` for the system API key. The gateway key file (`gateways/common/keyfile.ts`) is mode-600 file storage for gateway-held provider keys; it is not extended, because per-user credentials belong in the database. Nothing else fit.
- IDs: none shared across tables; each new table uses its own primary key.

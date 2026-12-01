## Why

Everyone on the system account draws on one pay-as-you-go API key, and nothing stops one user from using it all up. Users who bring their own subscription or key also have no way to keep their own spending in check. `assistant-accounts` (archived 2026-12-01) left this as its task 5.4: record what each turn costs, per user, and limit it.

## What Changes

- Record every Chat assistant turn: who ran it, on which account (system or own), which assistant and model, its tokens and its cost in dollars.
  - The cost is worked out from the turn's tokens and the **price defined for the assistant and model on the Price Management page** (System Admin → System), which is extended to price a Claude Code or Codex model in dollars per million tokens. Without a defined price, the cost the assistant reports is used (Claude Code reports one). With neither, the turn is recorded as *unpriced* with cost 0, logged, and shown as unpriced.
- Two kinds of limit, each a **5-hour** and a **weekly** dollar limit, measured over **rolling** windows (the last 5 hours, the last 7 days):
  - **Shared-key limits.** Set by an administrator: a default for everyone and an override for each user. Users cannot change them. They count only turns that ran on the system account.
  - **Own-account limits.** Set by each user, to any values or none, in Settings → Accounts. They count only that user's turns on their own accounts. For a subscription, the dollar value is the notional pay-as-you-go value of the turn, because no money is charged.
- A turn that would start while a limit is reached is **stopped before it starts**, with a message that names the limit, the amount used and when it can run again. SemOS never switches accounts.
- Users see their spending against their limits in Settings → Accounts. Administrators see every user's spending and edit shared-key limits on a System Admin page.

Not in this change: a total cap for the whole shared key, e-mail alerts, a warning before the limit, and the other assistants (Pi, DeepSeek Harness) until they have an account choice.

## Capabilities

### New Capabilities
- `assistant-spend-records`: recording each assistant turn's tokens and cost per user and account, including pricing Codex turns from configuration.
- `assistant-spending-limits`: the shared-key and own-account limits, the stop before a turn, and where users and administrators see and edit them.

### Modified Capabilities
<!-- None. `assistant-accounts` and `assistant-usage` keep their requirements; the new limit is checked in addition to a subscription's own limit. -->

## Impact

- **Server:** `server/api/harnessfrontend/` (record on turn end, check before a turn), new package `server/api/harnessspending/` (store, pricing, limits, routes), `server/api/priceshandler/` (an assistant and a model on a price definition, and a reader of the assistant prices).
- **Database:** goose migrations with `kb.assistant_turns`, `kb.assistant_limits`, `kb.assistant_limit_defaults`, and two columns (`assistant`, `model`) and a cache-write value on the existing `price_defs` and `price_items`.
- **Gateways:** none. Both already send cost and token counts in the `result` event.
- **Web:** a Spending block in `shared-ui/assistant-accounts/`; a System Admin page; the Price Management page gains an assistant and a model.
- **Docs:** the Chat Explorer devdoc (accounts section and limitations), the hand-off.

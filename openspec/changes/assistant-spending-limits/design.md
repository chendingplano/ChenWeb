## Context

- The relay (`server/api/harnessfrontend/handler.go`) resolves the account for each turn (`turnAccount`), starts the turn on a gateway and copies the gateway's event stream to the browser (`relay`). The stream's last event, `result`, carries `costUsd` and `usage` (input, output, cache read, cache write tokens). Claude Code fills `costUsd`; Codex sends `costUsd: 0` with tokens.
- A browser that loses its stream re-attaches through `Events`, which uses the same `relay` function. A turn can also end after the browser has gone: the gateway keeps running it.
- `assistant-accounts` decides whose account a turn uses and stops a turn at a *subscription's own* limit as the assistant reports it. That stays as it is. The limits here are SemOS's own, in dollars.
- A Price Management page already exists (System Admin → System): price definitions (`public.price_defs`) with items (`public.price_items`: input or output, cache hit or miss, peak or off-peak, unit, currency, value). Nothing tied a definition to a model, and nothing used the prices. Model names and prices must stay out of code (`ChenWeb/CLAUDE.md`, *Model configuration*): that page is where they are kept.

## Goals / Non-Goals

**Goals:**
- Know what each user's turns cost, split into the shared key and the user's own accounts.
- Let an administrator keep one user from using up the shared key, and let a user cap their own use.
- Stop a turn before it starts when a limit is reached, with a message the user can act on.

**Non-Goals:**
- A cap on the shared key as a whole; alerts or warnings before a limit; invoicing; the other assistants until they have an account choice.
- Stopping a turn in the middle. A turn that has started runs to its end, so a limit can be overshot by one turn (and by concurrent turns).

## Decisions

1. **One table of turns, summed on demand.** `kb.assistant_turns` holds one row per finished turn. A limit check sums the rows of the last 5 hours and 7 days for the user and scope. Rolling windows need no stored window start, no reset clock, and no counters that can drift. An index on `(user_id, account_mode, created_at)` keeps the sum cheap. *Alternative:* running counters per window — rejected, they need resets and are hard to correct.
2. **Account mode is the scope.** Turns on the system account count toward the shared-key limits; turns on an own account (subscription or key) count toward the user's own limits. The row stores `account_mode` and `credential_kind`, so a report can tell a subscription turn from an own-key turn.
3. **Where a turn is recorded.** In `relay`, when a turn started by `Turn` ends with a `result` event. `Events` (re-attach) never records, so a re-attached stream cannot count a turn twice. If the browser disconnects, `relay` keeps reading the gateway's stream, without writing it, until the `result` arrives or the stream ends, so that the cost is not lost. *Known loss:* a turn still running when ChenWeb restarts is not recorded. (A turn that errors or is interrupted is recorded with whatever cost it reported.)
4. **Where a limit is checked.** In `Turn`, after the account is resolved and before the gateway is called. The check returns the first limit that is reached: shared-key limits apply to a system-account turn, own limits to an own-account turn. A reached limit answers 429 with a code and the message.
5. **Prices live on the Price Management page.** A price definition may name an **assistant** (Claude Code or Codex) and a **model**; one price for each assistant and model (model compared without case). Such a definition is LLM-type, in **USD per million-tokens**, with no time span, and must have an input item with cache **miss** (a blank cache is stored as a miss) and an output item, which has no cache; a cache-hit input item is the cached-input price and a new cache value **write** is the cache-write price. A missing cached or cache-write price uses the input price. The page offers these as a starter set when an assistant is chosen. *Alternative:* a `[[assistant_prices]]` configuration table (built first, then removed): rejected because the page already exists, edits there need no restart, and an administrator does not have to touch files.
   - **Which cost counts.** When a price is defined for the turn's assistant and model, the cost is the turn's tokens × that price (`cost_source = priced`), so the price an administrator keeps is what counts for every assistant. Otherwise a cost the assistant reported is used (`reported`). With neither, the turn is `unpriced` with cost 0, a warning naming the model is logged once, and the unpriced count appears on the screens. A missing price never blocks a turn.
   - **Token counts.** Codex counts cached tokens inside its input count, so only the rest of the input is priced at the input price; Claude Code counts cache reads and writes apart from input, so they are added. This follows from the assistant, not the model.
   - **Freshness.** ChenWeb reads the assistant prices again when they are older than a minute, so an edit on the page applies without a restart; if a read fails the last prices stay in use and the failure is logged.
6. **Limits and their storage.**
   - `kb.assistant_limit_defaults`: one row for the shared-key default (`scope = 'shared'`), with the 5-hour and weekly dollar amounts.
   - `kb.assistant_limits`: a user's override of the shared-key limits (`scope = 'shared'`, written only by an administrator) and a user's own limits (`scope = 'own'`, written only by that user). A null amount means no limit on that window for an own limit, and "use the default" for a shared override.
   - No default for own limits: a user with no own limit is unlimited by SemOS.
   - Limits apply to a user's total across assistants, not to each assistant.
7. **The stop message.** *"Your shared-key 5-hour spending limit is reached: $4.80 of $5.00 used in the last 5 hours. A turn can run again at 2026-12-02 03:10 UTC, when earlier spend has aged out. The message was not sent on another account (MID-…)"* (or *own-account*, or *weekly*). The time is when the oldest spend leaves the window far enough for the total to drop below the limit; it is computed from the rows. It never offers or uses another account.
8. **Who may do what.** A user reads their own spending, shared-key limits (read-only) and own limits, and sets their own limits. An administrator, by the role check the System Admin pages already use, reads every user's spending and edits shared-key defaults and overrides. An administrator can see a user's own limits but cannot change them; own limits are the user's.
9. **Reuse.** The admin page, the role check and the chip and table elements are the ones the System Admin pages use. The account service in `harnessaccounts` is not extended; the new package only reads the resolved account. Searched the module catalogue for cost, price and usage recording: nothing records per-user assistant spend.

## Risks / Trade-offs

- **A limit can be overshot** by the turn that was already running, and by turns started at the same moment → accepted and stated; the check is before a turn, never during one.
- **A missing price hides Codex spend** → an unpriced turn is flagged on the user's and the administrator's screens, and logged.
- **Subscription dollars are notional**: a user's own subscription turn costs no money, so its dollar figure is the pay-as-you-go value the assistant computes → documented in the screen's wording; users choose the limit knowing this.
- **Lost record on a ChenWeb restart mid-turn** → accepted; the loss is one turn per restart.
- **Table growth**: one row per turn → small per row; add a retention setting later if needed (open question).

## Migration Plan

1. Goose migrations create the three tables and add the assistant, model and cache-write support to the price tables (no data to move; existing price definitions are unchanged). Existing turns have no record, so spending starts at zero.
2. On Price Management, add a price for each assistant model in use (Assistant and Model on the definition). Without one, a turn uses the cost the assistant reports, or is unpriced; neither blocks a turn.
3. Set the shared-key default on the administrator page. Until it is set there is no shared-key limit. **A turn is never blocked by a missing setting.**
4. Rollback: ignore the tables; the relay stops checking when the package is not registered. The migration's Down drops the tables.

## Open Questions

- Retention: keep all turns, or prune after N days? (Default: keep; revisit when the table is large.)
- Should the shared-key default also have a per-assistant split? (No for now: totals across assistants.)

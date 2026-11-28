## Why

Asking a coding harness to change a page today means taking a screenshot, marking the part
that should change, describing it in words and attaching the image. This change is an
experiment to replace that with names: open the page inside the Chat page, see a short ID
on each part, and write "make p-1-12 wider". ChenWeb tells the harness exactly which page
and which line of code each ID means. If the experiment works, a later change brings the
same parts to production for customers' problem reports (see [Later work](#later-work)).

## What Changes

- New chat command `/open-page <path> [tab-name]`. It opens a ChenWeb page in a new tab of
  the Chat page's message area. The tab is named `tab-name`, or the path when no name is
  given. ChenWeb handles the command itself; it is never sent to the harness.
- A page tab holds the live page (a same-site frame). The user can click, use menus and
  open other pages inside it. A small bar above it shows the page's current address and
  has Back, Forward, Reload and **Show IDs** buttons.
- A page tab has its own harness session. The page fills the message area and the
  conversation (replies, tool calls, permission prompts) is shown in a narrow strip beside
  it. Messages typed while the tab is active go to that session with the selected harness
  and model.
- Page context: when a message is sent from a page tab, ChenWeb adds a short block after
  the user's text that names the page and, for each component ID mentioned in the
  message, the element, its text and the source file and line that render it. The source
  location is read from the information Svelte keeps on each element in development
  builds.
- After a harness turn that changed files, the page tab reloads, so the change shows even
  in browsers that do not receive Vite's live updates.
- Component IDs, written in the source as `data-cid`:
  - `p-N` for elements of a page and `r-N` for elements inside a reusable component, where
    a page is one (view, child) pair and a reusable component is a feature-level
    component used by more than one page.
  - Shown and typed as `p-V-N` / `r-V-N`, where V is the code's version. In this change V
    is always 1; the build that sets real versions is later work.
  - N never changes once given; numbers of deleted elements are not reused. `p-` numbers
    are unique within a page; `r-` numbers are unique across all reusable components.
  - A page does not give IDs to the reusable components it uses. Basic controls from the
    UI kit (`components/ui/`) are not reusable components; each use gets a page ID.
  - Pages with many parts (more than about 30) give IDs only to large parts. Menu items,
    the header and the footer get no IDs.
- **Show IDs** draws a badge with the ID on every element that has one. Clicking a badge
  inserts the ID into the message box. An ID that appears more than once on the page is
  inserted with its position (`p-1-14#3`). An ID used at two different places in the code
  on one page is marked as a conflict.
- A check script lists malformed IDs, numbers used twice in one file, `r-` numbers used
  twice anywhere, and the next free number for a file.
- Pilot: IDs are added to the Deployment page (System Admin → System → Deployment) and to
  the System Monitor component it contains, which the System Monitor page also uses.
- Page tabs survive leaving the Chat page through the menu and coming back, and a browser
  reload, within the same browser tab.
- Added after the first build:
  - **Assign IDs** in the page bar sends the assignment prompt
    (`prompts/prompt-assign-component-ids-v1.md`, chosen by
    `VITE_ASSIGN_COMPONENT_IDS_PROMPT`) to the tab's harness. The harness then adds the
    missing `p-` IDs to the page open in the frame and keeps all existing IDs.
  - A browser reload now restores the whole Chat view, not only page tabs: ordinary
    conversation tabs, their order, the active tab, the draft, the panels and reading
    positions. The saved view is kept per user and per browser tab.
  - `/open-page` works while stored chat conversations are still loading at startup.

Development only: source locations exist only in development builds, and the harness
features are admin-only.

## Capabilities

### New Capabilities

- `chat-page-tabs`: the `/open-page` command, page tabs with their own harness session, the
  page bar, reloading after file changes, keeping tabs across navigation and reloads, and
  the page context added to messages.
- `component-ids`: the `data-cid` ID format and rules, the Show IDs badges,
  click-to-insert, conflict marking, the check script and the pilot page.

### Modified Capabilities

None. The harness front end (`harness-frontend-sessions`, not yet archived) is used as it
is: page context is plain text inside the message, so all four harnesses work unchanged.

## Impact

- Frontend: `web/src/lib/components/shared-ui/chatter-01.svelte` (command handling, page
  tabs, layout), new page-tab and component-ID modules under `web/src/lib/`, the Deployment
  page `home3/deployment-view.svelte` and `home3/system-monitor-view.svelte` (pilot IDs),
  `web/messages/en.json` and `zh-cn.json` (new labels).
- New script `web/scripts/check-component-ids.ts`, run from `bun run check`.
- New prompt `prompts/prompt-assign-component-ids-v1.md`, read at build time; the
  frontend setting `VITE_ASSIGN_COMPONENT_IDS_PROMPT` selects the file.
- Backend, database and harness gateways: no change. No new IDs are stored, so the ID
  manager is not involved.
- Reusable modules: searched the catalogue for iframe/page embedding, element overlays and
  badges, slash commands, chat tabs and sessions, harness messages, and source-location
  inspection; nothing catalogued fits. Code reused without cataloguing: the harness client
  `services/harnessFrontendService.ts` and `shared-ui/harness-dialog.svelte` (conversation
  display). The new page-tab and component-ID modules are meant for reuse by the later
  production work and are registered with `create-reusable-module` as `under-dev`.
- Coordination: `chatter-01.svelte` and `content-panel.svelte` have another session's
  uncommitted edits (2026-11-25); implementation starts after those are committed or with
  the other session's agreement.

<a id="later-work"></a>
## Later work (not in this change)

- Real code versions: the build counts a version per page and per reusable component and
  fills V in.
- Production: a "Report problems" menu page like Chat that creates a ticket from the
  conversation, with Knowledge Desk assistants replying in the same thread, and an admin
  page for tickets.
- Web Page Interpreter pages.

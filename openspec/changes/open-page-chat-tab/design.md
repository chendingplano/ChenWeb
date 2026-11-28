## Context

The Chat page (`shared-ui/chatter-01.svelte`, shown for the `chat` section by
`home3/content-panel.svelte`) is a front end to four coding harnesses: Claude Code, Codex,
DeepSeek Harness and pi. Each harness tab sends plain text with `streamHarnessTurn` and
shows the streamed reply with `harness-dialog.svelte`. The harness runs on the Mac with the
workspace as its folder, so it can edit ChenWeb's source.

Facts this design relies on, checked on 2026-11-25:

- In development, port 8080 forwards the frontend to Vite (`server/api/routes.go`, the
  `VITE_DEV_ONLY_URL` reverse proxy). A page loaded from the same address is the source
  code as it is on disk.
- Vite's live updates are pinned to `localhost:5173` (`web/vite.config.ts`, `server.hmr`).
  A browser on another machine never receives them.
- Svelte development builds attach `__svelte_meta` to every element:
  `{ loc: { file, line, column }, parent }`. `file` is relative to `web/`
  (e.g. `src/lib/components/home3/build-info-view.svelte`). `parent` is a chain of
  entries `{ type, file, line, column, parent }`. A `component` entry records where a
  component was used, in the file that used it. Production builds have none of this.
- UI kit components pass unknown attributes to their element (`components/ui/button`
  spreads `restProps`), so `<Button data-cid="p-3">` puts the attribute on the `<button>`.
- The dashboard keeps some pages alive while hidden (`retainedPages` in
  `content-panel.svelte`, with `hidden` and `inert`), so a page's document can hold
  hidden copies of other pages' elements.
- `content-panel.svelte` already embeds a same-site page in a frame
  (`dev-demos-customers`).
- Browser tests are Python Playwright scripts in `web/scripts/` that run against Vite on
  port 5173 without a login and stub API routes. Unit tests use `bun test`, with no DOM
  library.

## Goals / Non-Goals

**Goals:**

- `/open-page` opens a ChenWeb page in a chat tab that the user can browse, with its own
  harness session.
- The user refers to parts of the page by short IDs. The harness receives the page and
  the exact source line of each ID mentioned, with no screenshot.
- Show IDs and click-to-insert make IDs easy to find and type.
- The rules for giving IDs are written down and checked, and tried on one pilot page.

**Non-Goals:**

- Production use, customer tickets, Knowledge Desk assistants (later work).
- Real code versions. V is always 1 here.
- IDs on pages other than the pilot, on menu items, the header or the footer.
- Badges for elements without an ID.
- Web Page Interpreter pages.
- Changing Vite's live-update settings or the harness gateways.

## Decisions

### A page tab is a harness tab with a page attached

`ChatSession` gains an optional `page` field: the address the tab was opened with, the
page's current address, and whether IDs are shown. Everything else (harness, session ID,
items, running) works as for any harness tab. The tab appears under its harness in the
agent menu, like other harness tabs.

Layout when a page tab is active: the message area splits into the page column (page bar
and frame) and a conversation strip on the right (default 360 px, drag to resize between
260 px and half the width, can be collapsed). The strip reuses `harness-dialog.svelte`.
The composer stays at the bottom and sends to the tab's session.

*Alternative:* a page-only tab whose replies land in a separate conversation tab. Rejected
by the user: permission prompts and replies must be visible next to the page, and
follow-up messages must continue the same session.

### `/open-page` is handled by ChenWeb, before the harness

`sendMessage` checks for `/open-page` first and never sends it to the harness. Syntax:
`/open-page <path> [tab-name]`. Everything after the path is the tab name, so names can
contain spaces. The path may be `development`, `/development?view=…&child=…`, or a full
address on the same site. It is resolved against the current site, and anything that
resolves to another site, or a path starting with `//`, is refused with a notice. With no
path, a notice shows the usage. A harness agent must be selected; otherwise a notice asks
the user to choose one. The command is listed first in the `/` suggestion menu.

Parsing is a pure function in its own module, so it can be unit-tested.

### The page is a same-site frame, observed from the Chat page

The frame loads the address without a `sandbox` attribute. Because it is the same site,
the Chat page can read the frame's address, its document and the elements' `__svelte_meta`
directly. The embedded page needs no code for any of this, so every existing page works
without changes.

The page bar shows the current address and the (view, child) pair it names. It updates on
the frame's `load` event and once a second (SvelteKit changes the address without firing
an event). Reload reloads the frame at its current address.

Back and Forward keep the tab's own list of the addresses it has shown, and open the
previous or next one with `location.replace`, which reloads the frame there. They do not
use the frame's `history`: the dashboard menu replaces history entries instead of adding
them, and a frame shares the browser tab's history, so `history.back()` in the frame went
back in the Chat page itself (found by the browser test).

*Alternative:* render the page's component directly inside the Chat page. Rejected: the
user wants to browse the whole app (menus, other pages) inside the tab, and a component
alone has no navigation.

### Component IDs are literal `data-cid` attributes

Source holds `data-cid="p-12"` or `data-cid="r-117"`, always as a plain string, so the ID
can be found by text search. It is shown and typed as `p-1-12` / `r-1-117`. The version
part comes from one function that returns 1 for now. The later build will supply real
versions per page and per reusable component, so the source never has to be rewritten
when a version changes.

Rules (from the user's decisions):

- A page is one (view, child) pair. `p-` numbers are unique within the page's own files.
- A reusable component is a feature-level component used by more than one page. It
  numbers its own elements with `r-`, and `r-` numbers are unique across all reusable
  components. A page gives no ID to the reusable components it uses.
- UI kit controls (`components/ui/`) are not reusable components: each use gets the
  page's `p-` ID.
- A file holds either `p-` or `r-` IDs, never both.
- Numbers start at 1, never change, and are not reused after an element is deleted.
- More than about 30 parts on a page: IDs go only on large parts. No IDs on menu items,
  the header or the footer.

What users type: `p-12` and `p-1-12` both mean element 12 (a missing version means the
current one). `#k` picks the k-th visible copy of a repeated element, counting in page
order from 1.

### Source location: the first entry outside the UI kit

To find the line of an element's ID, walk the element's `loc` and then its `parent` chain.
Take the first entry whose file is not under `src/lib/components/ui/`. For
`<Button data-cid="p-3">` the `<button>` element's own `loc` is inside the UI kit's button
file, and the first entry outside the UI kit is the page line where `<Button>` is written.
For a plain `<div data-cid="p-4">` it is the element's own `loc`.

*Alternative:* search the source for the literal. Rejected: `p-` numbers repeat across
pages, so a text search cannot tell which file is meant. The frame knows exactly which
code rendered the element.

### The page context is plain text after the user's message

When a message is sent from a page tab, ChenWeb appends:

```
[ChenWeb page context — added automatically]
Page: view=system-admin, child=sysadmin-system-deployment
Address: /development?view=system-admin&child=sysadmin-system-deployment
Source root: ChenWeb/web (development build)
Component IDs are data-cid attributes, written in source as p-12 / r-117 and shown as
p-<version>-<number>.
- p-1-12: <button> "Deploy" at src/lib/components/home3/deployment-view.svelte:412
- r-1-3: <select> "Log source" at src/lib/components/home3/system-monitor-view.svelte:40 (reusable component)
- p-1-40: not visible on this page
```

The page and address lines are always included. An ID line is added for each distinct ID
in the user's text, searching visible elements only (hidden retained pages hold copies
that the user cannot see). An element's text is its visible text, or for a field its
placeholder, `aria-label` or `title`, cut to 60 characters. A typed version different
from the current one gets a note saying the user was looking at older code. The block is
always in English, because it is written for the harness. In the conversation strip it
is shown collapsed under the user's message, behind a translated "Page context" label.
This also applies when the session is reloaded from the harness's history: a user message
containing the marker line is split at the marker.

Plain text keeps all four harnesses working with no gateway or protocol change.

### Show IDs draws badges in a layer over the frame

The badge layer belongs to the Chat page and sits over the frame. It is clipped to the
frame and never touches the embedded page's DOM or styles. For each element with
`data-cid`, the badge is placed at the element's top-left corner: the element's position
in the frame plus the frame's position. A badge is drawn only when the element is visible
there: it has a size, and the topmost element at its centre is the element itself or one
of its children. This hides elements behind dialogs, scrolled out of view, or in hidden
retained pages.

Positions are recomputed, at most once per animation frame, after any of these: scrolling
anywhere in the frame (a capturing scroll listener on its document), a resize of the frame
or its window, DOM changes in the frame (`MutationObserver`), and the frame's `load`.

- **Repeated elements:** an ID that appears more than once from the same source line is
  shown as `p-1-14#3` on its third copy.
- **Conflicts:** an ID that appears on one page from two different source lines is drawn
  in the error colour. Its tooltip lists both locations.
- **Clicking a badge** inserts the badge's text (with `#k` when repeated) into the
  composer at the cursor, with a space after it, and focuses the composer. The page
  itself still responds to normal clicks everywhere except on badges.

### Reload after a turn that changed files

When a page tab's turn ends (`result` event), the frame reloads at its current address if
any tool call in the turn was a file edit. A tool name counts as an edit when it is
`Edit`, `Write`, `MultiEdit` or `NotebookEdit`, compared without regard to case. That
covers Claude Code, Codex (whose gateway reports file changes as `Edit`) and pi (`edit`,
`write`). For other tool calls, such as shell commands that might also change files, the
Reload button is highlighted instead. If Vite's live update already applied the change,
the reload does no harm.

*Alternative:* always reload after a turn. Rejected: a question-only turn would throw away
what the user had open in the page, such as an open dialog or typed values.

### Keeping tabs across navigation and reloads

- **Leaving the Chat page through the menu:** the Chat view becomes a retained page in
  `content-panel.svelte` (kept mounted, `hidden` and `inert` while another page is shown).
  Frames, running turns and scroll positions survive, as the frontend rules require.
- **Browser reload:** page tabs are saved in `sessionStorage` under
  `chenweb.chat.pageTabs.v1` (title, harness, session ID, current address, Show IDs). On
  mount they are restored. The frame opens at its last address, and the conversation is
  reloaded with `getHarnessMessages`, as the Sessions menu does today. Reads and writes
  are wrapped in `try`/`catch`; without storage, tabs simply do not come back.
- **Whole Chat view (added later):** the Chat page also saves its whole view in
  `sessionStorage` under `chenweb.chat.view.v1:<user id>`. The view holds every tab, page
  tabs included, in order: id, title, harness, provider, harness session ID, and for a
  page tab its address and Show IDs. It also holds the active tab, the agent and model,
  the draft, the result format, the skill, the info panel (open, tab, width) and each
  conversation's scroll position. When it exists, it replaces the startup tabs, so an
  unavailable API cannot erase it. Conversations are reloaded from the harnesses, and
  stored chats from the chat API. Without it, the older `chenweb.chat.pageTabs.v1`
  restore still runs. Running turns are not resumed.
- **Startup race (fixed later):** stored chats from the chat API no longer replace harness
  tabs created while settings were loading. `/open-page` is parsed before the check for
  an active tab, so it never needs **New Session** first.

### Check script

`web/scripts/check-component-ids.ts`, run by `bun run check`, scans `src/**/*.svelte` and
reports:

- a `data-cid` value that is not a plain string;
- a malformed ID (`^[pr]-[1-9][0-9]*$`);
- a file holding both `p-` and `r-` IDs;
- an `r-` number used twice anywhere;
- a `p-` number used twice within a page's files.

For the last check, a page's files are approximated as one file plus the `.svelte` files
it imports that hold `p-` IDs, followed recursively and stopping at the UI kit and at
files with `r-` IDs. `--next <file>` prints the next free number for that file: the
largest `r-` number anywhere plus one for a reusable component, or the largest `p-` number
in its page files plus one. The badge layer still catches conflicts that the static check
cannot see.

### Assign IDs asks the tab's harness (added later)

Older pages have no IDs. **Assign IDs**, placed just before Show IDs, sends a fixed
request to the tab's own harness session, through the same send path as a typed message,
so the page context (current address, view and child) is added. The request text is
`prompts/prompt-assign-component-ids-v*.md`, bundled at build time with
`import.meta.glob` and chosen by `VITE_ASSIGN_COMPONENT_IDS_PROMPT` (default
`prompt-assign-component-ids-v1.md`). Clicking it:

- reads the frame's current address, opens the conversation strip and turns on Show IDs;
- leaves the composer draft untouched;
- is disabled before the frame's first load, while a turn runs, while the tab is not
  active, or when the prompt file or the callback is missing.

The prompt tells the harness to follow the ID rules in the check script, to use `--next`,
never to renumber or reuse an ID, and to keep reusable components' `r-` IDs. A page
with `r-` IDs only in a reusable component it contains still needs its own `p-` IDs. If
the page already has its IDs, the harness reports that and edits nothing. The usual
reload or Reload highlight follows the turn.

*Alternative:* number the elements in the browser. Rejected: the IDs must be in the
source, and choosing which parts deserve an ID takes judgement.

### Pilot page

The Deployment page (`view=system-admin`, `child=sysadmin-system-deployment`,
`home3/deployment-view.svelte`, about 870 lines) gets `p-` IDs on its buttons, fields and
main panels. The System Monitor component it contains (`home3/system-monitor-view.svelte`)
is also the System Monitor page, so it is a reusable component and gets `r-` IDs. Neither
file had uncommitted changes on 2026-11-25.

### Code layout

| File | Content |
|---|---|
| `web/src/lib/page-tabs/open-page-command.ts` | Parse `/open-page` (pure) |
| `web/src/lib/page-tabs/component-ids.ts` | Parse and format IDs; find visible elements; resolve the source line; build the page context (pure functions over element-like objects) |
| `web/src/lib/page-tabs/edit-tools.ts` | Decide whether a turn edited files |
| `web/src/lib/page-tabs/page-tab-store.ts` | Save and restore page tabs and the whole Chat view |
| `web/src/lib/page-tabs/PageTab.svelte` | Page bar (including Assign IDs), frame, conversation strip |
| `prompts/prompt-assign-component-ids-v1.md` | The Assign IDs request |
| `web/src/lib/page-tabs/IdOverlay.svelte` | Show IDs badges and click-to-insert |
| `web/scripts/check-component-ids.ts` | The check script |

## Reused modules

The catalogue had no match for iframe or page embedding, element overlays or badges,
slash commands, chat tabs and sessions, harness messages, or source-location inspection.
Code reused without being catalogued:

- `web/src/lib/services/harnessFrontendService.ts`: `streamHarnessTurn`,
  `getHarnessMessages`, the event types. Used as is.
- `web/src/lib/components/shared-ui/harness-dialog.svelte`: the conversation strip. It
  gets one small change: an optional collapsed display of the page context.
- `content-panel.svelte` retained pages: extended to keep the Chat view alive.

The new `page-tabs` modules and the check script are meant for reuse by the later
production work. They are registered with `create-reusable-module` as `under-dev`, because
the experiment may still change their interface.

## Risks / Trade-offs

- [Editing the Chat page, the dashboard shell or the root layout from a browser on the
  Mac: Vite's live update also reaches the Chat page around the frame and may restart it,
  ending a running turn.] → The pilot page is not part of the Chat page. Page tabs are
  saved in `sessionStorage`, so a restart brings them back. The live check covers this
  once.
- [Remote browsers get no live updates.] → Reload after edit turns, and the Reload button.
- [Tool names for file edits differ between harnesses, and shell commands can edit
  files.] → One list in `edit-tools.ts`. Other tool calls highlight Reload instead of
  reloading.
- [Badge positions lag behind animations, and badges can overlap on dense pages.] →
  Recomputed on every animation frame that follows a change. Dense pages give IDs only to
  large parts.
- [The static check only approximates a page's files.] → The badge layer marks real
  conflicts at run time.
- [A retained Chat view keeps its frames loaded while the user is on other pages.] → This
  only matters while page tabs are open, and they can be closed.
- [`chatter-01.svelte` and `content-panel.svelte` have another session's uncommitted
  edits.] → Start only after those are committed, or with that session's agreement, and
  commit with explicit paths.

## Migration Plan

Frontend only, development only. No database, backend or gateway change. To roll back,
revert the commit; the `data-cid` attributes left in the pilot files do nothing without
the Chat page.

## Open Questions

- After the experiment: are `p-V-N` numbers easy enough to use, or do the pilot results
  argue for names? This decides the production design.
- Should IDs move to more pages before the production work starts?

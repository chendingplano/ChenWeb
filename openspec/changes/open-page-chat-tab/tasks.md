## 1. Before starting

- [x] 1.1 Check `jj st` for uncommitted edits to `chatter-01.svelte`, `content-panel.svelte` and `harness-dialog.svelte` from other sessions; start only once they are committed or the user agrees, and work in a separate jj workspace if another session is moving the working copy

## 2. Pure modules and unit tests

- [x] 2.1 `web/src/lib/page-tabs/open-page-command.ts`: parse `/open-page <path> [tab-name]` (bare name, site-relative, same-site full address; refuse other sites and `//`; usage error without a path) with `bun test` cases for every scenario in the chat-page-tabs spec
- [x] 2.2 `web/src/lib/page-tabs/component-ids.ts`: parse typed IDs (`p-12`, `p-1-12`, `p-1-14#3`), format displayed IDs (version function returning 1), source-line resolution from `__svelte_meta` (first entry outside `src/lib/components/ui/`), element text (visible text or placeholder/`aria-label`/`title`, 60 characters), visibility test, conflict and repeat grouping, and the page context block; tests use element-like objects
- [x] 2.3 `web/src/lib/page-tabs/edit-tools.ts`: decide reload / highlight / nothing from a turn's tool names, with tests (Claude Code, Codex `Edit`, pi `edit`/`write`, shell only, no tools)
- [x] 2.4 `web/src/lib/page-tabs/page-tab-store.ts`: save and restore page tabs in `sessionStorage` (`chenweb.chat.pageTabs.v1`), every access in `try`/`catch`, with tests for round trip, bad data and missing storage

## 3. Check script

- [x] 3.1 `web/scripts/check-component-ids.ts`: scan `src/**/*.svelte` for `data-cid`; report non-literal values, malformed IDs, mixed `p-`/`r-` files, duplicate `r-` numbers, duplicate `p-` numbers within a file and its imported `p-` files; `--next <file>`; the ID rules written in the script's header
- [x] 3.2 Tests in `web/scripts/check-component-ids.test.ts` with fixture files for each failure and for `--next`
- [x] 3.3 Add the script to the `check` script in `web/package.json`

## 4. Page tab components

- [x] 4.1 `web/src/lib/page-tabs/IdOverlay.svelte`: badge layer over the frame, clipped to it; recompute on capturing scroll, resize, `MutationObserver` and `load`, at most once per animation frame; repeat (`#k`) and conflict display with tooltip; badge click calls an `onInsert` callback
- [x] 4.2 `web/src/lib/page-tabs/PageTab.svelte`: page bar (address and view/child, Back, Forward, Reload, Show IDs, Reload highlight), same-site frame, address polling each second, conversation strip using `harness-dialog.svelte` (resizable 260 px to half width, collapsible); exposes the frame's document and a reload function to the Chat page
- [x] 4.3 `harness-dialog.svelte`: show a user message's page context collapsed behind a translated label (split at the marker line), including messages reloaded from harness history
- [x] 4.4 Paraglide keys for every new label, tooltip and notice in `web/messages/en.json` and `web/messages/zh-cn.json` (real Chinese); new files have no hard-coded text

## 5. Chat page integration

- [x] 5.1 `chatter-01.svelte`: `ChatSession.page`; handle `/open-page` in `sendMessage` before the harness; notices for usage, other site and no harness; list `/open-page` first in the `/` menu
- [x] 5.2 `chatter-01.svelte`: render `PageTab` when the active tab has a page; insert badge text into the composer at the cursor with a trailing space and focus
- [x] 5.3 `chatter-01.svelte`: append the page context when sending from a page tab; on the turn's `result` event, reload or highlight Reload as `edit-tools.ts` decides
- [x] 5.4 `chatter-01.svelte`: save page tabs on change and restore them on mount (frame at last address, conversation from `getHarnessMessages`)
- [x] 5.5 `content-panel.svelte`: keep the Chat view mounted while another page is shown (`hidden` + `inert`), following the retained-pages pattern

## 6. Pilot IDs

- [x] 6.1 `home3/system-monitor-view.svelte`: `r-` IDs on its controls and main areas, numbered with `--next`
- [x] 6.2 `home3/deployment-view.svelte`: `p-` IDs on buttons, fields and main panels (large parts only if over about 30), none on the System Monitor component it contains
- [x] 6.3 `bun run check` passes (svelte-check, i18n, component IDs) and `bun test` passes for the new tests

## 7. Verification

- [x] 7.1 Browser test `web/scripts/test-open-page-tab.py` against Vite :5173 with stubbed harness and Deployment APIs: open the Deployment page by command, navigate inside it, Show IDs, badge hidden behind a dialog, click-to-insert, send with page context (assert the stubbed request body), reload after an `Edit` turn, no reload after a text-only turn, leave and return through the menu, browser reload restores tabs
- [x] 7.2 Check light and dark themes and English and Chinese in the browser test screenshots
- [ ] 7.3 Live check with the user on port 8080 with Claude Code: open the Deployment page, ask for a small change to one ID, confirm the message's file and line and the reload; note how often IDs helped or got in the way

## 8. Documents and records

- [x] 8.1 Devdoc for the feature with the `create-devdoc` skill (KnowledgeStore): what it does, ID rules, page context, limits, results of the live check
- [x] 8.2 Register the `page-tabs` modules and the check script with `create-reusable-module` as `under-dev`, and run the catalogue check
- [x] 8.3 Record a release item (`new feature`, component ChenWeb) with `release-tool add-item`
- [x] 8.4 Commit with explicit paths through `jj` (ChenWeb, then KnowledgeStore), confirm `jj log` is linear

## 9. Added after the first build

- [x] 9.1 Startup race: keep harness tabs when stored chats finish loading; parse `/open-page` before requiring an active tab; browser test scenario "Stored conversations arrive after settings"
- [x] 9.2 Assign IDs: `prompts/prompt-assign-component-ids-v1.md`, `VITE_ASSIGN_COMPONENT_IDS_PROMPT`, the button in `PageTab.svelte` before Show IDs, sending in the tab's own session (`sendHarnessMessage(request, session.id)`), three Paraglide keys in both languages
- [x] 9.3 Browser test for Assign IDs: button position, request reaches the tab's session with the page context, draft kept, Show IDs on, current child used after navigating inside the frame
- [x] 9.4 Whole Chat view across browser reloads and backend restarts: `saveChatState` / `loadChatState` in `page-tab-store.ts` with unit tests; restore in `chatter-01.svelte`; browser test in `scripts/test-harness-sessions-page.py`
- [ ] 9.5 Live check of Assign IDs with a real harness on a page without IDs, for example the Doc Processor page, which contains the System Monitor

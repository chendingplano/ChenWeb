## 1. Agent doc lookup by document ID (backend)

- [x] 1.1 Add `GET /api/v1/research/diaries/by-document-id/:documentId` in `server/api/researchdiary`, using the same access check as `HandleGet`. Check the ID format before any query. Log through `CreateDefaultLogger`, with MIDs on every message.
- [x] 1.2 Go tests: found, not found, malformed ID (no query run), no access.

## 2. Pictures in turns (gateway + relay)

- [x] 2.1 Claude Code gateway: accept an optional `image { mediaType, data }` in the turn request (JPEG or PNG, at most 3 MB of base64). Push a user message with an image block followed by the text block. Unit tests in `gateway.test.ts`.
- [x] 2.2 Codex, DeepSeek Harness and Pi gateways: refuse a turn that carries a picture with a clear error. Tests.
- [x] 2.3 Go relay `server/api/harnessfrontend`: check the picture's type and size, pass it through, and answer bad request otherwise. Go tests.
- [x] 2.4 `harnessFrontendService.ts`: send the picture. Report whether the harness accepts pictures (Claude Code only for now).

## 3. Page actions (gateway + relay)

- [x] 3.1 Gateway: an in-process tool server `chenweb-page` with `open_agent_doc`, `open_page`, `highlight` and `reload_page`, added to each session's options without replacing Claude Code's own MCP servers or settings.
- [x] 3.2 Gateway: on a tool call, emit `page_action { requestId, action, args }` on the running turn's stream. Wait for the answer, or 15 seconds. Return an error when no turn is running. Tests: answer, timeout, no turn, unknown request ID.
- [x] 3.3 Gateway: `POST /v1/sessions/:sessionId/page-actions/:requestId` with `{ ok, message }`. Tests.
- [x] 3.4 Go relay: `POST /:harness/sessions/:sessionId/page-actions/:requestId`, admin-only, as for `Decide`. Go tests.
- [ ] 3.5 Live check with the real Claude Code: the tool appears in the session, and Claude Code's own tools and skills are unchanged.

## 4. Shared page chat (frontend)

- [x] 4.1 Move `DesktopChat`, `DesktopChatComposer` and `DesktopChatHistoryWindow` to `lib/components/page-chat/`, without changing behaviour. The desktop imports them from there. Run the existing desktop tests.
- [x] 4.2 Add a `PageChat` wrapper: a floating button and a panel that can be docked or floated, with an "embedded" mode for the desktop. All UI text goes through Paraglide (en and zh-cn).
- [x] 4.3 Mount `PageChat` from the root layout for administrators in development builds, not on sign-in pages, and not on `/semos/desktop`.
- [x] 4.4 Keep the chat state across navigation and reload: per-tab `sessionStorage` (open conversations, active one, drafts) and the last active session in `localStorage` with a "continue" offer. Reconnect to a running turn's events after a reload.
- [x] 4.5 "Reload page" button under replies whose turn used Edit, Write, MultiEdit or NotebookEdit.

## 5. /send-page (frontend)

- [x] 5.1 Extend `lib/page-tabs/component-ids.ts` (`buildPageContext`): main-content source file, selection, visible-text outline (headings, dialogs, table headers, labelled buttons and links, alerts, form labels and values, never passwords), a 6,000-character cap with "(cut)", and a list of regions that could not be drawn. Unit tests.
- [x] 5.2 Add `lib/page-chat/page-capture.ts`: capture the visible viewport with `html-to-image`, filter out the chat and `data-no-capture` elements, produce a JPEG with the longer side at most 1,600 px and at most 2 MB. Make `lib/wpi/page-image.ts` use it. Unit tests for the filter and the size steps.
- [x] 5.3 Handle the `/send-page` command in the composer before sending: the chip with remove, attach to the next message only, `/send-page <text>` sends at once, and add it to the command list.
- [x] 5.4 Transcript: the folded description block (reuse `splitPageContext`), the picture thumbnail, and the "picture not sent" note for agents without pictures.

## 6. Agent doc window and page actions (frontend)

- [x] 6.1 Extract the view-mode detail markup of `research-diary-view.svelte` into `AgentDocDetail.svelte` with the same props and messages. The Agent Docs page uses it. Run the research-diary tests and a browser check of the Agent Docs page.
- [x] 6.2 `AgentDocDialog.svelte`: a non-modal `<dialog>` using Movable Dialog (20261120-01), corner resize and close. Bring an already-open doc to the front, offset new windows, show Width and Versions, Edit opens the Agent Docs page on that doc in a new tab, and no Delete.
- [x] 6.3 A page-action handler in the page chat with the fixed action list and input checks (same-site paths, component-ID format, document-ID format). Answer through the relay. Save the chat state before navigating.
- [x] 6.4 Show each page action as one line with its result in the transcript.

## 7. Checks

- [x] 7.1 Browser test (Playwright, Vite :5173 with stubs as in `test-open-page-tab.py`): chat button on a page, `/send-page` chip and attach-once, the folded block, a page-action event opening the doc window, move, resize, close, and en/light plus zh-cn/dark. Done in `web/scripts/test-page-chat.py`, which also checks the sign-in page, a non-administrator and the desktop. It runs en and zh-cn in the light theme only. The corner resize is the browser's own and the test does not drive it.
- [x] 7.2 `svelte-check` and the Svelte compiler-warning sweep for the touched components. `bun test` for the gateway. `go test ./...` for the touched Go packages.
- [ ] 7.3 Live check with the user on macmini:8080: on the Agent Docs page, `/send-page` plus a request gets a correct answer, and "open the agent doc 20261125-01-devdoc" opens the window.

## 8. Docs and catalogue

- [x] 8.1 Update the Chat Page Tabs module (20261125-02) row and doc for the extended page context, and Movable Dialog (20261120-01) for its new user. Run the catalogue check.
- [x] 8.2 Register new reusable modules with `create-reusable-module`: Page Chat, Page Capture, Agent Doc Window, and Agent Page Actions. Registered as 20261216-01 to 20261216-04, with the new capability `agent-chat`.
- [x] 8.3 Update the harness front-end devdoc (2026101802) for pictures and page actions. Write a devdoc for page chat and `/send-page` as an agent doc. Written as 20261216-02-devdoc.
- [x] 8.4 Add a release item for the build's release notes.

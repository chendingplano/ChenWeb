## Context

- **Desktop chat.** The SemOS desktop (`/semos/desktop`) has a chat panel that talks to Claude Code, Codex, DeepSeek Harness and Pi through ChenWeb's harness front end. ChenWeb only relays: the agent keeps its own instructions, tools, memory and history (harness front end, devdoc 2026101802). The panel is a set of desktop components (`DesktopChat`, `DesktopChatComposer`, `DesktopChatHistoryWindow`) and exists only on that page. Apps on the desktop open in a new browser tab.
- **Turns.** A turn is a POST with plain text, `message` capped at 100,000 characters. The Claude Code gateway pushes it into a long-running Claude Agent SDK session and streams events back over server-sent events. Approval requests already go both ways: the gateway emits `permission_request` with a `requestId`, and the browser answers with `POST /sessions/:sessionId/permissions/:requestId`.
- **Page context.** The Chat page's `/open-page` tab (Chat Page Tabs, module 20261125-02) already builds a context block: page, address, and the source file and line of each component ID the user mentions. The chat folds that block away under the user's message. The source locations come from the location data Svelte 5 attaches to elements in development builds.
- **Page capture.** WPI page images (`lib/wpi/page-image.ts`) already capture a DOM subtree as a PNG with `html-to-image`, and filter out editor-only elements.
- **Agent docs.** The detail view shown on the Agent Docs page (title, document ID, type, summary, keywords, content, width presets, Versions, Edit and Delete) is inline markup inside `research-diary-view.svelte`, which is 3,800 lines long. The API can fetch a doc by numeric ID, but not by document ID.
- **Remote browser.** Vite's live reload does not reach a browser on another machine, so changes made by the agent need a page reload.

Decisions already made by the user (agent doc 20261216-01-feature, 2026-12-16): the chat is on every page; a page goes with the next message only; development only; `/send-page` takes the picture itself; the first page actions are a few easy ones, and "open agent doc" opens a movable, resizable, closable window.

## Goals / Non-Goals

**Goals:**
- A developer can ask an agent about the page in front of them, with a picture and a source-aware description, without leaving the browser.
- The agent can open an agent doc, go to a page, highlight a part, and reload the page in the developer's tab.
- The developer can check the result and continue the same conversation on the reloaded page.

**Non-Goals:**
- Pick mode (`/pick`), with numbered markers and notes.
- Production builds and customer use.
- Page actions for Codex, DeepSeek Harness and Pi, and pictures for those agents.
- Page actions that change data (save, delete, submit).
- Actions in a browser tab other than the one that sent the message.

## Decisions

### D1. One shared chat, mounted from the root layout
The desktop chat components move to `lib/components/page-chat/`. A `PageChat` wrapper adds a floating button (bottom right) and a panel that can be docked or floated. The root layout mounts it when the build is a development build and the signed-in user is an administrator; the harness front end is administrator-only already. The desktop page keeps its current layout by using the same component in "embedded" mode.

- *Alternative:* show pages inside the chat (`/open-page`). Rejected by the user: you work on a smaller copy of the page instead of the real page.
- *Alternative:* a second, lighter chat. Rejected because it would duplicate 700+ lines that would drift apart.

### D2. Keeping the conversation across pages, tabs and reloads
The chat records the open conversations (agent, agent session ID, draft) in `sessionStorage`, keyed by user. The pattern is the same as the Chat page's view restore (`chenweb.chat.view.v1:<user>`), which keeps each browser tab independent. It also records the last active session in `localStorage`, so a new tab can offer "continue last conversation". It never sends a turn on its own. Agents already keep their history, so the chat reloads the transcript from the agent's session.

### D3. `/send-page` is handled in the browser, attaches to the next message, and is never sent to the agent
- Typing `/send-page` and pressing Enter captures the page at that moment and shows a chip in the composer: "Page attached: <page title> · picture". The chip can be removed.
- The next Send adds the description block and the picture to that message, then clears the chip.
- `/send-page <text>` captures and sends `<text>` straight away.
- The command list in the composer shows `/send-page` among the server-provided commands.
- The command is matched before the message reaches the agent, the same way `/open-page` is.

### D4. What the description contains
The description is built by extending the Chat Page Tabs context block, so it keeps the same marker line and the chat folds it away the same way. It is always English, because it is written for the agent:
- address, page title, and the menu `view` and `child` when present;
- the source file of the main content: the Svelte location of the largest visible content element that is not part of the chat;
- every visible component ID (`data-cid`) with its source file and line;
- text the user has selected on the page, if any;
- an outline of visible text, in document order: headings, open dialogs, table headers, buttons and links with labels, alert and error banners, and form labels with their values. Password fields are never read. The outline is capped at 6,000 characters, with a "(cut)" marker.

### D5. The picture
`html-to-image` captures the visible part of `document.body`. The chat panel, the floating button and any `data-no-capture` element are filtered out. The approach follows `capturePageImage` in `lib/wpi/page-image.ts`.
- The picture is a JPEG, resized so its longer side is at most 1,600 pixels, at quality 0.85, with a 2 MB cap. A picture that is too large is sent smaller.
- Elements `html-to-image` cannot draw (cross-origin frames and images, some canvases) appear blank. The description lists such regions so the agent knows the picture is incomplete.
- *Alternative:* the browser's screen-sharing capture (`getDisplayMedia`). Rejected: it asks the user for permission every time and captures browser chrome.

### D6. A turn can carry one picture
- The turn request gets an optional `image: { mediaType: "image/jpeg" | "image/png", data: <base64> }`.
- The Go relay checks the type and size (at most 3 MB of base64) and passes it on.
- The Claude Code gateway pushes a user message with an image block followed by the text block. The transcript shows a thumbnail. History replay already shows `{type: "image"}` as a placeholder.
- For Codex, DeepSeek Harness and Pi, the browser leaves the picture out and adds the note "picture not sent: this agent does not accept pictures" under the message.

### D7. Page actions as an in-process tool server in the Claude Code gateway
- The gateway gives each Claude Code session an extra tool server, `chenweb-page`, through the Agent SDK's in-process MCP server option. Its four tools are `open_agent_doc(document_id)`, `open_page(path)`, `highlight(component_id)` and `reload_page()`. This adds tools without changing Claude Code's own prompt, tools, settings or memory, as the harness front-end rule requires.
- When a tool is called during a turn, the gateway emits `{ type: "page_action", requestId, action, args }` on that turn's event stream and waits for the browser's answer. The browser answers with `POST /sessions/:sessionId/page-actions/:requestId` and `{ ok, message }`. This is the same round trip as approvals.
- The tool returns the browser's message to the agent, for example "Opened agent doc 20261125-01-devdoc" or "No agent doc 2026-x exists". It gives up after 15 seconds with "the page did not answer".
- Outside a turn, or when no browser is listening, the tool returns an error instead of waiting.
- *Alternative:* the agent writes action markers in its reply text and the browser parses them. Rejected: fragile, and the agent gets no result back.
- *Alternative:* one MCP server in ChenWeb for every agent. Deferred: it needs a way to route each call to the right browser tab. The turn stream gives that routing for free in v1.

### D8. Limits on page actions
- Only the browser tab that sent the turn receives the request, because it is that turn's stream.
- The action list is fixed in browser code. Unknown actions are refused.
- `open_page` accepts only same-origin paths starting with `/`.
- `highlight` accepts only the `p-…`/`r-…` ID format.
- `open_agent_doc` accepts only the document ID format `YYYYMMDD-NN-<type>`. The doc is fetched with the user's own session, so the agent cannot see anything the user cannot.
- None of the four changes data, so none asks for approval. A future action that changes data must use the approval card.
- The transcript shows each action as a compact row, such as "Opened agent doc 20261125-01-devdoc", with its result.
- `open_page` and `reload_page` navigate away. The browser first answers the request, saves the chat state (D2), then navigates. The reloaded chat reconnects to the session's event stream.

### D9. The agent doc window
- A new `AgentDocDialog` is a non-modal native `<dialog>` opened with `show()`, so the page stays usable. It uses the Movable Dialog action (module 20261120-01) for dragging, and `resize: both` for the corner handle.
- The window shows the same detail view as the Agent Docs page. That view is extracted from `research-diary-view.svelte` into `AgentDocDetail.svelte`, which both places use, so the two cannot drift apart.
- In the window, the Width presets and Versions work as on the page. Edit opens the Agent Docs page on that doc in a new tab. Delete is not shown, because the window is read-and-review only.
- Several windows can be open at once, each offset slightly from the last, and opening an already open doc brings its window to the front.
- The doc is looked up through a new endpoint, `GET /api/v1/research/diaries/by-document-id/:documentId`, with the same access rules as `GET /research/diaries/:id`.

### D10. Reload after code changes
The chat watches the tool calls of each turn. When a turn used Edit, Write, MultiEdit or NotebookEdit, a "Reload page" button appears under the reply. The reload is not automatic, because a reload would throw away unsaved input on the page. This differs from `/open-page` tabs, which reload by themselves because they show nothing else. The agent can also reload through `reload_page`.

## Risks / Trade-offs

- [The picture misses parts the browser drew from other origins, or canvas] → The description lists blank regions, and the user can still attach a real screenshot with Attach.
- [Moving the desktop chat may break the desktop page] → Embedded mode keeps the desktop markup, and the existing desktop chat browser checks run against both modes.
- [Two tabs on the same session send at the same time] → The gateway already refuses a second turn while one is running (HTTP 409). The second tab shows that message and keeps the draft.
- [A tool call arrives after the tab has closed] → 15-second timeout, and the agent is told the page did not answer.
- [Pictures make turns large and expensive] → A picture is sent only on request (`/send-page`), with the size caps in D5 and D6.
- [Prompt injection from page text: the outline may contain text written by others] → The outline is placed inside the marked context block, labelled as page content. Actions are limited to the four non-changing ones in D8.
- [`research-diary-view.svelte` is large and busy, so the extraction can break it] → Extract the view-mode markup only, keep the same props and messages, and run its existing tests and a browser check of the Agent Docs page.

## Migration Plan

- No data migration.
- Deploy order: gateway and Go relay first (the new fields are optional and ignored by the old browser code), then the web app.
- Rollback: revert the web app. The gateway's extra tools stay unused when no browser answers, because calls time out.

## Open Questions

Resolved by the user on 2026-12-16:

- **Sign-in page:** no chat button there. What to offer people who have not signed in yet is left for later.
- **`open_page`:** opens in the same tab.
- **Where the agent doc window opens:** on whichever page sent the message, the desktop included.

Still open: none.

## Reused modules

- **20261120-01 Movable Dialog:** reused as is for dragging the agent doc window and keeping it inside the viewport.
- **20261125-02 Chat Page Tabs:** extended, not copied. `buildPageContext`, `splitPageContext` and `withPageContext` gain inputs for the outline, selection and main-content source, and the reading of DOM source locations is shared. The module's row and doc are updated.
- **20261109-01 Markdown Viewer:** reused, through `AgentDocDetail`, for the doc content.
- **Page capture:** `lib/wpi/page-image.ts` is not catalogued. Its filter-and-capture approach is generalised into `lib/page-chat/page-capture.ts`. `page-image.ts` keeps its own editor-only filter list, but calls the shared capture function, so there is one capture path. The new capture is registered as a reusable module.
- **Desktop chat:** moved, not copied. The new page chat is registered as a reusable module.
- **Nothing catalogued** covers agent page actions or the agent doc window. Both are new and registered.

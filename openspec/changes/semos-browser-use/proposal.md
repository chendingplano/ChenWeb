## Why

When a user works on SemOS Desktop (for example, with **Calendar**, **Weather**, and **Agent Docs** open) and asks the embedded AI agent a question like *"What agent docs were created today?"*, the agent currently cannot tell which desktop app is active and cannot operate any app controls (such as filling the Agent Docs search form). Furthermore, today's `chenweb-page` action bridge is hardcoded inside the Claude Code gateway, leaving Codex, DeepSeek Harness, Pi, and upcoming harnesses (Google Gemini, Meta Muse, Grok, and open-source harnesses) without browser control.

This change introduces **SemOS Browser Use** (design doc `20261217-01-design`): a harness-transparent **SemOS Frontend Controller** (WebMCP-style structured app actions) plus always-on SemOS Desktop active-app context, so any supported agent harness can understand the active app and reliably drive SemOS UI controls.

## What Changes

- **SemOS Frontend Controller (`web/src/lib/page-chat/frontend-controller.ts`):** Introduce a browser-side action registry with a WebMCP-compatible tool shape (`app`, `name`, `description`, `inputSchema`, `safety`, `execute`). Mounted SemOS pages and desktop apps register structured controls when opened and unregister them when closed, with a clear `read_only` vs. `mutating` safety boundary.
- **Always-on Desktop & Active-App Context:** Track the active app/widget and open windows/widgets in SemOS Desktop (`MacDesktop.svelte`) and pass a lightweight context snapshot to `DesktopChat.svelte`. Every message sent from SemOS Desktop attaches a compact folded `[ChenWeb page context]` block describing the desktop surface, active app, active app state summary, and available registered controls; `/send-page` adds the JPEG screenshot, visible component IDs, and full page outline on top.
- **Agent Docs Browser Controls:** Register the first app control set on `ResearchDiaryView` / `AgentDocsAppWindow`: `set_filters` (query, type, time, title, keywords, document ID), `reset_filters`, `expand_list` / `collapse_list`, and `select_doc`.
- **Generic `run_app_action` Page Tool:** Extend `chenweb-page` with `run_app_action(app, action, args)` so adding new SemOS apps or controls requires only frontend registration and zero gateway changes.
- **Harness-Transparent Page-Action Broker (`gateways/common/`):** Move the page-action pending-request broker, validation, prompt loading, and tool schemas out of `gateways/claude-code/` into `gateways/common/`, exposed via a standard session-scoped MCP server (plus a thin adapter for non-MCP extension harnesses such as Pi). Wire **Claude Code** in Phase 1 and **Codex**, **DeepSeek Harness**, and **Pi** in Phase 2, removing the browser's Claude-Code-only page-action gate.

## Capabilities

### New Capabilities

- `semos-frontend-controller`: Browser-side registry and dispatcher for WebMCP-style structured app controls (`run_app_action`), safety classification (`read_only` vs. `mutating`), and optional future `document.modelContext` mirroring.
- `desktop-active-app-context`: Active-app and open-items tracking on SemOS Desktop and always-on lightweight desktop context injection into `DesktopChat` messages (augmented by `/send-page` screenshots and outlines).
- `agent-docs-browser-controls`: First-milestone SemOS Browser Use controls (`set_filters`, `reset_filters`, `expand_list`, `collapse_list`, `select_doc`) registered by Agent Docs.
- `harness-transparent-page-actions`: Shared `gateways/common/` page-action broker, standard MCP server exposure, and thin per-harness wiring for Claude Code, Codex, DeepSeek Harness, Pi, and future harnesses.

### Modified Capabilities

- `harness-frontend`: Enable `page_action` tool availability across all connected harnesses (not only Claude Code) and document graceful degradation when a harness is text-only (structured Desktop/app context and `run_app_action` still work without screenshots).

## Impact

- **Frontend (`ChenWeb/web/`):**
  - New `web/src/lib/page-chat/frontend-controller.ts` registry and unit tests.
  - Updates to `web/src/lib/page-chat/page-actions.ts`, `web/src/lib/page-tabs/component-ids.ts`, `web/src/lib/components/page-chat/DesktopChat.svelte`, `web/src/lib/components/shared-ui/harness-dialog.svelte`, `web/src/lib/services/harnessFrontendService.ts`.
  - Updates to `web/src/routes/semos/desktop/MacDesktop.svelte`, `web/src/routes/semos/desktop/components/AgentDocsAppWindow.svelte`, and `web/src/lib/components/home3/research-diary-view.svelte`.
- **Gateways (`ChenWeb/gateways/`):**
  - New shared `gateways/common/page-actions.ts` broker and standard MCP endpoint, plus updated `prompts/prompt-page-actions-v1.md` (or v2) documenting `run_app_action`.
  - Refactor `gateways/claude-code/` to consume `gateways/common/page-actions.ts`.
  - Wire `gateways/codex/`, `gateways/deepseek-harness/`, and `gateways/pi/` to the shared broker and `POST /v1/sessions/:id/page-actions/:requestId`.
- **Go Server (`ChenWeb/server/api/harnessfrontend/`):** Already relays `page_action` SSE events and `POST /:harness/sessions/:sessionId/page-actions/:requestId` generically; only minor tests/verification needed. No new database tables, migrations, or ID sequences are required.
- **Reusable Modules (searched via `find-reusable-module`):**
  - **Extend `20261216-04` (Agent Page Actions):** Add `run_app_action` and move the shared broker/MCP server into `gateways/common/` for all harnesses.
  - **Extend `20261216-01` (Page Chat):** Accept an optional desktop/page context provider in `DesktopChat.svelte` and dispatch `run_app_action` through the SemOS Frontend Controller.
  - **Extend `20261125-02` (Chat Page Tabs):** Extend `buildPageContext` to format Desktop active-app state and available app actions cleanly inside the folded `[ChenWeb page context]` block.
  - **Reuse `20261216-02` (Page Capture):** Unchanged; continues providing `/send-page` screenshots for multimodal harnesses.
  - **Register new reusable module:** After implementation, register the **SemOS Frontend Controller** (`frontend-controller.ts`) via `create-reusable-module` so all future SemOS pages adopt it consistently.

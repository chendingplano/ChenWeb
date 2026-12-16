## Context

- **SemOS Desktop (`20261216-03-devdoc`):** `/semos/desktop` renders a macOS-inspired desktop canvas (`MacDesktop.svelte`) with persisted widgets (Calendar, Weather, Shortcuts), an Applications dialog, native desktop app windows (starting with `AgentDocsAppWindow.svelte` wrapping `ResearchDiaryView`), and an embedded `DesktopChat`.
- **Page Chat & Page Actions (`20261216-02-devdoc`, `send-page-and-page-actions`):**
  - `/send-page` captures a JPEG screenshot and appends a folded `[ChenWeb page context — added automatically]` block (`buildPageContext` in `web/src/lib/page-tabs/component-ids.ts`).
  - ChenWeb's Go relay (`server/api/harnessfrontend/handler.go`) already forwards `page_action` SSE events and `POST /:harness/sessions/:sessionId/page-actions/:requestId` generically for any `:harness`.
  - However, the `chenweb-page` tool server currently lives only inside `gateways/claude-code/page-actions.ts` (via Claude Agent SDK's `createSdkMcpServer`) and exposes only 4 fixed actions (`open_agent_doc`, `open_page`, `highlight`, `reload_page`).
- **Multi-Harness Landscape:** ChenWeb currently supports **Claude Code**, **Codex**, **Pi**, and **DeepSeek Harness** (`gateways/claude-code/`, `gateways/codex/`, `gateways/pi/`, `gateways/deepseek-harness/`), sharing common helpers in `gateways/common/`. Planned additions include **Google Gemini**, **Meta Muse**, **Grok**, and open-source harnesses.
- **Confirmed Design Decisions (`20261217-01-design`, 2026-12-17):**
  - Split agent computer use into **Computer-No-SemOS Use** (OS & third-party sites) and **SemOS Browser Use** (SemOS pages we own act as a **Frontend Controller**).
  - Choose **Option A (SemOS Frontend Controller)** with a WebMCP-compatible tool shape (`app`, `name`, `description`, `inputSchema`, `safety`, `execute`).
  - Send lightweight Desktop + active-app + available-actions context on **every** message from SemOS Desktop; `/send-page` adds the screenshot + full DOM outline.
  - First-milestone Agent Docs controls: `set_filters`, `reset_filters`, `expand_list` / `collapse_list`, and `select_doc`.
  - Make SemOS Browser Use **harness-transparent** across all current and future harnesses.

## Goals / Non-Goals

**Goals:**
- Any SemOS page or desktop app can register structured, typed UI controls with a browser-side **SemOS Frontend Controller** and unregister them on unmount.
- SemOS Desktop tracks the active app/widget and open items, automatically attaching lightweight Desktop/active-app context and registered controls to every message sent from `DesktopChat` (while `/send-page` adds the screenshot and DOM outline).
- Agent Docs exposes `set_filters`, `reset_filters`, `expand_list`, `collapse_list`, and `select_doc` so a user can ask *"What agent docs were created today?"* and see the live Agent Docs window filter immediately.
- Extract the page-action broker and `chenweb-page` tool server into `gateways/common/` as a standard session-scoped MCP server (plus a thin adapter for non-MCP extension harnesses) so **Claude Code**, **Codex**, **DeepSeek Harness**, **Pi**, and future harnesses (**Gemini**, **Meta Muse**, **Grok**, open-source) all share one harness-transparent implementation.

**Non-Goals:**
- Relying on browser-native WebMCP (`document.modelContext`) as the primary transport (currently Chromium-only, flag/Origin-Trial-gated, and unavailable on plain-HTTP LAN dev URLs).
- Generic DOM click/type automation (`fill_field`, `click`) for unregistered pages.
- Mutating (create/edit/delete) Agent Docs actions in Phase 1 (only read/view/filter controls are registered in Phase 1; the `safety: 'mutating'` field is included in the contract so future write controls must go through user approval).
- Full browser-tab routing across multiple open tabs (actions remain scoped to the browser tab whose turn is running).

## Decisions

### D1. SemOS Frontend Controller with WebMCP-compatible tool shape
Introduce `web/src/lib/page-chat/frontend-controller.ts` as a singleton per-tab registry (and reactive state store) where mounted SemOS pages and desktop apps register controls:

```ts
export type AppControlSafety = 'read_only' | 'mutating';

export interface AppControl {
  app: string;                 // e.g. 'agent_docs', 'desktop'
  name: string;                // e.g. 'set_filters'
  description: string;         // plain-English description for the agent
  inputSchema: Record<string, unknown>; // JSON Schema
  safety: AppControlSafety;    // 'read_only' runs immediately; 'mutating' requires approval
  execute: (args: Record<string, unknown>) => Promise<AppControlResult> | AppControlResult;
}
```

- Calling `registerAppControls(app, controls, getState?)` returns an `unregister()` cleanup function wired into Svelte `$effect` / `onDestroy`, ensuring closed windows leave no stale controls.
- `run_app_action(app, action, args)` in `page-actions.ts` looks up `(app, action)` in the controller, rejects unregistered or closed apps with a clear MID-tagged message, blocks `mutating` actions until an explicit approval flow is wired, executes `read_only` actions directly against Svelte state, and returns `{ ok, message }`.
- *Why this shape:* Matches WebMCP's `{ name, description, inputSchema, execute }` contract so a tiny optional adapter can mirror registered SemOS controls to `document.modelContext.registerTool(...)` once browser support matures.
- *Alternative considered:* Generic DOM tools (`fill_field`, `click`). Rejected because reactive UI controls, collapsed panels, and custom selects make DOM automation brittle and multi-step.

### D2. Always-on lightweight Desktop & active-app context
- `MacDesktop.svelte` tracks `activeApp` (`{ kind: 'desktop_app' | 'widget' | 'desktop', key: string, title: string }`) whenever a user clicks, opens, or focuses a desktop app window or widget (e.g., clicking `AgentDocsAppWindow` sets `activeApp = { kind: 'desktop_app', key: 'agent_docs', title: 'Agent Docs' }`; clicking Calendar/Weather sets the widget; clicking empty wallpaper resets to `desktop`).
- `MacDesktop.svelte` passes a `getDesktopContext()` prop to `<DesktopChat>`.
- On **every** message sent from SemOS Desktop, `DesktopChat.svelte` attaches a compact `[ChenWeb page context — added automatically]` block (via an extended `buildPageContext` in `component-ids.ts`) containing:
  - Surface: `SemOS Desktop (/semos/desktop)`
  - Active app (`key`, `title`, and optional short read-only state summary from the app's `getState()` callback)
  - Open apps & widgets list
  - Registered controls for the active app (and `desktop`), formatted concisely with parameter names/types
- When `/send-page` is used, `DesktopChat.svelte` attaches the **same** Desktop/active-app block **plus** the JPEG screenshot (for multimodal harnesses), visible component IDs, and DOM outline.
- Because the block starts with `PAGE_CONTEXT_MARKER`, the chat transcript folds it automatically just like existing `/send-page` context.
- *Alternative considered:* Sending Desktop context only on `/send-page`. Rejected by the user because simple desktop commands (*"filter by today"*) should work without requiring `/send-page`.

### D3. Agent Docs controls (`agent_docs`)
`ResearchDiaryView` exposes an imperative control handle (or registers directly with the Frontend Controller when mounted inside `AgentDocsAppWindow` or the Agent Docs page) for the `agent_docs` app key:
- `set_filters({ query?, type?, time?, title?, keywords?, document_id? })`: Expands the left search/list pane if currently collapsed so results are visible, updates the specified filter states (leaving omitted filters unchanged or clearly reporting active filters), triggers the list query, and returns a concise summary (count + top matching document IDs/titles).
- `reset_filters()`: Clears all search/filter fields, refreshes the list, and returns the updated count.
- `expand_list()` / `collapse_list()`: Expands or collapses the left document list pane.
- `select_doc({ document_id })`: Selects a matching document in the list (or loads it by `document_id`) so its detail view is displayed in the Agent Docs window.
- State summary (`getState()`): Reports `{ listCollapsed, filters, selectedDocumentId, totalCount }` so the agent knows the current view before acting.

### D4. Harness-transparent Page-Action Broker & Standard MCP Server (`gateways/common/`)
To make SemOS Browser Use work transparently across **Claude Code, Codex, DeepSeek Harness, Pi**, and future harnesses (**Google Gemini, Meta Muse, Grok, open-source**):

1. **Shared Broker (`gateways/common/page-actions.ts`):**
   - Owns the tool catalog (`open_agent_doc`, `open_page`, `highlight`, `reload_page`, **`run_app_action`**), Zod/JSON schemas, prompt loader (`prompts/prompt-page-actions-v1.md` updated with `run_app_action`), answer validator (`validatePageActionAnswer`), and per-session pending-request map with 15-second timeout.
   - Exposes a shared HTTP route helper for `POST /v1/sessions/:id/page-actions/:requestId` so every gateway handles browser answers identically.
2. **Standard Session-Scoped Local MCP Server (`gateways/common/page-actions-mcp.ts`):**
   - Serves the `chenweb-page` tools over standard **Streamable HTTP MCP** on localhost (authenticated with a per-session random bearer token and routed to the session's active turn).
   - **Claude Code:** Uses either the shared MCP server or the shared broker's tool definitions (no duplicate schemas/validation).
   - **Codex:** Connects via Codex's MCP server config (`mcp_servers.chenweb-page` pointing to the session-scoped localhost MCP URL).
   - **DeepSeek Harness (ACP):** Passes `chenweb-page` in `mcpServers` on `session/new` and `session/resume` (replacing `NO_MCP`).
   - **Pi:** Connects via a thin ~30-line Pi extension adapter that registers the exact same shared tool definitions and forwards calls to the shared broker (or via MCP if Pi MCP support is enabled).
   - **Future harnesses (Gemini, Meta Muse, Grok, open-source):** Plug into the exact same session-scoped `chenweb-page` MCP URL during gateway onboarding — zero new browser or Go server code required.
3. **Browser & Go Relay:**
   - `ChenWeb/server/api/harnessfrontend/handler.go` already relays `page_action` SSE events and `POST /:harness/sessions/:sessionId/page-actions/:requestId` for any `:harness`.
   - `web/src/lib/services/harnessFrontendService.ts` replaces the hardcoded Claude-Code-only `HARNESS_HAS_PAGE_ACTIONS` set with capability-driven / all-wired-harnesses support.
   - Vision remains independent of page actions: text-only harnesses omit the JPEG image with the existing note, while still receiving the structured Desktop/active-app context and calling `run_app_action`.

## Risks / Trade-offs

- [MCP config differences across harnesses (Claude Code, Codex, DeepSeek ACP, Pi)] → Keep the broker and tool definitions 100% shared in `gateways/common/`; isolate only the small session-config wiring inside each gateway, backed by gateway unit tests (`page_action` round-trip test per gateway).
- [Always-on Desktop context adds tokens to every Desktop chat message] → Keep the always-on header concise (~10–25 lines: surface, active app, short state summary, and compact parameter signatures for active app controls); reserve the large DOM outline and JPEG screenshot for `/send-page`.
- [Prompt injection from user-visible text inside app state] → Keep `getState()` restricted to structured control state (filter values, selected document ID, collapsed flag), never full document bodies, and keep all context inside the marked `[ChenWeb page context]` block.
- [Agent calls `run_app_action` after user closes the Agent Docs window] → `unregister()` removes the app's controls on unmount; `run_app_action` returns `{ ok: false, message: "... is not open (MID-...)" }` so the agent recovers cleanly.
- [Future mutating controls executed without user awareness] → `frontend-controller.ts` refuses `safety: 'mutating'` controls by default until an approval card round-trip is wired.

## Migration Plan

- **Phase 1:** Ship `frontend-controller.ts`, Desktop active-app tracking & always-on context, Agent Docs controls, `run_app_action`, and the `gateways/common/` shared broker + MCP server wired into `gateways/claude-code/`. No database migrations required.
- **Phase 2:** Wire `gateways/codex/`, `gateways/deepseek-harness/`, and `gateways/pi/` to `gateways/common/page-actions.ts` + `POST /v1/sessions/:id/page-actions/:requestId` and enable page actions for those harnesses in `harnessFrontendService.ts`.
- **Rollback:** Frontend and gateway changes are backward-compatible; old browsers ignore unknown `run_app_action` calls (returning an unknown-action error), and old gateways simply do not emit `run_app_action`.

## Open Questions

None — all decisions were confirmed in `20261217-01-design` on 2026-12-17.

## Reused modules

- **20261216-04 Agent Page Actions (extended):** Add `run_app_action` and move the shared pending-action broker, validation, and MCP server into `gateways/common/` so all gateways share it instead of duplicating per harness.
- **20261216-01 Page Chat (extended):** Extend `DesktopChat.svelte` to accept an optional `getDesktopContext()` callback and route `run_app_action` through the SemOS Frontend Controller.
- **20261125-02 Chat Page Tabs (extended):** Extend `buildPageContext()` in `component-ids.ts` to include the optional Desktop active-app & available-controls section inside `[ChenWeb page context — added automatically]`.
- **20261216-02 Page Capture (reused as-is):** Continues capturing `/send-page` viewport screenshots for multimodal harnesses.
- **New reusable module to register:** **SemOS Frontend Controller** (`web/src/lib/page-chat/frontend-controller.ts`) — no existing catalogued module provides an in-browser WebMCP-style app control registry; register via `create-reusable-module` once implemented.

## 1. SemOS Frontend Controller (Browser Registry & Dispatcher)

- [x] 1.1 Create `ChenWeb/web/src/lib/page-chat/frontend-controller.ts` with `registerAppControls(app, controls, getState?)`, `unregister`, `getRegisteredApps()`, `getAppControls(app)`, `getAppState(app)`, and `executeAppAction(app, action, args)` enforcing `read_only` vs. `mutating` safety rules and MID-tagged English messages.
- [x] 1.2 Add unit tests in `ChenWeb/web/src/lib/page-chat/frontend-controller.test.ts` covering registration, cleanup on unmount, read-only execution, mutating-action refusal, and unknown app/action errors.
- [x] 1.3 Extend `ChenWeb/web/src/lib/page-chat/page-actions.ts` (`PAGE_ACTIONS` and `runPageAction`) to handle `run_app_action`, and update `ChenWeb/web/src/lib/components/shared-ui/harness-dialog.svelte` (plus EN/ZH Paraglide messages) to render compact action rows for `run_app_action`.
- [x] 1.4 Add unit tests in `ChenWeb/web/src/lib/page-chat/page-actions.test.ts` for `run_app_action` dispatch and error handling.

## 2. SemOS Desktop Active-App Tracking & Always-On Context

- [x] 2.1 Update `ChenWeb/web/src/routes/semos/desktop/MacDesktop.svelte` to track `activeApp` (`desktop_app`, `widget`, or `desktop`) when opening, clicking, focusing, or closing desktop windows and widgets, and pass a `getDesktopContext()` callback to `<DesktopChat>`.
- [x] 2.2 Extend `ChenWeb/web/src/lib/page-tabs/component-ids.ts` (`PageContextInput` and `buildPageContext`) to format optional Desktop surface info, active app, open apps/widgets, active app state summary, and registered app controls inside `[ChenWeb page context — added automatically]`, with unit tests in `component-ids.test.ts`.
- [x] 2.3 Update `ChenWeb/web/src/lib/components/page-chat/DesktopChat.svelte` to attach lightweight Desktop context on every message sent from SemOS Desktop (and include it alongside the screenshot and DOM outline on `/send-page`) and pass `runAppAction` into `runPageAction`.

## 3. Agent Docs Browser Controls

- [x] 3.1 Update `ChenWeb/web/src/lib/components/home3/research-diary-view.svelte` (and `AgentDocsAppWindow.svelte` if needed) to register the `agent_docs` controls with the SemOS Frontend Controller (`set_filters`, `reset_filters`, `expand_list`, `collapse_list`, `select_doc`) and `getState()`, automatically expanding the list pane when `set_filters` is called while collapsed and unregistering on unmount.
- [x] 3.2 Add unit/component tests verifying `agent_docs.set_filters({ time: "today" })`, `reset_filters`, `expand_list`/`collapse_list`, and `select_doc` update state and return accurate summaries.

## 4. Shared Harness-Transparent Page-Action Broker (`gateways/common/`) — Phase 1

- [x] 4.1 Update `ChenWeb/prompts/prompt-page-actions-v1.md` to document `run_app_action(app, action, args)` and when agents should use registered SemOS app controls.
- [x] 4.2 Extract the shared page-action broker (`PAGE_ACTION_TOOLS`, `run_app_action` schema, prompt loader, `validatePageActionAnswer`, pending-request timeout map, and `POST /v1/sessions/:id/page-actions/:requestId` route helper) into `ChenWeb/gateways/common/page-actions.ts` with unit tests (`page-actions.test.ts`).
- [x] 4.3 Add a session-scoped localhost Streamable HTTP MCP server in `ChenWeb/gateways/common/page-actions-mcp.ts` exposing `chenweb-page` tools with per-session bearer-token authentication and unit tests (`page-actions-mcp.test.ts`).
- [x] 4.4 Refactor `ChenWeb/gateways/claude-code/` (`page-actions.ts`, `session.ts`, `server.ts`, `protocol.ts`) to use `gateways/common/page-actions.ts` and support `run_app_action`; verify all existing and new `gateway.test.ts` tests pass.

## 5. Multi-Harness Integration (Codex, DeepSeek Harness, Pi) — Phase 2

- [x] 5.1 Wire `ChenWeb/gateways/codex/` to `gateways/common/page-actions.ts` and the session-scoped `chenweb-page` MCP server, add `page_action` to `codex/protocol.ts` and `POST /v1/sessions/:id/page-actions/:requestId` to `codex/server.ts`, and add round-trip tests in `codex/gateway.test.ts`.
- [x] 5.2 Wire `ChenWeb/gateways/deepseek-harness/` to pass the session-scoped `chenweb-page` MCP server in `mcpServers` on `session/new` and `session/resume`, add `page_action` event & answer route, and add round-trip tests in `deepseek-harness/gateway.test.ts`.
- [x] 5.3 Wire `ChenWeb/gateways/pi/` to `gateways/common/page-actions.ts` via a thin Pi extension tool adapter, add `page_action` event & answer route, and add round-trip tests in `pi/gateway.test.ts`.
- [x] 5.4 Update `ChenWeb/web/src/lib/services/harnessFrontendService.ts` (and tests) so `page_action` support is enabled across Claude Code, Codex, DeepSeek Harness, and Pi while preserving graceful text-only `/send-page` handling for harnesses without image support.
- [x] 5.5 Verify `ChenWeb/server/api/harnessfrontend/` Go tests cover `page_action` relay and answer forwarding for multiple harnesses (`go test ./server/api/harnessfrontend/...`).

## 6. Verification, Documentation & Reusable Module Catalogue

- [x] 6.1 Run frontend typecheck and tests (`cd ChenWeb/web && bun run check && bun test`), gateway tests (`cd ChenWeb/gateways && bun test`), and Go tests (`cd ChenWeb && go test ./server/api/harnessfrontend/...`).
- [ ] 6.2 End-to-end browser verification on `/semos/desktop`: click Agent Docs, send `/send-page What agent docs created today?` (and a plain message without `/send-page`), confirm the live Agent Docs window expands and filters by `Today`, and verify the action row in chat.
- [x] 6.3 Register the new **SemOS Frontend Controller** module via `create-reusable-module`, update the `kb.reusable_modules` rows and docs for `20261216-04` (Agent Page Actions), `20261216-01` (Page Chat), and `20261125-02` (Chat Page Tabs), and run `python3 ~/Workspace/.agents/skills/find-reusable-module/scripts/modules.py check`.
- [ ] 6.4 Update `20261216-03-devdoc` (SemOS Desktop) and `20261216-02-devdoc` (Page chat, `/send-page` and agent page actions) to reflect SemOS Browser Use, active-app context, and multi-harness `chenweb-page` support.

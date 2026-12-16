## ADDED Requirements

### Requirement: Shared page-action broker and tool catalog live in `gateways/common/`
The page-action tool definitions (`open_agent_doc`, `open_page`, `highlight`, `reload_page`, and `run_app_action`), prompt loader, answer validator, pending-request timeout broker (15 seconds), and HTTP answer handler (`POST /v1/sessions/:id/page-actions/:requestId`) SHALL live in `gateways/common/` rather than inside a single harness gateway.

#### Scenario: Round-trip through the shared broker
- **WHEN** any gateway invokes the shared broker to request `run_app_action` during an active turn
- **THEN** the broker emits `{ type: "page_action", requestId, action: "run_app_action", args }` on that turn's event stream
- **AND** when the browser posts `{ ok, message }` to `POST /v1/sessions/:id/page-actions/:requestId`, the waiting tool call resolves with that answer

#### Scenario: Timeout when the browser does not answer
- **WHEN** a `page_action` request receives no browser answer within 15 seconds
- **THEN** the shared broker fails the waiting tool call with a timeout error and cleans up the pending request

### Requirement: Standard session-scoped MCP server exposes `chenweb-page` to any MCP-capable harness
`gateways/common/` SHALL expose the `chenweb-page` tool set through a standard session-scoped localhost MCP server (authenticated with a per-session secret token) so that any MCP-capable harness (**Claude Code**, **Codex**, **DeepSeek Harness**, and future harnesses such as **Google Gemini**, **Meta Muse**, **Grok**, and open-source harnesses) can attach `chenweb-page` via standard MCP configuration without duplicating tool schemas or broker code.

#### Scenario: Attaching `chenweb-page` to Claude Code, Codex, and DeepSeek Harness
- **WHEN** a session starts in the Claude Code, Codex, or DeepSeek Harness gateway
- **THEN** the gateway configures `chenweb-page` from `gateways/common/` for that session without replacing the harness's own instructions, tools, settings, or user MCP servers

#### Scenario: Attaching `chenweb-page` to a non-MCP extension harness (Pi)
- **WHEN** a session starts in the Pi gateway
- **THEN** a thin Pi extension adapter registers the exact same tool definitions from `gateways/common/` and routes calls through the shared broker

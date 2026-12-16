## ADDED Requirements

### Requirement: Page actions are available across all wired harness front ends
The harness front end SHALL relay `page_action` events and `POST /api/v1/harness-frontend/:harness/sessions/:sessionId/page-actions/:requestId` answers for every harness whose gateway integrates the shared `chenweb-page` broker (Claude Code, Codex, DeepSeek Harness, and Pi, plus future onboarded harnesses), rather than restricting page actions to Claude Code alone.

#### Scenario: Running `run_app_action` from a Codex or DeepSeek Harness session
- **WHEN** the user selects Codex or DeepSeek Harness on SemOS Desktop and asks it to filter Agent Docs by today
- **THEN** the browser receives the `page_action` event on that turn's SSE stream, executes `run_app_action` via the SemOS Frontend Controller, and posts the result back through `/api/v1/harness-frontend/:harness/sessions/:sessionId/page-actions/:requestId`

### Requirement: Text-only harnesses still receive Desktop context and can invoke page actions
When a selected harness does not accept image attachments, `/send-page` SHALL omit the JPEG picture with its existing text-only notice while still sending the full Desktop active-app context, registered app controls, and page outline, and allowing the harness to invoke `run_app_action`.

#### Scenario: Using `/send-page` with a text-only harness on SemOS Desktop
- **WHEN** the user sends `/send-page What agent docs created today?` to a text-only harness while Agent Docs is active
- **THEN** the browser omits the JPEG picture, includes the Desktop active-app context and registered `agent_docs` controls, and executes the harness's `run_app_action` call normally

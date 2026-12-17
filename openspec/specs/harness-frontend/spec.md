# harness-frontend Specification

## Purpose
TBD - created by archiving change codex-harness-frontend. Update Purpose after archive.
## Requirements
### Requirement: Codex is a harness front end
ChenWeb SHALL serve Codex as harness `codex` through a gateway that speaks harness front-end protocol v1 and drives Codex through `codex app-server`. Codex SHALL keep its own instructions, tools, sandbox and approval rules, memories and thread history; the gateway SHALL NOT add instructions or override the sandbox or approval policy, except as a permission mode requests.

#### Scenario: Codex selected in the chat page
- **WHEN** an admin selects Codex in the chat page's agent menu while the Codex gateway is configured
- **THEN** the model menu lists the models Codex offers the account, and messages run as Codex turns in the workspace folder

#### Scenario: Continuing a Codex session
- **WHEN** a turn names an existing Codex thread
- **THEN** the gateway sends only the new message, and Codex supplies the earlier context

### Requirement: Codex uses the machine's Codex login
The Codex gateway SHALL start Codex without the gateway secret and without variables whose names contain `SECRET`, `PASSWORD`, `API_KEY`, `TOKEN`, `ENCRYPTION`, `CREDENTIAL` or `DATABASE_URL` or end in `_KEY` or `_DSN`.

#### Scenario: OpenAI key in the gateway's environment
- **WHEN** the gateway runs with `OPENAI_API_KEY` set by the ChenWeb environment
- **THEN** Codex does not receive it and uses its own sign-in

### Requirement: Codex sessions are confined to the workspace folder
The Codex gateway SHALL start threads in `CODEX_WORKSPACE`, list only threads whose folder is the workspace, and SHALL refuse to read or resume any other thread with 404.

#### Scenario: Thread from another folder
- **WHEN** a turn names a Codex thread whose recorded folder is not the workspace
- **THEN** the gateway returns 404

### Requirement: Codex approvals and questions reach the user
Codex's command, file-change and permission approval requests SHALL be emitted as `permission_request` events and answered with the user's allow or deny. Codex's `request_user_input` questions SHALL be emitted as `AskUserQuestion` requests, and an allow decision's answers SHALL be passed to Codex keyed by question ID. Requests the page cannot show (MCP elicitations) SHALL be declined.

#### Scenario: Approving a command
- **WHEN** Codex asks to run a command outside its sandbox
- **THEN** the page shows an approval card, and Allow sends `accept` to Codex

#### Scenario: Answering a Codex question
- **WHEN** Codex asks "Which DB?" with options Postgres and MySQL and the user picks Postgres
- **THEN** Codex receives `{answers: {<question id>: {answers: ["Postgres"]}}}`

### Requirement: DeepSeek Harness is a harness front end
ChenWeb SHALL serve DeepSeek Harness as harness `deepseek-harness` through a gateway that speaks harness front-end protocol v1 and drives dsh through `dsh --profile acp`. dsh SHALL keep its own instructions, tools, sandbox and approval rules, skills and session history; the gateway SHALL NOT add instructions, MCP servers or a permission policy.

#### Scenario: DeepSeek Harness selected in the chat page
- **WHEN** an admin selects DeepSeek Harness in the chat page's agent menu while its gateway is configured
- **THEN** the model menu lists the models dsh offers, and messages run as dsh turns in the workspace folder

#### Scenario: Continuing a dsh session
- **WHEN** a turn names an existing dsh session
- **THEN** the gateway sends only the new message, and dsh supplies the earlier context

#### Scenario: Saved agent list without DeepSeek Harness
- **WHEN** a user's saved chat settings list agents that do not include DeepSeek Harness
- **THEN** the agent menu still offers DeepSeek Harness

### Requirement: DeepSeek Harness uses its own login
The DeepSeek Harness gateway SHALL start dsh without the gateway's own variables and without variables whose names contain `SECRET`, `PASSWORD`, `API_KEY`, `TOKEN`, `ENCRYPTION`, `CREDENTIAL` or `DATABASE_URL` or end in `_KEY` or `_DSN`.

#### Scenario: DeepSeek key in the gateway's environment
- **WHEN** the gateway runs with `DEEPSEEK_API_KEY` set
- **THEN** dsh does not receive it and uses the login stored under its own home folder

### Requirement: DeepSeek Harness sessions are confined to the workspace folder
The DeepSeek Harness gateway SHALL create sessions in `DEEPSEEK_HARNESS_WORKSPACE`, list only root sessions whose recorded folder is the workspace, and SHALL refuse to read or resume any other session with 404.

#### Scenario: Session from another folder
- **WHEN** a turn names a dsh session whose log records another folder
- **THEN** the gateway returns 404

### Requirement: DeepSeek Harness history comes from dsh's session log
The gateway SHALL read a session's history from dsh's own session log, showing the user's messages, the assistant's text and tool calls, and tool results, and never reasoning or dsh's injected context. A log in a format version the gateway does not read SHALL be reported as an error naming the version.

#### Scenario: Reopening a session started in dsh's Web UI
- **WHEN** an admin opens, from the Sessions menu, a session started in dsh's own Web UI in the workspace folder
- **THEN** the chat page shows its messages and tool calls

### Requirement: DeepSeek Harness approvals reach the user
dsh's `session/request_permission` requests SHALL be emitted as `permission_request` events showing the tool and input of the matching tool call. Allow SHALL select dsh's `allow_once` option and Deny its `reject_once` option; the gateway SHALL NOT select an "always" option.

#### Scenario: Approving an escalated write
- **WHEN** dsh asks to escalate a write outside the workspace
- **THEN** the page shows an approval card for the `write` tool, and Allow selects `allow_once`

### Requirement: Unsupported permission modes are refused
Because dsh's ACP server has no permission modes, a DeepSeek Harness turn with permission mode `acceptEdits` or `plan` SHALL end with an error and SHALL NOT run.

#### Scenario: Plan mode
- **WHEN** a turn asks for permission mode `plan`
- **THEN** the gateway emits an error and sends nothing to dsh

### Requirement: The harness owns the agent
A front-end turn SHALL run on the harness's own system prompt, tools, settings, memory and session history. ChenWeb SHALL NOT add a system prompt, replace or remove the harness's tools, or store or resend conversation history.

#### Scenario: Continuing a session
- **WHEN** a turn names an existing session
- **THEN** the gateway sends only the new message to that session, and the harness supplies the earlier context

### Requirement: Claude Code uses the machine's Claude Code login
The Claude Code gateway SHALL start Claude Code without `ANTHROPIC_API_KEY` or `ANTHROPIC_AUTH_TOKEN` unless `CLAUDE_CODE_GATEWAY_USE_API_KEY=1`. It SHALL NOT pass the gateway secret, or variables whose names contain `SECRET`, `PASSWORD`, `API_KEY`, `TOKEN`, `ENCRYPTION`, `CREDENTIAL` or `DATABASE_URL` or end in `_KEY` or `_DSN`, to Claude Code.

#### Scenario: API key in the gateway's environment
- **WHEN** the gateway runs with `ANTHROPIC_API_KEY` set by the ChenWeb environment
- **THEN** Claude Code reports `apiKeySource: none` and uses the signed-in account

### Requirement: Sessions are confined to the workspace folder
The gateway SHALL run sessions in `CLAUDE_CODE_WORKSPACE`. It SHALL list only sessions in that folder, and SHALL refuse to resume or read a session that is not among them.

#### Scenario: Foreign session
- **WHEN** a turn names a session ID that Claude Code does not list for the workspace folder
- **THEN** the gateway returns 404

### Requirement: One turn at a time per session
A session SHALL run one turn at a time; a second turn while one is running SHALL get 409. A turn whose client disconnects SHALL be interrupted.

#### Scenario: Second turn while busy
- **WHEN** a turn is sent to a session whose previous turn has not produced its `result`
- **THEN** the gateway returns 409 and the running turn continues

### Requirement: Permission prompts reach the user
When the harness asks to use a tool, the turn SHALL emit `permission_request` and wait. Answering it with allow (optionally with `updatedInput`) or deny SHALL resume the harness. Permission mode `bypassPermissions` SHALL be refused.

#### Scenario: Answering a question
- **WHEN** Claude Code calls `AskUserQuestion`
- **THEN** a `permission_request` with the questions is emitted, and an allow decision whose `updatedInput` carries the answers is passed to Claude Code

### Requirement: The harness lists its own models
The gateway SHALL list the models the harness offers the signed-in account, as the harness's own model picker does (for Claude Code, `supportedModels()`: aliases such as `default`, `opus`, `sonnet`, plus pinned IDs), without sending a message. A turn MAY name a model from that list. A new session SHALL start on it, and a live session on another model SHALL switch to it as `/model` does. The chat page's model menu SHALL show this list when the selected agent is harness-backed, and keep the configured list for other agents.

#### Scenario: Google Gemini in Development Chat
- **WHEN** the user chooses Google Gemini in the agent selector
- **THEN** Chat lists Gemini models for the selected account through its own Google Gemini gateway, using Gemini CLI for API keys and Antigravity CLI for Google sign-in
- **AND** sending stays disabled until a Gemini model is available and selected, so a turn cannot fall back to Pi's default model
- **AND** choosing pi again restores its full model list

#### Scenario: Claude Code selected
- **WHEN** the user selects Claude Code in the chat page's agent menu
- **THEN** the model menu lists the Anthropic models Claude Code offers, labelled with its display names

#### Scenario: Switching model mid-session
- **WHEN** a turn names `sonnet` on a live session that was on `opus`
- **THEN** the session continues on `sonnet` with its history intact

### Requirement: The chat page is a front end to the harness
When a harness-backed agent is selected, the chat page SHALL send each message to the harness and stream its reply. It SHALL show tool calls (collapsed, with input and result), approval requests with allow and deny (and option buttons for the harness's questions), and stop the running turn on request. Its Sessions menu SHALL list the harness's stored sessions and open one with the history the harness returns. Answer text SHALL be rendered as Markdown with raw HTML escaped and only http(s) and mailto links kept.

#### Scenario: Approving a tool from the page
- **WHEN** Claude Code asks to use `Write` during a turn
- **THEN** the page shows an approval card, and clicking Allow lets Claude Code write the file and finish the turn

### Requirement: Admin-only front-end routes
The ChenWeb routes under `/api/v1/harness-frontend` SHALL require an admin or root user, and SHALL relay turn events as SSE without storing them.

#### Scenario: Non-admin user
- **WHEN** a signed-in user without an admin or root role calls any harness front-end route
- **THEN** the response is 403


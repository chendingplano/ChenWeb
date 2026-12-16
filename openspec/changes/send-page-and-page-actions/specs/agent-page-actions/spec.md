## ADDED Requirements

### Requirement: Page actions for Claude Code
Every Claude Code session started from ChenWeb SHALL have four page-action tools: open agent doc (by document ID), open page (by path), highlight (by component ID), and reload page. Adding these tools SHALL NOT change Claude Code's own instructions, tools, settings or memory.

#### Scenario: Open an agent doc by instruction
- **WHEN** the user types "open the agent doc 20261125-01-devdoc" to Claude Code in the page chat
- **THEN** Claude Code calls the open-agent-doc tool, the doc opens in a window on the user's page, and Claude Code is told it opened

### Requirement: Actions reach only the sending tab
A page action SHALL be delivered only to the browser tab whose message started the current turn. A page action called when no turn is running, or when that tab does not answer within 15 seconds, SHALL fail with a message the agent receives.

#### Scenario: Other tabs unaffected
- **WHEN** the user has two ChenWeb tabs open and sends a message from tab A that leads to a page action
- **THEN** only tab A performs the action

#### Scenario: Tab closed
- **WHEN** the tab is closed before the action is answered
- **THEN** after 15 seconds the agent receives "the page did not answer"

### Requirement: Fixed and checked actions
The browser SHALL perform only the actions on its fixed list, and SHALL refuse any other action. Each action SHALL check its input:
- **open page:** only same-site paths starting with `/`.
- **highlight:** only component IDs of the form `p-…` or `r-…`.
- **open agent doc:** only document IDs of the form `YYYYMMDD-NN-<type>`, fetched with the user's own sign-in.

None of the first four actions SHALL change data.

#### Scenario: Outside address refused
- **WHEN** the agent asks to open `https://example.com`
- **THEN** the page refuses, and the agent receives "only ChenWeb paths can be opened"

#### Scenario: Unknown doc
- **WHEN** the agent asks to open agent doc `20990101-01-devdoc`, which does not exist
- **THEN** no window opens, and the agent receives "no agent doc 20990101-01-devdoc"

#### Scenario: Highlight a part
- **WHEN** the agent asks to highlight `p-1-12` and that part is on the page
- **THEN** the page scrolls to it and outlines it for a few seconds, and the agent receives "highlighted p-1-12"

### Requirement: Actions shown in the transcript
The chat SHALL show each page action the agent took as one line with its result, for example "Opened agent doc 20261125-01-devdoc" or "Could not open page /nowhere: not found".

#### Scenario: Action listed
- **WHEN** Claude Code opens a page during a turn
- **THEN** the transcript shows "Opened page <path>" in that turn

### Requirement: Navigation keeps the conversation
For open page and reload page, the browser SHALL answer the agent first, save the chat state, and then navigate. On the new page, the chat SHALL show the same conversation and SHALL keep showing the running turn's events.

#### Scenario: Agent reloads the page
- **WHEN** the agent calls reload page in the middle of a turn
- **THEN** the page reloads, the chat reopens the same conversation, and the rest of the turn's reply appears

## ADDED Requirements

### Requirement: Agent Docs registers search, list, and selection controls
When Agent Docs (`ResearchDiaryView`) is mounted in SemOS Desktop (`AgentDocsAppWindow`) or on the Agent Docs page, it SHALL register the `agent_docs` controls with the SemOS Frontend Controller as `read_only` controls: `set_filters`, `reset_filters`, `expand_list`, `collapse_list`, and `select_doc`, along with a read-only `getState` summary reporting `listCollapsed`, current filter values, `selectedDocumentId`, and matching count.

#### Scenario: Filtering Agent Docs by time to today
- **WHEN** the agent calls `run_app_action(app="agent_docs", action="set_filters", args={ time: "today" })` while the Agent Docs window is open with its list collapsed
- **THEN** Agent Docs expands the document list pane, sets the `By Time` filter to `today`, refreshes the document list, and returns `{ ok: true, message }` summarizing the number of matching documents and their document IDs and titles

#### Scenario: Resetting Agent Docs filters
- **WHEN** the agent calls `run_app_action(app="agent_docs", action="reset_filters", args={})`
- **THEN** Agent Docs clears all search and filter fields, refreshes the document list, and returns `{ ok: true, message }` with the updated count

#### Scenario: Expanding or collapsing the Agent Docs list pane
- **WHEN** the agent calls `run_app_action(app="agent_docs", action="collapse_list", args={})` or `expand_list`
- **THEN** Agent Docs updates the list pane collapsed state accordingly and returns `{ ok: true, message }`

#### Scenario: Selecting an Agent Doc in the active window
- **WHEN** the agent calls `run_app_action(app="agent_docs", action="select_doc", args={ document_id: "20261217-01-design" })`
- **THEN** Agent Docs selects and displays that document in the detail pane and returns `{ ok: true, message }` (or `{ ok: false, message }` if the document ID is not found)

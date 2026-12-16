## ADDED Requirements

### Requirement: Chat available on every signed-in page
In development builds, ChenWeb SHALL show a chat button on every signed-in page for administrators. The button SHALL open the same chat that the SemOS desktop shows, with the same agents, models and sessions. The chat SHALL NOT appear in production builds, for users who are not administrators, or on sign-in pages.

#### Scenario: Administrator opens the chat on a page
- **WHEN** an administrator on a development build opens `/development?view=research&child=research-diary` and clicks the chat button
- **THEN** the chat panel opens over the page and lists the same agents and sessions as the desktop chat

#### Scenario: Not shown in production or to other users
- **WHEN** a production build is loaded, or a user who is not an administrator signs in
- **THEN** no chat button is shown

#### Scenario: Desktop keeps its chat
- **WHEN** the user opens `/semos/desktop`
- **THEN** the desktop shows its chat as before, and no second floating chat button is added

### Requirement: Conversation kept across pages and reloads
The chat SHALL keep its open conversations, the active conversation and the unsent draft for each browser tab when the user navigates to another page or reloads. It SHALL reload each conversation's transcript from the agent's own session. It SHALL NOT send any message on its own.

#### Scenario: Navigate to another page
- **WHEN** the user has a Claude Code conversation open and goes to another ChenWeb page in the same tab
- **THEN** the chat on the new page shows the same conversation and draft

#### Scenario: New tab offers the last conversation
- **WHEN** the user opens a ChenWeb page in a new tab and opens the chat
- **THEN** the chat offers to continue the last active conversation, and opens it only if the user accepts

### Requirement: Reload page after the agent changed files
When a turn used a tool that edits files (Edit, Write, MultiEdit, NotebookEdit), the chat SHALL show a "Reload page" button under that reply. The chat SHALL NOT reload the page automatically. After the reload, the chat SHALL show the same conversation.

#### Scenario: Turn edited a file
- **WHEN** Claude Code finishes a turn in which it used Edit
- **THEN** a "Reload page" button appears under the reply, and clicking it reloads the page with the conversation still open

#### Scenario: Turn changed nothing
- **WHEN** a turn used only Read and Grep
- **THEN** no "Reload page" button appears

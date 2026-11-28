## ADDED Requirements

### Requirement: Open a page in a chat tab
The Chat page SHALL handle `/open-page <path> [tab-name]` itself and SHALL NOT send it to
the harness. It SHALL open the page at `<path>` in a new tab of the message area, named
`tab-name` when given (everything after the path, spaces included) and the path as typed
otherwise. The path SHALL be accepted as a bare name (`development`), a site-relative
address (`/development?view=…&child=…`) or a full address on the same site. The command
SHALL be listed first in the `/` suggestion menu.

#### Scenario: Open with a tab name
- **WHEN** a user with Claude Code selected sends `/open-page development?view=system-admin&child=sysadmin-system-deployment Deploy page`
- **THEN** a new tab named "Deploy page" opens and shows `/development?view=system-admin&child=sysadmin-system-deployment`
- **AND** nothing is sent to Claude Code

#### Scenario: Open without a tab name
- **WHEN** the user sends `/open-page development`
- **THEN** a new tab named "development" opens showing `/development`

#### Scenario: Stored conversations arrive after settings
- **WHEN** the selected coding assistant already has a tab and stored chat conversations finish loading
- **THEN** its tab and active selection are preserved
- **AND** sending `/open-page development Dashboard` opens a page tab without first creating a new conversation

#### Scenario: Address on another site is refused
- **WHEN** the user sends `/open-page https://example.com/x` or `/open-page //example.com/x`
- **THEN** no tab opens and a notice says only pages of this site can be opened

#### Scenario: Missing path
- **WHEN** the user sends `/open-page`
- **THEN** no tab opens and a notice shows the command's usage

#### Scenario: No harness selected
- **WHEN** the selected agent is not a harness agent and the user sends `/open-page development`
- **THEN** no tab opens and a notice asks the user to choose Claude Code, Codex, DeepSeek Harness or pi

### Requirement: Browse the page inside the tab
A page tab SHALL show the live page in a same-site frame in which the user can click, use
menus and open other pages. A bar above the frame SHALL show the page's current address
and SHALL offer Back, Forward, Reload and Show IDs. The address SHALL follow navigation
inside the frame within one second.

#### Scenario: Navigate inside the tab
- **WHEN** the user picks another menu item inside the embedded page
- **THEN** the embedded page shows that page and the bar shows its address within one second

#### Scenario: Back and reload
- **WHEN** the user clicks Back and then Reload
- **THEN** the frame returns to the previous address and reloads it there

### Requirement: Page tab has its own harness session
Each page tab SHALL have its own harness session with the harness that was selected when
it opened. While the tab is active, the message area SHALL show the page beside a
conversation strip that shows replies, tool calls and permission prompts. The strip SHALL
be resizable and collapsible. Messages sent while the tab is active SHALL go to the tab's
session with the selected model.

#### Scenario: Follow-up continues the session
- **WHEN** the user sends "make p-1-3 wider" and, after the reply, "a bit narrower"
- **THEN** both messages go to the same harness session and both replies appear in the tab's strip

#### Scenario: Permission prompt beside the page
- **WHEN** the harness asks permission to edit a file during a page tab's turn
- **THEN** the prompt appears in the strip while the page stays visible, and the user's decision is sent to the harness

### Requirement: Page context is added to messages
When a message is sent from a page tab, the Chat page SHALL append a page context block
after the user's text. The block SHALL name the (view, child) pair and the address shown
in the frame. For each distinct component ID in the user's text it SHALL give the
element's tag, its text (visible text, or placeholder, `aria-label` or `title`, at most
60 characters) and the source file and line, or say that the ID is not visible on the
page. Only visible elements SHALL be considered. The block SHALL be in English, and the
strip SHALL show it collapsed under the user's message behind a translated label, also
when the session is reloaded from the harness's history.

#### Scenario: Context for a mentioned ID
- **WHEN** the Deployment page is open in the tab and the user sends "make p-1-3 wider"
- **THEN** the harness receives the user's text followed by a block that names `view=system-admin, child=sysadmin-system-deployment`, the address, and `p-1-3` with its tag, text and `src/lib/components/home3/deployment-view.svelte:<line>`

#### Scenario: ID on a UI kit control
- **WHEN** the mentioned ID is on a `<Button data-cid="p-5">` in the page file
- **THEN** the source line given is the page file's line where `<Button>` is written, not a line inside the UI kit

#### Scenario: ID not visible
- **WHEN** the user mentions `p-1-40` and no visible element has `data-cid="p-40"`
- **THEN** the block says `p-1-40` is not visible on this page

#### Scenario: No ID mentioned
- **WHEN** the user sends "why is this page slow?" from a page tab
- **THEN** the block still names the page and the address, with no ID lines

#### Scenario: Message from an ordinary tab
- **WHEN** the user sends a message from a harness tab without a page
- **THEN** no page context is added

### Requirement: Reload after a turn that edited files
When a page tab's turn ends, the frame SHALL reload at its current address if any tool call
in the turn was named `Edit`, `Write`, `MultiEdit` or `NotebookEdit` (case-insensitive). If
the turn had other tool calls only, the Reload button SHALL be highlighted instead. A turn
without tool calls SHALL leave the page as it is.

#### Scenario: Edit turn reloads
- **WHEN** Claude Code edits `deployment-view.svelte` during a page tab's turn and the turn completes
- **THEN** the frame reloads at the address the user had navigated to

#### Scenario: Question turn keeps the page
- **WHEN** the user asks a question, the harness answers without tool calls, and a dialog is open in the embedded page
- **THEN** the page is not reloaded and the dialog stays open

### Requirement: Page tabs are kept
Page tabs, their frames and running turns SHALL survive leaving the Chat page through the
menu and returning. After a browser reload in the same browser tab, page tabs SHALL be
restored with their title, harness session and last address, and their conversation
SHALL be reloaded from the harness. Without browser storage the Chat page SHALL still
work, without restoring tabs. Chat SHALL also restore ordinary conversation tabs, their order, the active tab, the composer draft, panel settings and conversation reading positions. The saved view SHALL be scoped to the user and browser tab and survive backend restarts; startup defaults or failed API requests SHALL NOT erase it.

#### Scenario: Leave and return through the menu
- **WHEN** a page tab has a running turn, the user opens another menu page and returns to Chat
- **THEN** the tab, its page and the running turn are as the user left them

#### Scenario: Browser reload
- **WHEN** the user reloads the browser with two page tabs open
- **THEN** both tabs come back with their names, open at their last addresses, and show their conversations

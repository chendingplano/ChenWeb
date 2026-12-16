# harness-sessions-index Specification

## Purpose
TBD - created by archiving change harness-sessions-index. Update Purpose after archive.
## Requirements
### Requirement: Uniform session index
ChenWeb SHALL keep an index in `kb.harness_sessions` and `kb.harness_messages` of the sessions of every harness (Claude Code, Codex, DeepSeek Harness, Pi), one row per session with harness, provider, model, directory, title, turns, last-updated time and sync time, and one row per message with role, text and tool call. The index SHALL be read-only data about sessions the harness owns; the harness SHALL remain the source of truth.

#### Scenario: Sessions of all harnesses together
- **WHEN** the index has been synced for all four harnesses
- **THEN** one query lists their sessions together

#### Scenario: Index dropped
- **WHEN** all index rows are deleted
- **THEN** no session is lost and the next full sync restores the index

### Requirement: Filled from the gateways
The index SHALL be filled by reading each gateway's session list and session history, including sessions that were started outside ChenWeb in the gateway's workspace folder. No harness-specific writer SHALL be required.

#### Scenario: Session started in a terminal
- **WHEN** a session was started in a terminal in the workspace folder and the gateway lists it
- **THEN** the next sync adds it to the index

#### Scenario: Thinking not stored
- **WHEN** a session contains model thinking
- **THEN** the index holds no thinking text

### Requirement: Sync triggers
The index SHALL be updated after a turn that ends in ChenWeb (that session only), at start-up and on a timer (only new or changed sessions), and on demand from the page.

#### Scenario: Turn ends
- **WHEN** a turn on a Codex thread ends in Chat
- **THEN** that thread's row and messages in the index are brought up to date

#### Scenario: Unchanged session
- **WHEN** a timed sync finds a session whose last-updated time has not changed
- **THEN** its messages are not fetched again

#### Scenario: Manual sync
- **WHEN** an administrator presses Sync now
- **THEN** the selected harnesses are synced and each shows the time of its last good sync

### Requirement: Consistent replacement
When a session has changed, the index SHALL replace its row and all its messages in one transaction, so a reader never sees a mixture of old and new messages.

#### Scenario: Branch or compaction
- **WHEN** a harness rewrites a session's history
- **THEN** the index shows the new history after sync and none of the old messages

#### Scenario: Failure during sync
- **WHEN** fetching a session's history fails part way
- **THEN** the previous rows of that session are unchanged

### Requirement: Gateway failures do not damage the index
A gateway that is unavailable SHALL be skipped and reported, and its rows SHALL NOT be removed. A row SHALL be removed only after the gateway no longer lists its session in two consecutive complete listings.

#### Scenario: Gateway down
- **WHEN** a sync runs while the Pi gateway is down
- **THEN** the other harnesses are synced, Pi's rows stay, and the page shows Pi as unreachable

#### Scenario: Session deleted in the harness
- **WHEN** a session disappears from two consecutive complete listings
- **THEN** its index rows are removed

### Requirement: Search and filters
The page SHALL search session titles and message text across all harnesses with BM25 ranking in Chinese and English, and SHALL filter by harness, provider, model, directory and date range. Results SHALL show the session, the matching message and a snippet.

#### Scenario: Keyword across harnesses
- **WHEN** an administrator searches a word that appears in a Claude Code session and a Pi session
- **THEN** both sessions are listed with snippets

#### Scenario: Chinese query
- **WHEN** an administrator searches a Chinese phrase present in a session
- **THEN** that session is found

#### Scenario: Model unknown
- **WHEN** a session was started outside ChenWeb and no turn has run in Chat
- **THEN** its model and provider are shown as unknown and it is found by every filter except provider and model

#### Scenario: Filter by provider
- **WHEN** the filter is set to provider DeepSeek
- **THEN** only sessions on DeepSeek models are listed, whichever harness ran them

### Requirement: Viewing and actions
The page SHALL show a session's messages with tool calls collapsed, SHALL offer Open in Chat that resumes the session through its harness, and SHALL offer Delete from index that removes only the index rows.

#### Scenario: Open in Chat
- **WHEN** an administrator presses Open in Chat on a Claude Code session and its gateway is running
- **THEN** Chat opens that session through the Claude Code gateway and prominently identifies its harness above the conversation

#### Scenario: Active session harness
- **WHEN** a harness session is active in Chat, including after changing sessions or leaving Chat and returning
- **THEN** the top toolbar shows the harness name from that active session in the current interface language

#### Scenario: Refresh and backend restart
- **WHEN** the user refreshes Chat after opening harness sessions, including while the backend restarts
- **THEN** the open session tabs, their order, active session, selected harness and model, composer draft, panel settings and conversation reading positions are restored from storage scoped to that user and browser tab
- **AND** conversation history is loaded again from the harness; a failed history request does not remove the saved tabs or draft
- **AND** a tab the user closed stays closed after refresh

#### Scenario: Delete from index
- **WHEN** an administrator deletes a session from the index
- **THEN** the harness still holds the session and a later sync may add it back

### Requirement: Retention
The index SHALL keep a session for 90 days after its last activity by default, a number of days set in the server configuration (0 keeps all). A daily purge SHALL remove older sessions and their messages from the index only, and sync SHALL NOT add a session older than the retention window.

#### Scenario: Old session purged
- **WHEN** a session's last activity is 91 days old and the daily purge runs
- **THEN** its index rows are removed and the harness still holds the session

#### Scenario: Not re-added
- **WHEN** a sync lists a session older than the retention window
- **THEN** it is not added to the index

#### Scenario: Session used again
- **WHEN** a purged session receives a new message in its harness
- **THEN** the next sync indexes it again

#### Scenario: Retention changed
- **WHEN** the configured retention is 30 days
- **THEN** the next purge removes sessions inactive for more than 30 days

### Requirement: Access and sensitivity
All index routes and the page SHALL be admin-only. The page SHALL state that the index may contain text sent to third-party providers and anything pasted into a conversation.

#### Scenario: Non-administrator
- **WHEN** a user without the admin role requests the sessions page or its routes
- **THEN** the request is refused

### Requirement: Legacy rows and the Pi Sessions page
Existing rows written by earlier writers SHALL remain valid: Chad rows stay under harness `chad`, and old Pi rows SHALL be replaced by the first sync. The Pi Sessions page SHALL be removed and its navigation entry replaced by Harness Sessions.

#### Scenario: Old Pi row
- **WHEN** the first Pi sync runs and finds the same session ID as an old copied row
- **THEN** the row is updated from the gateway and no duplicate is created


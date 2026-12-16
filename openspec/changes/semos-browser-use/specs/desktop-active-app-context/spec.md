## ADDED Requirements

### Requirement: SemOS Desktop tracks the active app and open desktop items
SemOS Desktop SHALL maintain an `activeApp` state (`kind`: `desktop_app`, `widget`, or `desktop`; `key`; and human-readable `title`) that updates whenever the user opens, clicks, or focuses a desktop app window, clicks a desktop widget, or clicks the empty desktop canvas.

#### Scenario: Clicking Agent Docs makes it the active app
- **WHEN** the user has Calendar, Weather, and Agent Docs open on SemOS Desktop and clicks the Agent Docs window
- **THEN** SemOS Desktop sets `activeApp` to `{ kind: 'desktop_app', key: 'agent_docs', title: 'Agent Docs' }`

#### Scenario: Closing the active app clears active focus
- **WHEN** the user closes the Agent Docs window while it is the active app
- **THEN** SemOS Desktop updates `activeApp` to the next active surface or resets it to `{ kind: 'desktop', key: 'desktop', title: 'SemOS Desktop' }`

### Requirement: Every message from SemOS Desktop includes lightweight Desktop and active-app context
The embedded `DesktopChat` on SemOS Desktop SHALL attach a compact, folded `[ChenWeb page context — added automatically]` block to every message sent to a harness agent. That block SHALL identify the surface (`SemOS Desktop`), the active app, the open apps and widgets, the active app's short read-only state summary (if registered), and the available controls registered for the active app and desktop.

#### Scenario: Sending a normal message from SemOS Desktop without `/send-page`
- **WHEN** the user clicks Agent Docs and sends `"Filter by today"` without typing `/send-page`
- **THEN** the outgoing message includes the folded `[ChenWeb page context — added automatically]` block naming `Agent Docs` as the active app and listing its registered controls
- **AND** no screenshot or full DOM outline is attached

#### Scenario: Sending `/send-page` from SemOS Desktop
- **WHEN** the user clicks Agent Docs and sends `/send-page What agent docs created today?`
- **THEN** the outgoing message includes the Desktop active-app context and registered controls **plus** the `/send-page` JPEG screenshot (when the selected harness accepts pictures), visible component IDs, and page text outline

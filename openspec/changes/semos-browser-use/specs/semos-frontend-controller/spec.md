## ADDED Requirements

### Requirement: SemOS pages and desktop apps can register structured browser controls
The web application SHALL provide a per-tab SemOS Frontend Controller registry where mounted SemOS pages and desktop apps register structured controls with a WebMCP-compatible definition (`app`, `name`, `description`, `inputSchema`, `safety`, and `execute`) and an optional read-only `getState` callback. Registering controls SHALL return an unregister function that removes the app's controls when the component unmounts.

#### Scenario: Registering and unregistering an app's controls
- **WHEN** a desktop app mounts and calls `registerAppControls('agent_docs', controls, getState)`
- **THEN** the controller lists those controls for `agent_docs` and exposes its state snapshot
- **AND** when the returned unregister function runs on unmount, `agent_docs` controls and state are removed from the controller

### Requirement: Generic `run_app_action` dispatches to registered controls
The page-action dispatcher SHALL support `run_app_action(app, action, args)` and route calls only to controls currently registered in the SemOS Frontend Controller. Every result returned to the agent SHALL be an `{ ok, message }` object whose message is English and ends with a message ID `(MID-yyyymmdd-ss)`.

#### Scenario: Executing a registered read-only control
- **WHEN** an agent calls `run_app_action` for a registered `read_only` control with valid arguments
- **THEN** the controller executes the control's handler and returns `{ ok: true, message }` containing the handler's outcome summary

#### Scenario: Rejecting an unregistered or closed app
- **WHEN** an agent calls `run_app_action` for an app or action that is not currently registered
- **THEN** the controller refuses execution and returns `{ ok: false, message }` stating that the app or action is not available on the current page

### Requirement: Mutating controls are blocked without user approval
Every registered control SHALL declare `safety` as either `read_only` or `mutating`. The SemOS Frontend Controller SHALL execute `read_only` controls immediately and SHALL refuse `mutating` controls unless an explicit user approval flow authorizes them.

#### Scenario: Blocking an unapproved mutating control
- **WHEN** an agent calls `run_app_action` targeting a control declared with `safety: 'mutating'` without an approval grant
- **THEN** the controller does not execute the handler and returns `{ ok: false, message }` explaining that mutating actions require user approval

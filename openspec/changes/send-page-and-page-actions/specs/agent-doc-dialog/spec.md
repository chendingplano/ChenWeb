## ADDED Requirements

### Requirement: Agent doc window
ChenWeb SHALL be able to show one agent doc, given its document ID, in a window on any page. The window SHALL:
- be movable by its title bar and resizable from its corner;
- be closable;
- not block the page underneath.

It SHALL show the same detail view as the Agent Docs page: title, document ID, type, action, author, dates, summary, keywords and content, with the width presets and Versions. Edit SHALL open the Agent Docs page on that doc in a new tab. Delete SHALL NOT be offered in the window.

#### Scenario: Open, move, resize, close
- **WHEN** agent doc 20261214-01-service is opened in a window on the desktop
- **THEN** the window shows the doc as the Agent Docs page does, can be dragged and resized, and closes with its close button

#### Scenario: Same doc twice
- **WHEN** a doc that is already open in a window is opened again
- **THEN** the existing window comes to the front, and no second window opens

#### Scenario: Several docs
- **WHEN** two different docs are opened
- **THEN** two windows are shown, the second offset from the first

### Requirement: Look up an agent doc by document ID
The Research API SHALL return an agent doc by its document ID, with the same access rules as the lookup by numeric ID. The API SHALL answer "not found" for unknown document IDs and "bad request" for malformed ones.

#### Scenario: Known document ID
- **WHEN** a signed-in user requests document ID `20261125-01-devdoc`
- **THEN** the API returns that doc

#### Scenario: Malformed ID
- **WHEN** the document ID is `../x`
- **THEN** the API answers "bad request" and runs no database query

### Requirement: One detail view for page and window
The Agent Docs page and the agent doc window SHALL use the same detail-view component, so that a change to the view appears in both.

#### Scenario: View change appears in both
- **WHEN** a field is added to the agent doc detail view
- **THEN** it appears on the Agent Docs page and in the window

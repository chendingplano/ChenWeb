# chat-workspaces Specification

## Purpose
Every Chat assistant session runs in a workspace folder: per-user workspaces and host workspaces, with limits, guidance prompts, skills links and the relay passing the folder and guidance to the gateways. Created by archiving change chat-workspaces (2026-12-01).
## Requirements
### Requirement: Workspace roots hold users' workspaces
The system SHALL accept file roots of kind `workspace`, and SHALL keep one workspace root marked for new workspaces whenever any exists. A server workspace SHALL live in `<workspace root>/<user ID>/ws-<workspace ID>/`, so renaming it never moves its folder.

#### Scenario: Rename keeps the folder
- **WHEN** a user renames the workspace `Main` to `Pumps`
- **THEN** its folder stays `ws-<ID>` and its past sessions are still listed

### Requirement: Every user has workspaces
The system SHALL make a workspace named `Main` the first time a user's workspaces are listed and a workspace root exists. A user SHALL be able to make, rename and delete workspaces, at most `max_per_user` (default 5); a workspace's name SHALL follow the naming rules and be unique for its user ignoring capitals. Only its owner SHALL see or use a workspace.

#### Scenario: First use
- **WHEN** a user with no workspaces opens Chat
- **THEN** a workspace `Main` exists for them

#### Scenario: Limit
- **WHEN** a user with 5 workspaces makes another
- **THEN** the system refuses, naming the limit

#### Scenario: Someone else's workspace
- **WHEN** a user asks for a location in another user's workspace
- **THEN** the system answers that it does not exist

### Requirement: A new workspace has guidance and a skills folder
The system SHALL put in each new server workspace a `CLAUDE.md` copied from the file `[workspaces].guide_template` names in `prompts/`, a `skills/` folder, and links `.claude/skills`, `.agents/skills` and `.pi/skills` to `../skills`. After that the files are the user's own.

#### Scenario: New workspace contents
- **WHEN** a user makes the workspace `Pumps`
- **THEN** its folder holds `CLAUDE.md` with the template text, `skills/`, and the three links

### Requirement: Host workspaces come from the computer's configuration
The system SHALL read `[[workspaces.host]]` entries (`name`, `path`, `owner`) at start, make each a file root of kind `host` and a workspace of its owner, and remove those no longer configured. An entry whose folder does not exist, or overlaps another file root or the storage folder, SHALL be skipped with an error in the log. A file root that overlaps a host workspace SHALL be refused.

#### Scenario: Overlapping host workspace
- **WHEN** a host workspace's folder contains a user file root
- **THEN** it is not offered and the log names the overlap

#### Scenario: Owner only
- **WHEN** a user other than the owner lists workspaces
- **THEN** the host workspace is not among them

### Requirement: The Explorer shows workspaces
The Explorer's top level SHALL list the user's workspaces, and inside a workspace SHALL browse, preview, edit with drafts, upload, make, rename and delete as in Cloud Files. Inside a workspace only basic name checks SHALL apply: not empty, no `/`, `\` or NUL, not `.` or `..`. Hidden items SHALL stay hidden.

#### Scenario: Name rules inside a workspace
- **WHEN** a user makes a file `résumé.md` inside a workspace
- **THEN** the system accepts it

### Requirement: Workspaces are measured
The system SHALL measure every server workspace hourly and refuse to start a turn in a workspace larger than `max_gb` gigabytes (default 10), with a message naming the limit.

#### Scenario: Over the limit
- **WHEN** a workspace measured 12 GB and the user sends a message in it
- **THEN** the message is not sent and the user is told the workspace is over 10 GB

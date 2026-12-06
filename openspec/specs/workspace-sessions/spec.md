# workspace-sessions Specification

## Purpose
How sessions are bound to a workspace: the chosen workspace is sent with every harness call, sessions are listed per workspace, and the gateways keep one harness per folder. Created by archiving change chat-workspaces (2026-12-01).
## Requirements
### Requirement: Chat sessions run in a workspace
The Chat page SHALL offer **Work in** in its Settings tab, listing the user's workspaces, with the last one used chosen. A new harness session SHALL take the chosen workspace and keep it; the page SHALL list past sessions of the chosen workspace. Every harness call SHALL carry the session's workspace.

#### Scenario: New session
- **WHEN** a user picks the workspace `Pumps` and starts a Claude Code session
- **THEN** Claude Code runs in the `Pumps` folder and the session reopens there later

### Requirement: The server resolves workspaces for the gateways
The harness relay SHALL turn a workspace ID into its folder only when the workspace belongs to the caller and is under its size limit, and SHALL forward the folder as `cwd` with turns and session calls. When walled sessions are on and the workspace is a server workspace, the relay SHALL also send the session's folder list with every turn and session call. Without a workspace ID the gateway's default folder SHALL be used.

#### Scenario: Another user's workspace ID
- **WHEN** a turn names a workspace ID of another user
- **THEN** the relay refuses it and sends nothing to the gateway

#### Scenario: Folder list sent
- **WHEN** walled sessions are on and a user lists sessions of their server workspace
- **THEN** the gateway receives the workspace folder and the user's folder list with the call

### Requirement: SemOS's guidance goes with each turn
The relay SHALL send the `semos-session-prompt` (the file `[workspaces].session_prompt` names in `prompts/`) as `instructions`, with `{{workspace}}`, `{{cloud_files}}` and `{{shared_files}}` replaced by the user's folders. In a walled session, `{{shared_files}}` SHALL list only the shared folders on the session's folder list, each with its level. It SHALL then name the shared items the user may use but the assistant cannot reach, saying that they are not available to the assistant. Claude Code SHALL append the guidance to its system prompt; Codex SHALL pass it as developer instructions and read `CLAUDE.md`; Pi SHALL append it with `--append-system-prompt`; DeepSeek Harness SHALL ignore it.

#### Scenario: Guidance reaches Claude Code
- **WHEN** a Claude Code session starts in a workspace
- **THEN** its system prompt ends with the filled-in guidance

#### Scenario: Unreachable shared folder named
- **WHEN** a walled session's user holds an edit grant without subfolders on `/Reports`
- **THEN** the guidance lists `/Reports` as not available to the assistant, not among the shared folders it can use

### Requirement: Gateways keep one harness per folder
Each gateway SHALL take the folder from the `cwd` query parameter or turn field, refuse one that is not an absolute existing directory, and serve each folder with its own harness, made on first use. Sessions SHALL be listed and resumed only in their folder. A walled gateway SHALL run a server workspace's harness in that workspace's container, with the workspace's user's home. It SHALL refuse with 400 a request for such a folder that has no folder list, or whose folder is not a read-write folder on its list.

#### Scenario: Two workspaces
- **WHEN** sessions ran in workspaces A and B
- **THEN** listing with `cwd` = A shows only A's sessions

#### Scenario: Bad folder
- **WHEN** a request names `cwd=relative/path`
- **THEN** the gateway answers 400

#### Scenario: Folder list missing on a walled gateway
- **WHEN** a walled gateway receives a turn for a server workspace without a folder list
- **THEN** it answers 400 and starts nothing

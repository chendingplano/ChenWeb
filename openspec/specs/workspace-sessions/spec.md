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
The harness relay SHALL turn a workspace ID into its folder only when the workspace belongs to the caller and is under its size limit, and SHALL forward the folder as `cwd` with turns and session calls. Without a workspace ID the gateway's default folder SHALL be used.

#### Scenario: Another user's workspace ID
- **WHEN** a turn names a workspace ID of another user
- **THEN** the relay refuses it and sends nothing to the gateway

### Requirement: SemOS's guidance goes with each turn
The relay SHALL send the `semos-session-prompt` (the file `[workspaces].session_prompt` names in `prompts/`) as `instructions`, with `{{workspace}}`, `{{cloud_files}}` and `{{shared_files}}` replaced by the user's folders. Claude Code SHALL append it to its system prompt; Codex SHALL pass it as developer instructions and read `CLAUDE.md`; Pi SHALL append it with `--append-system-prompt`; DeepSeek Harness SHALL ignore it.

#### Scenario: Guidance reaches Claude Code
- **WHEN** a Claude Code session starts in a workspace
- **THEN** its system prompt ends with the filled-in guidance

### Requirement: Gateways keep one harness per folder
Each gateway SHALL take the folder from the `cwd` query parameter or turn field, refuse one that is not an absolute existing directory, and serve each folder with its own harness, made on first use. Sessions SHALL be listed and resumed only in their folder.

#### Scenario: Two workspaces
- **WHEN** sessions ran in workspaces A and B
- **THEN** listing with `cwd` = A shows only A's sessions

#### Scenario: Bad folder
- **WHEN** a request names `cwd=relative/path`
- **THEN** the gateway answers 400

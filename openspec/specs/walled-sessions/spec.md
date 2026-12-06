# walled-sessions Specification

## Purpose
Sessions in server workspaces run inside containers on Linux that hold only the folders the user may use; Chat opens to other users only when walled. Created by archiving change walled-off-sessions (2026-12-06).
## Requirements
### Requirement: Sessions in server workspaces run in a container on Linux
When walled sessions are switched on in SemOS (`[walled_sessions] enabled`) and the harness's gateway runs walled, every assistant process for a session in a server workspace SHALL run inside a container. The container SHALL hold only the folders on the session's folder list. A session in a host workspace, or in the gateway's default folder, SHALL run without a container. On a server that is not Linux, SemOS and the gateways SHALL refuse to switch walled sessions on, log an error, and run sessions as before.

#### Scenario: A session on Linux
- **WHEN** walled sessions are on and a user starts a Claude Code session in their workspace `Pumps`
- **THEN** Claude Code runs inside a container, and listing `/` inside it shows no other user's folders and no SemOS server folders

#### Scenario: A Mac
- **WHEN** `[walled_sessions] enabled = true` is set on a Mac
- **THEN** SemOS logs an error and sessions run unwalled, as before

#### Scenario: A host workspace
- **WHEN** an administrator starts a session in a host workspace on a walled server
- **THEN** the session runs without a container

### Requirement: The folder list follows the user's access
For a session, SemOS SHALL work out a folder list from the user's access at the time of the request:
- the session's workspace, read-write;
- the user's Cloud Files folder, read-write, when they have one;
- every shared folder or root covered by a grant the user holds that includes its subfolders: read-only for view, read-write for edit and own.

A folder SHALL be left out when a folder that contains it is already on the list at the same or a higher level. A folder deeper inside one with a lower level SHALL stay, at its higher level. Nothing else SHALL be on the list: not other workspaces, not the storage folder, not trash folders. Folders SHALL appear inside the container at their real server paths.

#### Scenario: View and edit grants nested
- **WHEN** a user holds view on the shared folder `/Projects` with subfolders and edit on `/Projects/Pumps` with subfolders
- **THEN** inside the container `/Projects` is read-only and `/Projects/Pumps` is writable, both at their server paths

#### Scenario: Another workspace of the same user
- **WHEN** a user has workspaces `Pumps` and `Valves` and runs a session in `Pumps`
- **THEN** the `Valves` folder does not exist inside that session's container

### Requirement: Narrow grants are not reachable by the assistant
A grant on a folder without its subfolders, and a grant on a single file, SHALL NOT be put on the folder list. Such items SHALL be reachable by the assistant only through a whole-folder grant that contains them, and only at that grant's level.

#### Scenario: Folder grant without subfolders
- **WHEN** a user's only grant on `/Reports` is edit without subfolders
- **THEN** `/Reports` does not exist inside the session's container

### Requirement: One container per workspace and harness, stopped when idle
A gateway SHALL run all processes of its harness for one workspace in one container, started when the first is needed. It SHALL stop and remove the container when none of its processes has run in it for the configured idle time. At start, it SHALL remove the containers it left behind. A session SHALL resume by its ID in a new container as it would after a restart.

#### Scenario: Idle stop and resume
- **WHEN** a Codex session in workspace `Pumps` has been idle past the idle time and the user sends another message
- **THEN** a new container is started and the session continues with its history

### Requirement: Containers change when access changes
Every turn and session call for a server workspace SHALL carry the session's current folder list to the gateway. When the list differs from the one the running container was started with, the gateway SHALL end the container's processes and start a new container with the new list before serving the request. When a grant is deleted or lowered, a shared root or folder is deleted or renamed, or a workspace is deleted, SemOS SHALL tell every walled gateway the affected folders at once. The gateway SHALL stop every container holding one of them, or a folder inside or around one. A failure to tell a gateway SHALL be logged and SHALL NOT stop the grant change.

#### Scenario: A grant is removed during a session
- **WHEN** an owner removes a user's grant on `/Projects` while the user's session is running
- **THEN** the user's container is stopped at once, and the user's next message runs in a container without `/Projects`

#### Scenario: Removed from a role
- **WHEN** a user is removed from a role whose grant covered `/Projects`
- **THEN** their next request starts a container without `/Projects`

### Requirement: Each user has their own assistant home
Each gateway SHALL keep a home folder per user, readable only by the server's account. It SHALL hold that user's session records and the harness's settings. A user's sign-in folders SHALL be added only to that user's containers. A container SHALL NOT hold another user's home, sessions or sign-ins, or the server account's own home. Sessions of a walled workspace SHALL be listed and read from its user's home.

#### Scenario: Another user's sessions
- **WHEN** two users run Claude Code sessions on the system account
- **THEN** neither container holds the other user's session records

### Requirement: What a container can reach
A session container SHALL reach the internet and its gateway's key proxy, and SHALL NOT reach any other port on the server or any address on private, link-local or loopback networks. It SHALL run as the server's account, so that files it writes are owned by that account. It SHALL run without added privileges, with a read-only system folder, and with memory, processor and process limits from the gateway's settings. Its environment SHALL hold only what the gateway passes, never the gateway's own secrets. A walled gateway SHALL refuse to start when its container network is missing, its harness program is missing from the session image, or a reach check from a container finds a forbidden address open.

#### Scenario: The database is out of reach
- **WHEN** a model inside a session tries to connect to the server's Postgres port
- **THEN** the connection fails

#### Scenario: File ownership
- **WHEN** an assistant writes a file in the workspace
- **THEN** the file on the server is owned by the server's account, and the Explorer can rename and delete it

### Requirement: Chat opens to other users only when walled
The harness routes SHALL accept a user who is not an administrator only when walled sessions are on in SemOS and the harness's gateway reports that it runs walled. A call that works in a folder (turns, session lists and history, events, interrupts, approvals) SHALL also name a server workspace of that user that has a folder list; such calls for host workspaces or without a workspace SHALL stay administrator-only. Calls that work in no folder (the list of assistants, models, the usage meter, the user's own sign-in) need no workspace. The skills of the gateway's default folder stay administrator-only.

#### Scenario: Gateway not walled
- **WHEN** walled sessions are on in SemOS but the Codex gateway was started without walled mode
- **THEN** a user who is not an administrator is refused on Codex, with a message saying the assistant is not yet available to them

#### Scenario: No workspace named
- **WHEN** on a walled server a user who is not an administrator sends a turn without choosing a workspace
- **THEN** the turn is refused with a message asking them to choose one of their workspaces

#### Scenario: Ordinary user on a walled server
- **WHEN** a user who is not an administrator starts a Claude Code session in their workspace on a walled server
- **THEN** the session runs in a container

### Requirement: The sessions index covers every workspace
The harness sessions index SHALL include the sessions of every server workspace with activity in the index's retention window, as well as each gateway's default folder.

#### Scenario: A workspace session is searchable
- **WHEN** a user ran a session in workspace `Pumps` yesterday
- **THEN** a session search finds it

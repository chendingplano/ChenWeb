## ADDED Requirements

### Requirement: Every sync event is recorded
The server SHALL record every send, fetch, rename, move, delete, restore, conflict, refused file, lock change and device sign-in or removal, with time, user, device (if any), path and, when refused, the reason. Records SHALL be kept `history_days` (default 90) and then removed.

#### Scenario: Refused name
- **WHEN** a device tries to upload a file with a name that breaks the rules
- **THEN** a refused event with the reason is recorded

#### Scenario: Pruning
- **WHEN** an event is older than `history_days`
- **THEN** the daily cleanup removes it

### Requirement: Users see only their own history and files they may see
A user's sync history SHALL show events of the user's own devices and, for a file, every event on files the user may see. The Explorer SHALL offer **History** on a file showing its events; the driver's page SHALL be able to fetch the user's history across all devices. An administrator SHALL get no history of files they cannot see.

#### Scenario: File history
- **WHEN** a user opens History on a shared file they may view
- **THEN** they see sends, fetches, conflicts and lock changes for that file from all users' devices

#### Scenario: Hidden file
- **WHEN** a user asks for the history of a file in a folder they may not see
- **THEN** the server answers 404

### Requirement: Events that came from a Chat assistant or the watcher are marked
An event recorded by the watcher SHALL say it came from the server's file watch, and one made while a lock was held by someone else SHALL say it changed while locked.

#### Scenario: Changed while locked
- **WHEN** the watcher finds an assistant's write to a file locked by another user
- **THEN** the history event says the file changed while locked

# file-sync-history Specification

## Purpose
One activity log of every operation on files in Cloud Files and shared folders: who, how (Explorer, device, Chat assistant, administrator, server), what, when and which file, following files through renames and moves, with who may read it and how long it is kept.
## Requirements
### Requirement: Every operation on a file is logged
The server SHALL keep one activity log of every operation on files and folders in user and shared
roots: creating, changing, viewing, downloading or fetching, renaming, moving, deleting, restoring
(from the trash or from an older version), removing for good (the trash emptied, old versions
pruned), marking a version kept, sharing and unsharing, locking and unlocking (including expiry and
Force release), conflicts and refusals, and device sign-in and removal. Each entry SHALL say who
(the user), how (the Explorer, a named device, a Chat assistant and its session, an administrator,
or the server itself), what (the kind), when, which file (its path, and its old path for a rename
or move) and, for a refusal or conflict, why. Entries SHALL be kept `history_days` (default 90),
longer than the trash and versions, and then removed. The sync history is this log.

#### Scenario: Refused name
- **WHEN** a device tries to upload a file with a name that breaks the rules
- **THEN** a refused entry with the reason is logged

#### Scenario: Purge
- **WHEN** the daily cleanup removes a trashed file for good
- **THEN** a purge entry for that file is logged, and the file's earlier entries stay

#### Scenario: Pruning
- **WHEN** an entry is older than `history_days`
- **THEN** the cleanup removes it

### Requirement: Views and downloads are logged once per sitting
Opening or previewing a file in the Explorer SHALL be logged as a view, a download as a download,
and a device's fetch as a fetch. Repeated views of the same file by the same user within 10 minutes
SHALL be logged once.

#### Scenario: Preview twice
- **WHEN** a user previews a file twice within a minute
- **THEN** one view entry is logged

### Requirement: Changes found on disk say who made them, when that can be known
A change found by the server's file watch SHALL be attributed to the Chat session that made it:
**exactly** when the session's assistant named the file in a write tool call shortly before;
**likely** when exactly one session that could write the folder was running a turn at the time;
otherwise it SHALL say that the writer is not known and name the sessions that were running a turn
and could write there, if any. Such an entry SHALL say it was found by the file watch. A change
found on a file locked by someone else SHALL say it changed while locked; a change attributed to
the lock holder's own session SHALL NOT.

#### Scenario: Assistant writes a file
- **WHEN** a Chat assistant in Bob's session writes `plan.md` with its file-writing tool
- **THEN** the change is logged as made by Bob's session, exactly, found by the file watch

#### Scenario: Changed while locked
- **WHEN** the watch finds a change to a file Alice has locked, and the writer is not Alice's session
- **THEN** the entry says the file changed while locked by Alice

### Requirement: A file's history follows it through renames and moves
A file's history SHALL include every entry since the file was created, under every name and in
every folder it has had: its own renames and moves, the renames and moves of folders above it, and
deletes followed by restores. It SHALL begin with the file's creation, if that is still kept. A new
file made at a path where another file was deleted SHALL start its own history. A file renamed or
moved on the server's disk (a file gone and a file with the same content appearing in the same root
within the stable wait) SHALL be logged as a rename or move, not as a delete and a new file.

#### Scenario: Renamed file
- **WHEN** a user opens History on `report-2.md`, which was created as `report-1.md` and renamed
- **THEN** they see its creation as `report-1.md`, every entry under that name, the rename, and every entry since

#### Scenario: Folder renamed
- **WHEN** the folder holding a file is renamed
- **THEN** the file's history shows the folder's rename and continues with its entries under the old folder name

#### Scenario: Path reused
- **WHEN** `a.md` is deleted and a new `a.md` is made
- **THEN** the new file's history begins with its own creation

### Requirement: Users see only their own history and files they may see
A user's own history SHALL show every entry that names them as the one who acted, or as the lock
holder affected, wherever it was. A file's history SHALL show every entry on that file, from
everyone, to a user who may see the file; a file in the trash is seen by those who may restore it.
The Explorer SHALL offer **History** on a file; the driver's page SHALL be able to fetch the user's
history across all devices. An administrator SHALL get no history of files they cannot see.

#### Scenario: File history
- **WHEN** a user opens History on a shared file they may view
- **THEN** they see every entry for that file from all users, devices and assistants

#### Scenario: Hidden file
- **WHEN** a user asks for the history of a file in a folder they may not see
- **THEN** the server answers 404


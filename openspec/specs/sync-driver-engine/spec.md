# sync-driver-engine Specification

## Purpose
How the sync program keeps the local SemOS folder and Cloud Files the same: uploads, downloads, renames, deletes, conflicts, locks, shared folders and working offline.
## Requirements
### Requirement: The SemOS folder mirrors Cloud Files and the synced shared folders
The driver SHALL keep `cloud_files/` in step with the user's Cloud Files and `shared_files/<folder>/` in step with each Shared Files top entry the user syncs. It SHALL never read or write outside the SemOS folder, SHALL not follow symbolic links, and SHALL keep its own record outside the SemOS folder.

#### Scenario: First sync
- **WHEN** a signed-in driver starts with an empty SemOS folder
- **THEN** it downloads every allowed file and folder of Cloud Files and of each synced shared folder, and the status page shows the progress

#### Scenario: Symbolic link in the SemOS folder
- **WHEN** the user puts a symbolic link inside the SemOS folder
- **THEN** the driver does not follow or send it and records a notice

### Requirement: The three-fingerprint rule decides what to do
For each file the driver SHALL compare the fingerprint at the last sync, the fingerprint on disk now and the fingerprint on the server now. It SHALL do nothing when neither changed, send when only the local copy changed, fetch when only the server's changed, and make a conflict copy when both changed. Only fingerprints SHALL decide; modified times SHALL be used only to skip reading files whose size and modified time match the record.

#### Scenario: Local edit
- **WHEN** a file changed on disk and not on the server since the last sync
- **THEN** the driver uploads it with the last-synced fingerprint as base, and the record takes the new fingerprint

#### Scenario: Server edit
- **WHEN** a file changed on the server and not on disk
- **THEN** the driver fetches it, and the record takes the server's fingerprint

#### Scenario: Unchanged tree
- **WHEN** a full comparison runs over files whose size and modified time match the record
- **THEN** the driver reads none of their contents and sends nothing

### Requirement: Conflicts keep both versions
When a file changed in both places, or the server refuses an upload with `409 conflict`, `409 changed_meanwhile` or `423 locked`, the driver SHALL rename the local copy to `<name>-conflict-<device>-<yyyymmdd>-<hhmm>.<ext>`, fetch the server's version under the original name, and sync the conflict copy as a new file. It SHALL record the conflict in its notices.

#### Scenario: Both sides edited
- **WHEN** `plan.md` was edited on the Mac while offline and in the Explorer meanwhile
- **THEN** `plan.md` holds the Explorer's version and `plan-conflict-macbook-<date>-<time>.md` holds the Mac's, on every device

#### Scenario: Lock reached the computer too late
- **WHEN** the user changed a shared file before someone else's lock arrived and the server answers 423
- **THEN** the change is kept as a conflict copy and the original file is restored from the server

### Requirement: Changes are sent only when stable and allowed
The driver SHALL send a file only after its size and modified time stayed the same for `stable_seconds`. It SHALL skip ignored names and names starting with a dot, and SHALL not send names that break the naming rules, recording a notice that names the rule. It SHALL check the rules with the same rules package the server uses.

#### Scenario: Large copy in progress
- **WHEN** a 2 GB file is being copied into the folder
- **THEN** the driver sends nothing until the copy has finished and `stable_seconds` have passed

#### Scenario: Name not allowed
- **WHEN** the user saves `résumé.md`
- **THEN** the file stays on the computer, is not sent, and a notice says "é" is not allowed in file names

#### Scenario: Office temporary file
- **WHEN** Word creates `~$report.docx` beside `report.docx`
- **THEN** the driver never sends it

### Requirement: Transfers resume and never expose half a file
Uploads SHALL go in pieces through the resumable upload API and continue from the server's offset after a break. Downloads SHALL be written to a hidden partial file in the same folder, continued with byte ranges after a break, checked against the server's fingerprint, and moved into place in one step. Folders SHALL be created on the server before the files in them.

#### Scenario: Connection lost during upload
- **WHEN** the network drops halfway through an upload and returns
- **THEN** the driver asks the server's offset and sends only the rest

#### Scenario: Corrupt download
- **WHEN** a downloaded file's sha256 differs from `X-Fingerprint`
- **THEN** the driver discards it, leaves the existing file untouched and tries again

#### Scenario: File changed during download
- **WHEN** the local file changes after the driver decided to fetch and before the partial file is moved into place
- **THEN** the driver treats it as a conflict instead of overwriting

### Requirement: Renames and moves are sent as moves
When a file or folder disappears and an item with the same content appears in the same root within one stable wait, the driver SHALL send a move with the fingerprint last seen, so the file keeps its versions, grants, locks and history. A move between roots SHALL be sent as a delete and a new file.

#### Scenario: Rename a folder
- **WHEN** the user renames `notes/` to `notes-2026/` in `cloud_files/`
- **THEN** the server records one move of the folder, and no file is uploaded again

### Requirement: Deletes go to a trash, never erased
A local delete SHALL be sent as a delete with the fingerprint last seen. A delete on the server SHALL move the local copy to the computer's trash, or, when the computer has none, to the driver's own trash folder. The driver SHALL never erase a user file outright.

#### Scenario: Deleted in the Explorer
- **WHEN** a file is deleted in the Explorer
- **THEN** the driver moves its local copy to the computer's trash

#### Scenario: Stale delete
- **WHEN** the user deletes a file that changed on the server meanwhile and the server answers 409
- **THEN** the driver fetches the server's version back instead of losing it

### Requirement: The driver follows the server's change feed
The driver SHALL keep the event stream open, read `/changes` from its cursor when told of a change, and move its cursor only after the changes read are applied or queued. On `410` it SHALL list the tree and compare in full. It SHALL also compare in full at start, on Resume, on reconnecting, on `resync` and every `full_scan_minutes`. It SHALL reload settings on a `settings` event.

#### Scenario: Change from another device
- **WHEN** the user saves a file on the Linux machine
- **THEN** the Mac's driver fetches it within seconds of the server's change event

#### Scenario: Cursor too old
- **WHEN** a device that was off for longer than the change log is kept connects and gets 410
- **THEN** it lists every synced root and reconciles each path, losing no local change

#### Scenario: Crash after reading changes
- **WHEN** the driver stops after reading changes and before applying them
- **THEN** on restart it reads them again from the old cursor

### Requirement: Offline, Pause and Resume lose nothing
While offline the driver SHALL keep queueing local changes and SHALL send them when the connection returns, then compare in full. While paused it SHALL sync nothing in either direction. On Resume it SHALL compare in full and apply the three-fingerprint rule.

#### Scenario: Work on a plane
- **WHEN** the user edits files offline and reconnects
- **THEN** each edit is sent, and files also changed on the server get conflict copies

### Requirement: Shared-folder choices and lost access are followed safely
When the user stops syncing a shared folder, the driver SHALL first send that folder's pending changes, then move its local copy to the trash. When a shared folder stops being shared with the user, the driver SHALL move files with unsent changes to `cloud_files/Recovered/<folder>/`, record a notice, and move the rest to the trash. A newly chosen folder SHALL be downloaded.

#### Scenario: Folder turned off in the Explorer
- **WHEN** the user turns off Sync for `Projects` in the Explorer
- **THEN** every device sends its unsent changes in `Projects`, then removes its copy, and the files remain on the server

#### Scenario: Share removed with unsent work
- **WHEN** a folder stops being shared while the user has an unsent edit in it
- **THEN** that file is in `cloud_files/Recovered/` and a notice says so

### Requirement: Read-only folders and locked files are read-only on disk
The driver SHALL remove write permission from files in view-only shared folders and from files someone else has locked, and SHALL restore it when the lock ends or the level becomes edit. It SHALL act on lock events: `locked`, `extended`, `unlocked`, `expired`, `released`, `deleted`, and `ending` (shown to the holder as a notice).

#### Scenario: Colleague locks a file
- **WHEN** another user locks `shared_files/Projects/spec.md`
- **THEN** the file becomes read-only on this computer until the lock ends

#### Scenario: Lock about to end
- **WHEN** the holder's lock reaches `lock_warning_minutes` before its end
- **THEN** the holder's driver shows a notice naming the file and the end time

### Requirement: Every driver operation is logged
The driver SHALL log every sync operation, refusal, conflict and error through `CreateDefaultLogger`, and every message SHALL end with a message ID. Logs SHALL never contain the device key.

#### Scenario: Refused upload
- **WHEN** the server refuses an upload
- **THEN** the driver's log has a line with the path, the server's code and a message ID, and no key


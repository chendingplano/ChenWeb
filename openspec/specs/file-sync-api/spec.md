# file-sync-api Specification

## Purpose
The server side of the Cloud File sync service: the file index and numbered change log for user and shared roots, the change feed and event stream, resumable uploads with conflict checks, device moves, deletes and downloads, shared-folder choices, and the watcher that finds changes made directly on disk.
## Requirements
### Requirement: The server keeps a file index and a change log
The server SHALL keep, for every file and folder in the `user` and `shared` file roots, its fingerprint, size and modified time, and SHALL append every put, delete and move to a change log whose ids only grow. A change's id is the cursor.

#### Scenario: Change after an Explorer edit
- **WHEN** a user syncs an edit in the Explorer
- **THEN** the index shows the new fingerprint and the log gains one put with a higher id

### Requirement: Devices read changes since a cursor
`GET /api/v1/sync/changes?cursor=N` SHALL return, in order and in pages, the changes after N in folders the caller may see, judged by the grants at the time of the request. A cursor older than the oldest kept change SHALL get `410` so the device compares the whole tree through `GET /api/v1/sync/tree`.

#### Scenario: Offline device catches up
- **WHEN** a device that was off asks for changes since its last cursor
- **THEN** it receives every change made meanwhile in the folders it may see, and none from others

#### Scenario: Cursor too old
- **WHEN** the cursor is older than the oldest kept change
- **THEN** the server answers 410 and the device must list the tree

### Requirement: Devices are told at once through an event stream
`GET /api/v1/sync/events?cursor=N` SHALL stay open and send an event when a change is logged, a lock changes, settings change, or the caller's access or folder choice changed (`resync`), and a heartbeat at least every 30 seconds. An event SHALL carry no file content.

#### Scenario: Change announced
- **WHEN** another device uploads a file in a folder the caller syncs
- **THEN** the caller's open stream receives a change event within 5 seconds

#### Scenario: Grant removed
- **WHEN** a folder is no longer shared with the caller
- **THEN** the stream sends resync

### Requirement: Uploads are resumable and carry the base fingerprint
A device SHALL upload in pieces: begin with root, path, base fingerprint, size and sha256; append at an offset; ask the offset after a broken connection; commit. The server SHALL store the file only if the size and sha256 match, the caller may edit the path, the name is allowed, no other user holds a lock, no other file in the folder has the same name apart from capitals, and the base fingerprint equals the server's current one (empty for a new file).

#### Scenario: Resume
- **WHEN** a connection breaks halfway through a 2 GB upload and the device asks the offset
- **THEN** the server returns the bytes received and the device continues from there

#### Scenario: Server copy changed meanwhile
- **WHEN** the base fingerprint differs from the server's current fingerprint
- **THEN** commit answers 409 with the server's fingerprint and stores nothing

#### Scenario: Wrong checksum
- **WHEN** the committed bytes do not match the declared sha256
- **THEN** commit is refused and the partial upload is removed

### Requirement: Device writes make versions with the version window
A committed device upload SHALL be kept as a version. If the newest version came from the same device and was started less than `version_window_minutes` ago, it SHALL replace that version instead of adding one.

#### Scenario: Frequent saves
- **WHEN** a device uploads a file every minute for an hour
- **THEN** at most 6 versions from that device exist for it

### Requirement: Devices download files and make folders
`GET /api/v1/sync/files` SHALL return a file's bytes with its fingerprint in `X-Fingerprint` and SHALL honour byte ranges, so a broken download can continue. It SHALL refuse folders and files whose names are not allowed or ignored. `POST /api/v1/sync/folders` SHALL make a folder under the Explorer's rules and SHALL succeed when the folder is already there. An upload of a new file SHALL need its folder to exist.

#### Scenario: Continue a download
- **WHEN** a download breaks and the device asks for the rest with a range
- **THEN** the server sends the remaining bytes

#### Scenario: Folder already there
- **WHEN** a device makes a folder that another device made meanwhile
- **THEN** the server answers success and changes nothing

### Requirement: Rename, move and delete keep history and respect fingerprints
`POST /api/v1/sync/move` and `DELETE /api/v1/sync/files` SHALL apply the Explorer's rules: grants, versions and drafts follow a rename or move, and a delete goes to the file root's trash. Each request SHALL carry the fingerprint the device last saw, and the server SHALL refuse with 409 if the file has changed since.

#### Scenario: Move keeps versions
- **WHEN** a device moves `notes/a.md` to `plan/a.md`
- **THEN** the versions and grants of the file follow it and the log has one move

#### Scenario: Stale delete
- **WHEN** a device deletes a file whose server copy changed after the device last synced
- **THEN** the server answers 409 and the file stays

### Requirement: The server watches the file roots
The server SHALL watch every `user` and `shared` file root for changes made directly on disk, wait until a file's size and modified time stay the same for `stable_seconds`, then record the change like any other. It SHALL also compare disk with the index at start and every `server_scan_minutes`. A root created, or given a new folder, while the server runs SHALL be watched and compared at once, not at the next scan. Before recording a change to a file with no version of its current content, it SHALL keep the previous content as a version. A change that matches the index SHALL record nothing.

#### Scenario: Assistant writes a file
- **WHEN** a Chat assistant writes `/semos/cloud_files/notes/plan.md` directly
- **THEN** after the stable wait the file is in the log and the sync service announces it

#### Scenario: Written while the server was stopped
- **WHEN** a file changed on disk while the server was down
- **THEN** the scan at start records it

#### Scenario: Root added while the server runs
- **WHEN** an administrator adds a shared root whose folder already holds files, and a file is then written into it
- **THEN** the files already there and the new file are recorded without waiting for the next scan

### Requirement: Names that break the rules are not synced
A file or folder on disk whose name breaks the naming rules SHALL be marked "Not synced: name not allowed" with the reason, SHALL stay on the server, and SHALL NOT be offered to any device until it is renamed. Files matching the ignore list SHALL never be indexed or offered.

#### Scenario: Assistant makes a bad name
- **WHEN** an assistant creates `résumé.md`
- **THEN** it is marked not allowed, appears with that notice in the Explorer, and no device receives it

#### Scenario: Renamed
- **WHEN** a user renames it to `resume.md`
- **THEN** the mark is removed and the file is offered to devices

### Requirement: Each user chooses which shared folders sync
The server SHALL keep, per user, whether each shared folder syncs, defaulting to `shared_sync_default`. The choice SHALL apply to every device of the user, and a change SHALL send `resync`. Folders the user holds only at view level SHALL be marked read-only for devices.

#### Scenario: Choice on one computer
- **WHEN** a user stops syncing `Projects` from one device
- **THEN** the server records it for the user and every device receives resync and removes its copy after sending pending changes

#### Scenario: New share
- **WHEN** a folder is newly shared with a user and the default is `auto-sync`
- **THEN** the folder appears in that user's shared-folder list as syncing

### Requirement: Devices fetch the settings from the server
`GET /api/v1/sync/settings` SHALL return the values of `stable_seconds`, `full_scan_minutes`, `lock_default_minutes`, `lock_max_hours`, `lock_warning_minutes`, the name limits and the ignore list.

#### Scenario: Setting changed
- **WHEN** the administrator changes `stable_seconds` and restarts the server
- **THEN** devices receive a settings event and the new value

### Requirement: Every sync operation is checked, logged and answered with a code
Every refusal SHALL name the reason and end with a message ID, and every operation SHALL be logged. Access SHALL always be judged by the file service's grant rules; an administrator SHALL get no file access through the sync API.

#### Scenario: No access
- **WHEN** a device asks for a file in a folder its user may not see
- **THEN** the server answers 404 as the Explorer does


## 1. Settings and schema

- [x] 1.1 Add the new `[cloud_files]` settings with defaults and validation in `cloud_files_config.go`; tests for defaults and bad values
- [x] 1.2 Goose migration `20261206000001_create_file_sync.sql`: `kb.files`, `kb.file_changes`, `kb.file_sync_devices`, `kb.file_sync_events`, `kb.file_locks` (partial unique active index), `kb.file_sync_folder_choices`, one-time code table; no reserved-word column names
- [x] 1.3 Extend `Store` and the memory and SQL stores for the new tables; `CLOUDFILES_TEST_PG=1` tests

## 2. Index, change log and recorder

- [x] 2.1 `recordChange` (index + log + history + wake) and the idempotent fingerprint comparison
- [x] 2.2 Call it from every existing `Service` write path (upload, sync, keep-both, rename/move, delete, restore, restore-version, workspace moves)
- [x] 2.3 `GET /sync/tree` and `GET /sync/changes` with paging, per-caller grant filtering and the 410 rule; pruning job

## 3. Root watcher

- [x] 3.1 fsnotify watcher over `user` and `shared` roots with growing directory set, stable-wait debounce, ignore list
- [x] 3.2 Start and periodic reconcile scan; `capture` before recording an untracked change; log failed watches
- [x] 3.3 Not-allowed names: mark in the index, hide from devices, clear on rename; Explorer shows the notice
- [x] 3.4 Tests: assistant-style write, write while stopped, bad name, ignored file, no double announcement

## 4. Devices

- [x] 4.1 Authorize page and one-time code with PKCE challenge; token exchange; hashed key storage
- [x] 4.2 Device-key middleware building the existing `Caller` with current roles; removal ends keys and streams
- [x] 4.3 Devices list and remove endpoints; tests for reuse, expiry, wrong verifier, other user's device

## 5. Sync API

- [x] 5.1 Resumable uploads (begin, patch, head, commit, cleanup of stale pieces) with all commit checks and 409/423 answers
- [x] 5.2 Device version window (`source = device`)
- [x] 5.3 `POST /sync/move`, `DELETE /sync/files` with fingerprint checks
- [x] 5.4 Event stream (change, lock, settings, resync, heartbeat) and `resync` on grant, root and choice changes
- [x] 5.5 Shared-folder choice endpoints and `GET /sync/settings`
- [x] 5.6 Go test client and scenario tests (first sync, both sides edit, offline cursor, cut upload, removed device, grant removed)

## 6. Locks

- [x] 6.1 Lock, extend, unlock endpoints with the shared-only, edit-level and time rules
- [x] 6.2 `checkWritable` in every write path and the sync API; 423 answers; lock follows rename, ends on delete
- [x] 6.3 Expiry sweep with the notice event; locks reported to devices
- [x] 6.4 Administrator list and Force release with notification; tests including the no-file-access rule

## 7. History

- [x] 7.1 Record all event kinds (including watcher and changed-while-locked marks); daily pruning
- [x] 7.2 Per-file and per-user history endpoints with grant filtering
- [ ] 7.3 Migration `20261207000003`: `old_path`, `assistant`, `session_id`, `attribution` on `kb.file_sync_events`; kinds `create`, `rename` (same folder) vs `move`
- [ ] 7.4 File history follows renames and moves (own and folders above), through delete and restore, ending at creation; paging over the walked list
- [ ] 7.5 Log every remaining operation: Explorer view (once per 10 minutes) and download, share and unshare, version keep and unkeep, purge of trash items and pruned versions
- [ ] 7.6 Relay → file service turn activity (turn start and end with writable folders, write tool calls with paths); attribution exact, likely or unknown in watcher entries; changed-while-locked only when not the holder's session
- [ ] 7.7 Watcher: a file gone and the same content appearing in the same root within the stable wait (or one scan) is recorded as a rename or move
- [ ] 7.8 Trash: read-only content and versions of a trash item for those who may restore it

## 8. Web

- [ ] 8.1 Explorer: lock badge, Lock/Extend/Unlock in the file menu, Lock button in the editor, Not-synced notice
- [ ] 8.2 Explorer: File History dialog (names, devices, assistants, renames, "changed while locked") and Cloud Files → Devices list with Remove; read-only preview of trash items
- [ ] 8.3 Explorer: shared-folder sync switch per folder
- [ ] 8.4 System Admin locks page with Force release
- [ ] 8.5 English and Chinese messages, component IDs, `check-i18n`, svelte compiler sweep, unit tests

## 9. Wrap-up

- [ ] 9.1 Live check on the Linux dev instance with the Go test client against a real server and database: first sync, conflict, lock, watcher
- [ ] 9.2 Update the driver devdoc (what 3a built, settings table, open question answered), the Chat Explorer devdoc and the hand-off
- [ ] 9.3 Update the Cloud File Service module (version, files, configuration) with `create-reusable-module`; add a release item
- [ ] 9.4 Sync specs to `openspec/specs` at archiving

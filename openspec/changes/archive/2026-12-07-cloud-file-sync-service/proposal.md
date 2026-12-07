## Why

Step 3 of the Chat Explorer build is the Cloud File driver: a program that keeps a folder on
the user's computer in step with their SemOS files. The driver can only be built against a
server that knows how to authenticate a device, report what changed, accept resumable uploads,
detect conflicts and enforce locks. That server side (3a) is useful and testable on its own,
without any driver, so it is built first. The driver program is a separate change (3b).

## What Changes

- A **sync service** in the ChenWeb server: a file index (`kb.files`), a change log
  (`kb.file_changes`) whose id is the cursor devices use, and a **root watcher** that finds
  changes made straight on disk (Chat assistants write there without telling anyone).
- **Devices**: browser login hands the driver a one-time code, which it exchanges for a random
  per-device key (stored hashed). Explorer → Cloud Files → **Devices** lists devices and removes
  one, which stops its key at once.
- **Sync API** under `/api/v1/sync/`: changes since a cursor, a server-sent-events stream that
  announces new changes, resumable uploads carrying the base fingerprint, conflict refusal,
  rename/move, delete to the trash, and the per-user choice of which shared folders to sync.
- **Locks** on shared files (default 60 minutes, at most 24 hours, extend, five-minute notice,
  early unlock), enforced on every write path, with a System Admin page and **Force release**.
- **One activity log** (`kb.file_sync_events`, 90 days) of every operation on shared and Cloud Files: who, how
  (Explorer, device, Chat assistant and session, server), what, when and which file; a file's **History** in the
  Explorer follows it through renames and moves back to its creation. Deleted files can be viewed in the trash.
- Names that break the naming rules, made directly on disk, are marked "Not synced: name not
  allowed" and are not offered to devices until renamed.
- New `[cloud_files]` settings (stable wait, scan interval, lock times, history days, shared-sync
  default, ignore list) that devices fetch when they connect.
- A Go test client (test code only) that speaks the sync API, so the whole protocol is covered
  without the driver.

No breaking changes. Existing Explorer, version, trash and grant behaviour is unchanged except
that locks now refuse writes by other users.

## Capabilities

### New Capabilities
- `file-sync-devices`: device sign-in, device keys, the Devices list and removal.
- `file-sync-api`: file index, change log and cursor, event stream, resumable upload, conflicts,
  rename/move/delete, root watcher, ignored and not-allowed names, shared-folder sync choice,
  settings for devices.
- `file-locks`: locks on shared files, enforcement, expiry and notice, administrator release.
- `file-sync-history`: the activity log of every file operation, who made changes found on disk, history that
  follows renames; per-file and per-user views.

### Modified Capabilities
- `file-explorer-tab`: adds viewing deleted files, read-only, in the trash. (Lock button, History and Devices are
  stated in the new specs.)

## Impact

- Server: new files in `ChenWeb/server/api/cloudfiles/` (`sync_*.go`, `locks.go`, `watcher.go`),
  routes in `server/api/routes.go`, settings in `server/cmd/config/cloud_files_config.go`.
- Database: one goose migration creating `kb.files`, `kb.file_changes`, `kb.file_sync_devices`,
  `kb.file_sync_events`, `kb.file_locks`, `kb.file_sync_folder_choices`.
- Web: Explorer Lock/History/Devices, System Admin locks page; English and Chinese messages.
- Dependency: `fsnotify` (already in `ChenWeb/go.mod`).
- Reusable modules: Cloud File Service module doc/version updated; searched the catalogue and
  code, found no sync, watcher or lock module.
- Devdoc: `2026113002-devdoc-cloud-file-driver.md` is updated to say what 3a built.

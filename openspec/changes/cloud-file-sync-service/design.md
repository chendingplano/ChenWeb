## Context

Step 1 built file roots, grants, versions, drafts and the trash in `server/api/cloudfiles`. Files
live on disk under each root's folder; there is **no file index table**, only versions, drafts and
trash rows keyed by `(root_id, path)`. Chat assistants write straight to disk. Every SemOS write
already goes through `Service` (naming rules, grant checks, `capture` of an untracked on-disk
copy as a `server` version, `MovePaths` on rename). The devdoc
`2026113002-devdoc-cloud-file-driver.md` fixes the user-visible behaviour; this design fixes the
server mechanics. Owner decisions (2026-12-06): server first, server-sent events with a change
cursor, random hashed per-device key.

## Goals / Non-Goals

**Goals:** a complete server protocol a driver can be written against; correctness of conflict,
lock and grant rules enforced on the server, not trusted to the driver; everything covered by Go
tests through a test client; no change to what the Explorer already does.

**Non-Goals:** the driver program, installers, signing, tray UI (3b); placeholder/on-demand
files; phone apps; enforcing locks against an assistant's raw disk write (see Risks).

## Decisions

1. **Same package, new files.** Sync code needs `target`, `Service`, `capture`, `atomicWrite`,
   so it lives in `cloudfiles` as `sync_*.go`, `locks.go`, `watcher.go`. Alternative: a new
   package — rejected, it would force exporting half the package's internals.

2. **File index `kb.files` + change log `kb.file_changes`.** `kb.files(root_id, path, is_dir,
   fingerprint, size, mtime, not_allowed_reason, updated_at)` is the server's idea of "what is
   there". `kb.file_changes(id BIGSERIAL, root_id, path, kind put|delete|move, old_path,
   fingerprint, size, device_id, user_id, at)` is append-only; **its id is the cursor**. Each
   table's own primary key is `BIGSERIAL`, as the workspace rules allow. A device asks
   `GET /changes?cursor=N`; the server returns changes in roots the caller may see, filtered by
   grants **at read time**, so a grant change needs no rewriting. Change rows are pruned after
   `history_days`; a cursor older than the oldest row gets `410 resync`, and the device compares
   the whole tree via `GET /tree?root=&prefix=`.

3. **Every writer goes through one recorder.** `recordChange(...)` updates `kb.files`, appends
   to `kb.file_changes`, writes a history event and wakes the event stream. Called from the
   existing `Service` paths (upload, sync, rename, delete, restore, restore-version, workspace
   moves), from the sync API, and from the watcher. Idempotent: the watcher fingerprints the
   file and does nothing when it equals `kb.files`, so SemOS's own writes (already recorded) are
   not announced twice and no suppression list is needed.

4. **Root watcher.** One `fsnotify` watcher per file root of kinds `user` and `shared` (not
   workspaces or host roots: those are not synced). fsnotify is not recursive, so the watcher
   adds directories as they appear. Events feed a per-path debounce implementing the **stable
   wait** (size and mtime unchanged for `stable_seconds`). At start, and every
   `server_scan_minutes`, a reconcile scan compares disk to `kb.files` (catches missed events,
   inotify limits, changes while the server was down). Names failing `names.go` rules are stored
   with `not_allowed_reason` and are never put in the change log for devices. Ignored patterns are
   skipped. Before recording an untracked change the watcher calls `capture` so the previous disk
   content is kept as a version.

5. **Devices and keys.** The driver opens `/sync/authorize?port=P&state=S&challenge=C` in the
   browser; the logged-in user approves; the server redirects to `http://127.0.0.1:P/…?code=X`
   (one-time, 5 minutes, hashed in DB, PKCE challenge). `POST /sync/token {code, verifier,
   device_name, os}` returns `sfk_<32 random bytes>`; the server stores `sha256` only in
   `kb.file_sync_devices` with last-seen time. Sync routes use their own middleware that resolves
   the key to a user, loads their roles (as `harnessfrontend/walls.go` does from Kratos) and
   builds the existing `Caller`, so all access checks are the Explorer's. Removing a device
   deletes the row; the next request gets 401. Alternative (long-lived JWT) rejected: revocation
   would need a deny-list.

6. **Change announcements: server-sent events.** `GET /sync/events?cursor=N` streams
   `change` (just the new maximum cursor, not content), `lock`, `resync`, `settings` and a
   heartbeat every 25 s. Devices then call `/changes`. Plain HTTP, works behind Caddy and over
   http. Grant, root or folder-choice changes emit `resync` to the affected users.

7. **Resumable upload.** `POST /sync/uploads {root, path, base_fingerprint, size, sha256}` →
   `{upload_id, offset:0}`; `PATCH /sync/uploads/:id` with `Upload-Offset` appends a piece;
   `HEAD` returns the offset; `POST /sync/uploads/:id/commit` verifies size and sha256, then
   under the existing per-file lock (`Service.lock`) checks name rules, write level, **lock held
   by another user**, case-insensitive name clash, and **base fingerprint = `kb.files`
   fingerprint** (new file: base empty and path absent). Mismatch → `409 conflict` with the
   server's fingerprint, nothing stored; the driver keeps its copy as a conflict copy. Pieces
   sit in `<store_dir>/uploads/` and are removed on commit or after 24 h.

8. **Versions from devices.** Version `source` is `device` with the device id. The existing
   window rule applies: the newest version from the same device started within
   `version_window_minutes` is replaced instead of adding another.

9. **Rename, move, delete.** `POST /sync/move {root, from, to}` and `DELETE /sync/files`
   reuse `Service.Rename` / `Delete` logic (grants, versions and drafts follow a rename; delete
   goes to the trash). They carry the fingerprint the device last saw so a stale move/delete of
   a changed file is refused with 409 rather than discarding a newer change.

9a. **Downloads and folders** (added while building group 5). `GET /sync/files?space=&root=&path=`
   serves the bytes through `http.ServeContent` (ranges) with `X-Fingerprint`, taken from `kb.files`
   when size and modified time match the disk, else computed. `POST /sync/folders` makes a folder,
   succeeding when it exists. A new file's folder must exist, so a driver sends folders first.
   Version rows gain `device_id` (migration `20261207000001`) for the device window. The change feed
   is not filtered by folder choices; the driver skips folders the user does not sync.

10. **Locks.** `kb.file_locks(id, root_id, path, holder, expires_at, created_at, released_at,
    released_by)` with a partial unique index on `(root_id, path)` where `released_at IS NULL`.
    Only `shared` roots; a lock is refused unless the caller holds edit. A single helper
    `checkWritable(c, t)` is added to every write path of `Service` and to the sync API: another
    user's lock → `423 locked` naming holder and end time. A lock on a folder is not offered in
    v1 (files only). Expiry is checked on read (`expires_at < now` = no lock) and swept every
    minute to emit the five-minute notice and the end event. Force release is administrator-only
    and gives no file access. Extension counts from the moment of extending, capped at 24 h from
    then.

11. **Shared-folder sync choice.** `kb.file_sync_folder_choices(user_id, root_id, path, sync)`
    plus `shared_sync_default`. `GET /sync/shared-folders` returns each shared folder the user may
    see, its level and whether it syncs; `PUT` changes it and emits `resync`. Choice is per user,
    not per device.

11a. **History** (as built in group 7). `kb.file_sync_events` rows have a kind (`send`, `fetch`, `move`,
    `delete`, `restore`, `conflict`, `refused`, `lock`, `extend`, `unlock`, `force_release`, `sign_in`,
    `device_removed`) and a source (`device`, `explorer`, `watcher`, `server`). A restore from the
    trash or of an older version is `restore`, not `send`; an Explorer save refused because the file
    changed meanwhile is a `conflict`. Column `locked_by` (migration `20261207000002`) holds the lock
    holder when the file watch found a file changed, or deleted, while it was locked: the watch cannot
    tell who wrote, so every change it finds on a locked file is marked. A delete the watch finds also
    ends the item's locks, as a delete through the file service does. Endpoints, newest first, paged
    with `before` (an event id) and `limit` (default 100, at most 500), answering `{events, next_before}`:
    `GET /files/history/file?space=&root=&path=` and `GET /sync/history/file?…` (a file or folder the
    caller may see, every user's events; not visible → 404, administrators included; the item need
    not exist any more; workspace and host roots have no history), and `GET /files/history/mine` and
    `GET /sync/history/mine` (the caller's own events from every device and the Explorer, their
    sign-ins and device removals and what happened to their locks, shown even where their access has
    since ended). An event names its device only to the device's owner. Pruning after `history_days`
    runs in the hourly cleanup. A file's history does not follow it across a rename: events before
    the rename stay under the old path (the `move` event says where it came from).

12. **Settings.** Added to `[cloud_files]` (`cloud_files_config.go`), served to devices by
    `GET /sync/settings` and announced by `settings` events after a restart. New: `shared_sync_default`,
    `stable_seconds`, `full_scan_minutes`, `server_scan_minutes`, `lock_default_minutes`,
    `lock_max_hours`, `lock_warning_minutes`, `history_days`, `ignore`.

13. **Testing without a driver.** A `syncclient` helper in test code speaks the sync API against
    `httptest`, with a fake clock. Scenarios: first sync, edit both sides, offline cursor, resume
    after a cut upload, lock refusal from Explorer and from a device, expired lock, removed
    device, assistant-style disk write found by the watcher, bad name marked not allowed, grant
    removed. SQL store tests behind `CLOUDFILES_TEST_PG=1` as in step 1.

14. **Cross-cutting rules.** Every operation logged via `CreateDefaultLogger`; every message ends
    with `(MID-yyyymmdd-ss)`; schema through one goose migration; Explorer text through Paraglide
    (English and Chinese); component IDs on new UI; module doc updated with
    `create-reusable-module`.

## Risks / Trade-offs

- **Assistants write raw to disk, so a lock cannot stop them.** → v1: guidance names locked
  files as read-only; the watcher records an assistant's write to a locked file as an ordinary
  version and flags it in history ("changed while locked"). Real enforcement would need a
  read-only mount of the file in walled sessions; deferred.
- **inotify limits on very large trees** → the reconcile scan is the safety net; log when adding a
  watch fails.
- **Change log growth** → pruned by `history_days`; stale cursors fall back to a full tree
  compare.
- **Clock skew between device and server** → the server never trusts device times; only
  fingerprints and the server clock decide.
- **Key theft** → keys are shown once, stored hashed, revocable in the Devices list; transport is
  https in production (the dev site is plain http, so the key is exposed there; documented).
- **Large first download load** → the tree and changes endpoints page (`limit`, `next`).

## Open Questions

- Whether the Explorer should show locks on folders' children inline (a badge) in v1 or only in
  the file menu; proposed: badge on the row, no folder locks.

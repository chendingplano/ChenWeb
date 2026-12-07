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

11a. **One activity log** (decided 2026-12-07; the sync history is this log). `kb.file_sync_events` logs every
    operation on files and folders in user and shared roots: who (`user_id`), how (`source`: `explorer`,
    `device` with `device_id`, `assistant` with `assistant` and `session_id`, `admin`, `server`, or
    `watcher` when the writer is not known), what (`kind`), when, which file (`path`, `old_path` for a
    rename or move) and why (`reason`, for refusals and conflicts). Kinds: `create`, `send` (content
    changed), `view`, `download`, `fetch`, `rename` (same folder), `move` (another folder), `delete` (to
    the trash), `restore` (from the trash or an older version), `purge` (trash emptied, or old versions
    pruned, with the count), `keep` and `unkeep` (a version), `share` and `unshare` (a grant added,
    changed or removed), `lock`, `extend`, `unlock`, `force_release`, `conflict`, `refused`, `sign_in`,
    `device_removed`. Views by the same user of the same file within 10 minutes are logged once (kept in
    memory; a restart may log one more). The log is kept `history_days` (90), longer than the trash and
    versions (30 days each), so a purged file's history can still be read. Workspace and host roots are
    not logged: they are a user's or an administrator's own working folders, not shared files.
    The server's application log keeps its own lines for every operation, as before; this table is the
    record users and administrators read.

11b. **Who made a change the watch found.** Assistants write straight to disk, so the relay tells the
    file service what each Chat turn is doing: at turn start and end (user, assistant, session, and the
    folders it can write: the user's Cloud Files folder and shared folders granted at edit level), and
    each `tool_use` that names a file in a write tool (Claude Code `Write`, `Edit`, `MultiEdit`,
    `NotebookEdit`; Codex file changes; Pi `write` and `edit`). Kept in memory for a few minutes. When
    the watch records a change at a path: a write tool call on that path within `stable_seconds` + 60 s
    → `source = assistant`, `attribution = exact`; else exactly one session whose turn was running (or
    ended within that window) and could write the folder → `attribution = likely`; else
    `source = watcher`, `attribution = unknown`, and `reason` names the candidate sessions, if any (none:
    the change came from outside SemOS, such as someone on the server machine). A shell command's
    writes are at best `likely`. "Changed while locked" (`locked_by`) is set when the file was locked
    and the change is not attributed to the holder's own session. Columns `assistant`, `session_id`,
    `attribution` and `old_path` are added by migration `20261207000003`.

11c. **A file's history follows the file.** The history of a path is built backwards from the newest
    entry: entries at the path are taken; a `rename` or `move` into it switches to its `old_path` for
    older entries; a `rename` or `move` of a folder above it is shown and switches the folder part of
    the path; a `delete` followed by a `restore` carries on; a `create` (a path that was not in the
    index, not a restore) ends the walk. So a new file at a reused path starts its own history. Paging
    is over the walked list. A rename on disk found by the watch (a file gone and one with the same
    fingerprint and size appearing in the same root within the stable wait, or in one reconcile scan)
    is recorded as a rename or move, like the driver's own rename detection, so versions, grants,
    locks and history follow it.

11d. **History endpoints.** Newest first, paged with `before` (an entry id) and `limit` (default 100,
    at most 500), answering `{events, next_before}`: `GET /files/history/file?space=&root=&path=` and
    `GET /sync/history/file?…` (every entry on a file the caller may see, following it as 11c says; not
    visible → 404, administrators included; a deleted file's history can still be read; workspace and
    host roots answer an empty list), and `GET /files/history/mine` and `GET /sync/history/mine` (every
    entry naming the caller as the one who acted or as the lock holder affected, wherever it was). An
    entry names its device only to the device's owner.

11e. **Deleted files can be viewed.** A file in the trash can be previewed read-only, and its versions
    read, by those who may restore it (`GET /files/trash/:id/content`, and the versions of a trash item),
    until the cleanup removes it for good. Versions are immutable: each is stored by its fingerprint;
    restoring one writes a new version. Versions are pruned after `version_days` (30) or beyond
    `version_max` per file, except versions marked kept and each file's newest version.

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
  version and flags it in history ("changed while locked"), naming the session when it can (11b).
  Real enforcement would need a read-only mount of the file in walled sessions; deferred.
- **Attribution from turns can be wrong.** A shell command's writes are matched only by time and
  folder (`likely`), and two sessions writing the same folder at once leave the writer unknown. The
  entry says how sure it is; it never claims `exact` without a write tool call on that path.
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

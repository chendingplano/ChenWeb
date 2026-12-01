## 1. Database and settings

- [x] 1.1 Goose migration: `kb.file_root_dirs`, `kb.cloud_file_users`, `kb.file_access_controls`, `kb.file_drafts`, `kb.file_versions`, `kb.file_trash_items`, with Down section; dry-run inside `BEGIN … ROLLBACK`
- [x] 1.2 `[explorer]` and `[cloud_files]` sections in `server/cmd/config` with defaults and getters; document them in `config.toml`

## 2. File service core (`server/api/cloudfiles`)

- [x] 2.1 Naming rules (characters, dots, reserved names, lengths, case-insensitive uniqueness) with table tests
- [x] 2.2 Location resolution (space, root, path → disk path; `..`, absolute, empty and dot components; symlink containment; hide patterns) with tests
- [x] 2.3 Access levels from grants (cloud ownership; user and role principals; folder, direct files, subfolders; highest level; topmost shared entries) with tests
- [x] 2.4 Store: file roots, cloud user folders, grants, drafts, versions, trash (SQL), with an interface for tests
- [x] 2.5 Atomic write, per-file write lock, fingerprint; version capture-before-write and the version window; version blobs by fingerprint
- [x] 2.6 Operations: list, text, raw/download, new folder, new file, upload (with replace), rename (moving versions, drafts, grants), delete to trash, trash list, restore
- [x] 2.7 Drafts and sync: get/save/discard draft with `editor_id` and take-over; sync with base fingerprint, replace and keep-both; beacon sync
- [x] 2.8 Versions API: list, content, restore, keep
- [x] 2.9 Previews: Office → PDF with LibreOffice (timeout, two at a time, cache by fingerprint); Typst → PDF with the compile limit and error parsing; draft Typst preview
- [x] 2.10 Grants API for *own* holders (list, add, remove, last-owner guard) and the narrow user search
- [x] 2.11 Assistant path function and `check-paths`
- [x] 2.12 File root administration API (admin only; folder checks; first owner grant; one user root for new users)
- [x] 2.13 Hourly cleanup of trash, versions and unreferenced blobs
- [x] 2.14 Handler tests: auth (401/403), refusals with message IDs, cloud privacy, administrator without access, rename/delete/restore, sync conflict paths
- [x] 2.15 Register routes in `server/api/routes.go`; start cleanup

## 3. Explorer frontend

- [x] 3.1 Add CodeMirror 6 dependencies; `code-view.ts` (language by extension, read-only mode)
- [x] 3.2 `explorer-api.ts` and `doc-lines.ts` with unit tests for numbering, repeats and path extraction
- [x] 3.3 `explorer-tab.svelte`: toolbar (Back, Up, path bar, filter, Refresh, Attach (n)), top level, listing with sort, selection, chips, keys, upload by drag, new folder/file, rename, delete, trash view
- [x] 3.4 `file-preview.svelte`: text, Markdown, PDF, Office, Typst errors, images, no preview
- [x] 3.5 `file-editor.svelte`: drafts, Sync Changes, Discard, Edit here, resume notice, conflict choices with Compare, JSON check, Markdown/Typst preview, beacon on tab close
- [x] 3.6 `file-window.svelte`, `share-dialog.svelte`, `versions-dialog.svelte` with `movableDialog`
- [x] 3.7 Chat page: Explorer tab, "Photos and files" opens it, attach into the draft, drag onto the message box, reload at turn end, send-time check with Sync and send / Send anyway; page-tab store state
- [x] 3.8 File roots admin page (`sysadmin-file-roots`) in nav-rail and content-panel
- [x] 3.9 Messages in `en.json` and `zh-cn.json`; `bun run check` passes; text selection allowed

## 4. Verify, document, register

- [x] 4.1 `go test` for the package and `go vet`; `bun run check`, unit tests, svelte compiler warning sweep
- [x] 4.2 Exercise the Explorer in a browser: browse, preview each kind, edit and sync, conflict, versions, rename, delete, restore, upload, share, attach. Done so far without a browser: the SQL store against the real database (`CLOUDFILES_TEST_PG=1`), real LibreOffice and Typst conversions, and an HTTP contract test with the browser's request shapes. Browser check done by the owner on 2026-12-01, briefly (browse, create, edit and sync, upload, PDF preview, rename and delete); it found and fixed three bugs (editor crash over plain http, PDF preview reload loop, Work in selection). Not yet tried in a browser: Office and Typst previews, edit conflicts, versions restore, share, drag onto the message box
- [x] 4.3 Update the devdoc (storage folder, compile limit, assistant paths in step 1, what was built); the Chat devdoc covers providers only and needs no change
- [x] 4.4 Register the file service as a reusable module with `create-reusable-module`; run the catalogue check (Cloud File Service `20261130-01`, new capability `file-storage`)
- [x] 4.5 Add the release item (pending item 145, added at the merge on the build machine)

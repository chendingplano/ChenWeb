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

- [ ] 3.1 Add CodeMirror 6 dependencies; `code-view.ts` (language by extension, read-only mode)
- [ ] 3.2 `explorer-api.ts` and `doc-lines.ts` with unit tests for numbering, repeats and path extraction
- [ ] 3.3 `explorer-tab.svelte`: toolbar (Back, Up, path bar, filter, Refresh, Attach (n)), top level, listing with sort, selection, chips, keys, upload by drag, new folder/file, rename, delete, trash view
- [ ] 3.4 `file-preview.svelte`: text, Markdown, PDF, Office, Typst errors, images, no preview
- [ ] 3.5 `file-editor.svelte`: drafts, Sync Changes, Discard, Edit here, resume notice, conflict choices with Compare, JSON check, Markdown/Typst preview, beacon on tab close
- [ ] 3.6 `file-window.svelte`, `share-dialog.svelte`, `versions-dialog.svelte` with `movableDialog`
- [ ] 3.7 Chat page: Explorer tab, "Photos and files" opens it, attach into the draft, drag onto the message box, reload at turn end, send-time check with Sync and send / Send anyway; page-tab store state
- [ ] 3.8 File roots admin page (`sysadmin-file-roots`) in nav-rail and content-panel
- [ ] 3.9 Messages in `en.json` and `zh-cn.json`; `bun run check` passes; text selection allowed

## 4. Verify, document, register

- [ ] 4.1 `go test` for the package and `go vet`; `bun run check`, unit tests, svelte compiler warning sweep
- [ ] 4.2 Run the server in this workspace on spare ports and exercise the Explorer in a browser: browse, preview each kind, edit and sync, conflict, versions, rename, delete, restore, upload, share, attach
- [ ] 4.3 Update the devdoc (storage folder, compile limit, assistant paths in step 1, what was built) and the related Chat devdoc
- [ ] 4.4 Register the file service as a reusable module with `create-reusable-module`; run the catalogue check
- [ ] 4.5 Add the release item

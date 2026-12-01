## Context

The Chat page (`web/src/lib/components/shared-ui/chatter-01.svelte`) has a control panel with
three tabs: Dialog, Context and Settings. The coding assistants it fronts (Claude Code, Codex,
DeepSeek Harness, Pi) run on the server, today unwalled, in one fixed folder per gateway, and the
harness routes are admin-only. Nothing in ChenWeb lets a user browse arbitrary server folders,
keep private files, share them, or point an assistant at them.

The plain-language design is devdoc `2026113001-devdoc-chat-file-explorer.md`; this change is its
build step 1. Later steps add walled-off workspaces (step 2), the sync service, Cloud File driver
and locks (step 3), and code workspaces (step 4). Choices here keep those steps possible without
rework: files are addressed by root and relative path, the assistant path of a file comes from
one server function, and versions record their source.

Users come from Kratos (`auth.KratosListAllIdentities`); the request user is
`EchoFactory.NewFromEcho(c, loc).IsAuthenticated()` with `UserId` and `Roles`. Configuration is
`config.toml` merged with `config.local.toml` into `appconfig.AppConfig` (viper, `mapstructure`).

## Goals / Non-Goals

**Goals:**

- File roots (user, shared), each user's Cloud Files folder, grants to users and roles.
- An Explorer tab that browses, previews, edits (with drafts), versions, renames, deletes to
  trash, restores, uploads, downloads, shares and attaches files.
- Every access decision on the server; no administrator bypass.
- Safe file handling: no path escape, atomic writes, nothing destroyed at once.

**Non-Goals:**

- Locks, the Cloud File driver, the sync service and its change watching (step 3).
- Workspaces, walled-off sessions, the session prompts (step 2). Until then `docN` lines carry
  real server paths.
- User groups (grants accept the principal kind later; only `user` and `role` are allowed now).
- Move and copy between folders, search across folders, live updates, non-UTF-8 text editing.

## Decisions

### Addressing files: a location is a space, a root and a relative path

Every API call names a location: `space` = `cloud` | `shared`, `root` = the file root ID (shared
only; `0` for cloud), and `path`, relative, `/`-separated, empty for the top. The server turns it
into a disk path:

- cloud: `<user root folder>/<user ID>/<path>`, where the user root is the one recorded for the
  user in `kb.cloud_file_users` (made on first use from the root marked for new users);
- shared: `<shared root folder>/<path>`.

`Resolve` cleans the path, refuses `..`, absolute paths, empty components and any component
starting with a dot, then evaluates symlinks and refuses a result outside the base folder. The
user ID prefix of cloud paths never reaches the browser, so the browser cannot name another
user's folder at all.

*Alternative considered:* absolute server paths in the API. Rejected: it exposes the server layout
and makes every check a prefix test that is easy to get wrong.

Raw file bytes use a path-style route, `/api/v1/files/raw/:space/:root/*`, so that the Markdown
viewer's `imageBaseUrl` can resolve relative image links (`img/a.png`) by plain URL joining.

### Access is one pure function over grants

`Level(user, location, grants) → none | view | edit | own`:

- cloud: `own` for the folder's user; `none` for everyone else, administrators included;
- shared: the highest level among grants whose principal matches (`user` = user ID; `role` = a role
  that `pageconfighandler.RoleAllowed` accepts against the configured valid roles) and that cover
  the location. A grant on path G covers: G itself; the files directly in G (not subfolders); and,
  with `include_subfolders`, everything below G. A grant on a file covers that file.

Listing a shared folder shows only items the user's grants cover. The Shared Files top level
lists the topmost covered grant paths, each under its own name; a grant inside another covered
grant's subtree is not listed separately. *Own* is needed to read or change grants.

*Alternative considered:* inherited permissions computed at write time. Rejected: grants change
rarely and are few per user; evaluating at read time keeps rename and delete simple.

### Storage folder for trash and versions

`[cloud_files].store_dir` names one folder, outside every file root, holding `<root id>/trash/`
and `<root id>/versions/`. The server refuses to start the file service if it is unset or lies
inside a file root, and administrators cannot add a root that contains it. Keeping trash and
versions outside the roots means an assistant given a whole root (step 2) never sees them.

*Alternative considered:* a sibling folder next to each root (as the devdoc first said). Rejected:
it needs write access to each root's parent and spreads system data across disks; the devdoc is
updated to match.

### Fingerprints, atomic writes, per-file serialisation

A fingerprint is the SHA-256 of the content, hex. Writes go to a hidden temporary file in the
target folder and are renamed into place. Each `(root, disk path)` write is serialised by an
in-process lock, so two syncs of one file cannot interleave. The server keeps line endings as
sent; the editor sends them as the file had them.

### Drafts in the database

`kb.file_drafts` holds one row per `(user_id, file_root_dir_id, path)`: text (at most
`edit_max_mb`), the fingerprint the draft began from, an `editor_id` (random per editor window)
and `updated_at`. Saving with another window's `editor_id` is refused unless the request says
`take_over`; that is **Edit here**. Drafts are invisible to everyone but their user.

Closing a tab sends `navigator.sendBeacon` to `POST /files/draft/sync` with the location and, when
it fits in 60 KB, the latest text. The app uses cookie sessions and no CSRF header, so the beacon
authenticates. If the sync would conflict, the draft stays and nothing is written.

### Versions: stored by fingerprint, captured before every write

`kb.file_versions` rows hold `file_root_dir_id`, `path`, `fingerprint`, `size`, `source`
(`explorer`, `upload`, `restore`, `server`), `user_id`, `created_at`, `kept`. Content lives in
`versions/<fp[0:2]>/<fp>`, written once per fingerprint.

Before any write the server compares the file on disk with the newest version. If they differ,
or there is no version, the disk content is stored first as a `server` version: a change an
assistant made directly, or the original content of a file never versioned. A `server` version
replaces the newest version instead of adding one when that version is also `server` and began
less than `version_window_minutes` ago. Explorer syncs, uploads and restores always add one.
So **Replace** never loses the other change.

Rename moves the `path` of versions, drafts and grants (and their subtree for a folder). Delete
leaves them keyed by path: restoring puts the item back at the same path, where they match again.

### Trash

Delete moves the item to `trash/<trash id>/<name>` and inserts a `kb.file_trash_items` row (root,
original path, kind, size, deleted_by, deleted_at); the folder name is the row's own primary key.
A user's Trash lists items from their Cloud Files and items whose original folder they may now
edit. Restore moves the item back if the place is free, else refuses.

### Previews

- Text: `GET /files/text` returns JSON with the text (first `preview_max_mb`, or last for `.log`),
  whether it was cut, the size and fingerprint. Unknown extensions are text when their first 8 KB
  hold valid UTF-8 without NUL bytes.
- Raw: served with `X-Content-Type-Options: nosniff` and a `Content-Security-Policy: sandbox`
  that blocks scripts, so HTML and SVG never run. Downloads add `Content-Disposition: attachment`.
- Office: `soffice --headless --convert-to pdf` on a copy in a temporary folder, with a temporary
  LibreOffice profile per run, under `convert_timeout_seconds`, at most two at once. The PDF is
  cached in `preview_dir` by fingerprint.
- Typst: `typst compile --root <limit> --diagnostic-format short`, for each request (not cached,
  because a document's included files can change without its own fingerprint changing). The limit is the user's own
  Cloud Files folder, or the topmost shared folder the user's grant covers, so a document cannot
  pull in files its reader may not see. Errors come back as file, line and message. A draft is
  compiled from a hidden temporary file beside the original, removed straight after.
- The browser shows PDFs with the shared PDF viewer, given the PDF URL and a numeric key derived
  from it (the viewer reloads when the key changes and fetches nothing else when there are no
  table references).

### Assistant paths and the send-time check

Each listed item carries `assistant_path`, computed by one server function. In this step it is
the item's real path on the server, because the assistants are unwalled and admin-only. Step 2
changes that function to `/semos/...` session paths. `POST /files/check-paths` takes the paths of
a message's `docN` lines; each path inside a file root must exist and be visible to the user, or
the line is named in the refusal. Paths outside every file root are not judged here: the
assistant may still be able to read them (for example the development workspace).

### Frontend structure

`web/src/lib/components/shared-ui/file-explorer/`:

- `explorer-api.ts`: typed client for `/api/v1/files`;
- `doc-lines.ts`: pure functions to find the highest `docN`, append lines without repeats and
  extract paths for the send-time check (unit tested);
- `explorer-tab.svelte`: toolbar, top level, list, preview area, selection chips, trash view;
- `file-preview.svelte`: preview by kind;
- `file-editor.svelte` and `code-view.ts`: CodeMirror 6 setup (language by extension, read-only
  mode for text previews), drafts, Sync Changes, conflict choices;
- `file-window.svelte`: the **Open in window** view in a native dialog with `movableDialog`;
- `share-dialog.svelte`, `versions-dialog.svelte`.

The Chat page adds the `explorer` tab, opens it from "Photos and files", inserts attach lines into
the draft, and calls the send-time check before sending. The page-tab store saves the Explorer's
location and preview size per tab.

The file roots page is `home3/file-roots-admin-view.svelte`, registered as
`sysadmin-file-roots` in `nav-rail.svelte` and `content-panel.svelte`, calling admin-only routes.

### Messages and logging

Every error and status message ends with `(MID-20261130-ss)`. Each handler logs through a
`CreateDefaultLogger` logger; each change logs user, location and action, and each refusal logs
its reason.

## Reused modules

| Module | How |
|---|---|
| Markdown Viewer (`20261109-01`) | Markdown preview and the editor's live preview, with `imageBaseUrl` pointing at the raw route of the file's folder. Unchanged. |
| PDF View Window's shared PDF viewer (`20261114-06`) | PDF, Office and Typst previews. Reused unchanged by passing a numeric key per URL; the devdoc's "Extend" turned out unnecessary. |
| Movable Dialog (`20261120-01`) | The **Open in window** view, Share and Versions dialogs: anchored beside the trigger, movable and resizable. |
| Role Access Check (`20261128-03`) | Role grants: `RoleAllowed([grant role], user.Roles, validRoles)`. |
| Chip Picker (`20261128-02`) | Choosing roles in the Share dialog. |
| Document Builder (`20261109-02`) | Its rules (no `..`, no hidden items, symlink containment) are reapplied; its code serves only registered documents by number, so it is not called. |

Built new, with the reason: the file service (nothing browses or changes arbitrary folders); the
file list (nothing browses files); the code editor (the project has none; CodeMirror 6 is added);
Office conversion (nothing converts Office files); drafts and versions (nothing keeps them); the
user search for the Share dialog (the System Admin user list is admin-only and returns whole
identities, so a narrow search returning ID, name and email for owners of shared folders is added).

## Risks / Trade-offs

- [Symlinks or races that escape a root] → resolve and check containment on every request, after
  symlink evaluation; refuse dot components; temporary files are hidden and removed.
- [Large folders] → listing returns the first 1,000 items with a note.
- [LibreOffice hangs or is missing] → timeout, two at a time, "No preview" when `office_converter`
  cannot run.
- [Beacon lost on tab close] → the draft stays and is offered on next open.
- [Real server paths in `docN` lines expose the layout to the user] → only until step 2; the
  harness routes that consume them are admin-only.
- [Disk changes that bypass SemOS have no history until the next SemOS write] → the capture-before-
  write rule keeps the overwritten content; the sync service (step 3) will capture them as they
  happen.
- [Version store grows] → hourly cleanup of trash and versions; unreferenced blobs are deleted.

## Migration Plan

1. The goose migration creates the six tables; it has no data to move.
2. Set `[cloud_files].store_dir` (and `[explorer].preview_dir`, `office_converter` on a Mac) in
   `config.local.toml`; restart.
3. An administrator adds a user root marked for new users, and shared roots with first owners.
4. Rollback: the feature is new; drop the tables with the migration's Down section. Files on disk
   are untouched.

## Open Questions

None blocking. The devdoc's statement that trash and versions sit "next to the file root" is
updated to the single storage folder.

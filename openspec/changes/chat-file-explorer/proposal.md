## Why

People using the Chat page have no way to see, read, edit or point an assistant at files on the
server. They type paths by hand and cannot check them. This change is step 1 of the Chat Explorer
design (devdoc `KnowledgeStore/doc-repo/devdocs/202611/2026113001-devdoc-chat-file-explorer.md`):
private Cloud Files per user, shared folders with grants, and an Explorer tab that browses,
previews, edits and attaches them. Later steps (walled-off workspaces, the Cloud File driver and
locks, code workspaces) build on the file roots, grants, drafts and versions added here.

## What Changes

- **File roots.** Administrators add folders on the server as file roots of kind `user` (one
  private folder per user, the user's Cloud Files) or `shared`. A shared root is added with its
  first owner. A system administration page manages them. Administrators get no access to files.
- **Grants.** Owners of shared folders and files give *view*, *edit* or *own* grants to users and
  roles, on a folder (with or without its subfolders) or a file. User groups are not part of this
  step; the grant table accepts them later.
- **Explorer tab** in the Chat page's control panel: a top level with Cloud Files, Shared Files and
  Trash; folder listing with sort and filter; preview of text, Markdown, PDF, Office (through
  LibreOffice), Typst (compiled to PDF) and images; an **Open in window** view; new file and
  folder, upload, download, rename, delete to trash and restore; a Share dialog for *own* holders.
- **Editing with drafts.** A plain text editor (CodeMirror, a new dependency). Typing saves a
  private draft on the server; **Sync Changes**, or closing the file or tab, writes it to the file.
  Drafts survive a closed browser and can be resumed on any computer. Changes made meanwhile by
  others are detected by fingerprint and offer Compare, Keep both or Replace.
- **Versions.** Each sync and upload keeps a version; a change found on disk that no version holds
  is kept as a version first. Users list, open, download, restore and keep versions. Versions are
  removed after 30 days or beyond 100 per file, except kept ones and the newest.
- **Naming rules** for every name made or changed through SemOS: case-insensitive uniqueness,
  allowed characters (Latin letters, digits, Chinese characters and punctuation, space, `- _ . ( )`),
  no leading dot, no trailing dot or space, no Windows reserved names, at most 80 characters per
  name and 200 per path.
- **Attach.** Selected items are added to the message box as `docN: <path>` lines, numbered on
  from the highest `docN` already there, without repeats. Until walled-off sessions exist (step 2)
  the path is the file's real path on the server, which the assistants can open today. The
  Attach menu's "Photos and files" item opens the Explorer tab. Before a message is sent, its
  `docN` lines are checked; a missing or forbidden path stops the send and is named.
- New settings: `[explorer]` and `[cloud_files]` sections in `config.toml` / `config.local.toml`.

## Capabilities

### New Capabilities

- `file-roots`: file roots of kind user and shared, each user's Cloud Files folder, the storage
  folder for trash and versions, and the administration page.
- `file-grants`: who may see and change which files: owners of Cloud Files, grants on shared
  folders and files to users and roles, levels, subfolder coverage, and the Share dialog.
- `file-naming-rules`: the rules every new or changed file or folder name must follow.
- `file-explorer-tab`: the Explorer tab: top level, listing, preview, new, upload, download,
  rename, delete, trash and restore, selection and attach, the send-time `docN` check, and the
  remembered state.
- `file-drafts-versions`: drafts, Sync Changes, conflict handling, versions and their retention.

### Modified Capabilities

None. No existing spec covers the Chat page or files.

## Impact

- **Database (goose migration, project DB):** `kb.file_root_dirs`, `kb.cloud_file_users`,
  `kb.file_access_controls`, `kb.file_drafts`, `kb.file_versions`, `kb.file_trash_items`. Every row uses
  only its own primary key; no other IDs are needed, so the shared ID manager is not used.
- **Server:** a new package `server/api/cloudfiles` (file service, access rules, naming rules,
  drafts, versions, trash, previews, grants, file root administration) registered under
  `/api/v1/files` and `/api/v1/system-admin/file-roots`; new config sections in
  `server/cmd/config`. Calls LibreOffice (`soffice`) and `typst` as external programs.
- **Web:** a new component folder `web/src/lib/components/shared-ui/file-explorer/`; the Chat page
  `chatter-01.svelte` gets the fourth tab, the Attach menu wiring and the send-time check; the
  saved tab state in `web/src/lib/page-tabs/page-tab-store.ts` gets the Explorer's state; a new
  System Admin page for file roots; messages in both `web/messages/*.json`.
- **Dependencies:** CodeMirror 6 (`codemirror`, `@codemirror/language-data`,
  `@codemirror/lang-markdown`).
- **Reusable modules** (searched for file browsing, preview, PDF, Markdown, Office, Typst, editors,
  upload, user and role pickers, role checks, dialogs):
  - Reused: Markdown Viewer (`20261109-01`), PDF View Window's shared PDF viewer (`20261114-06`;
    it loads a plain address when given a numeric key and no table references, so it is reused
    unchanged), Movable Dialog (`20261120-01`), Role Access Check (`20261128-03`), Chip Picker
    (`20261128-02`) for roles in the Share dialog.
  - Rules reused from Document Builder (`20261109-02`): path checks and hidden items.
  - Nothing fit for a file service, file list, code editor, Office conversion, drafts, versions or
    a user search; these are built new, and the file service is registered as a reusable module.
- **Not in this change:** locks, the Cloud File driver and sync service, workspaces and walled-off
  sessions, user groups, the version rule for computers and assistants (there are no such writers
  yet besides direct disk changes).

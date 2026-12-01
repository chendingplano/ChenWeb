## Context

Step 1 (`chat-file-explorer`) built file roots, Cloud Files, Shared Files, grants, drafts,
versions and the Explorer tab, in `server/api/cloudfiles`. The four gateways
(`gateways/claude-code`, `codex`, `pi`, `deepseek-harness`) each read one folder at start
(`*_WORKSPACE`) and list and resume only that folder's sessions. The Go relay
(`server/api/harnessfrontend`) is admin-only and forwards turns and session calls. Chat is
admin-only today and stays so until walled-off sessions (step 2b) exist.

All four harnesses accept a folder per session or thread: Claude Code's `query({cwd})`, Codex's
`thread/start {cwd}` and `thread/list {cwd}`, ACP's `session/new {cwd}` and `session/list {cwd}`,
and Pi's process working folder. Claude Code takes appended system text, Codex takes
`developerInstructions` on `thread/start` and `thread/resume`, and Pi takes
`--append-system-prompt`; DeepSeek Harness has no such option. Claude Code and Pi read
`CLAUDE.md`; Codex reads it when `project_doc_fallback_filenames` names it.

## Goals / Non-Goals

**Goals:** workspaces for every user with their own `CLAUDE.md` and skills folder; host
workspaces for SemOS developers; every Chat session bound to a workspace; SemOS's guidance sent
with each turn; the Explorer showing workspaces.

**Non-Goals:** containers, `/semos/...` paths, restarting sessions when grants change (step 2b);
shared skill folders and Git repositories (step 4); indexing other workspaces' sessions in the
harness sessions index (it keeps indexing each gateway's default folder).

## Decisions

### Workspaces are file roots plus a table

A file root of kind `workspace` holds server workspaces; kind `host` is a host workspace's own
folder. `kb.file_root_dirs` gets these kinds, and "for new" becomes one root per kind (user and
workspace). `kb.workspaces` holds `id, user_id, name, file_root_dir_id, path, workspace_kind
('server'|'host'), size_bytes, measured_at, last_used_at, created_at, updated_at`, unique on
`(user_id, lower(name))`. Reusing file roots means drafts, versions, trash and the Explorer's
code work for workspaces unchanged.

### A workspace folder is named by its ID

A server workspace lives in `<workspace root>/<user ID>/ws-<ID>/`. The assistants key their
session records by folder path (Claude Code's `~/.claude/projects/<path>`, Pi's
`sessions/--<path>--`), so a folder named after the workspace would orphan every past session
on rename. *Alternative:* folder by name and move session records on rename. Rejected: it means
editing four harnesses' private stores.

### Host workspaces come from configuration

`[[workspaces.host]]` entries (`name`, `path`, `owner`) are synced at server start: each gets a
file root of kind `host` (folder = `path`) and a workspace row; rows for entries no longer
configured are removed. An entry that overlaps another file root or the storage folder is
skipped with an error in the log, so a host workspace never exposes other users' Cloud Files in
the Explorer. Adding a file root that overlaps a host workspace is refused too.

### The Explorer's third space

`Location.Space = "workspace"`, `RootID` = the workspace ID. Resolving checks that the workspace
belongs to the caller (others see "not found"), then works like Cloud Files with the base
`<root folder>/<workspace path>`. Inside a workspace only basic name checks apply (not empty, no
`/`, `\` or NUL, not `.` or `..`); the naming rules apply to the workspace's own name. Hidden
items stay hidden.

### Contents of a new workspace

`CLAUDE.md` copied from the `workspace-guide-prompt` file, `skills/`, and links
`.claude/skills`, `.agents/skills` and `.pi/skills` pointing at `../skills`, where Claude Code,
Codex and Pi look for skills. The first workspace, `Main`, is made when the user's workspace list
is first read and a workspace root exists.

### Limits

At most `max_per_user` workspaces (default 5). The hourly cleanup measures every server
workspace into `size_bytes`; a turn in a workspace over `max_gb` (default 10) is refused with a
message. Host workspaces are not measured.

### Turns carry a folder and guidance

The browser sends `workspace_id` with every harness call. The relay asks a `WorkspaceResolver`
(implemented by the file service) for the folder and the guidance: the workspace must be the
caller's and under its size limit. The guidance is the `semos-session-prompt` file with
`{{workspace}}`, `{{cloud_files}}` and `{{shared_files}}` replaced by the user's real folders
(real paths until step 2b). The relay forwards `cwd` and `instructions` in the turn request and
`cwd` as a query parameter on session calls. Without `workspace_id` the gateway's default folder
is used, so older pages keep working.

### One harness per folder in each gateway

Each gateway keeps a map from folder to its existing single-folder harness (or handler, for
Claude Code), made on first use; the folder comes from the `cwd` query parameter or turn field
and must be an absolute existing directory. The gateway trusts ChenWeb's choice of folder: only
ChenWeb, holding the gateway secret, can call it, and ChenWeb has checked ownership. *Alternative:*
an allowlist of folders in each gateway's environment. Rejected for now: it duplicates the file
roots in four places; containers (step 2b) give the real boundary.

Guidance: Claude Code appends it to its system prompt preset; Codex passes it as
`developerInstructions` and runs with `project_doc_fallback_filenames = ["CLAUDE.md"]`; Pi passes
`--append-system-prompt`; DeepSeek Harness ignores it.

### Chat page

The Settings tab gets **Work in**: the user's workspaces. New sessions take the chosen
workspace; each saved session keeps its `workspaceId`; the session list asks for the chosen
workspace's sessions.

## Reused modules

| Module | How |
|---|---|
| Cloud File Service (`20261130-01`) | Extended: workspace space, workspace routes, host workspace sync, size measuring, guidance rendering. Its catalogue row and doc are updated. |
| Movable Dialog (`20261120-01`) | Through the Explorer's existing dialogs (new and rename workspace). |

Nothing in the catalogue manages per-user working folders or a gateway's per-session folders.

## Risks / Trade-offs

- [Unwalled sessions can read other folders on the server] → unchanged from today; Chat stays
  admin-only until step 2b.
- [The gateway trusts ChenWeb's folder] → only secret-holding callers reach it; step 2b mounts
  only the allowed folders.
- [More harness processes, one set per folder] → existing idle timeouts end unused ones.
- [Sessions index shows only default-folder sessions] → stated limitation; extended later.
- [DeepSeek Harness gets no guidance and may not read `CLAUDE.md`] → stated limitation.

## Migration Plan

One migration (kinds, per-kind "for new" index, `kb.workspaces`); add a workspace root on the
File roots page; optionally `[[workspaces.host]]` in `config.local.toml`; restart the gateways so
they accept per-request folders. Rollback: the Down section; workspace folders stay on disk.

## Open Questions

None.

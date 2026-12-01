## Why

Chat is for using language models with the knowledge base on almost any task, and an assistant
works best in a folder of its own. Today every Chat session of every gateway runs in one fixed
folder (`CLAUDE_CODE_WORKSPACE` and its three siblings, all the SemOS developer's code folder).
This change is the first half of step 2 of the Chat Explorer design (devdoc
`2026113001-devdoc-chat-file-explorer.md`, section "Workspaces"): every user gets workspaces,
each with a `CLAUDE.md` they own and a skills folder, and each Chat session runs in one of them.
The second half, walling sessions off in containers, is a separate change; until it is built
Chat stays admin-only, as it is today.

## What Changes

- **Workspaces.** A workspace root is a new kind of file root. Each user's workspaces are folders
  `<workspace root>/<user ID>/ws-<workspace ID>/` (named by ID, so renaming a workspace never
  moves its folder or orphans the assistants' session records). The first, `Main`, is made on
  first use; users make more (at most `max_per_user`, default 5), rename and delete them. A new
  workspace holds `CLAUDE.md` (a copy of the `workspace-guide-prompt`) and `skills/`, shown to
  Claude Code, Codex and Pi where each looks for skills. The server measures workspaces hourly;
  no session starts in one over `max_gb` (default 10).
- **Host workspaces** for SemOS developers: `[[workspaces.host]]` in the computer's
  `config.local.toml` names a folder and its one owner. It becomes a file root of kind `host` at
  start. It is refused when it overlaps another file root or the storage folder.
- **The Explorer** lists Workspaces at the top level and browses, previews, edits, uploads,
  renames and deletes inside them; the naming rules do not apply inside a workspace (only to its
  name).
- **Sessions in workspaces.** The Chat Settings tab picks the workspace of new sessions; each
  session remembers its workspace; Chat lists past sessions of the chosen workspace. The server
  turns the workspace into its folder and SemOS's guidance (the `semos-session-prompt`, filled
  in with the user's folders) and sends both to the gateway with each turn.
- **Gateways.** All four take the folder per request (one harness per folder), defaulting to
  their old fixed folder. Claude Code, Codex and Pi receive the guidance as extra instructions;
  Codex also reads `CLAUDE.md`. DeepSeek Harness gets the folder only.
- New settings `[workspaces]` (`max_per_user`, `max_gb`, `session_prompt`, `guide_template`,
  `host`). Two new prompt files.

## Capabilities

### New Capabilities

- `chat-workspaces`: workspace roots, server and host workspaces, their lifecycle, contents,
  limits and Explorer browsing.
- `workspace-sessions`: Chat sessions bound to workspaces, the guidance sent with turns, and the
  gateways' per-folder sessions.

### Modified Capabilities

None in `openspec/specs`. The not-yet-archived `chat-file-explorer` change's specs gain
workspaces as a third space; they are extended here rather than edited there.

## Impact

- **Database:** one goose migration: file root kinds `workspace` and `host`, one "for new" root
  per kind, and `kb.workspaces`. Only primary keys are used as IDs; the ID manager is not needed.
- **Server:** `server/api/cloudfiles` (workspace space, workspace routes, host workspace sync,
  size measuring, session prompt rendering); `server/api/harnessfrontend` (workspace on turns and
  session routes); `server/cmd/config` (`[workspaces]`); `server/api/routes.go`.
- **Gateways:** `gateways/claude-code`, `codex`, `pi`, `deepseek-harness` (per-folder harnesses,
  `cwd` and `instructions` in the protocol).
- **Web:** the Explorer tab (Workspaces), the Chat page (workspace picker, session workspace),
  `harnessFrontendService.ts`, page-tab state, messages.
- **Prompts:** `prompts/prompt-semos-session-v1.md`, `prompts/prompt-workspace-guide-v1.md`.
- **Reusable modules** (searched for workspace, session folder, prompt templates, skills): extends
  Cloud File Service (`20261130-01`); reuses Movable Dialog (`20261120-01`) through the Explorer's
  dialogs. Nothing in the catalogue manages per-user working folders or gateway session folders.
- **Not in this change:** containers and `/semos/...` paths (step 2b), shared skill folders and
  Git repositories in workspaces (step 4), indexing sessions of workspaces other than each
  gateway's default folder in the harness sessions index.

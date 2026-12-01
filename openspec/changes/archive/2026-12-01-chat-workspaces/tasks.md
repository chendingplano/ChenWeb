## 1. Data and settings

- [x] 1.1 Migration: file root kinds `workspace` and `host`, one "for new" root per kind, `kb.workspaces`; dry-run
- [x] 1.2 `[workspaces]` settings (`max_per_user`, `max_gb`, `session_prompt`, `guide_template`, `host`)
- [x] 1.3 Prompt files `prompt-semos-session-v1.md` and `prompt-workspace-guide-v1.md`

## 2. File service

- [x] 2.1 Store: workspaces CRUD, host roots, per-kind "for new" roots, sizes
- [x] 2.2 Workspace space in Location resolution; basic name checks inside workspaces
- [x] 2.3 Workspace routes: list (making `Main`), create (contents and links), rename, delete; limits
- [x] 2.4 Host workspace sync at start; overlap checks both ways; admin page accepts workspace roots
- [x] 2.5 Hourly measuring; `ResolveWorkspace` (owner, size limit) and guidance rendering
- [x] 2.6 Tests

## 3. Relay and gateways

- [x] 3.1 Relay: `workspace_id` on turns and session calls; `cwd` and `instructions` forwarded; tests
- [x] 3.2 Shared gateway helper: folder from request, validation, per-folder map
- [x] 3.3 Claude Code: per-folder handlers; appended system prompt; tests
- [x] 3.4 Codex: per-folder harnesses; developer instructions; `CLAUDE.md` fallback; tests
- [x] 3.5 Pi: per-folder harnesses; `--append-system-prompt`; tests
- [x] 3.6 DeepSeek Harness: per-folder harnesses; tests

## 4. Web

- [x] 4.1 Explorer: Workspaces at the top level; new, rename, delete workspace
- [x] 4.2 Chat: Work in picker, session workspace saved and sent, session list per workspace
- [x] 4.3 Messages in both languages; checks and build

## 5. Verify and document

- [x] 5.1 Live check: a Claude Code turn in a workspace through the real gateway (2026-12-01: ran in the workspace folder, answered with the guidance's check word, session listed only under that folder)
- [x] 5.2 Update the devdoc and the Cloud File Service module (row and doc; 1.1.0)
- [x] 5.3 Release item (pending item 146)

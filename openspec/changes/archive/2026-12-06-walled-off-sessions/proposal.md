## Why

Chat's assistants (Claude Code, Codex, Pi, DeepSeek Harness) run as the server's own account, so a session can read any file that account can, including other users' Cloud Files, shared folders the user has no grant for, and the API keys handed to it. Telling the model to stay in its folders does not stop it. Until sessions are walled off, Chat must stay limited to administrators. This change is step 2c of the Chat Explorer build order. It walls sessions off on Linux servers so Chat can be opened to other users.

## What Changes

- **Each assistant session on a Linux server runs in a container** that holds only what its user may reach:
  - the session's workspace (read-write);
  - the user's Cloud Files folder (read-write);
  - each shared folder the user has a grant for that includes its subfolders, read-only for view grants and read-write for edit and own grants.
  - Nothing else on the server exists inside the container.
- **Folders appear inside the container at their real server paths.** The assistant paths in `docN:` lines, the guidance and the send-time check stay as they are. Each assistant's own session records, which are filed by folder path, keep working unchanged. **BREAKING** for the devdoc's promise of `/semos/workspace`, `/semos/cloud_files` and `/semos/shared_files`: those paths are dropped.
- **Narrow grants are not reachable by the assistant.** A grant on a folder without its subfolders, or on a single file, cannot be expressed as a container folder. The assistant does not get it. The guidance lists such items as not available, and the send-time check warns when a `docN:` line points at one.
- **One container per workspace and assistant.** The gateway starts it when the first session in that workspace needs it, runs the assistant inside it, and stops it after an idle time. The container runs as the server's account, so files written inside are owned by that account.
- **Each user gets their own assistant home** for each assistant: session records, settings and sign-in folders. A container never sees another user's sessions or sign-ins.
- **No API key enters a container.** Each gateway runs a key proxy. A container gets the proxy's address and a token that works only through that proxy and only while the container runs. The proxy puts the real key on each request and forwards it to the provider. This covers the system account's keys, the provider table's keys and a user's own API keys. Subscription sign-ins, which belong to the user, are mounted from that user's sign-in folder.
- **A container reaches the internet and its gateway's key proxy, and nothing else on the server or its local network.** Its resources are capped (memory, processor, processes). It runs without extra privileges.
- **Grant changes take effect.** Every request carries the folder list. When it differs from the running container's, the gateway replaces the container before serving the request. When a grant is removed or a shared folder or workspace is deleted, SemOS tells the gateways at once, and they stop every container that holds that folder.
- **Linux only.** On a Mac, sessions run as they do today, unwalled, whatever the setting. Host workspaces are unwalled everywhere and stay administrator-only.
- **Chat opens to other users only when walled off.** The harness routes, administrator-only today, accept other users only when walled sessions are switched on in SemOS and the gateway reports that it runs them, and only for sessions in server workspaces.
- **The harness sessions index covers every workspace**, not just each gateway's default folder.
- **A session image** with Claude Code, Codex, Pi, DeepSeek Harness, Git, Node, Bun, Python and Go, built from a Dockerfile in the repository. Its assistant versions match those the gateways expect.

## Capabilities

### New Capabilities

- `walled-sessions`: what a session container holds and reaches, the folder list SemOS sends, container lifecycle and replacement on grant changes, per-user assistant homes, file ownership, resource caps, Linux only, and which users may use Chat.
- `assistant-key-proxy`: no API key inside a container; per-container tokens, forwarding with the real key, revocation when the container stops, and what the proxy logs.

### Modified Capabilities

- `workspace-sessions`: the relay sends the session's folder list with every call. The guidance lists only folders the assistant can reach and names the ones it cannot. The gateways run walled sessions in containers. Sessions are listed from the user's own assistant home.
- `file-explorer-tab`: the send-time check also warns about a `docN:` line the user may read but the assistant cannot reach.

## Impact

- **Server (Go):**
  - `server/api/cloudfiles`: a session's folder list, worked out from the workspace, the Cloud Files root and the grants. The guidance and `CheckPaths` gain the "not reachable" case. Grant removal and folder deletion notify the gateways.
  - `server/api/harnessfrontend`: sends the folder list with every call; the gate for other users replaces `adminOnly` for server workspaces; reads the gateway's walled flag from `/health`.
  - `server/cmd/config`: a `[walled_sessions]` section.
  - `harnesssessions`: indexes every workspace.
- **Gateways (TypeScript, Bun):**
  - New `gateways/common/walled.ts`: container launcher and folder-list check.
  - New `gateways/common/keyproxy.ts`: the key proxy.
  - Each gateway starts its assistant through the launcher: Claude Code through the Agent SDK's `spawnClaudeCodeProcess`; Codex's app-server, Pi's RPC process and DeepSeek Harness's ACP process through `docker exec`.
  - Key injection moves from the environment to the proxy in `claude-code/accounts.ts`, `claude-code/providers.ts`, `codex/providers.ts`, `codex/accounts.ts`, and the Pi and DeepSeek Harness provider settings.
- **Image:** `docker/semos-session/Dockerfile` and a build script.
- **Server setup (Linux):** Docker, or rootless Podman; a dedicated container network; firewall rules that keep containers off the server's own ports and the local network; the runbook. Built and checked on a Linux test server that the owner is preparing. Nothing is checked on that server until the owner says it is ready.
- **No database changes.** No new tables or IDs. Tokens are random values held in the gateway's memory.
- **Reusable modules** (searched with find-reusable-module for container launching, reverse proxies, API keys and key files, file grants, role checks and process spawning):
  - Extends **Cloud File Service** `20261130-01`: session folder lists; the "not reachable" check. Its row and doc are updated.
  - Reuses **Role Access Check** `20261128-03` through the existing grant evaluation.
  - Code not in the catalogue:
    - `shared/go/api/llm/agentrun/sandbox_docker.go` (Go, runs one container to completion) does not fit the long-lived TypeScript launcher. Its flags (cidfile kill, limits) are followed.
    - `docker/agentrun-claude` and `docker/agentrun-codex` are the starting point for the session image.
    - `gateways/common/keyfile.ts` and `providers.ts` are reused for keys and upstreams.
  - Nothing catalogued does container launching or key proxying. The launcher and the proxy are new and are registered as reusable modules.

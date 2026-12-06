## Context

Steps 2a and 2b gave every Chat session a workspace and an account. Today the gateway starts the assistant directly as the server's account, with the workspace as its folder:

- Claude Code: one process per session, through the Agent SDK.
- Codex: one `codex app-server` per provider, folder and account.
- Pi: one RPC process per session.
- DeepSeek Harness: one ACP process per folder.

Each such process can read everything the server's account can: other users' folders, every gateway's state folder, and the API keys in its own environment or settings files. The harness routes are therefore administrator-only (`harnessfrontend.adminOnly`).

Decisions already made:

- Containers, chosen over separate system accounts or the assistants' own sandboxes (devdoc *What the assistants can read*).
- Containers only on Linux; Mac sessions and host workspaces stay unwalled (2026-12-01).
- On 2026-12-02 the owner chose:
  - real server paths inside the container, not `/semos/...`;
  - a key proxy in this change;
  - narrow grants (a folder without its subfolders, a single file) not reachable by the assistant;
  - building and checking on a Linux test server that the owner is still preparing. Nothing is run there until the owner says so.

## Goals / Non-Goals

**Goals:**

- A session can read and write only its workspace, its user's Cloud Files and the shared folders that the user's whole-folder grants cover, at the level the grant gives.
- No API key, gateway secret, other user's data, or server service is reachable from a session.
- Grant changes reach running sessions: at once when a grant is removed, otherwise at the next request.
- All four harnesses keep their full behaviour: tools, approvals, session history, resume, the usage meter and sign-ins.
- Chat can be opened to users who are not administrators, for server workspaces, when walled sessions are on.

**Non-Goals:**

- Containers on a Mac, or walled host workspaces.
- Narrow grants inside containers (see Decision 3).
- Spending enforcement inside a turn through the proxy. The proxy could do it later; the limits stay as built.
- Knowledge-base tools for sessions, the Cloud File driver, Git deploy keys (steps 3 and 4).
- Hiding what an assistant reads from the model's provider.

## Decisions

### 1. Real paths inside the container (identity mounts)

Every folder is mounted at its own server path. The workspace `/srv/semos/ws/<user>/ws-12/` is the same path inside and outside.

- Why: all four harnesses file their session records by the folder path. Codex's `thread/list` filters on `cwd`, Claude Code keeps `projects/<path>`, Pi keeps `sessions/--<path>--`. With one shared path such as `/semos/workspace`, every workspace of a user would collide. Each would need its own harness home, and sign-in folders would have to be split per workspace. Codex and Claude rotate their refresh tokens, so copies of a sign-in folder break each other.
- With identity mounts, `assistantPath`, `CheckPaths` and the guidance placeholders do not change, and neither does each gateway's session bookkeeping.
- Alternative: `/semos/...` paths, as the devdoc described. Tidier for the model and matched the folder layout on the user's computer. Rejected for the reasons above. The devdoc is updated.

### 2. One container per workspace and harness

Name `semos-<harness>-ws<workspace id>`, labels `semos.user`, `semos.workspace`, `semos.harness`, `semos.wall=<hash>`. The gateway that owns a harness owns its containers. The container runs `sleep infinity` under `--init`. Each assistant process is a `docker exec -i -w <cwd> -e … <container> <program> <args>`.

- Why per workspace, not per session: Codex serves many threads from one app-server per provider, folder and account, and DeepSeek Harness one ACP process per folder. Both fit a container per workspace. Every session in a workspace belongs to the same user, so it would get the same folder list anyway.
- Why per harness: no coordination between four gateway processes. Each starts, replaces and stops only its own containers. Extra containers cost a few megabytes each.
- Idle stop: when no process of the gateway runs in a container for `SEMOS_WALLED_IDLE_MINUTES` (default 30), the gateway stops and removes it. At start a gateway removes every container carrying its harness label, because any process inside was cut off when the gateway stopped.
- Alternative: one container per session. That does not fit Codex or DeepSeek Harness without one app-server or ACP process per session.

### 3. The folder list, and narrow grants

`cloudfiles.Service.SessionWall(ctx, caller, workspaceID)` returns:

- the workspace folder (read-write);
- the user's Cloud Files folder, if the user has one (read-write);
- for each grant the caller holds that is either on a root or a folder with `include_subfolders`: the folder, read-only for `view`, read-write for `edit` and `own`.

The list is then reduced. A mount under another mount of the same or higher level is dropped; a deeper mount with a higher level is kept, for example `view` on `/A` and `edit` on `/A/B`. Docker mounts parents before children, so the deeper read-write mount wins. The storage folder, trash folders and other roots never appear.

Grants without subfolders and grants on files are listed separately as `unreachable` (with level). The guidance names them. `CheckPaths` warns when a `docN:` path is readable by the user but not inside any mount. A narrow grant under a whole-folder mount reaches the assistant only at the mount's level, and the guidance says so.

- Why: a bind mount cannot show a folder without its subfolders. Hiding subfolders with empty mounts misses subfolders made later. Mounting single files breaks when an editor saves by writing a new file and renaming it.
- Alternative: mount the folder whole. That gives more reach than the grant. Rejected by the owner.

### 4. How the folder list reaches the gateway

The relay sends `X-SemOS-Wall: <base64url JSON>` on every turn and session call for a server workspace. The JSON holds:

- `user`: the user ID;
- `workspace`: the workspace ID;
- `mounts`: a list of `{path, rw}`;
- `unreachable`: for logs only.

The gateway accepts it only from a caller with its secret. It checks that every path is absolute and an existing folder, and that `cwd` is one of the read-write mounts. It refuses (400) a request for a server workspace without the header when it runs walled.

- A header, not a query parameter: session calls are GETs, and the list can be long.
- The gateway does not compute access itself. ChenWeb owns grants and roles; the gateway stays a relay.
- The `semos.wall` label holds a hash of the image and the sorted mounts. When a request's hash differs, the gateway ends the container's processes, removes it and starts a new one before serving the request. Sessions resume by ID as after an idle stop.

### 5. Removing access at once

When a grant is deleted or lowered, a shared root or folder is deleted or renamed, or a workspace is deleted, `cloudfiles` calls each walled gateway's `POST /v1/walls/stop` with the affected folder paths. The gateway stops every container with a mount equal to, inside, or containing one of those paths. It does this in the background with a short timeout and a logged failure, and it never blocks the grant change.

- Why paths and not users: a role grant's members would have to be resolved, and paths match what the gateway holds.
- A user removed from a role is not a grant change. It takes effect at that user's next request, through the hash in Decision 4. This is stated as a limitation.

### 6. Per-user harness homes

Each gateway keeps `<state dir>/homes/<user id>/`, created with mode 0700 and mounted read-write at its own path. Inside the container `HOME` points there.

- Claude Code: on the system account or a provider, `CLAUDE_CONFIG_DIR=<home>/.claude`. On a sign-in, the account's folder `<state dir>/accounts/<hex>` is mounted at its own path and used as `CLAUDE_CONFIG_DIR`, as today.
- Codex: `CODEX_HOME=<home>/.codex` for the system account; an account home for an own account, mounted at its own path. On a walled gateway, an account home's session history links point into that user's own home, never the gateway's shared one.
- Pi: `HOME/.pi/agent`.
- DeepSeek Harness: `HOME/.dsh`.

The gateway seeds Pi's and DeepSeek Harness's settings from its own copy, without keys and with providers pointed at the proxy. Session listing and reading for a walled folder use that user's home: the per-folder handler is made with the user's environment.

- User-level skills and settings of the server account are not visible to walled sessions. Workspace skills are (`skills/` and its links inside the workspace).

### 7. The key proxy

`gateways/common/keyproxy.ts` runs inside each gateway with `Bun.serve`, on `SEMOS_WALLED_PROXY_ADDR`: the container network's gateway address, with a port per gateway.

- **Issuing a token.** When the gateway starts a container, it issues a random 32-byte token per container and holds a table `token → {container, user, upstreams}`. An upstream is `{id, baseUrl, header, key}`. The header is `x-api-key`, or `authorization` with the `Bearer` prefix.
- **What the container gets.** The container is given base URLs of the form `http://<proxy>/u/<upstream id>`, with the token as the key:
  - Claude Code: `ANTHROPIC_BASE_URL` and `ANTHROPIC_API_KEY`, or `ANTHROPIC_AUTH_TOKEN` for providers. These go in the per-session settings file inside the user's home, mode 0600.
  - Codex: `model_providers.<id>.base_url` and the provider's environment key.
  - Pi: `models.json` `baseUrl`/`apiKey`.
  - DeepSeek Harness: its base-URL setting (spike).
- **Forwarding.** A request with a known token has the token header replaced by the real one and is forwarded to `baseUrl + rest of path`, streaming both ways (SSE). An unknown or revoked token gets 401. Other headers and the body pass unchanged; `host` is rewritten.
- **Revoking.** The token is revoked when the container stops.
- **Logging.** Each request is logged through the gateway logger with the user, the upstream, the status and the duration, never a body or key.
- **Which keys.** The system account key, provider-table keys and a user's own API key all go through the proxy: no API key ever enters a container. Subscription sign-ins (Claude, ChatGPT) are the user's own and are mounted. Their tokens are visible to that user's own sessions only.
- Why in each gateway: each gateway already holds exactly the keys it injects (`accounts.ts`, `providers.ts`, `keyfile.ts`). A separate proxy service would need the keys copied to it and a way to learn the tokens.
- Alternative: keys in the environment, as today. A user could ask the model to print them and use them outside SemOS, past any spending limit. Rejected by the owner.

### 8. Reach of a container

- **Network.** The dedicated network `semos-sessions`, a bridge with containers unable to talk to each other.
- **Firewall.** The server's firewall drops traffic from that network to the server's own addresses except the proxy ports, and to private, link-local and loopback ranges. Rules go in `DOCKER-USER` and in `INPUT` for the bridge interface. Everything else, the internet, is allowed.
- **Gateway check at start.** A walled gateway refuses to start when the network is missing.
- **Live check.** From inside a container, a server port such as Postgres and a local-network address must be unreachable, and the proxy and a public site reachable. This is run on the test server.
- **Privileges.** `--cap-drop=ALL`, `--security-opt=no-new-privileges`, `--read-only` with a tmpfs `/tmp`. No Docker socket. `--user <uid>:<gid>` of the gateway's own account, so files written are the server account's.
- **Resource caps.** `--memory`, `--cpus` and `--pids-limit` from `SEMOS_WALLED_MEMORY`, `SEMOS_WALLED_CPUS`, `SEMOS_WALLED_PIDS`.
- **Clean environment.** Only the variables the launcher passes are set. The gateway's own environment, secrets included, never goes in.
- **Runtime.** `SEMOS_WALLED_RUNTIME` is `docker` (default) or `podman`. With rootless Podman, `--userns=keep-id` keeps file ownership. Rootless Podman is preferred where the server allows it, because membership of the `docker` group amounts to root.

### 9. The session image

`docker/semos-session/Dockerfile`, based on Debian with Node, Bun, Git, Python and Go, plus Claude Code, Codex, Pi and DeepSeek Harness. Each assistant's version is a build argument.

`scripts/build-semos-session-image.sh` reads the versions the gateways expect:

- Claude Code: the CLI version bundled with the gateway's Agent SDK;
- Codex: the version pinned in the Codex gateway;
- Pi and DeepSeek Harness: their configured binaries.

It tags the image `semos-session:<hash of versions>`. A gateway refuses to start walled when its harness program is missing from the image, checked with `docker run --rm <image> <program> --version`.

Claude Code: the Agent SDK's `spawnClaudeCodeProcess` replaces the host executable with `claude` inside the container and keeps the SDK's arguments.

### 10. Switching on, and who may use Chat

- **ChenWeb side.** `[walled_sessions] enabled` (default `false`). When it is `true` on a non-Linux server, ChenWeb logs an error and stays unwalled.
- **Gateway side.** A gateway runs walled when started with `SEMOS_WALLED=1` (Linux only; refused elsewhere) and reports `walled: true` on `/health`.
- **Server workspaces.** For these, the relay sends the folder list when enabled. It lets a user who is not an administrator in only when enabled and the harness's gateway reports walled.
- **Host workspaces and the default folder.** These stay administrator-only and unwalled.
- **Why both sides.** A walled ChenWeb in front of an unwalled gateway must not let other users in, and neither must the reverse.

### 11. Sessions index

`harnesssessions` indexes, for each harness, the default folder as today plus every server workspace with activity in the index's retention window. It calls the session list with `cwd` and the folder list, through the same relay code.

As built: the first sync of a harness after the server starts lists every workspace used in the retention window; later syncs list the workspaces used since the harness's previous successful sync (minus an hour). Listing a Codex or DeepSeek Harness workspace starts its container, so listing every workspace of the window every ten minutes would keep containers running for good; every change to a workspace's sessions goes through the relay, which marks the workspace used, so nothing is missed. Only sessions of the folders listed in a sync can be counted missing. The turn-end hook carries the workspace, so a turn's session is indexed at once. The folder list for a workspace is worked out with its owner's roles, looked up from the identity service, so it matches the owner's own requests and never replaces their running container.

## Reused modules

- **Cloud File Service** (`20261130-01`, file-storage), **extended**:
  - adds `SessionWall`, the "unreachable" case in `CheckPaths` and the guidance, and the stop notifications on grant and folder changes;
  - its row and doc get the new interface and version.
- **Role Access Check** (`20261128-03`), reused unchanged through the grant evaluation (`Caller.holds`).
- **Code not in the catalogue:**
  - `gateways/common/keyfile.ts` and `providers.ts` are reused for keys and upstreams.
  - `shared/go/api/llm/agentrun/sandbox_docker.go` runs one short container to completion from Go. The launcher is long-lived, TypeScript, and execs into a running container, so it is not extended. Its practices are followed: kill by container ID, limits as flags.
  - `docker/agentrun-claude` and `docker/agentrun-codex` are the starting point for the session image.
- **New:**
  - `gateways/common/walled.ts` (container launcher, folder-list check, idle stop);
  - `gateways/common/keyproxy.ts` (key proxy).
  - Nothing catalogued launches containers or proxies keys. Both are registered as reusable modules.

## Risks / Trade-offs

- [A harness reads a path outside the mounts and fails in a confusing way: Claude Code's global settings, Codex's system config] → Each harness gets a seeded home; the live check runs each harness's full turn, approval, resume and listing.
- [The `claude` program in the image drifts from the Agent SDK's protocol] → The image takes the SDK's bundled CLI version; the gateway checks the version at start.
- [Codex uses a transport the proxy does not pass, such as websockets for Responses] → Spike first; switch Codex to HTTP streaming for proxied providers if needed.
- [DeepSeek Harness has no base-URL setting] → Spike. If none, DeepSeek Harness refuses walled sessions with a message until it has one.
- [A sign-in token is visible to the user's own session] → Accepted: it is the user's own subscription. The owner's subscriptions are used only by the owner.
- [Firewall rules are server setup, outside the code, and easy to get wrong] → Runbook steps plus a reach check from inside a container that the gateway runs at start. The gateway refuses walled start if a forbidden address answers.
- [Replacing a container cuts a running Codex thread in the same workspace] → Only when the folder list changed, which means access did change. The thread resumes at the next turn.
- [Removing a user from a role keeps access until their next request] → Stated limitation. Idle stop bounds it.
- [A walled container and the gateway's per-user home grow without limit] → Homes count towards nothing today. Stated limitation; the hourly measuring may cover them later.
- [Docker group membership amounts to root for the server account] → Prefer rootless Podman; documented in the runbook.

## Migration Plan

1. Build and test everything on the Mac with walled mode off. Unit tests cover the launcher's argument building, the proxy, the folder list and the gate.
2. When the owner says the Linux test server is ready:
   - install the runtime, network and firewall;
   - build the image;
   - start the gateways with `SEMOS_WALLED=1` and ChenWeb with `[walled_sessions] enabled = true`;
   - run the live checks.
3. Rollback: turn `enabled` off and restart the gateways without `SEMOS_WALLED`. Sessions run unwalled again, and the routes are administrator-only again. No data changes.

## Open Questions

- Docker or rootless Podman on the test server. This depends on the server's Linux version, which the owner may upgrade.
- DeepSeek Harness's base-URL setting, and Codex's transport (spikes, tasks 1.x).
- Whether the gateways also run on the production box later. It has an old Ubuntu release; out of scope here.

## Spike findings (2026-12-02, tasks 1.1–1.4)

- **Claude Code** (Agent SDK 0.3.304): `spawnClaudeCodeProcess` receives the bundled binary's path, the full argument list (`--output-format stream-json --verbose --input-format stream-json --permission-prompt-tool=stdio --setting-sources=… --permission-mode=…`, plus `--resume`, `--settings <file>` and `--model` when set), the working folder and the whole environment, including the SDK's own `CLAUDE_AGENT_SDK_VERSION`, `CLAUDE_CODE_ENTRYPOINT` and `CLAUDE_CODE_SDK_READS_SESSION_STATE`. The appended system prompt travels over stdin, not the command line. The same binary started from another path with those arguments initialises and lists its models. The bundled CLI's version is `version` in the SDK package's `manifest.json` (2.1.304); the SDK's platform package `@anthropic-ai/claude-agent-sdk-linux-<arch>` at the SDK's version holds the identical binary, so the image installs that rather than a separately published CLI.
- **Codex** (0.163): a `model_providers` entry with `wire_api = "responses"` is called with plain HTTP (`POST <base_url>/responses`, SSE answer, `Authorization: Bearer <value of env_key>`); a base URL with a path prefix (`/u/<id>`) works. The built-in `openai` provider ignores `OPENAI_BASE_URL`, honours the config key `openai_base_url`, and first tries a websocket (`GET <base>/responses` with `Upgrade: websocket`); when that is refused with 426 it falls back to HTTP streaming. Websockets cannot be switched off (`features.responses_websockets=false` has no effect) and the built-in provider cannot be redefined. So the key proxy answers websocket upgrades with 426, and an API-key account runs with `openai_base_url` at the proxy and the token in the home's `auth.json`.
- **Pi** (0.84): `PI_CODING_AGENT_DIR` names its folder; `models.json` provider entries take `baseUrl` and a literal `apiKey`, built-in providers included ("Overriding built-in providers"). `get_available_models` returns each model's provider, wire and `baseUrl`, so the gateway learns each provider's real endpoint from its own Pi. Only API keys saved in Pi's `auth.json` (`type: api_key`) are offered to walled sessions; OAuth sign-ins there belong to the server's account and are not.
- **DeepSeek Harness**: `DEEPSEEK_BASE_URL` and `DEEPSEEK_API_KEY` set the DeepSeek endpoint and key (default endpoint `https://api.deepseek.com/anthropic`). A key stored in `$DSH_HOME/.credentials.yaml` would win, but a walled session's home has none. So DeepSeek Harness can be walled: its key comes from a new gateway setting `DEEPSEEK_HARNESS_SYSTEM_API_KEY`, through the proxy. Its web search (a separate endpoint) and its other provider routes are not offered in walled sessions.
- **Codex account homes**: today each account home (`<state dir>/accounts/<id>/`) links `sessions` and `config.toml` from the shared `~/.codex`. On a walled gateway an API-key account (system or own) needs no account home: the user's own home `<home>/.codex` holds `auth.json` with the container's token. An own subscription keeps its account home, mounted at its own path for its user only, with `sessions` linked to `<home>/.codex/sessions` (replacing a link to the shared home) and no `config.toml` link.
- **Key proxy**: the token is swapped in place in whichever of `x-api-key`, `authorization: Bearer …` or `x-goog-api-key` carries it, so each harness keeps the header it already uses. Environment values reach `docker exec` as names only (`-e NAME`, value taken from the docker client's own environment), so no token appears on the server's process list.

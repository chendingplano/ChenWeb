## 1. Spikes (on the Mac, no container needed unless stated)

- [x] 1.1 Claude Code: confirm `spawnClaudeCodeProcess` receives the SDK's full arguments and that `claude <args>` from an npm install of the SDK's bundled CLI version speaks the same stream protocol; record how to read that version from the installed SDK
- [x] 1.2 Codex: confirm which transport `codex app-server` uses for a custom `model_providers` entry (HTTP streaming vs websockets) and that a `base_url` with a path prefix (`/u/<id>`) works; same for the system account's OpenAI key
- [x] 1.3 DeepSeek Harness and Pi: find the setting that points a provider at another base URL with another key; if DeepSeek Harness has none, record that it refuses walled sessions (design Decision 7)
- [x] 1.4 Codex account homes: how the session-history links are made today (`gateways/codex/accounts.ts`), and how to point them at the user's own home on a walled gateway

## 2. Server: folder list and access changes (`server/api/cloudfiles`)

- [x] 2.1 `SessionWall(ctx, caller, workspaceID)`: workspace (rw), Cloud Files folder (rw), whole-folder and root grants at view (ro) / edit, own (rw), reduction of nested mounts, `unreachable` for narrow grants; unit tests for nesting, role grants, narrow grants, other workspaces, no Cloud Files root
- [x] 2.2 Guidance: in a walled session `{{shared_files}}` lists only mounted folders with their level, then the unreachable items; unwalled guidance unchanged; tests
- [x] 2.3 `CheckPaths`: a `not_reachable` warning for a readable path outside every mount when walled; tests
- [x] 2.4 Stop notifications: after a grant is deleted or lowered, a shared root or folder is deleted or renamed, or a workspace is deleted, call each walled gateway's `POST /v1/walls/stop` with the affected paths in the background (timeout, logged failure, never blocks); tests with a fake gateway
- [x] 2.5 `[walled_sessions] enabled` in `server/cmd/config` (default false; error log and off when not Linux); `config.toml` commented example

## 3. Server: relay (`server/api/harnessfrontend`)

- [x] 3.1 Send `X-SemOS-Wall` (user, workspace, mounts, unreachable) on every turn and session call for a server workspace when enabled; not for host workspaces or the default folder; tests
- [x] 3.2 Read `walled` from each gateway's `/health` (cached, refreshed); gate: a user who is not an administrator passes only when enabled, the gateway is walled, and the call names their server workspace; message with message ID otherwise; tests for each refusal
- [x] 3.3 Web: the Chat page shows the gate's message and the send-time `not_reachable` warning (Send anyway / Cancel); English and Chinese messages; component IDs; `bun run check`

## 4. Gateways: launcher and key proxy (`gateways/common`)

- [x] 4.1 `walled.ts`: settings (`SEMOS_WALLED`, `_RUNTIME`, `_IMAGE`, `_NETWORK`, `_PROXY_ADDR`, `_IDLE_MINUTES`, `_MEMORY`, `_CPUS`, `_PIDS`), Linux-only check, folder-list header parsing and checks (absolute, existing, `cwd` among rw mounts, from a caller with the secret), wall hash
- [x] 4.2 `walled.ts`: container start (`run -d --init --name … --label … --user uid:gid --cap-drop=ALL --security-opt=no-new-privileges --read-only --tmpfs /tmp --network … limits, identity mounts`), `exec` spawn returning a process with stdin/stdout/exit like `Bun.spawn`, replace on hash change, idle stop, removal of leftovers at start, `stopContaining(paths)`; Podman `--userns=keep-id`; unit tests on the built arguments with a fake runtime
- [x] 4.3 Start checks: network present, harness program in the image (`--version`), reach check from a throwaway container (proxy and a public address open; a server port and a private address closed); refuse walled start otherwise
- [x] 4.4 `keyproxy.ts`: token issue/revoke per container, upstream table, header swap (`x-api-key` / `authorization: Bearer`), streaming forward, 401 for unknown/revoked tokens and for upstreams not given to the token, log line without keys or bodies; tests with a fake upstream, including SSE streaming and revocation
- [x] 4.5 `POST /v1/walls/stop` route (secret required) and `walled` on `/health`, shared by the four gateways
- [x] 4.6 Per-user homes `<state dir>/homes/<user id>/` (0700), with seeding of harness settings without keys

## 5. Gateways: each harness

- [x] 5.1 Claude Code: walled folder handlers made with the user's home; `spawnClaudeCodeProcess` through the launcher; system account and providers through the proxy (settings file in the user's home, mode 0600); sign-in folders mounted only for their user; session listing from the user's home; tests
- [x] 5.2 Codex: app-server through the launcher; system key, provider keys and own API keys through the proxy; account homes mounted for their user, history links into the user's home; thread list and usage meter unchanged; tests
- [x] 5.3 Pi: RPC process through the launcher; seeded `models.json` with proxy base URLs and the token; session listing from the user's home; tests
- [x] 5.4 DeepSeek Harness: ACP process through the launcher with proxied provider settings, or a walled-session refusal with a message if spike 1.3 found no base-URL setting; tests
- [x] 5.5 All four gateway suites and `tsc --noEmit` green; message IDs renumbered

## 6. Sessions index

- [x] 6.1 `harnesssessions`: index every server workspace with activity in the retention window, through the relay with `cwd` and the folder list; tests

## 7. Session image

- [x] 7.1 `docker/semos-session/Dockerfile` (Debian; Node, Bun, Git, Python, Go; Claude Code, Codex, Pi, DeepSeek Harness at build-argument versions; no secrets; no user baked in)
- [x] 7.2 `scripts/build-semos-session-image.sh`: reads the versions the gateways expect, tags `semos-session:<hash>`, prints the tag for `SEMOS_WALLED_IMAGE`; `mise` task

## 8. Verify on the Linux test server (only after the owner says it is ready)

- [x] 8.1 Server setup written as a runbook section: runtime (Docker or rootless Podman), the `semos-sessions` network, firewall rules (`DOCKER-USER` and `INPUT` for the bridge), gateways as a non-root account, the image build
- [x] 8.2 Live check (2026-12-03, through ChenWeb as an ordinary user, real API keys): DeepSeek Harness, Codex and Pi each ran a real turn in a server workspace (Codex's three tool approvals went through the relay), the file written belongs to the server account, only the user's folders are inside, the gateway's stop (the idle timer's code) and a resume of the same session worked, and the session was listed. **Claude Code was not run live**: it has no system key with credit (the Mac has none either); its walled start, container, mounts and key proxy path were checked with a fake key.
- [x] 8.3 Live check (2026-12-03, Docker 24 on Ubuntu 26.04, fake canary keys; the model was not asked to print its environment, the container and its processes were inspected instead): Postgres port and a local-network address unreachable from a container; proxy and a public site reachable; no API key visible to the model (ask it to print the environment and its settings); a copied token refused after the container stops
- [x] 8.4 Live check (2026-12-03, through ChenWeb; the container removal takes about 11 s on that Docker, so the launcher now kills the processes inside first, which ends the session in about 1 s, and the relay's stop call timeout was raised from 10 s to 60 s): removing a grant stops the container at once; a nested view/edit pair behaves as specified; a narrow grant is absent and the send-time warning appears
- [x] 8.5 Live check (2026-12-03, through ChenWeb with an administrator and an ordinary user in a dev Kratos): a user who is not an administrator can use Chat in their workspace; refused when the gateway runs without walled mode

## 9. Documents and catalogue

- [x] 9.1 Chat Explorer devdoc: *What the assistants can read* (real paths, narrow grants, key proxy, one container per workspace and harness), build order, limitations (role removal waits for the next request; homes not measured); the hand-off; release item
- [x] 9.2 Update the Cloud File Service module row and doc (`20261130-01`: `SessionWall`, unreachable check, stop notifications, version) and run `modules.py check`
- [x] 9.3 Register the container launcher (`gateways/common/walled.ts`) and the key proxy (`gateways/common/keyproxy.ts`) with the create-reusable-module skill
- [ ] 9.4 Sync the specs to `openspec/specs` when archiving

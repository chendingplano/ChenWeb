## 1. Shared rules package

- [x] 1.1 Move the naming rules, ignore matching and default ignore list into `server/api/cloudfiles/syncrules` (standard library only, errors with code and parameters); `cloudfiles` wraps them in `apiError` with unchanged codes and texts (MIDs keep their date; the line part follows the new lines)
- [x] 1.2 Naming-rule and ignore tests in `syncrules`; the existing `cloudfiles` name tests stay as the guard of the server's answers and pass unchanged

## 2. Server changes

- [x] 2.1 Code-entry sign-in: `ApproveDevice` accepts code mode (challenge, no port or state) and returns the code; the `/sync/authorize` page shows it with a Copy button (Paraglide, English and Chinese); tests for code mode, reuse, expiry and wrong verifier
- [x] 2.2 `POST /api/v1/sync/login`: email and password through `KratosClient.LoginNativePassword`, Kratos session ended with `LogoutNativeSession`, device made as `/sync/token` does; one refusal text; 5 failures per email and per address in 15 minutes → 429; attempts logged and in the history without the password; tests
- [x] 2.3 `/sync/authorize` sends a signed-out user to the login page with a return address, and the login page returns there (same-site paths only); tests for return and for a foreign address
- [x] 2.4 `DELETE /api/v1/sync/device`: a device removes itself, its stream ends, history `device_removed`; tests that it cannot remove another device
- [x] 2.5 `[cloud_files].driver_dir` setting; `GET /api/v1/sync/driver/releases` (from file names, `SHA256SUMS` and its signature) and file serving; tests with and without the setting
- [x] 2.6 Explorer download page linked from Cloud Files → Devices: files, fingerprints, check commands per system, Open Anyway / Run anyway steps; component IDs; `bun run check` passes

## 3. Driver skeleton

- [x] 3.1 `server/cmd/semos-sync` (entry point only) and `server/syncdriver/{client,state,engine,localfs,app,ui,update}`; version, build time and server address (`SEMOS_SYNC_SERVER_URL`) from `-ldflags`; `--describe`, exit codes 0/1/2
- [x] 3.2 Dependency guard test: `go list -deps ./server/cmd/semos-sync` contains no `cloudfiles` (except `syncrules`), other `server/api` package, NATS or cgo SQLite driver; `loggerutil`'s pure-Go imports (Echo, pq, mysql through `ApiTypes`) are allowed (design 1, 19)
- [x] 3.3 Logging through `CreateDefaultLogger` to the config folder's `logs/` with size rotation; every message ends with a MID; no key in any log line (test)
- [x] 3.4 Add `fyne.io/systray`, `github.com/webview/webview_go`, `github.com/zalando/go-keyring`, `modernc.org/sqlite` to `go.mod`; `go mod tidy`
- [x] 3.5 `SEMOS_SYNC_SERVER_URL` lives in ChenWeb's untracked `mise.local.toml` (already git-ignored); no server address in any committed file, and the public-text denylist covers the hosts

## 4. API client and local record

- [x] 4.1 `client`: typed calls for every `/api/v1/sync` endpoint used (token, changes, tree, events stream, uploads with HEAD/PATCH/commit, files with ranges, folders, move, delete, shared folders, settings, locks, history, device, driver releases); errors carry status, code and params; an interface the engine depends on
- [x] 4.2 `state`: SQLite record (`entries`, `meta`, `queue`, `uploads`, `notices`, `activity` kept 30 days), schema changed only by additions with migrations inside the driver; path-prefix moves and deletes; tests

## 5. Sync engine

- [x] 5.1 Root map: `cloud_files/` ↔ space `cloud`, `shared_files/<entry>/` ↔ synced shared roots; rebuilt on start and `resync`; path confinement and no symlink following (tests)
- [x] 5.2 `reconcile(path)` with the three-fingerprint table; fingerprints only when size or mtime differ; tests for every row
- [x] 5.3 Local watcher (fsnotify, growing directory set), stable wait, ignored and refused names with notices; fake event source and clock in tests
- [x] 5.4 Downloads: partial file, ranges, sha256 check, atomic rename, re-check before the rename; crash tests
- [x] 5.5 Uploads: folders first, begin/PATCH 8 MiB/commit, resume through HEAD, restart on a lost upload, abandon if the file changes; tests
- [x] 5.6 Conflicts on both-changed, 409 `conflict`, 409 `changed_meanwhile` and 423; conflict copy name with the device name made safe; tests
- [x] 5.7 Rename and move detection (files and folders) sent as moves; across roots as delete + new; tests
- [x] 5.8 Deletes both ways; system trash on macOS, Linux (freedesktop) and Windows, with the driver's own trash folder as fallback; never erase; tests
- [x] 5.9 Event stream with backoff, `/changes` paging with the cursor moved only after apply or queue, `410` full listing, full comparison on start/Resume/reconnect/`resync`/`full_scan_minutes`, settings reload; tests
- [x] 5.10 Offline queue, Pause and Resume; tests
- [x] 5.11 Shared-folder choice off (drain, then trash), lost share (unsent files to `cloud_files/Recovered/<folder>/`), choice on (download); tests
- [x] 5.12 Read-only marks for view-only folders and others' locks, restored when they end; lock events including `ending` notices; tests

## 6. The program around the engine

- [x] 6.1 `login` on a desktop: folder prompt, then the sign-in window (web view; default browser if it cannot start) on `/sync/authorize` with 127.0.0.1 callback and state check; tests against the server with a scripted approval
- [x] 6.2 `login` in a terminal: email, hidden password and folder prompts to `/sync/login`, plain-http warning; `--code` mode (printed link, pasted code); `--terminal` and `--server` options; tests
- [x] 6.3 Key storage: Keychain / Credential Manager / Secret Service through go-keyring, 0600-file fallback; status says which; no key in logs, window, record or arguments (tests)
- [x] 6.4 `run` with single-instance lock; icon with the sync state when a desktop session is present, headless otherwise or with `--no-tray`
- [x] 6.5 Activity window (web view under the icon; default browser fallback) over the local page on 127.0.0.1 with session token: Now with progress, Activity, Sync history, Shared folders, Locks (Lock/Extend/Unlock), Settings (folder move with pause, automatic updates on/off), Pause/Resume, Open folder, Sign out, Quit; embedded templates; English and Chinese message table with a completeness test and no hard-coded text
- [x] 6.6 Terminal commands over the running driver: `status [--json] [--open]`, `activity [--follow]`, `history`, `folders`, `folders sync|unsync`, `locks`, `lock`, `unlock`, `pause`, `resume`; `logout` and Sign out through `DELETE /sync/device`; reaction to 401 and `revoked`; tests
- [x] 6.7 `service install|uninstall`: macOS LaunchAgent (`KeepAlive`), Linux systemd user unit (`Restart=always`) (with the `enable-linger` hint), Windows Startup shortcut; tests of the generated files
- [x] 6.8 Automatic update: check at start and hourly; download, verify the Ed25519 signature of `SHA256SUMS` (public key built in) and the sha256; wait until idle; keep `semos-sync.previous`; swap in one step (Windows: rename the running file first); restart; roll back after three starts that exit within 2 minutes and skip that version; refuse plain http unless the build allows it; on/off setting and `update [--check]`; tests with a local release server

## 7. Integration tests and builds

- [x] 7.1 Integration test: the real 3a server on `httptest` with two driver engines on two temp folders: first sync, edits both ways, conflict copy, folder rename, delete to trash, lock making a file read-only, folder choice off and on, removed device
- [x] 7.2 Release key: make the Ed25519 key pair on the build machine in `~/.config/semos-sync-release/` (private key never committed, never on the server); commit only the public key
- [x] 7.3 `mise build-sync-driver`: each target built on its system or in a container (cgo), with the server address from `mise.local.toml`; `SHA256SUMS` and its signature; names the targets it could not build; a test build for the LAN test server with `SEMOS_SYNC_ALLOW_HTTP_UPDATES=1`
- [x] 7.4 `go vet` and `go test -race ./server/syncdriver/... ./server/api/cloudfiles/...` pass

## 8. Live check on the Mac and the Linux machine (needs the owner)

- [x] 8.1 Deploy the server change to the `~/synccheck` test server (8280) and set `driver_dir`; publish the build
- [x] 8.2 Download from the page on both machines and check fingerprints; Mac: sign in with the window; Linux: sign in with email and password over SSH, and once with `--code`
- [x] 8.3 Check both directions, a conflict, a rename, a delete, a lock from the Explorer, a shared-folder choice, offline on one machine, the activity window and `activity --follow`, `service install` on both, Sign out from the window, and removal of a device (owner tried sign-in and syncing both ways on the Mac and the Linux machine on 2026-12-08 and judged that enough; the remaining cases are covered by the automatic tests)
- [x] 8.4 Publish a newer build and watch both machines update themselves within the hour; publish a build with a bad signature and see it refused; record all results in the driver devdoc

## 9. Docs, modules and release

- [x] 9.1 Driver devdoc: status, what is built, how to install and sign in (window, terminal password, code), the icon and activity window, automatic updates and the release key, key storage and why it is not home-made encryption, a "Testing on two computers" section, limitations updated; Chat Explorer devdoc's Devices section and download page
- [x] 9.2 Update the Cloud File Service module (20261130-01) row and doc together (code-entry sign-in, device self-removal, downloads, `syncrules`) with `create-reusable-module`; run the catalogue check
- [x] 9.3 Register the Cloud File driver as a new module, and `KratosClient.LoginNativePassword` / `LogoutNativeSession` (native sign-in), with `create-reusable-module`; run the catalogue check
- [x] 9.4 Release item (new feature) for the Cloud File driver with `release-tool add-item`

## Why

Step 3a (`cloud-file-sync-service`, archived 2026-12-07) built and live-checked the server side
of Cloud File sync. But no computer can sync yet, because the program that runs on people's
computers does not exist. Step 3b builds that program: the Cloud File driver. It keeps a SemOS
folder on a Mac, Linux or Windows computer in step with the user's Cloud Files and the Shared
Files they choose, in both directions, as the
[Cloud File driver devdoc](../../../../KnowledgeStore/doc-repo/devdocs/202611/2026113002-devdoc-cloud-file-driver.md)
describes. The owner wants to install it on a Mac and on the Linux machine and test it there.

## What Changes

- A new Go program, **`semos-sync`**, in the ChenWeb repository. It has no logic in `cmd/`; the
  logic lives in its own packages. It is built for macOS (arm64, amd64), Linux (amd64, arm64)
  and Windows (amd64).
- **Sign-in like OneDrive's.**
  - On a desktop, the driver opens its own small window with the SemOS sign-in page, so
    password, Google and phone-code accounts all work. The login page returns to the approval
    afterwards.
  - On a Linux machine without a desktop, `semos-sync login` asks for the email and password
    in the terminal and sends them to a new `POST /sync/login`. The server checks them with
    Kratos and answers a device key.
  - Google and phone-code accounts in a terminal use `--code`: approve in any browser and
    paste the one-time code.
  - The password is never stored.
- **The server address is built into each build** from an untracked build setting. The
  address is not in the repository, which is public.
- **Key storage.** The device key goes in the system's password store: Keychain, Credential
  Manager or Secret Service. On a Linux machine without one, it goes in a file readable only by
  the user. The design explains why encrypting the key with a key the program holds would add
  no protection.
- **The sync engine.** It covers:
  - the first download and the record of what was last synced
  - the three-fingerprint comparison that decides what to send, fetch or keep as a conflict copy
  - the stable wait
  - the naming rules and ignored files, checked before sending
  - resumable uploads and downloads
  - folders made before their files
  - renames and moves found locally and sent as moves
  - deletes to the computer's own trash
  - the change cursor, the event stream and the full re-listing when the server answers `410`
  - the folder comparison every `full_scan_minutes`
  - offline work, Pause and Resume
- **Shared folders and locks.** The driver follows the user's sync choices: it removes the copy
  of a folder they stop syncing, after first sending what is unsent. It keeps view-only folders
  and files someone else has locked read-only on disk. A folder no longer shared with the user
  goes to the trash, with unsent changes saved to `cloud_files/Recovered/` first. The driver
  acts on the server's lock events: `ending`, `released` and the others.
- **The program around the engine.**
  - A menu bar or tray icon showing the sync state. Clicking it opens a small activity window,
    like OneDrive's, with:
    - what is happening now, and the recent activity and notices
    - the sync history, the shared-folder choices, and the locks with Lock, Extend and Unlock
    - Pause or Resume, Open SemOS folder, Settings, Sign out, Quit
  - Without a desktop, the driver runs headless and the same things are commands: `status`,
    `activity`, `history`, `folders`, `locks`, `lock`, `unlock`, `pause`, `resume`, `logout`.
  - Other commands: `login`, `run`, `update`, `service install` / `service uninstall` (macOS
    LaunchAgent, Linux systemd user unit), `version`.
  - Logs through `CreateDefaultLogger`.
- **Distribution.** A build task produces every system's binary with its sha256 fingerprint.
  The SemOS server serves them on a download page reached from Explorer → Cloud Files →
  Devices, listing each file's fingerprint (the program is not signed by Apple or Microsoft in
  this version).
- **Automatic updates.** Every hour the driver checks the server. It installs a newer version
  by itself when nothing is being transferred, and restarts. Each update must carry a signature
  from the SemOS build's own key, which is kept off the server, so nobody else can push code to
  every computer. A version that fails to start is rolled back. Updates can be turned off.
- **Shared rules package.** The naming rules and ignore patterns move into a small package with
  no dependencies beyond the standard library, which both the server and the driver import, so
  the two cannot disagree. Server behaviour is unchanged.

No breaking changes. The sync API is used as built in 3a, plus the sign-in additions, device
self-removal and the downloads endpoint.

## Capabilities

### New Capabilities

- `sync-driver-engine`: how the driver keeps the SemOS folder and the server in step:
  - the local record and the three-fingerprint rule
  - stable wait, naming rules and ignored files
  - uploads, downloads, folders, renames and moves, deletes and conflicts
  - cursor, event stream, re-listing and full comparison
  - offline, Pause and Resume
  - shared-folder choices, read-only files and locks
- `sync-driver-app`: the program around the engine:
  - sign-in (window, terminal password or pasted code), built-in server address, key storage
  - the icon and its activity window, or headless running with the same things as commands
  - running at login as a service, sign-out and device removal, logging
- `sync-driver-distribution`: builds for each system, the download page with fingerprints, and
  signed automatic updates with rollback.

### Modified Capabilities

- `file-sync-devices`: sign-in changes in four ways:
  - the login page returns to the approve page
  - a code-entry mode shows the one-time code instead of redirecting; the code is bound to the
    same PKCE challenge, expires in 5 minutes and works once
  - terminal sign-in with email and password, with limited attempts
  - a device can remove itself

## Impact

- **New code:**
  - `ChenWeb/server/cmd/semos-sync/` (entry point only)
  - `ChenWeb/server/syncdriver/` packages: engine, state store, API client, local page, tray,
    service install
  - `ChenWeb/server/api/cloudfiles/syncrules/` (naming rules and ignore patterns, extracted
    from `names.go` and the ignore matching)
- **Server changes** (`server/api/cloudfiles/`):
  - `POST /sync/login` (email and password through Kratos, limited attempts)
  - code-entry mode in `sync_devices.go` and the authorize page
  - the login page's return to `/sync/authorize`
  - `DELETE /sync/device` so a device can remove itself
  - a downloads endpoint and page for the driver binaries, from a new `[cloud_files]` setting
    `driver_dir`
  - the Devices view links to the download page (Paraglide, English and Chinese)
- **New Go dependencies:**
  - `fyne.io/systray` (icon)
  - `github.com/webview/webview_go` (sign-in and activity windows; cgo)
  - `github.com/zalando/go-keyring` (password stores)
  - `modernc.org/sqlite` (pure-Go local record; cross-compiles)
  - `fsnotify` is already in `go.mod`
- **Builds:** a `mise` task builds every target and writes `SHA256SUMS`, signed with an
  Ed25519 release key kept on the build machine outside every repository. Builds use cgo, so
  each system's binary is built on that system or in a container for it.
- **Database:** no server migration expected. The code-entry mode reuses `kb.file_sync_codes`,
  and the attempt limit for password sign-in is kept in memory; if either needs a column, that
  is one goose migration. The driver's local SQLite file holds only
  rows keyed by their own primary key or by path; the change allocates no shared IDs, so the ID
  manager is not used.
- **Reusable modules:**
  - Searched the catalogue for file sync, file watching, keychain or secret storage, device
    sign-in, naming rules, resumable upload, release builds and downloads, local state store,
    tray, and logging. None of these is catalogued except Cloud File Service.
  - Searched the code: `docsync/transfer` downloads segments over its own command protocol,
    not HTTP ranges, so it does not fit. `server/buildinfo` stamps server builds through NATS,
    which the driver will not import; the driver takes its version from linker flags.
  - Extends **20261130-01 Cloud File Service** (sign-in additions, device self-removal,
    downloads, the extracted `syncrules` package).
  - Reuses `CreateDefaultLogger` (`shared/go/api/loggerutil`), and `LoginNativePassword` /
    `LogoutNativeSession` (`shared/go/api/auth`, not catalogued; registered by this change).
  - The new driver is registered as its own module.
- **Docs:** the driver devdoc's status, "what is built" section, limitations and a new "Testing
  on two computers" section; the Chat Explorer devdoc's Devices section; a release item.

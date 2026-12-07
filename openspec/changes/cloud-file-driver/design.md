## Context

Step 3a built the sync service in `server/api/cloudfiles`. Its main parts:

- device sign-in (authorize page, PKCE, `sfk_` keys sent as `Authorization: Bearer`)
- `GET /sync/changes?cursor=` with `410` for a cursor that is too old, and `GET /sync/tree`
- `GET /sync/events` (server-sent events: `settings`, `change`, `lock`, `resync`, `heartbeat`,
  `revoked`)
- resumable uploads with a base fingerprint, `GET /sync/files` with byte ranges and
  `X-Fingerprint`, `POST /sync/folders`, `POST /sync/move` and `DELETE /sync/files`, both
  carrying the fingerprint last seen
- shared-folder choices, `/sync/settings`, locks (`/sync/lock*`, `/sync/locks`) and
  `/sync/history/*`

A fingerprint is the lowercase hex sha256 of the file's bytes. The server is the judge of every
rule: grants, locks, naming rules, conflicts. The driver only has to behave well and recover.
The user-visible behaviour is fixed by the
[Cloud File driver devdoc](../../../../KnowledgeStore/doc-repo/devdocs/202611/2026113002-devdoc-cloud-file-driver.md).
This design fixes how the program is built. The owner will first test on a Mac and on the
Linux machine, which has no desktop session and is usually reached over SSH.

## Goals / Non-Goals

**Goals:**

- One program per system that a person can download, check and run: no installer, no runtime,
  nothing else to install.
- No change is ever lost:
  - a conflict keeps both versions
  - a delete goes to a trash
  - a folder that stops syncing first sends what is unsent
  - a crash at any point resumes correctly
- The sync engine is testable without a real server, a real disk watcher or a real clock, and
  end to end against the 3a server in Go tests.
- Works headless (Linux over SSH) and with a desktop (menu bar icon and activity window).
- Keeps itself up to date without the user doing anything, and safely.

**Non-Goals:**

- Signing or notarising the program.
- Installers or packages (`.pkg`, `.msi`, `.deb`).
- Placeholder files that download only when opened.
- Right-click menus in Finder or File Explorer.
- Syncing a shared folder on one computer only.
- Windows-specific polish beyond building and passing the unit tests.
- Holding back Chat assistants with locks.

## Decisions

1. **Where the code lives.**
   - `server/cmd/semos-sync/main.go` only parses the command and calls into
     `server/syncdriver/...`.
   - The packages:
     - `client`: the typed HTTP client for `/api/v1/sync`
     - `state`: the local record
     - `engine`: reconciliation and the queue
     - `localfs`: the watcher, scans and the trash
     - `app`: wiring, commands, the service install
     - `ui`: the local page and the tray
   - The driver **must not import** `server/api/cloudfiles` (except `syncrules`), any other
     `server/api` package, NATS, or a SQLite driver that needs cgo. A test (`go list -deps`,
     `server/cmd/semos-sync/deps_test.go`) enforces this. The shared logger (decision 19) brings
     in Echo and the PostgreSQL and MySQL drivers through `ApiTypes`; they are pure Go, unused at
     run time, and keep the binary cross-compiling (about 16 MB stripped), so the guard allows
     them rather than splitting the shared library.
   - Alternative: a separate Go module or repository. Rejected: the driver shares the rules
     package and the wire types with the server, and the devdoc places it in ChenWeb.

2. **The rules are shared, not copied.**
   - The naming rules (`names.go`), the ignore matching and the default ignore list move to
     `server/api/cloudfiles/syncrules`, which uses only the standard library.
   - It returns plain errors with a code and parameters. `cloudfiles` wraps them in its
     existing `apiError`, so the server's answers and messages do not change; its existing
     tests guard that.
   - The driver checks names before sending and treats the server's refusal as final when the
     two disagree. Disagreement is impossible while both use one package.

3. **The local record: SQLite through `modernc.org/sqlite`** (pure Go, so it cross-compiles
   without cgo).
   - It lives at `<config dir>/semos-sync/state.db` and is never inside the SemOS folder.
   - Tables:
     - `entries(space, root_id, path, is_dir, fingerprint, size, mtime_ns, synced_at)`: the
       last-synced state, the base of the three-fingerprint rule
     - `meta(key, value)`: the change cursor
     - `dirty(space, root, path, attempts, next_at, error)`: paths waiting to be reconciled,
       so offline changes and crashes resume; a failure waits 5 s doubling to an hour
     - `uploads(space, root, path, upload_id, sha256, size)`: resumable uploads
     - `notices(id, at, level, text, path)`: notices for the local page
     - `activity(id, at, kind, path, detail)`: this device's recent operations, kept 30 days,
       for the activity window and `semos-sync activity`
   - Each table's key is its own primary key or the path; there are no shared IDs.
   - The server address, SemOS folder, device name and id, and the update setting are in
     `config.json` (mode 0600) beside it, because sign-in writes them before any record exists.
   - Alternatives: bbolt or JSON files. Rejected: the queue and the path-prefix queries (folder
     renames, removing a folder) are plain SQL, and a SQLite file can be opened with
     `sqlite3` when something goes wrong.

4. **Mapping the folder to roots.**
   - `cloud_files/` is space `cloud`, the user's own root (no root id).
   - `shared_files/<entry>/` is each Shared Files top entry from `GET /sync/shared-folders`
     with `sync = true`.
   - The driver keeps a table of local prefix ↔ `(space, root_id, base path)` and rebuilds it
     on start and on `resync`.
   - It never writes outside the SemOS folder. Every path is cleaned and checked to be
     underneath it, and symlinks are not followed.

5. **One reconciliation function, many triggers.**
   - `reconcile(path)` compares three fingerprints: base (the record), local (disk) and remote
     (the server's change or tree entry). It acts as the devdoc's table says.
   - It is called for:
     - local watcher events, after the stable wait
     - each change from `/changes`
     - each item of a full comparison: start, Resume, every `full_scan_minutes`, a `410`, a
       `resync`, reconnecting after being offline
   - The full comparison walks the disk and pages `GET /sync/tree` for each synced root, then
     reconciles the union of paths.
   - The local fingerprint is computed only when size or mtime differ from the record, so a
     scan of an unchanged tree reads no file contents.
   - Alternative: separate upload and download paths. Rejected: that is where sync programs
     lose data, because the conflict rule ends up applied differently by each path.

6. **Writing safely to disk.**
   - A download goes to `.<name>.semos-part` in the same folder and is resumed with `Range`.
     Its sha256 is checked against `X-Fingerprint`, then it is renamed into place in one step.
     Dot-names are ignored by the rules, so partial files never sync.
   - Before the rename, the driver checks the local file again. If it changed since the
     decision, the case is a conflict.
   - Deleting a local file moves it to the system trash: macOS `~/.Trash`, the Linux
     freedesktop trash `~/.local/share/Trash` with `.trashinfo`. On Windows, and wherever
     no trash is available, the file moves to `<config dir>/semos-sync/trash/` (the Recycle Bin
     needs the shell API through cgo; a later change can add it). A file is never erased
     outright.

7. **Conflicts.**
   - When base, local and remote all differ, the driver renames the local file to
     `<name>-conflict-<device>-<yyyymmdd>-<hhmm>.<ext>`, fetches the server's version under
     the original name, and uploads the conflict copy as a new file.
   - The device part is the device name, cut down to the characters the naming rules allow.
   - The same happens when the server answers `409 conflict` or `changed_meanwhile`, and for
     a `423 locked` refusal of a change the user had already made.

8. **Renames and moves.**
   - A local delete waits one stable wait on a "gone" list.
   - If a new path appears in the same root with the same fingerprint and size (a folder: the
     same set of file fingerprints), the driver sends `POST /sync/move` with the fingerprint
     last seen, then updates the record's prefix.
   - A move across roots is a delete plus a new file, because the server cannot move between
     roots.
   - This mirrors the server watcher's rename detection in 3a.

9. **Uploads.**
   - New folders are made first with `POST /sync/folders`, parents before children.
   - A file goes through begin, `PATCH` in 8 MiB pieces, and commit.
   - Upload IDs are kept in `uploads`. After a break, `HEAD` gives the offset and the upload
     resumes. A `404` or `410` on an old upload starts it again.
   - The sha256 is computed while reading. If the file changes during the upload, the upload
     is abandoned and the stable wait starts again.
   - Before the upload, the record is checked for the base fingerprint. After the commit, the
     record takes the new fingerprint.

10. **Events, cursor and backoff.**
    - One goroutine keeps `GET /sync/events?cursor=` open and reconnects with jittered backoff
      (1 s doubling to 60 s).
    - `change` wakes the `/changes` reader, which pages until it is caught up and moves the
      cursor only after the changes it read are applied or queued.
    - `settings` reloads the settings. `resync` rebuilds the root map and runs a full
      comparison. `lock` updates the lock table and read-only marks. `revoked` stops syncing,
      deletes the stored key and shows "This computer was removed; sign in again". Local files
      stay.
    - A `401` on any request has the same effect.
    - Network errors switch to offline. The watcher keeps queueing, and reconnecting starts a
      full comparison.

11. **Read-only files.**
    - Files in view-only shared folders, and files locked by someone else, get their write
      permission removed (POSIX mode `0444`, the Windows read-only attribute). It is put back
      when the lock ends or the level changes.
    - This is a courtesy, not a guarantee. If the user forces a change, the server refuses it
      and decision 7 applies.

12. **Shared-folder choices and lost access.**
    - Turning a folder off (on the local page, or in the Explorer, which arrives as `resync`)
      first drains that folder's queued uploads. Then its local copy moves to the trash and its
      record rows are dropped.
    - A folder that disappears from `/sync/shared-folders` (the share was removed) is handled
      the same way. But files with unsent changes cannot be sent there any more, so they move
      to `cloud_files/Recovered/<folder>/` first, and the history page says so.

13. **Sign-in: a SemOS window on a desktop, the terminal without one.** The owner asked
    (2026-12-07) for sign-in like OneDrive's: the driver asks for what it needs and sends it to
    the server. There are three ways in, and the driver picks one by itself:
    - **Desktop (macOS, and Linux or Windows with a desktop): a sign-in window.**
      - The driver opens a small window of its own, like OneDrive's, showing the SemOS
        sign-in page. Password, Google and phone-code accounts all work, with whatever the
        sign-in page offers now and later. Before the window, the driver asks only for the
        SemOS folder; the server address is already known (decision 22).
      - The window opens `/sync/authorize?port=P&state=S&challenge=C`. The approval comes back
        to `127.0.0.1:P` with the one-time code, which is exchanged with the PKCE verifier as
        3a built it.
      - The window is a web view (`github.com/webview/webview_go`: WKWebView on macOS, WebView2
        on Windows, WebKitGTK on Linux; cgo on each). Where the web view cannot start, the
        driver opens the default browser instead.
      - Server change: a person who is not signed in is sent from `/sync/authorize` to the
        login page with a return address, and the login page goes back there after signing in.
        The return address is accepted only for same-site paths. This removes the 3a limit
        "the login page does not bring them back".
    - **Terminal (Linux without a desktop, or `--terminal`): email and password.**
      - `semos-sync login` asks for the email, the password (not echoed) and the SemOS folder,
        and sends them to the new `POST /api/v1/sync/login {identifier, password, device_name,
        os}`.
      - The server checks them with Kratos through the existing
        `KratosClient.LoginNativePassword` (shared library), ends that Kratos session at once
        with `LogoutNativeSession`, and makes the device as `/sync/token` does. It answers the
        device key.
      - The password is used for this one request and is never stored, by the driver or by
        SemOS beyond Kratos.
      - Failed attempts are limited per email and per address (5 in 15 minutes, then 429), and
        logged and written to the history without the password.
      - The server answers one refusal for every failure, so an attacker learns nothing about
        which accounts exist. Its text adds: accounts that sign in with Google or a phone code
        use `semos-sync login --code`.
    - **Terminal for Google or phone-code accounts (`--code`): approve on another computer.**
      The driver prints a link; the user opens it in any browser, signs in and presses
      **Approve**. The page shows a one-time code, which the user pastes into the terminal. The
      code is bound to the driver's PKCE challenge, so a code seen by someone else is useless
      without the driver. No new table: `kb.file_sync_codes` holds it.
    - Over plain http (the LAN test server) a password travels unencrypted. The driver says so
      once and asks to continue. Production is https.
    - `DELETE /sync/device` is also new: a device removes itself (`semos-sync logout`). It ends
      the device's event stream, as removal in the Explorer does.

14. **Key storage: the system's password store, not home-made encryption.**
    - The owner suggested an encrypted file or database that only the code can read. Encrypting
      the key with a second key that the program holds does not protect it. The program must
      have that second key at hand: in the binary, or beside the file. So anyone who can read
      the file can read the second key the same way. It hides the key from a casual look but
      gives no protection against a program running as the user, which is the real threat.
    - The design therefore uses what each system offers:
      - macOS: the Keychain, encrypted by the system with the login password and locked while
        the user is logged out
      - Windows: the Credential Manager (DPAPI)
      - Linux with a desktop: the Secret Service (GNOME Keyring, KWallet)
      - all through `zalando/go-keyring`
    - On a Linux machine without a desktop, which has none of these, the key goes to
      `<config dir>/semos-sync/device-key` with mode `0600`: only the user and root can read it.
      This is how SSH keys and cloud command-line tools keep theirs.
    - What limits the harm of a stolen key is on the server, not the file:
      - the key works only for that user's sync API
      - it is shown once and stored hashed
      - removing the device in the Explorer, or `logout`, stops it at once
      - every use is logged with the device
    - The key never appears in logs, command lines, the activity window or the state database.
    - Later improvement, not in this change: **key rotation**. The server would swap the key
      for a new one now and then and refuse the old one. If a stolen copy and the real driver
      ever both use the key, the device would be stopped and the owner told.

15. **The menu bar or tray icon and its window.**
    - The icon comes from `fyne.io/systray`: the menu bar on macOS, the tray on Windows and on
      Linux desktops. It shows the state: synced, syncing, paused, offline, error, signed out.
    - Clicking it opens the **activity window**, a small web-view window placed under the icon
      on macOS. It shows the local page (decision 16):
      - what is happening now, with progress
      - the recent activity
      - the notices
      - Pause or Resume, Open SemOS folder, Sync history, Settings, Sign out, Quit
    - Where the web view cannot start, the click opens the same page in the default browser.
    - On macOS the icon and a web view each need the main thread, so the activity window runs
      as a second process of the same binary (`semos-sync window`), with the page address
      (which holds the session token) passed in its environment, not its command line.
    - `semos-sync run` shows the icon when a desktop session is present: macOS when not under
      SSH, or `DISPLAY` / `WAYLAND_DISPLAY` set. Otherwise it runs headless. `--no-tray` forces
      headless.
    - cgo is needed for the icon on macOS and for the web view on every system. Builds without
      cgo have neither (a build tag) and run headless: terminal sign-in, the page in the
      browser. The Linux and Windows builds made on the Mac are of that kind (decision 20).

16. **The local page (the activity window's content).**
    - It is served by the driver on `127.0.0.1:<port>`, with the port kept in `meta`.
    - Every request needs a random session token. The icon, `semos-sync status --open` or the
      printed link opens `http://127.0.0.1:P/?t=<token>`, which sets a cookie. The token stops
      other local programs and other websites from driving the page.
    - Sections:
      - **Now**: connected or offline or paused, files being sent or fetched with progress,
        the queue
      - **Activity**: this device's recent operations, from the local record
      - **Sync history**: `/sync/history/mine`, all devices, paged
      - **Shared folders**: switches through `PUT /sync/shared-folders`
      - **Locks**: `/sync/locks` for synced files, with Lock, Extend and Unlock
      - **Settings**: SemOS folder, automatic updates, sign out
    - Plain HTML templates embedded in the binary, with no build step. The text is in English
      and Chinese from an embedded message table, following the system's language. The page is
      not part of the SemOS web app, so Paraglide does not apply; the same rule still holds: no
      hard-coded text, both languages complete, checked by a test.
    - Changing the SemOS folder asks for confirmation, then moves the folder. The driver pauses
      while the folder moves.

17. **Running at login.**
    - `semos-sync service install` writes a macOS LaunchAgent
      (`~/Library/LaunchAgents/com.semos.sync.plist`, `KeepAlive`) or a Linux systemd user
      unit (`~/.config/systemd/user/semos-sync.service`, `Restart=always`), enables it and
      starts it. Both restart the driver after an update (decision 20).
    - `service uninstall` stops and removes it.
    - On Linux the command says to run `loginctl enable-linger` if the driver should run
      without an open session. It does not run it itself, because that needs the user's
      decision.
    - Windows: a shortcut in the Startup folder.
    - Only one driver runs per user and SemOS folder, guarded by a lock file in the config
      folder.

18. **Commands.** Everything in the activity window can also be done from the terminal:
    - `semos-sync login [--terminal] [--code] [--folder PATH] [--name NAME] [--server URL]`
    - `run [--no-tray]`
    - `status [--json] [--open]`: what is happening now
    - `activity [--follow]`: this device's recent operations, or a live view
    - `history [--limit N] [--json]`: the sync history across all devices
    - `pause`, `resume`
    - `locks`, `lock <path> [--minutes N]`, `unlock <path>`
    - `folders`, `folders sync|unsync <name>`
    - `update [--check]`: check now, and install now unless `--check`
    - `logout`: asks the server to remove this device with `DELETE /sync/device` (key only; a
      device removes only itself, logged as `device_removed`), then deletes the stored key and
      keeps the local files
    - `service install|uninstall`
    - `version`
    - `--describe` prints the command list as JSON, following the workspace tool convention.
    - Exit codes: `0` success, `1` error, `2` usage error.
    - Commands other than `login`, `run` and `version` talk to the running driver through the
      local page's API, with the token kept in the config folder (mode `0600`).

19. **Logging and messages.**
    - Every operation is logged through `CreateDefaultLogger` to `<config dir>/semos-sync/logs/`,
      with a size-based rotation that keeps 5 × 10 MB.
    - Every message, logged or shown, ends with `(MID-yyyymmdd-ss)`.
    - `loggerutil` brings in pure-Go server packages (decision 1); nothing was factored out.
      The driver unsets `SHARED_LIB_CONFIG_DIR` before the first logger (the server's library
      config does not apply, and a wrong path there would end the process) and turns off the
      logger's terminal output, so the terminal shows only the driver's own messages.

20. **Distribution and automatic updates.**
    - `mise build-sync-driver` builds each system's binary on that system, or in a container
      for it, because the icon and the web view need cgo:
      - `semos-sync-<version>-darwin-arm64` and `-darwin-amd64` on the Mac, with cgo
      - `-linux-amd64` and `-linux-arm64`, headless without cgo (a desktop Linux build with the
        icon needs cgo and WebKitGTK on Linux)
      - `-windows-amd64.exe`, headless without cgo
      - The task names any target it could not build. `server/cmd/semos-sync-sign` makes the
        key pair (`keygen`) and signs a build folder (`sign DIR`).
    - The version and build time are set with `-ldflags -X`, and `SHA256SUMS` is written next
      to the binaries.
    - **Update signature.** The build signs `SHA256SUMS` with an Ed25519 private key that is
      kept on the build machine, outside every repository (`~/.config/semos-sync-release/`).
      The matching public key is built into the driver. This costs nothing and is not the
      Apple or Windows signing described in the devdoc. It only proves that an update came
      from the SemOS build.
    - **Serving.** A new `[cloud_files]` setting `driver_dir` names the folder the server
      serves the files from:
      - `GET /api/v1/sync/driver/releases` (public, no key) lists each file with system,
        architecture, version, size and sha256, plus the signed `SHA256SUMS`
      - `GET /api/v1/sync/driver/files/<file>` serves each listed file (and `SHA256SUMS`, `SHA256SUMS.sig`); nothing else in the folder can be read
      - `GET /api/v1/sync/driver/latest/<os>-<arch>` serves the newest file for that system
        (such as `linux-amd64`), so download commands and scripts survive new versions
    - **Download page.** In the Explorer, linked from Cloud Files → Devices. It shows each
      file's fingerprint, the command to check it on each system (`shasum -a 256`,
      `sha256sum`, `Get-FileHash`), and the macOS **Open Anyway** step for the first start.
      When `driver_dir` is unset, the page says the program is not published on this server.
    - **Automatic update**, as the owner asked (2026-12-07): every hour, and at start, the
      driver asks the releases endpoint. When a newer version exists for its system, it:
      1. downloads it next to its own binary
      2. checks the signature of `SHA256SUMS` against the built-in public key, and the file's
         sha256 against `SHA256SUMS`; on any failure it discards the download, logs it,
         shows a notice and keeps running the old version
      3. waits until nothing is being sent or fetched
      4. keeps the old binary as `semos-sync.previous` and puts the new one in place in one
         step (on Windows: renames the running file first)
      5. restarts: under the service manager by exiting, otherwise by starting the new binary
    - **Rollback.** If the new version exits within 2 minutes of starting, three times in a
      row, the next start puts `semos-sync.previous` back and records that the update failed.
      That version is skipped until a newer one appears.
    - The local record's schema changes only by additions, so an older version can still read
      it after a rollback.
    - Automatic updates can be turned off in Settings (`updates = off`). `semos-sync update`
      updates on demand.
    - A binary the driver downloads itself carries no quarantine mark, so macOS does not ask
      for Open Anyway again after an update. Go's linker already gives darwin/arm64 binaries
      the ad-hoc signature that Apple silicon requires.
    - Updates are refused over plain http unless the server address is the one built in and
      the build was made with `SEMOS_SYNC_ALLOW_HTTP_UPDATES=1`. That build is for the LAN test
      server only; production builds refuse.

21. **Testing.**
    - The engine is unit-tested against an in-memory fake server (implementing the client
      interface), a fake file system event source and a fake clock. Every row of the
      three-fingerprint table, conflicts on every path (`409`, `423`, `changed_meanwhile`),
      rename detection, a crash between download and rename, the stable wait, ignored names
      and refused names, and Pause and Resume each get a test.
    - Integration tests start the real 3a server package on `httptest` (as
      `sync_client_test.go` does), with two driver engines on two temporary folders: first
      sync, edits both ways, conflict copy, move, delete to the trash, lock making the file
      read-only, folder choice off and on, removed device.
    - Server tests for password sign-in (success, wrong password, rate limit, no password in
      logs, Kratos session ended), code entry, the login return address and device
      self-removal.
    - Updater tests with a local release server: a valid update, a bad signature, a bad
      sha256, waiting while busy, rollback after repeated failed starts, and the http refusal.
    - A live check on the Mac and the Linux machine against the `~/synccheck` test server
      (8280) closes the change.

22. **The server address is built into the driver.**
    - The owner asked (2026-12-07) for the address to be kept in the driver. Each build bakes
      in its server's address with `-ldflags -X`, from `SEMOS_SYNC_SERVER_URL`. That value
      lives in the build machine's untracked `mise.local.toml`, never in a committed file:
      ChenWeb is a public repository, and production addresses must not appear in it.
    - So the production build reaches production, and the test build reaches the test server,
      with nothing to type.
    - After sign-in, the address is also saved in the driver's config. `--server URL` on
      `login` overrides the built-in one, for a developer pointing a build at another server;
      it is not shown in the activity window.
    - A binary built without the variable has no address, and `login` then asks for one.
    - Updates come only from the address in use, and the signature check (decision 20) keeps a
      changed address from installing code that the SemOS build did not sign.

## Reused modules

- **20261130-01 Cloud File Service** (extended):
  - the driver is written against its sync API, unchanged except the sign-in additions
    (password, code entry, return to the authorize page), device self-removal and the
    downloads endpoint
  - its naming rules and ignore matching move to the new `syncrules` package, which the
    service then imports
  - its module doc and version are updated
- **`CreateDefaultLogger`** (`shared/go/api/loggerutil`): all driver logging.
- **`KratosClient.LoginNativePassword` and `LogoutNativeSession`** (`shared/go/api/auth`,
  `kratos_native.go`, not catalogued): checking the email and password of a terminal sign-in
  on the server. It is registered with `create-reusable-module` as part of this change.
- **Searched, not reused:**
  - `docsync/transfer`, a segmented resumable download over the docsync command protocol: it
    does not fit HTTP ranges and fingerprints
  - `server/buildinfo`: it reports build metadata through NATS, which the driver must not
    import
  - no catalogued module covers sync, file watching, keychain storage, a tray or a local state
    store
- **New, and registered as a module:** the driver (`server/syncdriver`, `server/cmd/semos-sync`)
  and `syncrules`, the latter as part of the Cloud File Service module's files.

## Risks / Trade-offs

- **Data loss from a reconciliation bug** → one reconciliation function; never erase, only
  trash; conflict copies on any doubt; the cursor moves only after changes are applied; a crash
  test for each step.
- **fsnotify misses events** (macOS FSEvents coalescing, inotify watch limits on large trees) →
  a full comparison every `full_scan_minutes` and on start. A failure to add a watch is logged
  and shown as a notice.
- **Unsigned binary** → macOS refuses the first start until Open Anyway. The download page
  lists fingerprints and the steps. Signing is described in the devdoc and left for later.
- **cgo on every system** (icon, web view) → each binary is built on its system or in a
  container for it. The build task says which targets it could not build here.
- **Automatic updates are the strongest lever an attacker could get**: whoever can publish an
  update runs code on every computer. → Updates must carry a valid Ed25519 signature from a key
  kept off the server, so a broken-into server or a man in the middle cannot push code.
  Production updates need https. Failed updates roll back. Updates can be turned off.
- **A bad release reaching every computer within an hour** → the build is tested on the test
  server first, the driver rolls back after repeated failed starts, and a version can be
  withdrawn by removing it from `driver_dir`.
- **Password sign-in in the terminal invites guessing** → limited attempts per email and per
  address, one refusal text for every failure, every attempt logged. The password is never
  stored.
- **The device key in a file on headless Linux** → mode `0600` in the user's config folder,
  revocable in the Explorer; key rotation is the later improvement (decision 14). Over plain http (the LAN test server) the key travels unencrypted;
  this is documented, and production is https.
- **Clock skew** → only fingerprints and the server's cursor decide. Local mtimes are used only
  to skip unchanged files, never to choose a winner.
- **Big first download** → paged tree, resumable downloads, progress on the status page.
- **Case-insensitive local disks** (macOS, Windows) receiving two server names that differ only
  in capitals → cannot happen for names made through SemOS (the server refuses them). For files
  made straight on the server's disk, the driver fetches the first and records a notice for the
  second instead of overwriting.

## Migration Plan

- Nothing to migrate on the server. Deploy the server change (sign-in additions, device
  self-removal, downloads) first, then publish binaries to `driver_dir`.
- Rollback: remove the binaries. Devices already signed in can be removed in the Explorer. The
  server change is additive.

## Open Questions

- **Key rotation** (decision 14): proposed as a follow-up change once the driver is in use.
- **Whom the automatic update reaches first:** every device at once, or a few first? Proposed:
  all at once while the users are the team; staged rollout later if needed.

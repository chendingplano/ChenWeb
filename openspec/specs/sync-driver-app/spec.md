# sync-driver-app Specification

## Purpose
What the Cloud File sync program (semos-sync) does on a computer: signing in, the settings and activity windows, the tray icon, running as a background service, signing out and staying up to date.
## Requirements
### Requirement: The server address is built in
Each build SHALL carry its server's address, taken at build time from an untracked build setting and never from a committed file. `login` SHALL use it without asking. `--server` SHALL override it, and a build without an address SHALL ask for one. The address in use SHALL be saved in the driver's config after sign-in.

#### Scenario: Test build
- **WHEN** the user runs `semos-sync login` with a build made for the test server
- **THEN** the driver signs in to the test server without asking for an address

### Requirement: Signing in with a window on a desktop
On a computer with a desktop session, `semos-sync login` SHALL ask for the SemOS folder (default `SemOS` in the home folder), then open the driver's own sign-in window showing the SemOS sign-in page, with a local port, a random state and a PKCE challenge. It SHALL accept the approval only on `127.0.0.1` with the matching state and exchange the code and verifier for a device key. Every sign-in method the page offers SHALL work. Where the window cannot open, the driver SHALL use the default browser.

#### Scenario: Sign in on the Mac
- **WHEN** the user runs `semos-sync login` on the Mac, signs in with email and password in the window, and presses Approve
- **THEN** the window closes, the driver stores a device key, and the device appears under Cloud Files → Devices

#### Scenario: Google account
- **WHEN** a user whose account signs in with Google uses the sign-in window
- **THEN** the Google sign-in works in the window and the device is signed in

#### Scenario: Pasting in the window
- **WHEN** the user presses Command-V in a field of the sign-in window on the Mac
- **THEN** the copied text is pasted; Command-C, Command-X, Command-A and Command-Z work as well

#### Scenario: Wrong state
- **WHEN** an approval arrives with a state the driver did not send
- **THEN** the driver refuses it and does not exchange the code

### Requirement: Signing in with email and password in a terminal
Without a desktop session, or with `--terminal`, `semos-sync login` SHALL ask for the email, the password (not shown while typed) and the SemOS folder, and SHALL send them to `POST /api/v1/sync/login`. It SHALL never store or log the password. Over plain http it SHALL warn that the password is not encrypted and ask to continue.

#### Scenario: Sign in on the Linux machine over SSH
- **WHEN** the user runs `semos-sync login` on the Linux machine and types a correct email and password
- **THEN** the driver gets its own device key and asks no further questions

#### Scenario: Wrong password
- **WHEN** the password is wrong
- **THEN** the driver says the email or password is wrong, mentions `--code` for Google and phone-code accounts, and stores nothing

### Requirement: Signing in with a code from another computer
`semos-sync login --code` SHALL print the code-mode authorize link, read the one-time code the approve page shows, and exchange it with its verifier, so accounts without a password can sign in from a terminal.

#### Scenario: Phone-code account on the Linux machine
- **WHEN** the user runs `semos-sync login --code`, opens the link on the Mac, signs in with a phone code, approves and pastes the code
- **THEN** the Linux driver gets its own device key

### Requirement: Syncing starts after sign-in
After a successful sign-in, `semos-sync login` SHALL start syncing in the same terminal, as `semos-sync run` does, unless `--no-run` is given. When a sync program is already running for this user, `login` SHALL make it use the new sign-in instead of starting a second one.

#### Scenario: Sign in and sync
- **WHEN** the user runs `semos-sync login` and signs in
- **THEN** the driver starts syncing at once, without a second command

#### Scenario: Already running as a service
- **WHEN** the sync program runs as a login service and the user signs in again to the same server and folder
- **THEN** the running program uses the new key and no second program starts

### Requirement: The device key is kept safely
The driver SHALL store the key in the system password store (Keychain, Credential Manager, Secret Service) when one is available and otherwise in a file readable only by the user (mode 0600). It SHALL say which it used, and SHALL never show the key or write it to logs, the activity window, the local record or a command line.

#### Scenario: Mac
- **WHEN** the Mac's driver signs in
- **THEN** the key is in the login Keychain and in no file

#### Scenario: Headless Linux
- **WHEN** the Linux machine has no Secret Service
- **THEN** the key is in a mode-0600 file in the driver's config folder and `semos-sync status` says so

### Requirement: The icon and its activity window
`semos-sync run` SHALL show a menu bar or tray icon with the sync state (synced, syncing, paused, offline, error, signed out) when a desktop session is present. Clicking it SHALL open a small activity window showing what is happening now with progress, the recent activity, notices, the sync history, the shared-folder switches, the locks on synced files with Lock, Extend and Unlock, and Pause or Resume, Open SemOS folder, Settings, Sign out and Quit. Without a desktop session, or with `--no-tray`, the driver SHALL run headless. Only one driver SHALL run per user and SemOS folder.

#### Scenario: Look at activity on the Mac
- **WHEN** the user clicks the menu bar icon while files are being sent
- **THEN** the window shows each file in progress and the recently finished ones

#### Scenario: Sign out from the window
- **WHEN** the user chooses Sign out in the activity window and confirms
- **THEN** the device is removed on the server, the key is deleted, the local files stay, and the icon shows signed out

#### Scenario: Run over SSH
- **WHEN** `semos-sync run` is started in an SSH session with no display
- **THEN** it syncs without an icon

#### Scenario: Second copy
- **WHEN** a second `semos-sync run` starts for the same folder
- **THEN** it exits with an error naming the running one

### Requirement: The activity window's page is local and protected
The activity window's content SHALL be served by the driver on `127.0.0.1` only, reachable only with a random session token, and its text SHALL be in English and Chinese, following the system's language, with no hard-coded text.

#### Scenario: Request without the token
- **WHEN** another program on the computer requests the page without the token
- **THEN** the page answers 401 and changes nothing

#### Scenario: Chinese system
- **WHEN** the system's language is Chinese
- **THEN** every label, notice and button in the window is in Chinese

### Requirement: Everything in the window can be done from the terminal
The program SHALL offer `status [--json] [--open]`, `activity [--follow]`, `history [--limit N] [--json]`, `folders`, `folders sync|unsync <name>`, `locks`, `lock <path> [--minutes N]`, `unlock <path>`, `pause`, `resume`, `update [--check]`, `logout`, `login`, `run`, `service install|uninstall` and `version`. It SHALL print its commands as JSON with `--describe`, and SHALL exit `0` on success, `1` on an error and `2` on a usage error. Commands other than `login`, `run` and `version` SHALL act on the running driver.

#### Scenario: Watch activity over SSH
- **WHEN** the user runs `semos-sync activity --follow` on the Linux machine
- **THEN** each send, fetch, conflict and refusal is printed as it happens

#### Scenario: Pause from the terminal
- **WHEN** the user runs `semos-sync pause` while the driver runs
- **THEN** syncing stops in both directions and `status` reports paused

### Requirement: Running at login
`semos-sync service install` SHALL install and start a macOS LaunchAgent or a Linux systemd user unit (Windows: a Startup shortcut) that runs `semos-sync run`, and `service uninstall` SHALL stop and remove it. On Linux it SHALL say how to keep the driver running without an open session, without changing that itself.

#### Scenario: Linux service
- **WHEN** the user runs `semos-sync service install` on the Linux machine
- **THEN** `systemctl --user status semos-sync` shows it running, and the command mentions `loginctl enable-linger`

### Requirement: Signing out and removal
`semos-sync logout`, and Sign out in the activity window, SHALL remove the device on the server through `DELETE /api/v1/sync/device` and delete the stored key, keeping local files. When the server answers 401 or sends `revoked`, the driver SHALL stop syncing, delete the stored key, keep local files and tell the user to sign in again.

#### Scenario: Removed in the Explorer
- **WHEN** the user removes the Mac under Cloud Files → Devices
- **THEN** the Mac's driver stops syncing at once and shows that the computer was removed


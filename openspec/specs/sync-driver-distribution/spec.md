# sync-driver-distribution Specification

## Purpose
How the sync program is built for each system, signed, published on the server and downloaded, including the link that always gives the newest build.
## Requirements
### Requirement: One self-contained program per system
A build task SHALL produce `semos-sync` for macOS (arm64, amd64), Linux (amd64, arm64) and Windows (amd64), each one file needing nothing else installed, with the version, build time and server address built in, and SHALL write a `SHA256SUMS` file listing each file's sha256, signed with the SemOS release key, which is kept outside every repository and off the server.

#### Scenario: Build on the Mac
- **WHEN** the build task runs on a Mac
- **THEN** the macOS binaries are built there, together with the Linux and Windows ones its containers or cross compilers can make, and `semos-sync version` prints the version on each system

#### Scenario: Build elsewhere
- **WHEN** the build task runs on Linux
- **THEN** it builds what it can and names the targets, such as macOS, that must be built elsewhere

### Requirement: The server offers the program for download with fingerprints
When `[cloud_files].driver_dir` is set, the server SHALL list the binaries in it at `GET /api/v1/sync/driver/releases` (system, architecture, version, size, sha256) and serve each file. `GET /api/v1/sync/driver/latest/<os>-<arch>` SHALL serve the newest file for that system, so a download command keeps working after a new version is published. The Explorer SHALL link from Cloud Files → Devices to a download page that shows each file with its fingerprint, the command to check it on each system, and how to open an unsigned program on macOS and Windows, in English and Chinese. Without `driver_dir`, the page SHALL say the program is not published on this server.

#### Scenario: Download for Linux
- **WHEN** the user opens the download page and downloads the Linux amd64 file
- **THEN** `sha256sum` of the file equals the fingerprint the page shows

#### Scenario: Newest version from a fixed link
- **WHEN** versions 0.1.0 and 0.2.0 are published and the user runs `curl -f -o semos-sync <server>/api/v1/sync/driver/latest/linux-amd64`
- **THEN** the file is version 0.2.0, and an unknown system answers 404 instead of a file

#### Scenario: Not published
- **WHEN** `driver_dir` is not set
- **THEN** the releases endpoint answers an empty list and the page says the program is not published here

### Requirement: The driver updates itself safely
The driver SHALL check the releases endpoint at start and every hour. When a newer version exists for its system, it SHALL download it, verify the Ed25519 signature of `SHA256SUMS` against the public key built into the driver and the file's sha256 against `SHA256SUMS`, wait until nothing is being transferred, keep the old binary, put the new one in place in one step, and restart. It SHALL refuse an update that fails either check, and SHALL refuse updates over plain http unless the build allows it for a test server. If a new version exits within 2 minutes of starting three times in a row, the driver SHALL go back to the previous binary and skip that version. Automatic updates SHALL be on by default, and the user SHALL be able to turn them off and to update on demand.

#### Scenario: New version published
- **WHEN** a newer signed build for the driver's system is placed in `driver_dir`
- **THEN** within an hour the driver installs it between transfers, restarts, and `semos-sync version` shows the new version

#### Scenario: Unsigned or altered update
- **WHEN** the server offers a file whose sha256 or `SHA256SUMS` signature does not verify
- **THEN** the driver keeps running the old version, discards the file, logs the refusal and shows a notice

#### Scenario: Broken release
- **WHEN** a new version crashes on start three times in a row
- **THEN** the driver runs the previous version again, skips the broken one, and shows that the update failed

#### Scenario: Updates turned off
- **WHEN** the user turns off automatic updates
- **THEN** the driver installs nothing by itself, and `semos-sync update` still installs a newer version on demand


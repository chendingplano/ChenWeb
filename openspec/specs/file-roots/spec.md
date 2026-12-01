# file-roots Specification

## Purpose
File roots are folders on the server where SemOS keeps files: user roots (one private Cloud Files folder per user), shared roots and workspace roots, added by an administrator, with a storage folder for trash and versions that is never inside a root. Created by archiving change chat-file-explorer (2026-12-01).
## Requirements
### Requirement: Administrators manage file roots
The system SHALL let administrators list, add, change and remove file roots on a System Admin
page. A file root has a name, an absolute folder on the server that exists, and a kind, `user` or
`shared`. Exactly one `user` root SHALL be marked for new users whenever any `user` root exists.
A `shared` root SHALL be added with a first owner, a user, who receives an *own* grant on the
whole root. Non-administrators SHALL receive 403 from the administration routes.

#### Scenario: Add a shared root with its first owner
- **WHEN** an administrator adds a shared root "Projects" at an existing folder with user U as first owner
- **THEN** the root is stored and U holds an *own* grant with subfolders on the root's top folder

#### Scenario: Refuse a folder that does not exist or overlaps
- **WHEN** an administrator adds a root whose folder does not exist, is not absolute, lies inside or contains another root, or contains the storage folder
- **THEN** the system refuses it and names the reason

#### Scenario: Non-administrator
- **WHEN** a user who is not an administrator calls a file-root administration route
- **THEN** the system answers 403

### Requirement: Administrators get no access to files
Being an administrator SHALL give no access to Cloud Files or Shared Files. The administration
page SHALL show roots, not their contents.

#### Scenario: Administrator opens another user's files
- **WHEN** an administrator without a grant asks for a location in another user's Cloud Files or in a shared folder
- **THEN** the system refuses it as for any other user

### Requirement: Each user has a Cloud Files folder
The first time a user uses the file service, the system SHALL make their Cloud Files folder,
`<root folder>/<user ID>/`, in the user root marked for new users, and record which root it is
in. Later requests SHALL use the recorded root even if another root is marked for new users.

#### Scenario: First use
- **WHEN** user U lists Cloud Files for the first time
- **THEN** the folder `<root>/<U>/` exists, is recorded for U, and the listing is empty

#### Scenario: No user root
- **WHEN** no user root exists and a user opens Cloud Files
- **THEN** the system answers that Cloud Files are not set up, with a message ID

### Requirement: Trash and versions are kept in the storage folder
The system SHALL keep each root's trash and versions under `[cloud_files].store_dir`, in
`<root id>/trash/` and `<root id>/versions/`, never inside a file root. Without `store_dir`, or
with a `store_dir` inside a file root, the file service SHALL answer every request with a message
saying it is not set up.

#### Scenario: Storage folder missing
- **WHEN** `store_dir` is unset and a user opens the Explorer
- **THEN** every file request answers 503 with a message naming `[cloud_files].store_dir`

### Requirement: Locations never escape their folder
Every request SHALL name a location as a space (`cloud` or `shared`), a root (shared only) and a
relative path. The system SHALL refuse a path with `..`, an absolute path, an empty component, a
component starting with a dot, or one that after following links lies outside the user's Cloud
Files folder or the shared root. Items whose names start with a dot, or match `[explorer].hide`,
SHALL never be listed or served.

#### Scenario: Climbing out
- **WHEN** a request names the path `../1043/salary.xlsx` in Cloud Files
- **THEN** the system refuses it and serves nothing

#### Scenario: A link pointing outside
- **WHEN** a folder inside a root holds a link to `/etc` and a request lists it
- **THEN** the system refuses the link's contents

#### Scenario: Hidden items
- **WHEN** a folder holds `.env` and `notes.md`
- **THEN** the listing shows only `notes.md`, and a request for `.env` is refused

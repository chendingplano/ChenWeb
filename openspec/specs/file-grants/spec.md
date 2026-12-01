# file-grants Specification

## Purpose
Users and roles are granted view, edit or own access to shared folders and files, evaluated on every request with no administrator bypass, with a folder grant optionally covering subfolders. Created by archiving change chat-file-explorer (2026-12-01).
## Requirements
### Requirement: Cloud Files are private
Only a Cloud Files folder's user SHALL see or change anything in it. Cloud Files SHALL NOT be
shared.

#### Scenario: Another user
- **WHEN** user V asks for any location in user U's Cloud Files
- **THEN** the system cannot even name it: cloud locations always resolve inside V's own folder

### Requirement: Grants give access to shared folders and files
A grant SHALL name a shared root, a path (a folder or a file), a principal (`user` with a user ID,
or `role` with a configured role key), a level (`view`, `edit` or `own`) and, for a folder,
whether it includes subfolders. A grant on a folder SHALL cover the folder and the files directly
in it; with subfolders, everything below it. A grant on a file SHALL cover that file. When several
grants apply, the highest level SHALL count. *View* allows reading and downloading; *edit* also
allows changing, making, renaming, deleting and restoring; *own* also allows reading and changing
the grants of the folder or file and everything it covers.

#### Scenario: Folder grant without subfolders
- **WHEN** U has a *view* grant without subfolders on `Projects`, which holds `a.md` and folder `old/`
- **THEN** U sees `Projects` and `a.md`, cannot open `old/` or anything in it, and `old/` is not listed

#### Scenario: Role grant
- **WHEN** role `reviewer` has an *edit* grant with subfolders on `Specs` and U holds role `reviewer`
- **THEN** U may change any file below `Specs`

#### Scenario: Highest level counts
- **WHEN** U has *view* through a role and *own* through a user grant on the same folder
- **THEN** U's level there is *own*

### Requirement: Shared Files lists each shared folder by its own name
The Shared Files top level SHALL list one entry for each topmost folder or file covered by the
user's grants, named by its own name, even when the user cannot see the folders above it. A grant
on a path that another of the user's grants already covers SHALL NOT get its own entry.

#### Scenario: Nested grants
- **WHEN** U has grants with subfolders on `Projects` and on `Projects/Specs`
- **THEN** Shared Files lists only `Projects`

### Requirement: Owners manage grants in the Share dialog
A user with *own* on a shared folder or file SHALL be able to list its grants, add grants for
users (found by name or email) and roles, choose the level and whether subfolders are included,
and remove grants. Others SHALL be refused. The user search SHALL require at least two characters,
SHALL return at most 20 users with only their ID, name and email, and SHALL be available only to
users who hold *own* on at least one shared location.

#### Scenario: Owner adds a grant
- **WHEN** an *own* holder adds a *view* grant for role `engineer` on `Projects/spec`
- **THEN** users with role `engineer` see `spec` under Shared Files

#### Scenario: Removing the last owner
- **WHEN** an owner removes the last *own* grant on a shared root's top folder
- **THEN** the system refuses, so that every shared root keeps an owner

#### Scenario: Non-owner
- **WHEN** a user with *edit* asks to change grants
- **THEN** the system answers 403

### Requirement: Grants follow renames
When a shared folder or file is renamed, the system SHALL move the paths of the grants on it and
on everything below it, so that access is unchanged.

#### Scenario: Rename a shared folder
- **WHEN** an *edit* holder renames `Projects/spec` to `Projects/specification`
- **THEN** a grant that was on `Projects/spec/a.md` is now on `Projects/specification/a.md`

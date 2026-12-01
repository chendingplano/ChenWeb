# file-drafts-versions Specification

## Purpose
Edits are kept as drafts until synced; every change to a synced file is kept as a version that can be opened, restored or kept, with conflicts offered as compare, keep both or replace. Created by archiving change chat-file-explorer (2026-12-01).
## Requirements
### Requirement: The editor keeps a private draft on the server
The system SHALL open, in a plain text editor, text, Markdown and Typst files of at most
`edit_max_mb` megabytes, shown whole, where the user may edit; the editor has line numbers, colouring, find and replace, and undo.
The editor SHALL save the user's draft on the server `draft_seconds` after typing stops, and at
once on Command-S or Ctrl-S, and SHALL show when it last saved. A draft SHALL be visible only to
its user and SHALL NOT change the file. Markdown SHALL show a live preview beside the text; Typst
SHALL show a preview compiled from the draft each time the draft is saved.

#### Scenario: Draft is private
- **WHEN** user U types in `spec.md` without syncing
- **THEN** another user opening `spec.md` sees the file as it was, and U's computer-side and assistant-side views are unchanged

### Requirement: Sync Changes writes the draft to the file
**Sync Changes** SHALL write the draft to the file, keep the result as a version, and remove the
draft. Closing the file in the Explorer, closing its window, or closing the browser tab SHALL also
sync. When the tab closes, the page SHALL send one request with the location and, when it fits in
60 KB, the latest text. **Discard changes** SHALL remove the draft. A `.json` file whose text is not
valid JSON SHALL ask before syncing, naming the first error.

#### Scenario: Tab closed
- **WHEN** a user closes the browser tab with an unsynced draft and the request arrives
- **THEN** the file holds the draft text and the draft is gone

#### Scenario: Request lost
- **WHEN** the browser crashes with an unsynced draft
- **THEN** the draft stays on the server

### Requirement: Drafts are offered again on any computer
When a user opens a file for which they have a draft, the editor SHALL open the draft and say when
it was saved, offering to go on, sync or discard. A user SHALL have at most one draft per file. A
second editor window on the same file SHALL be read-only until the user chooses **Edit here**,
after which the first window SHALL become read-only on its next save.

#### Scenario: Resume elsewhere
- **WHEN** a user's draft was saved at 10:42 on one computer and they open the file on another
- **THEN** the editor shows the draft and "Unsynced changes from 10:42"

### Requirement: Changes made meanwhile are never lost
A sync SHALL send the fingerprint the draft began from. If the file changed since, the system SHALL
refuse, keep the draft, and offer **Compare** (both texts side by side), **Keep both** (write the
draft as `<name>-conflict-web-<yyyymmdd>-<hhmm>.<ext>` next to the file) and **Replace** (write the
draft; the other change stays as the previous version).

#### Scenario: Replace keeps the other change
- **WHEN** an assistant changed `plan.md` after U's draft began, and U chooses Replace
- **THEN** `plan.md` holds U's text and the assistant's text is the previous version

### Requirement: Every write keeps a version
Before writing a file through SemOS, the system SHALL store the file's current content as a
version when no version holds it yet (source "on the server"). Each sync, upload and restore SHALL
then add a version with its source, user and time. A version found on the server SHALL replace the
newest version instead of adding one when that version was also found on the server and began less
than `version_window_minutes` ago. Identical content SHALL be stored once.

#### Scenario: First edit of an old file
- **WHEN** a user syncs a change to a file that has no versions
- **THEN** the file has two versions: its original content and the synced text

### Requirement: Users work with versions
For a file they can see, users SHALL list its versions (time, user, source, size), open and download
any version. Users who may edit the file SHALL restore a version, which writes its content as a new
version, and mark a version **Keep**.

#### Scenario: Restore
- **WHEN** a user restores the version from 09:00
- **THEN** the file holds that content and the versions after 09:00 are still listed

### Requirement: Versions are pruned
The system SHALL remove versions older than `version_days` days and the oldest versions beyond
`version_max` per file, but never a kept version or a file's newest version. Rename SHALL carry a
file's versions and drafts to its new path. When a trashed item is removed for good, its versions
and drafts SHALL be removed unless an item exists again at that path. Stored content no version
refers to SHALL be deleted.

#### Scenario: Kept version survives
- **WHEN** a version marked Keep is 90 days old
- **THEN** it is still listed

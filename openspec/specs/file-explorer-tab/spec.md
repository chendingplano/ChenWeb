# file-explorer-tab Specification

## Purpose
The Explorer tab in the Chat control panel: browsing, previews, editing in a window, upload, download, rename, delete and trash, share, and attaching files to a message as docN lines with a send-time check. Created by archiving change chat-file-explorer (2026-12-01).
## Requirements
### Requirement: The Chat control panel has an Explorer tab
The Chat page's control panel SHALL have a fourth tab, **Explorer**, after Dialog, Context and
Settings. The Attach menu's "Photos and files" item SHALL open the control panel on the Explorer
tab. All text SHALL be in English and Chinese.

#### Scenario: Open from the Attach menu
- **WHEN** a user chooses Attach → Photos and files
- **THEN** the control panel opens on the Explorer tab

### Requirement: Top level and listing
The Explorer's top level SHALL list Cloud Files, Shared Files and Trash. Opening a folder SHALL
list folders first, then files, by name; each item SHALL show name, kind, size and modified date,
and whether the user has a draft of it. The user SHALL be able to sort by name, size or date and
filter by name within the folder. A folder with more than 1,000 items SHALL show the first 1,000
and say so. The list SHALL reload when the tab opens, when an assistant's turn ends, and on
Refresh.

#### Scenario: Large folder
- **WHEN** a folder holds 1,500 files
- **THEN** the list shows 1,000 and a note that the rest can be found with the filter

#### Scenario: Turn ends
- **WHEN** an assistant turn ends while the Explorer shows a folder
- **THEN** the folder is listed again

### Requirement: Preview by kind
The Explorer SHALL preview a selected file by its extension: text and source code as text with line
numbers and colouring, at most the first `preview_max_mb` megabytes (the last, for `.log`), saying
how much was left out; Markdown formatted, with images next to the file; PDF in the page viewer;
Office files (`.docx .doc .xlsx .xls .pptx .ppt .odt .ods .odp .rtf`) converted to PDF by
LibreOffice and cached by fingerprint; Typst compiled to PDF, or its errors with file and line;
images as pictures. HTML and SVG SHALL never run scripts. A file of unknown extension SHALL be shown
as text when its first 8 KB are UTF-8 without NUL bytes, else as "No preview" with a Download button.

#### Scenario: Log file
- **WHEN** a user previews a 35 MB `.log` file
- **THEN** the preview shows its last 1 MB and says it shows the last 1 MB of 35 MB

#### Scenario: Typst error
- **WHEN** a `.typ` file fails to compile
- **THEN** the preview lists each error with its file and line instead of a PDF

#### Scenario: Converter missing
- **WHEN** LibreOffice cannot be run and a user previews a `.docx`
- **THEN** the preview says "No preview" with a reason and a Download button

### Requirement: Open in window
The preview area SHALL have **Open in window**, which shows the file in a larger window anchored
beside the button that the user can move and resize. Editing SHALL happen in that window.

#### Scenario: Open a PDF in a window
- **WHEN** a user presses Open in window on a PDF
- **THEN** a movable, resizable window shows the PDF and the page behind stays usable

### Requirement: Make, upload, download, rename and delete
Where the user may edit, the Explorer SHALL offer New folder, New file, Upload (drag files onto the
list, at most `upload_max_mb` megabytes each) and Rename; everywhere the user may see a file it
SHALL offer Download. An upload whose name exists SHALL be refused unless the user chooses Replace.
Rename SHALL never overwrite another item, SHALL warn when the extension changes, and SHALL keep an
open file open under its new name. Delete SHALL ask, naming the item and for a folder how many files
it holds, and SHALL move the item to the trash.

#### Scenario: Upload over an existing name
- **WHEN** a user uploads `plan.md` into a folder that holds `plan.md`
- **THEN** the Explorer asks to replace it; Replace keeps the old content as a version

#### Scenario: Delete a folder
- **WHEN** a user deletes a folder holding 12 files and confirms
- **THEN** the folder moves to the trash and disappears from the list

### Requirement: Trash and restore
Trash SHALL list items deleted in the last `trash_days` days from the user's Cloud Files and from
shared folders the user may edit, with original path, who deleted it and when. Restore SHALL put an
item back where it was if the place is free, and otherwise SHALL leave it in the trash and say so.
Items older than `trash_days` SHALL be removed.

#### Scenario: Place taken
- **WHEN** a user restores `plan.md` while another `plan.md` exists at that place
- **THEN** the item stays in the trash and the Explorer says the place is taken

### Requirement: Select and attach
The user SHALL select items with click, Command/Ctrl-click and Shift-click, across folders; the
selection SHALL show as removable labels. **Attach (n)**, or dragging the selection onto the
message box, SHALL append one line `docN: <path>` per item not already in the message, numbered on
from the highest `docN` already present, at the end of the message; a folder's path SHALL end with
`/`. The path SHALL be the item's assistant path given by the server. The selection SHALL then be
cleared.

#### Scenario: Numbering and repeats
- **WHEN** the message holds `doc1: <path of plan-v1.md>` and the user attaches `plan-v2.md` and `plan-v1.md`
- **THEN** one line `doc2: <path of plan-v2.md>` is added and `plan-v1.md` is not added again

### Requirement: Send-time check of docN lines
Before a message is sent, the Chat page SHALL ask the server to check the paths of its `docN` lines.
A path inside a file root that does not exist or that the user may not see SHALL stop the send,
with the line named. Paths outside every file root SHALL pass unchecked. When the user has a draft
of an attached file, the Chat page SHALL warn that the assistant reads the synced file and offer
**Sync and send** or **Send anyway**. In a walled session, a path the user may see that is not on
the session's folder list SHALL produce a warning naming the line and saying that the assistant
cannot reach it, with **Send anyway** or **Cancel**.

#### Scenario: Unshared file
- **WHEN** a message's line `doc2:` names a shared file the user can no longer see
- **THEN** the message is not sent and the user is told doc2 is not available

#### Scenario: File the assistant cannot reach
- **WHEN** in a walled session a message's line `doc1:` names a file in `/Reports`, which the user holds only through a grant without subfolders
- **THEN** the Chat page warns that the assistant cannot reach doc1 and offers Send anyway or Cancel

### Requirement: The Explorer remembers its place
The Explorer SHALL remember, per browser tab, the current location and the size of the preview
area, and restore them when the user returns to the Chat page.

#### Scenario: Return to Chat
- **WHEN** a user leaves the Chat page while the Explorer shows `Cloud Files/notes` and comes back
- **THEN** the Explorer shows `Cloud Files/notes` again

### Requirement: Every change and refusal is logged
The system SHALL log each change (sync, new file or folder, upload, rename, delete, restore,
version restore, grant, file root change) with the user and the location; each refused request with its
reason. Every message shown to a user SHALL end with a message ID `(MID-yyyymmdd-ss)`.

#### Scenario: Refused path
- **WHEN** a request is refused because its path climbs out of the root
- **THEN** the log records the user, the requested path and the reason

### Requirement: Deleted files can be viewed in the trash
A file in the trash SHALL be viewable, read-only, by the users who may restore it, with the same
previews as any file, until it is removed for good. Its versions SHALL be viewable read-only too.
Nothing in the trash can be edited.

#### Scenario: Preview a deleted file
- **WHEN** a user clicks a file in Trash
- **THEN** the Explorer shows its preview, with no way to edit it, and offers Restore


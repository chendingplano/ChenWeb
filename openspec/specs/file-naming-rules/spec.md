# file-naming-rules Specification

## Purpose
The naming rules for files and folders in Cloud Files and shared folders: allowed characters, length limits, reserved names and case-insensitive uniqueness. Created by archiving change chat-file-explorer (2026-12-01).
## Requirements
### Requirement: Names follow the naming rules
The system SHALL refuse, naming the broken rule, any file or folder name it is asked to make or change (new file, new folder, rename, upload, conflict copy) that breaks these rules:

- allowed characters are A–Z, a–z, 0–9, Chinese characters and Chinese punctuation, space, and
  `- _ . ( )`;
- the name SHALL NOT start with a dot, and SHALL NOT end with a dot or a space;
- the name SHALL NOT be a Windows reserved name (`CON`, `PRN`, `AUX`, `NUL`, `COM1`–`COM9`,
  `LPT1`–`LPT9`), with or without an extension, in any capitals;
- the name SHALL have at most `name_max_chars` characters (default 80), and the path inside Cloud
  Files or the shared root at most `path_max_chars` characters (default 200).

#### Scenario: Accented letter
- **WHEN** a user makes a file named `résumé.md`
- **THEN** the system refuses it, saying `é` is not allowed

#### Scenario: Chinese name
- **WHEN** a user makes a file named `报告（初稿）.md`
- **THEN** the system accepts it

#### Scenario: Reserved name
- **WHEN** a user renames a file to `con.txt`
- **THEN** the system refuses it as a Windows reserved name

### Requirement: Names are unique regardless of capitals
Within a folder, a new or renamed name SHALL be refused when another item's name equals it
ignoring capitals. Changing only the capitals of an item's own name SHALL be allowed. Names SHALL
be stored as typed.

#### Scenario: Same name, other capitals
- **WHEN** `Report.md` exists and a user makes `report.md` in the same folder
- **THEN** the system refuses it

#### Scenario: Change of capitals only
- **WHEN** a user renames `Report.md` to `report.md`
- **THEN** the system accepts it and the file is named `report.md`

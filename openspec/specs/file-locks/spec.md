# file-locks Specification

## Purpose
Lets a user who may edit a shared file reserve it for a set time, so others can read but not change, rename, move or delete it; locks end by themselves, can be extended or released early, and an administrator can force-release one.
## Requirements
### Requirement: A user can lock a shared file
A user who may edit a file in a `shared` file root SHALL be able to lock it for a chosen time. The default SHALL be `lock_default_minutes` and the longest `lock_max_hours`. Files in `user` roots and folders SHALL NOT be lockable. A file has at most one active lock.

#### Scenario: Lock for the default time
- **WHEN** an editor locks a shared file without choosing a time
- **THEN** the lock ends 60 minutes later

#### Scenario: Already locked
- **WHEN** a second user tries to lock a file that is locked
- **THEN** the server refuses and names the holder and the end time

#### Scenario: Too long
- **WHEN** a user asks for a lock longer than the maximum
- **THEN** the server refuses with the maximum

#### Scenario: View only
- **WHEN** a user who may only view a file tries to lock it
- **THEN** the server refuses

### Requirement: A lock stops other users' changes
While a lock is active, the server SHALL refuse every change to the file by anyone but the holder, through the Explorer, the editor, uploads, rename, move, delete, restore and version restore, and SHALL answer `423` naming the holder and the end time. Others SHALL still read it. The holder SHALL keep full access on every device.

#### Scenario: Another user edits
- **WHEN** a user other than the holder syncs an edit of a locked file
- **THEN** the server answers 423 and the file does not change

#### Scenario: Change arrives too late
- **WHEN** a device uploads a version made before the lock reached it
- **THEN** the server refuses it with 423 so that the driver can keep a conflict copy

#### Scenario: Holder works on
- **WHEN** the holder edits from a second device
- **THEN** the change is accepted

### Requirement: Locks are extended, released and expire
The holder SHALL be able to extend a lock; each extension counts from that moment up to `lock_max_hours`. The holder SHALL be told `lock_warning_minutes` before the end. At the end a lock SHALL stop by itself, and unlock SHALL end it early.

#### Scenario: Extension
- **WHEN** the holder extends with 10 minutes left
- **THEN** the lock ends the chosen time after the extension, not later than 24 hours after it

#### Scenario: Expiry
- **WHEN** the end time passes
- **THEN** the file can be changed by others, with no action by anyone

#### Scenario: Notice
- **WHEN** 5 minutes remain
- **THEN** the holder receives a lock notice on the event stream and in the Explorer

### Requirement: Locks are shown where files are used
The Explorer SHALL show a lock on a file's row and in its menu with the holder and end time, with Lock, Extend and Unlock, and the editor SHALL have a Lock button. The sync API SHALL report the locks on a device's synced files so that its driver can make others' locked files read-only.

#### Scenario: Badge
- **WHEN** a file is locked by someone else
- **THEN** its Explorer row shows the lock with the holder's name and the end time, and Edit is not offered

### Requirement: An administrator can force a release
The System Admin area SHALL list all active locks with path, holder and end time, with **Force release**. Release SHALL give the administrator no access to the file, SHALL notify the holder, and SHALL leave anything the holder had not synced as their draft or on their device under the conflict rules.

#### Scenario: Forgotten lock
- **WHEN** an administrator releases a lock held by a user on leave
- **THEN** the lock ends, the holder is notified, and the administrator still cannot open the file

#### Scenario: Not an administrator
- **WHEN** a user who is not an administrator calls force release
- **THEN** the server refuses

### Requirement: Locks follow the file
A rename or move of a locked file by its holder SHALL keep the lock on the new path. Deleting a file SHALL end its lock.

#### Scenario: Holder renames
- **WHEN** the holder renames a locked file
- **THEN** the lock stays on the renamed file


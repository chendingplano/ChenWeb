## ADDED Requirements

### Requirement: Deleted files can be viewed in the trash
A file in the trash SHALL be viewable, read-only, by the users who may restore it, with the same
previews as any file, until it is removed for good. Its versions SHALL be viewable read-only too.
Nothing in the trash can be edited.

#### Scenario: Preview a deleted file
- **WHEN** a user clicks a file in Trash
- **THEN** the Explorer shows its preview, with no way to edit it, and offers Restore

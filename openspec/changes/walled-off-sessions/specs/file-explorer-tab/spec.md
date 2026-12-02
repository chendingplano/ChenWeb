## MODIFIED Requirements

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

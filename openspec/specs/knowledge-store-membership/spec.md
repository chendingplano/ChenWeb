# knowledge-store-membership Specification

## Purpose
TBD - created by archiving change knowledge-store-membership. Update Purpose after archive.
## Requirements
### Requirement: A document can belong to several stores
`kb.knowledge_store_inputs` SHALL list every store a document belongs to, one row per store and
document, with who added the store and when. A document SHALL always belong to its home store
(`kb.inputs.home_knowledge_store_id`). Deleting a store SHALL remove its memberships; deleting a
document SHALL remove its memberships.

#### Scenario: Existing documents after the migration
- **WHEN** the migration runs on a database whose documents each have a home store
- **THEN** every document has exactly one membership row, for its home store

#### Scenario: Existing duplicate record
- **WHEN** the migration finds a document marked as a duplicate of an earlier document
- **THEN** the earlier document also becomes a member of the duplicate's home store

### Requirement: Upload into an ordered list of stores
An upload SHALL name one or more stores in the form field `knowledge_store_ids`, in order. The
first store SHALL be the home store of every new document the upload creates, and every new
document SHALL become a member of every named store. The upload SHALL be refused when the list is
empty, names a store that does not exist or is not active, or names a store the user may not use
(see `knowledge-store-access`). Claims from the pending-files folder SHALL follow the same rules
with a JSON field `knowledge_store_ids`.

#### Scenario: Upload into two stores
- **WHEN** a user uploads a new file with `knowledge_store_ids` 3 then 8, and may use both
- **THEN** the new document has home store 3 and is a member of stores 3 and 8

#### Scenario: Upload names a store the user may not use
- **WHEN** a user uploads with `knowledge_store_ids` 3 and 9, and may not use store 9
- **THEN** the upload is refused, the message names store 9, and no document is created

### Requirement: Repeat uploads join the existing document
When an uploaded file's MD5 equals the MD5 of an existing document, the upload SHALL NOT create a
document. It SHALL add each named store to the existing document's memberships and report the
existing document's ID as joined. The existing document SHALL keep its home store, and SHALL NOT
be parsed, processed or indexed again because of the upload. This SHALL apply whatever the
existing document's processing state. A ZIP archive SHALL always be extracted; each file inside it
SHALL join an existing document with the same MD5 instead of creating a new one.

#### Scenario: Same file into a second store
- **WHEN** document 41 (home store 3) has MD5 `abc`, and a user uploads a file with MD5 `abc` into store 8
- **THEN** no document is created, document 41 becomes a member of store 8, its home store stays 3, and the response lists 41 as joined

#### Scenario: File inside a ZIP already known
- **WHEN** a ZIP uploaded into store 8 contains a file whose MD5 matches document 41
- **THEN** document 41 becomes a member of store 8 and no child document is created for that file

### Requirement: Change the stores of an existing document
`PUT /api/v1/kb/inputs/:id/stores` with `knowledge_store_ids` SHALL replace the document's
memberships with the given stores. The list SHALL contain the home store. The user SHALL be allowed
to use every store added and every store removed.

#### Scenario: Add a store to a document
- **WHEN** a user sets document 41's stores to 3 and 8, where 3 is its home store
- **THEN** document 41 is a member of 3 and 8

#### Scenario: Remove the home store
- **WHEN** a user sets document 41's stores to 8 only, where 3 is its home store
- **THEN** the request is refused and memberships are unchanged

### Requirement: Store-scoped document lists use membership
Listing inputs with `knowledge_store_id` SHALL return the documents that are members of that
store, and each listed document SHALL carry its `knowledge_store_ids`.

#### Scenario: List a store's documents
- **WHEN** document 41 (home store 3) is a member of store 8 and a user lists inputs with `knowledge_store_id=8`
- **THEN** document 41 is listed, with `knowledge_store_ids` 3 and 8

### Requirement: Documents without a home store receive the default
At startup, documents with no home store SHALL receive the configured default home store and its membership, and the server SHALL log how many were assigned. An absent, ambiguous or inactive default SHALL leave documents unchanged and report an error. Existing home stores SHALL be preserved.

#### Scenario: Legacy documents without stores
- **WHEN** startup finds 16 documents with no home store and the default resolves to one active store
- **THEN** those 16 documents receive that home store and membership, and subsequent starts assign none


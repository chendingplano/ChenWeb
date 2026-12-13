# benchmark-documents Specification

## Purpose
Benchmark documents are made-up documents whose planted statements have known answers, written against a reference document in the knowledge base to test one reviewer. This spec covers how they are recorded, where their files are kept, how a reference is chosen, how answers are checked, the Recent Activities entry, the limits of the skill that makes them, and how the Compliance Review keeps them out of its candidate search.
## Requirements
### Requirement: Benchmark document records
The system SHALL keep one row in `testbed.benchmark_documents` for each benchmark document. The row
SHALL name the reviewer it was made for, its reference records, its title, language, folder, files
with their checksums, the number of statements per expected answer, its status (`draft`, `ready` or
`retired`), the imported record when there is one, who made it and when. The system SHALL keep one
row in `testbed.benchmark_document_items` for each planted statement, with its clause number, its
exact text, the expected answer, the deciding reference record, clause and quote, and the reason.
A clause number SHALL be unique within its document.

#### Scenario: A compliance benchmark document is recorded
- **WHEN** a benchmark document for the compliance reviewer with 26 statements is created
- **THEN** one `testbed.benchmark_documents` row has `reviewer = 'compliance'`, its reference
  records and `status = 'ready'`, and 26 `testbed.benchmark_document_items` rows hold its statements

#### Scenario: Two statements with the same clause number
- **WHEN** two items of one document are stored with the same clause number
- **THEN** the database rejects the second

### Requirement: Benchmark document files
A benchmark document's files SHALL be stored in `$DATA_HOME_DIR/benchmark/<reviewer>/<id>/`: the
Markdown source, the Typst file, the PDF, the answer key and a README. Nothing SHALL be stored in a
Git repository. The PDF SHALL contain the text of every planted statement; a document whose PDF does
not SHALL NOT be marked `ready`.

#### Scenario: Files of a ready document
- **WHEN** a benchmark document is `ready`
- **THEN** its folder holds `document.md`, `document.typ`, `document.pdf`, `answer-key.json` and
  `README.md`, and their checksums match the row's `files`

#### Scenario: Rendering loses a statement
- **WHEN** a statement's text cannot be found in the PDF's extracted text
- **THEN** the document stays `draft`, and the skill names the statement

### Requirement: Choosing a reference document
When the user names no reference document, the skill SHALL propose reference documents that no
benchmark document for the same reviewer uses, that meet the reviewer's requirements (for
compliance: about 100 metrics and 100 provisions extracted, and a scope with measurable
requirements), and SHALL use the first unless the user picks another. When the user names one, the
skill SHALL use it, and SHALL warn when a benchmark document for the same reviewer already uses it.

#### Scenario: No reference given
- **WHEN** the user asks for a compliance benchmark document without a reference
- **THEN** the skill proposes three qualifying references not used by a compliance benchmark
  document, with the reason for each, and uses the first unless the user picks another

#### Scenario: A used reference is given
- **WHEN** the user names a reference already used by a compliance benchmark document
- **THEN** the skill says which benchmark document uses it before going on

### Requirement: Checked answers
Every statement's expected answer SHALL be checked against the reference before the document is
`ready`: the deciding text SHALL be quoted from the reference, arithmetic and table lookups SHALL be
redone, and a statement with more than one reasonable answer SHALL be rewritten or removed. Each
stored item SHALL hold its quote and reason, except that a statement outside the reference's
requirements holds no quote.

#### Scenario: An answer is stored
- **WHEN** a statement is stored as `not_compliant`
- **THEN** its row holds the reference record, the clause, a quote from the reference and the reason
  with any arithmetic

### Requirement: Recent Activities entry
When a benchmark document becomes `ready`, the skill SHALL add one Recent Activities entry with
activity type `benchmark`, written in every configured language, naming the document, its reviewer,
its reference and its number of statements.

#### Scenario: Entry added
- **WHEN** a compliance benchmark document becomes `ready`
- **THEN** `kb.recent_activities` has one row per configured language with the same `group_id` and
  `activity_type = 'benchmark'`

### Requirement: The skill stops after creating the files
The skill SHALL NOT import a benchmark document, run a reviewer or score a run.

#### Scenario: After creation
- **WHEN** the skill has made a document `ready`
- **THEN** no `kb.inputs` record, review run or model call of a reviewer has been created by it

### Requirement: Compliance search excludes benchmark documents
Compliance Review SHALL exclude from its candidate search every record whose MD5 equals the MD5 of
any benchmark document's PDF or Markdown file, and every record named as a benchmark document's
imported record, whatever the benchmark document's status. If this lookup fails, the review run
SHALL fail. Reviewing a benchmark document itself SHALL remain possible.

#### Scenario: A real document is reviewed
- **WHEN** a benchmark document's PDF has been imported as record 900, and record 818 is reviewed
- **THEN** no candidate of the review comes from record 900

#### Scenario: A benchmark document is reviewed
- **WHEN** record 900, a benchmark document, is reviewed
- **THEN** the review runs, and its candidates come from records that are not benchmark documents

#### Scenario: The lookup fails
- **WHEN** the query for benchmark documents fails
- **THEN** the review run is marked failed, with the error recorded


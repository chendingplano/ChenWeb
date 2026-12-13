## Why

The Compliance Review can only be measured on documents whose right answers are known. The labelled
test set of 2026-12-13 (records 818 and 825) had no candidate written for the reviewed document's own
kind of object, so the right number of compliant and not compliant verdicts was zero. It showed
wrong verdicts, but it could not show missed ones.

A made-up document, written against a standard that is already in the knowledge base, gives exact
answers without labelling: every statement is planted to be compliant, not compliant, undetermined,
or outside the standard. One was written by hand for GB/T 18837—2015. Doing this again for other
reference documents, and later for other reviewers, needs a repeatable procedure, a record of which
reference documents were used, and a place for the files.

Once imported, a made-up document is a document like any other. The compliance search covers every
knowledge store, so its metrics and provisions would become candidates in reviews of real
documents, and a review of its reference document would find a near copy of its own requirements.

## What Changes

- A new skill, `create-benchmark-document`. Given a reviewer (compliance first) and optionally a
  reference document, it:
  - picks a reference document not used before for that reviewer, when none is given;
  - writes a made-up document in Markdown with planted statements;
  - writes the expected answer for each statement, and checks each answer against the reference;
  - renders the Markdown as a PDF;
  - writes a README;
  - saves the files under `$DATA_HOME_DIR/benchmark/`;
  - records the document and its statements in the database;
  - adds a Recent Activities entry.

  It does not import, review or score the document.
- Two new tables in the `testbed` schema:
  - `testbed.benchmark_documents`: one row per document, naming the reviewer it was made for, its
    reference documents, its files and their checksums;
  - `testbed.benchmark_document_items`: one row per planted statement, with its exact text, the
    expected answer, and the reference clause and quote that decide it.
- Compliance Review excludes benchmark documents from its candidate search, matching imported
  records by the MD5 of the benchmark document's files. A benchmark document can still be reviewed
  itself.
- The hand-written test document in `ChenWeb/benchmark/compliance/` is removed, and made again
  through the skill as the first benchmark document.

## Non-goals

- Importing, reviewing and scoring a benchmark document. These cost paid model calls and need
  approval each time; a later skill will do them.
- Grounding for Markdown documents. Today the document viewer highlights an artifact's source only
  for PDF documents, from the coordinates the PDF parser writes into the line file. A Markdown
  document is shown in a plain frame, and its line file has no coordinates. That is why a benchmark
  document gets a PDF. Highlighting in Markdown documents would be a separate change.
- Benchmark documents for reviewers other than compliance. The tables and the skill allow them; each
  reviewer needs its own reference file in the skill, written when it is first needed.

## Capabilities

### New Capabilities
- `benchmark-documents`: made-up documents with planted statements and known answers, made for one
  reviewer against reference documents in the knowledge base; their files, records and creation
  procedure.

### Modified Capabilities
- None. The compliance reviewer's spec (`compliance-review-redesign`) is not archived yet, so the
  exclusion of benchmark documents is stated in the new capability.

## Impact

- New goose migration in `project_migrations/` for the two `testbed` tables.
- `server/api/doc-reviews/review-compliance.go`: the excluded records also include benchmark
  documents' records.
- New skill in `~/Workspace/.agents/skills/create-benchmark-document/`, with a reference file for
  the compliance reviewer and scripts to render the PDF and record the document.
- Files under `$DATA_HOME_DIR/benchmark/`; nothing in Git.
- Devdoc 2026111201 (compliance reviewer): the exclusion. A new devdoc for benchmark documents.
- Tools used: `pandoc` and `typst` (both installed), with a Chinese font for Chinese documents.

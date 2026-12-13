## Context

The Compliance Review compares what a reviewed document does or claims (its activities) with
candidates found in the knowledge base: metrics, provisions and text from other documents. The
existing gold set (`testbed.compliance_gold_*`, skill `compliance-review-benchmark`) labels a real
document's activities and candidates by agent. It is realistic but costly, and on the documents
labelled so far no candidate was written for the reviewed document's own kind of object.

On 2026-12-13 a made-up specification for a multi-split air-conditioning unit was written by hand
against GB/T 18837—2015 (record 818). Its 26 numbered statements were planted with known answers:
10 compliant, 8 not compliant, 4 undetermined and 4 outside the standard. This change turns that into
a repeatable procedure.

Facts this design relies on:

- `kb.recent_activities` is row-per-language (`en`, `zh-cn`) sharing a `group_id`. The `fix-bugs`
  skill shows how an agent adds an entry with `psql`.
- The document viewer highlights an artifact's source only for PDF documents, using the coordinates
  the PDF parser writes into the line file. Markdown documents are shown in a plain frame, and their
  line files have empty coordinates.
- `pandoc` converts Markdown to Typst, and `typst compile` produces a PDF. A test with the hand-made
  document and the font Songti SC gave a PDF whose text extracts correctly.
- The compliance reviewer already excludes records from its search: the reviewed record and every
  record with the same MD5 (`excludeIDs`, one lookup per review). A failed lookup fails the run.
- `kb.inputs.md5` is the MD5 of the uploaded file's bytes. An upload of a file already in
  `kb.inputs` joins the existing record.

## Goals / Non-Goals

**Goals:**
- One skill that makes a benchmark document for a reviewer: picks or takes a reference, writes the
  document and its answers, checks the answers, renders a PDF, saves the files and records them.
- A record of every benchmark document and its statements in the database, usable by any reviewer.
- Benchmark documents never become candidates in other reviews.

**Non-Goals:**
- Import, review and scoring (a later skill).
- Grounding in Markdown documents.
- Reference files for reviewers other than compliance.

## Decisions

### D1. Tables in `testbed`, not `kb`

All labelled and benchmark data is already in `testbed` (`compliance_gold_*`, `metric_benchmark_runs`,
`provisions`, ...). The `kb.benchmark_*` tables belong to the doc-processor benchmark tool, which
runs pipelines, not reviewers. So the tables are `testbed.benchmark_documents` and
`testbed.benchmark_document_items`, created by a goose migration in `project_migrations/`.

### D2. `testbed.benchmark_documents`

One row per benchmark document. Its own primary key is `BIGSERIAL`; no shared ID is needed.

| Field | Type | Meaning |
|---|---|---|
| `id` | bigserial | Primary key; also names the document's folder |
| `reviewer` | text, not null | The reviewer it was made for, as named in `[reviewers.<name>]` (`compliance`) |
| `reference_record_ids` | bigint[], not null | The `kb.inputs` records its answers are decided against; at least one for compliance |
| `title` | text, not null | The made-up document's title |
| `doc_lang` | text, not null | Language of the document (`zh-cn`, `en`) |
| `folder` | text, not null | Folder relative to `$DATA_HOME_DIR/benchmark/` |
| `files` | jsonb, not null | Per file (`document.md`, `document.pdf`, `answer-key.json`, `README.md`): name, SHA-256, MD5, size |
| `item_counts` | jsonb, not null | Statements per expected answer, e.g. `{"compliant":10,...}` |
| `status` | text, not null | `draft` (being written), `ready`, `retired` |
| `input_record_id` | bigint, null | The `kb.inputs` record once imported; set by the later skill |
| `notes` | text, not null, default `''` | Anything the creator or a user should know |
| `created_by` | text, not null | The agent and model, or the user |
| `created_at`, `updated_at` | timestamptz | |

`status` is checked with `CHECK (status IN ('draft','ready','retired'))`. `reviewer` is free text;
the skill checks it against `doc-review.local.toml`.

### D3. `testbed.benchmark_document_items`

One row per planted statement.

| Field | Type | Meaning |
|---|---|---|
| `id` | bigserial | Primary key |
| `benchmark_document_id` | bigint, not null, FK, on delete cascade | |
| `item_key` | text, not null | The statement's clause number in the document (`6.3`); unique per document |
| `statement` | text, not null | The statement's exact text as written in `document.md` |
| `expected` | text, not null | The expected answer; allowed values per reviewer (compliance: `compliant`, `not_compliant`, `undetermined`, `no_requirement`) |
| `reference_record_id` | bigint, null | The reference document that decides it; null for `no_requirement` |
| `reference_clause` | text, not null, default `''` | Clause, table or row in the reference |
| `reference_quote` | text, not null, default `''` | The deciding text, quoted from the reference |
| `reason` | text, not null | Why the answer follows, with any arithmetic |

The exact statement text matters more than the clause number. The reviewer reports findings by line
in the imported document, and after the PDF parser those lines differ from the Markdown's. A scorer
finds each statement's lines by its text.

Allowed `expected` values are not a database check, because they differ per reviewer. The skill's
reference file for each reviewer lists them, and its record script rejects others.

### D4. Files

```
$DATA_HOME_DIR/benchmark/<reviewer>/<id>/
  document.md        the source, written by the agent
  document.typ       the Typst file the PDF is built from
  document.pdf       the PDF to import
  answer-key.json    the statements and answers (the same content as the item rows)
  README.md          what the document tests, its reference, its counts
```

The database is the record; `answer-key.json` is a copy for reading and for use without the
database. Nothing is stored in Git: ChenWeb is a public repository, and test data belongs in the
database and the data folder.

The folder is named by the row's `id`. The skill inserts the row as `draft` first, writes the files,
then stores checksums and counts and sets `ready`. A `draft` row left behind by a failed run is
visible and can be deleted.

### D5. PDF

`pandoc document.md -t typst -s -V mainfont=<font> -o document.typ`, then
`typst compile document.typ document.pdf`. The font is checked first with `typst fonts`. For Chinese
documents the skill uses the first available of Songti SC, Noto Serif CJK SC and Source Han Serif SC,
and stops naming them when none is installed. After rendering, the skill extracts the PDF's text
and checks that every statement can be found in it, ignoring whitespace and line breaks. A statement
that cannot be found means the rendering lost or changed text, and the document is not marked
`ready`.

The PDF is what gets imported, so the PDF parser writes a line file with coordinates and the viewer
can highlight each artifact.

### D6. Picking a reference

When the user gives no reference, the skill proposes three and uses the first unless the user picks
another. A reference qualifies when:

- no `testbed.benchmark_documents` row for the same reviewer lists it in `reference_record_ids`;
- for compliance, it has at least about 100 metrics and 100 provisions extracted;
- it is a product or system standard with measurable requirements, not a test-method standard, a list
  of terms or a guideline. The skill reads its scope clause to decide.

A reference that also has a document in the knowledge base for a close but different kind of object
(GB/T 18837 and GB/T 25857, for example) is preferred: candidates from that document must not give
strong verdicts, which also tests the scope check.

### D7. Writing and checking the answers

The reviewer's reference file in the skill (`references/compliance.md` for compliance) sets:

- the kinds of statement and how many of each: for compliance, at least 8 compliant, 8 not compliant,
  4 undetermined and 4 outside the standard, about 25 in all;
- a mix of statements decided by a stated value, by arithmetic from two stated values, and by a
  table lookup;
- one statement per numbered clause, so each is one activity;
- declarations (nominal values) in their own clauses, with no answer of their own;
- made-up names only: no real manufacturer, product or person, and no text from customer documents.

After writing, the agent checks every answer in a separate pass: it quotes the deciding text from
the reference's line file, redoes any arithmetic or table lookup, and confirms that no other clause
of the reference changes the answer. A statement with more than one reasonable answer is rewritten
or removed. The quote and the reason go into the item rows.

### D8. Excluding benchmark documents from the compliance search

`excludeIDs` adds every `kb.inputs` record whose `md5` equals the MD5 of any benchmark document's
`document.pdf` or `document.md`, plus every non-null `input_record_id`. Matching by MD5 works even
when the later import skill has not set `input_record_id` yet. Retired benchmark documents are still
excluded: their records remain made-up text.

The lookup is one query per review, cached with the rest of the exclusion. If it fails, the run fails
as a failed exclusion does today, so a review never silently includes made-up candidates.

The reviewed record is not affected: a benchmark document can be reviewed, and the other benchmark
documents are excluded from its candidates too.

### D9. Recent Activities

When a document reaches `ready`, the skill adds one entry to `kb.recent_activities` with
`activity_type = 'benchmark'`, one row per configured language sharing a `group_id`, as the
`fix-bugs` skill does. Example: "Created benchmark document 3 for Compliance Review, against
GB/T 18837—2015 (26 statements)" / "为合规审查创建基准文档 3，参考 GB/T 18837—2015（26 条陈述）".

### D10. The skill

`~/Workspace/.agents/skills/create-benchmark-document/`:

- `SKILL.md`: inputs (reviewer, optional reference record, optional language), the steps of D4–D9,
  and what it does not do.
- `references/compliance.md`: D7's rules and allowed answers for the compliance reviewer.
- `scripts/pick_reference.py`: lists qualifying references for a reviewer (D6).
- `scripts/render_pdf.sh`: D5, including the text check.
- `scripts/record.py`: inserts the draft row, then stores the items from `answer-key.json`, the
  checksums and counts, sets `ready` and adds the Recent Activities entry, in one transaction for the
  last step. Credentials come from `ChenWeb/.env` through `PG*` environment variables.

It is model-invoked only when the user asks for a benchmark document; it never imports or runs a
reviewer.

## Reused modules

Searched the module catalogue and code for benchmark data, Recent Activities and Markdown-to-PDF:

- `kb.recent_activities` insertion as in the `fix-bugs` skill: reused.
- `excludeIDs` in the compliance reviewer: extended.
- `compliance-review-benchmark` (agent-labelled gold for real documents): a different method; kept
  separate. A later scoring skill may read both.
- No existing Markdown-to-PDF helper; the Typst upload path converts Typst to PDF on the server for
  uploads, but the skill needs the PDF before upload, so it calls `typst` directly.

## Risks / Trade-offs

- **Wrong answers in the key.** The agent writes both the statements and the answers. The check pass
  (D7) and the stored quotes make every answer verifiable by a person.
- **Made-up documents are cleaner than real ones.** Results on them are an upper bound; real
  documents stay in the gold set.
- **The PDF parser may garble the document.** The text check (D5) covers rendering, not parsing. The
  later import skill should check the parsed lines too.
- **A benchmark document imported before its row exists** would not be excluded. The skill records
  the row before writing the PDF, and the import skill imports only from a `ready` row.

## Migration Plan

1. Apply the migration (`doc-service --migrate-only`).
2. Deploy the reviewer change; with an empty table it excludes nothing extra.
3. Create the skill; make the multi-split document again through it, as benchmark document 1, and
   delete `ChenWeb/benchmark/compliance/`.

Rollback: revert the reviewer change; the tables can stay.

## Open Questions

- Should the scoring skill count a statement as found when any candidate from the reference gives
  the expected verdict, or require that no candidate gives a conflicting one? Decided with the
  scoring skill.

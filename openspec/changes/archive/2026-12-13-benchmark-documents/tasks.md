## 1. Tables

- [x] 1.1 Goose migration in `project_migrations/`: `testbed.benchmark_documents` and `testbed.benchmark_document_items` as in design D2 and D3 (status check, unique `(benchmark_document_id, item_key)`, cascade delete, table and column comments)
- [x] 1.2 Apply with `doc-service --migrate-only` on the development database and check both tables
- [x] 1.3 Table docs for both tables (`create-table-doc` skill)

## 2. Compliance search exclusion

- [x] 2.1 `excludeIDs`: add the records matched by benchmark documents' file MD5s and `input_record_id`s (design D8), one query per review, through a field like `duplicateIDs` so tests can stub it
- [x] 2.2 Tests: benchmark records are excluded from a real document's search; a benchmark document can be reviewed and other benchmark records are excluded from it; a failed lookup fails the run
- [x] 2.3 `go build ./...`, `go vet ./...`, `go test ./server/api/doc-reviews/...`

## 3. Skill

- [x] 3.1 `~/Workspace/.agents/skills/create-benchmark-document/SKILL.md`: inputs, steps (pick or take a reference, draft row, write document, check answers, render PDF, README, record, Recent Activities), and what it never does
- [x] 3.2 `references/compliance.md`: statement kinds and counts, allowed answers, how to check each answer (design D7)
- [x] 3.3 `scripts/pick_reference.py`: qualifying references for a reviewer, excluding used ones (design D6)
- [x] 3.4 `scripts/render_pdf.sh`: pandoc → Typst → PDF with an available CJK font, then the statement text check (design D5)
- [x] 3.5 `scripts/record.py`: draft row, then items, checksums, counts, `ready` and the Recent Activities entry (design D9); rejects answers the reviewer's reference file does not allow
- [x] 3.6 Symlinks so the skill is found (`~/.claude/skills/` and `~/Workspace/.claude/skills/`)

## 4. First document

- [x] 4.1 Make the multi-split document against GB/T 18837—2015 (record 818) again through the skill, as benchmark document 1
- [x] 4.2 Delete `ChenWeb/benchmark/compliance/`
- [x] 4.3 Run the skill once without a reference, and check that it proposes three unused qualifying references (stop after the proposal)

## 5. Documentation and release

- [x] 5.1 New devdoc for benchmark documents (purpose, tables, files, skill, exclusion, Markdown grounding not supported)
- [x] 5.2 Devdoc 2026111201: the search excludes benchmark documents
- [x] 5.3 Release item: `release-tool add-item --type "new feature" --component ChenWeb "Benchmark documents: made-up documents with known answers for testing reviewers; Compliance Review excludes them from its search"`

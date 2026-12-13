## 1. Scope prompt and its test (before the code relies on it)

- [x] 1.1 Write `prompts/prompt-review-compliance-scope-v1.md`: domain-neutral; input is two documents (title, number, first 60 lines); output `reviewed_object`, `source_object` (report language) and `scope` `same` | `broader` | `other`, with narrower, sibling and closely related kinds named as `other`
- [x] 1.2 Test it on the document pairs of records 818 and 825 from the 2026-12-13 test set (all expected `other`, including GB/T 18837 vs GB/T 25857) and on at least one pair expected `same` or `broader`; run twice, with and without reasoning, and record the answers and the cost in the devdoc
- [x] 1.3 If the test fails, stop and report to the user before task group 4

## 2. Settings

- [x] 2.1 `ReviewAspectConfig`: add `simple_version` (bool), `simple_version_prompt`, `scope_check` (bool), `scope_prompt`
- [x] 2.2 `complianceSettings` and `configure`: load only the prompts the mode uses; require `simple_version_prompt` (and `scope_prompt` with `scope_check`) in simple mode; stop with an error naming both settings when `scope_check` is true without `simple_version`; report all problems at once; log once that `effort` and `verifier_prompt` are unused in simple mode
- [x] 2.3 `runContext`: add `simple_version` and `scope_check` to the settings; list only the prompts of the stages used
- [x] 2.4 Tests: each mode's required settings, the scope-check-without-simple error, full mode unchanged

## 3. Combined call

- [x] 3.1 New `review-compliance-simple.go`: build the request (prompt, review header, unit evidence, activity view, candidates c1..cN), split at 60 candidates, call through `callWithTries` with stage `simple`
- [x] 3.2 Answer check: every key exactly once, verdict one of four values, analysis for strong verdicts, quotes and lines through `checkComplianceVerdict` with binding `mandatory`; all problems reported together, naming key and field
- [x] 3.3 `reviewUnit` branch: in simple mode, skip the relevance loop, the judgement batches and the verification; record a failed call as `relevance_failed` for that activity's candidates
- [x] 3.4 Map the answers to relevance decisions and verdicts as in design D3, so `complianceActivityRecords` stores them unchanged
- [x] 3.5 Tests (stub model): request layout; 30 and 75 candidates; each verdict stored as D3 says; a missing key and a wrong quote produce one correction request naming them; three wrong answers give `relevance_failed` and a failed run; full mode still makes relevance, judgement and verification calls

## 4. Scope check

- [x] 4.1 Per-review cache keyed by (reviewed record, source record), filled once per pair (`sync.Map` + `sync.Once`, like the plans)
- [x] 4.2 Scope call input from `kb.inputs` (title, doc_no) and `LoadRecordLinesByID` (first 60 lines, 300 characters each), through `callWithTries` with stage `scope`; answer check names wrong or missing fields
- [x] 4.3 Apply the answer to strong verdicts: `other` → `undetermined` with the note naming both objects; failed scope call → `undetermined` with its note, error recorded, run failed; unknown source record → `undetermined` with its note
- [x] 4.4 Tests: one call for eight strong verdicts on one source document; no call without a strong verdict; `same`/`broader` keep the verdict; `other` downgrades it; failed call and unknown source record; scope check off makes no call

## 5. Configuration, docs and release

- [x] 5.1 `doc-review.local.toml` `[reviewers.compliance]`: add `simple_version = false`, `simple_version_prompt = "prompt-review-compliance-simple-v2.md"`, `scope_check = false`, `scope_prompt = "prompt-review-compliance-scope-v1.md"`, each with a comment
- [x] 5.2 Devdoc 2026111201: a section on the simple version (calls, verdicts and how they are stored, the scope check and its per-document limitation, the 2026-12-13 test results) and the new settings in its Configuration section
- [x] 5.3 `go build ./...`, `go vet ./...` and `go test ./server/api/doc-reviews/...` from ChenWeb pass
- [x] 5.4 Release item: `release-tool add-item --type "new feature" --component ChenWeb "Compliance Review: optional simple version with one call per activity and an optional per-document scope check"`

## 6. Live check

- [ ] 6.1 Ask the user before starting a review run (it uses paid model calls)
- [ ] 6.2 Review record 818 with `simple_version = true` and `scope_check = true`; compare calls, tokens, failed calls and strong verdicts with run 29074, and record the results in the devdoc
- [ ] 6.3 Add a document whose candidates are written for its own kind of object to the test set, and measure whether the simple version finds its compliant and not compliant verdicts

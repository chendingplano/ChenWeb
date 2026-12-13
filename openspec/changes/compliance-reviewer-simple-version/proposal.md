## Why

Compliance Review makes many model calls: one relevance check per activity, then one judgement call per
unit for every 20 activity–candidate pairs, then a verification call for the compliant and not compliant
verdicts. On the same 30 activities of records 818 and 825 it made 69 calls with 505k input and 117k
output tokens, and its judgement left 41 of the 352 kept candidates without a verdict because all
three tries failed. A test on 2026-12-13 showed that one call per activity can do the relevance check and
the judgement together: 30 calls, about 320k input and 10k output tokens, no wrong answers, 85–87% of
the relevant candidates kept (the current relevance check keeps 91%) and fewer false compliant verdicts.
The user wants this cheaper version as an option.

The same test showed one weakness that neither version handles: a candidate written for a different
kind of object (for example a standard for low-ambient-temperature heat pumps, used for a document on
multi-split air conditioners) can still come out compliant. The user decided on 2026-12-13 that such a
candidate can never make an activity compliant or not compliant. Reasoning did not fix it and cost
17 times the output. A separate, small check per pair of documents does, and the user wants it as an
option.

## What Changes

- New setting `simple_version` (true or false, default false) in `[reviewers.compliance]`. When true,
  the reviewer makes **one call per activity** with a new prompt (`simple_version_prompt`,
  `prompt-review-compliance-simple-v2.md`) instead of the relevance check and the judgement, and makes
  **no verification call**. Activities, units, search, evidence window, the three tries, error handling
  and storage stay as they are.
- The simple call gives each candidate one of four verdicts: `compliant`, `not_compliant`, `relevant`
  or `irrelevant`. Only `compliant` and `not_compliant` carry an analysis, a candidate quote and a
  document quote with line numbers. Code checks the quotes the same way as the judgement's.
- Storage, without a schema change: `irrelevant` is stored like a candidate the relevance check
  removed (status `rejected`, no score); `relevant` is stored as a judged candidate with verdict
  `undetermined` and the note that the simple version does not judge it further; `compliant` and
  `not_compliant` are stored as judged with the analysis as summary and binding `mandatory`.
- New setting `scope_check` (true or false, default false), read only when `simple_version` is true.
  When true, before a compliant or not compliant verdict is kept, the reviewer asks once per pair of
  documents (the reviewed document and the candidate's source document) whether the source document's
  requirements are written for the same kind of object, a broader class that includes it, or another
  kind. New prompt `scope_prompt` (`prompt-review-compliance-scope-v1.md`). The answer is cached for the
  review. A verdict whose source document is `other` becomes `relevant` (stored as undetermined) with a
  note naming the two objects. If the scope call fails after three tries, the verdict becomes
  undetermined with a note, and the error is recorded like any other.
- The run settings stored with every finding record `simple_version` and `scope_check`, and the
  prompts used, so runs of the two versions can be told apart.
- `effort` and `verifier_prompt` are not used when `simple_version` is true; `relevance_prompt` and
  `judgement_prompt` are not required then.
- The default behaviour (`simple_version` unset or false) does not change.

## Capabilities

### New Capabilities
- `compliance-review-simple-version`: the simple version of Compliance Review — its setting, the
  combined call and its answer, how its verdicts are checked and stored, and the optional per-document
  scope check.

### Modified Capabilities
- None in `openspec/specs/`. The unarchived change `compliance-reviewer-redesign` describes the full
  version; this change adds an alternative mode and leaves that behaviour unchanged.

## Impact

- Code: `ChenWeb/server/api/doc-reviews/` — `review-config.go` (new settings), `review-compliance.go`
  (settings, prompt loading, run settings), `review-compliance-judgement.go` (`reviewUnit` branches),
  a new `review-compliance-simple.go` (the combined call, its checks and the scope check), tests in
  `review-compliance_test.go`.
- Prompts: `ChenWeb/prompts/prompt-review-compliance-simple-v2.md` (already written and tested),
  new `prompt-review-compliance-scope-v1.md`.
- Configuration: `[reviewers.compliance]` in `ChenWeb/doc-review.local.toml` gains `simple_version`,
  `simple_version_prompt`, `scope_check` and `scope_prompt`.
- Database: no schema change. Candidate rows already allow an empty relevance answer and no score, and
  the verdict column is free text.
- Screens and scorer: no change. The finding screen already shows "—" for a missing relevance score;
  the scorer counts judged candidates as reported in both versions.
- Docs: devdoc 2026111201 (Compliance Review) gains a section on the simple version and its settings.
- IDs: none. The change creates no run, batch or correlation IDs.
- Reusable modules (searched with find-reusable-module: structured output with retries, document lines
  by record, quote checks, quantity comparison, per-review cache):
  - Reuses **20261124-02 Canonical Record Lines** (`LoadRecordLinesByID`) for the opening lines of both
    documents in the scope check.
  - Reuses **20261121-01 Structured LLM Output** and **20261119-01 Recovered LLM Calls** through the
    reviewer's existing three-try path (`callWithTries`), unchanged.
  - **20261114-03 Quantity Constraint Comparison** is not used: the simple prompt asks for no quantity
    structure (the tested v2 compares quantities only when clearly the same and otherwise answers
    `relevant`).
  - The per-review cache follows the reviewer's existing `sync.Map` caches (plans, mentions); nothing
    catalogued fits a two-key per-review cache, and none is needed beyond it.

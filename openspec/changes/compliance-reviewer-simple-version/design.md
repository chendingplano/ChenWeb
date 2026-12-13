## Context

Compliance Review (devdoc 2026111201, openspec `compliance-reviewer-redesign`) works per chunk:

1. It finds text activities with one call per chunk, merges duplicates and groups metrics and
   provisions that share lines into units.
2. It searches candidates per activity.
3. It makes one relevance call per activity (yes/no and a score from 0 to 9 per candidate).
4. It makes one judgement call per unit for every 20 kept activity–candidate pairs.
5. It makes one verification call per unit with compliant or not compliant verdicts.

All structured calls go through `callWithTries` (three tries: the reviewer's model, the correction
model, the fallback model). Everything one unit found is saved as a finding: activity rows and
candidate rows in `kb.doc_review_compliance_activities` and `kb.doc_review_compliance_candidates`.

**What the test of 2026-12-13 showed.** The test used 30 activities from records 818 and 825, with
reference relevance labels; the test set is in `~/Apps/relevance-tests/20261213/`. One call per
activity that does the relevance check and the judgement together compared with the existing reviewer
on the same activities as follows:

| | Existing reviewer | Simple (prompt v2) |
|---|---|---|
| Calls | 69 | 30 |
| Input tokens | 505k | 319k |
| Output tokens | 117k | 10k |
| Relevant candidates kept (of 128) | 91% | 85–87% |
| Kept candidates with no verdict | 41 of 352 | 0 |
| Wrong answers | many retries | none in 60 calls |
| Compliant verdicts from another kind of object | 25 | 9 |

**The scope rule.** The user decided on 2026-12-13 that a candidate written for a different kind of
object can never make an activity compliant or not compliant, even a closely related one.

**How the rule was tested.** Putting the rule into the combined prompt cut the false verdicts but
did not stop them. Asking the model to name both objects in the same call (v4) still let the
low-ambient-temperature subtype through as "same" or "broader". Turning on reasoning (v2) left 1–5
false verdicts, dropped recall to 65–70% and cost 17 times the output. So the scope decision moves
out of the per-activity call.

## Goals / Non-Goals

**Goals:**
- A setting that switches Compliance Review to one call per activity and no verification call. With
  the setting off, nothing changes.
- The same activities, units, search, evidence, three tries, error handling, storage, screens and
  scorer as the full version.
- An optional per-document scope check that keeps compliant and not compliant verdicts only when the
  candidate's source document covers the reviewed document's kind of object.

**Non-Goals:**
- Changing the full version, its prompts or its verdicts. The scope check is not offered to the full
  version in this change (see Open Questions).
- Quantity comparison in the simple version. Prompt v2 compares quantities only when they are clearly
  the same, and otherwise answers `relevant`.
- New screens, new verdict values or a database schema change.

## Decisions

### D1. One call per activity, inside the existing unit

`reviewUnit` keeps the search, the candidate texts and the evidence window. When `simple_version` is
true, it skips the relevance loop and the judgement batches, and for each activity of the unit with
candidates it makes one call with `simple_version_prompt`.

- The request is laid out like the others, with what changes least first: the prompt, then the review
  header (document name and number, assessment date, report language), then the unit's evidence, then
  the activity and its candidates. This puts the evidence before the activity, which is what lets the
  calls of one unit share a cached opening.
- The activity view is `complianceMemberView`. The candidate view is `complianceRelevanceCandidate`,
  keyed c1, c2, …, the same as the relevance call.
- One call holds at most 60 candidates (`complianceSimpleMaxCandidates`); an activity with more is
  split across calls. The answer for most candidates is one word, so the judgement's limit of 20
  pairs, set by its output size, does not apply. With the default `max_search_candidates` of 30, every
  activity takes one call.

*Alternative:* one call per unit, like the judgement. Rejected: a table group can hold dozens of
metrics with 30 candidates each, and the test used and measured one activity per call.

### D2. The answer and its checks

The answer is one JSON object with exactly one entry per candidate key, in this form:
`{"c1":{"verdict":"irrelevant"},"c3":{"candidate_quote":"…","document_quote":"…","document_line_start":42,"document_line_end":42,"analysis":"…","verdict":"compliant"}}`.

The check reports every problem together, naming the key and the field and saying what to return
instead (ChenWeb `CLAUDE.md`, "Correction messages"):

- A key is missing or unknown, or its verdict is not one of `compliant`, `not_compliant`, `relevant`
  or `irrelevant`.
- A `compliant` or `not_compliant` entry has no analysis. Its quotes and lines are checked by building
  a `complianceVerdict` (binding `mandatory`) and passing it to the existing `checkComplianceVerdict`:
  the candidate quote must occur in the candidate's text, and the document quote must occur in the
  evidence lines it names.

A wrong answer gets the usual three tries with `correction_prompt`.

### D3. Storage without a schema change

| Simple verdict | Candidate row |
|---|---|
| `irrelevant` | relevance answer `no`, no score, not kept, status `rejected` |
| `relevant` | relevance answer `yes`, no score, kept, status `judged`, verdict `undetermined`, no binding, empty summary, note "Relevant; the simple version does not judge it further." |
| `compliant` / `not_compliant` | relevance answer `yes`, no score, kept, status `judged`, the verdict, binding `mandatory`, summary = analysis, evidence = the two quotes and lines |

If a call fails after three tries, its activity's candidates get status `relevance_failed` with the
error, like a failed relevance call today.

The screen already shows "—" for a missing score, and the scorer counts judged candidates as reported.
A `relevant` candidate therefore counts as reported. That matches the full version, which reports
compatible, undetermined and unqualified candidates.

*Alternative:* a sixth verdict value `relevant`. Rejected: it would touch the screen, the report, the
translations and the scorer, for a meaning `undetermined` already carries.

### D4. Per-document scope check

When `scope_check` is true, every `compliant` or `not_compliant` verdict is checked before it is kept.

**The call.**
- It is made once per pair of documents: the reviewed record, and the candidate's source record
  (`complianceCandidate.RecordID`). It is made only when the pair is first needed, i.e. when a strong
  verdict on that source document first comes up. Units run in parallel, so the answers are cached on
  the reviewer, keyed by the pair, and each entry is filled once (`sync.Map` of entries with
  `sync.Once`, as the plans and mentions are).
- Input, for each of the two documents: its title and number from `kb.inputs`, and its first 60 lines
  from `LoadRecordLinesByID` (module 20261124-02), each line cut to 300 characters. A document's
  opening usually states its scope.
- Output: `{"reviewed_object": "…", "source_object": "…", "scope": "same" | "broader" | "other"}`. The
  objects are written in the report language.
- The prompt (`scope_prompt`) is domain-neutral. It defines `same` as the same kind of object,
  `broader` as a class that includes the reviewed document's object, and `other` as everything else,
  naming narrower, sibling and closely related kinds explicitly.
- It is a structured call through `callWithTries`.

**What it changes.** A verdict whose pair answer is `other` becomes `relevant`: verdict `undetermined`,
with the note "The candidate's document is written for <source_object>, not <reviewed_object>." Its
analysis stays in the summary, so the reader sees what matched.

**When it cannot answer.**
- If the scope call fails after three tries, every strong verdict that needed it becomes undetermined
  with the note "The scope of the candidate's document could not be checked.", and the error is
  recorded with the finding. The run is then marked failed, as for any other error.
- If the source record is unknown (`RecordID` 0), the verdict becomes undetermined with a note. The
  check fails closed, because the user's rule forbids a strong verdict whose scope is not shown.

*Alternatives:*
- In the per-activity call. Rejected: tested, with no reasoning (v2, v4) and with reasoning.
- One call for all source documents of a review at once. Rejected: the reviewer works per chunk in
  parallel and does not know all source documents in advance. Calls made only when needed are few;
  the test had about 6 source documents per record.
- Per activity rather than per document. Rejected for cost; see Risks.

### D5. Settings and validation

`ReviewAspectConfig` gains `SimpleVersion bool` (`simple_version`), `SimpleVersionPrompt string`
(`simple_version_prompt`), `ScopeCheck bool` (`scope_check`) and `ScopePrompt string` (`scope_prompt`).
`configure` loads only the prompts the mode uses and reports every problem at once:

| Mode | Required |
|---|---|
| Full (`simple_version` false) | as today: relevance, judgement, verifier and correction prompts |
| Simple | `simple_version_prompt` and `correction_prompt` |
| Simple with `scope_check` | also `scope_prompt` |

Always required: `text_activity_prompt` and the two model variables.

`scope_check = true` with `simple_version` false is a configuration error that names both settings.
This makes it fail loudly rather than be silently ignored.

`effort` and `verifier_prompt` are ignored in simple mode; the reviewer logs once that they are unused.
Like every other setting, these are read when the review processor builds the reviewer, so a change
takes effect after the API restarts.

### D6. Run settings and models

`runContext` adds `simple_version` and `scope_check` to `Settings`. `Prompts` lists only the stages the
run used:
- simple mode: `detect`, `simple`, `correction` and, with the scope check, `scope`;
- full mode: as today.

The finding's models record `simple` and `scope` as their stage names.

## Reused modules

| Module | How it is used |
|---|---|
| 20261124-02 Canonical Record Lines | Used as it is (`LoadRecordLinesByID`) for both documents' opening lines in the scope check. |
| 20261121-01 Structured LLM Output | Used as it is, through `callWithTries`. |
| 20261119-01 Recovered LLM Calls | Used as it is: every failed try of the new calls is recorded in `kb.failed_llm_calls` by `callWithTries`. |
| 20261114-03 Quantity Constraint Comparison | Not used (see Non-Goals). |

No new component, package or script is meant for reuse. The new file `review-compliance-simple.go`
belongs to the reviewer.

## Risks / Trade-offs

- **[Recall is 4–6 points lower than the full version's relevance check, and moved between 80% and
  91% with small prompt changes]** → Ship prompt v2 as tested. Any new version must be measured on the
  same test set before it replaces v2.
- **[The test set has no candidate written for the reviewed documents' own objects, so it cannot show
  whether the simple version misses real compliant or not compliant verdicts]** → A task adds such a
  document to the test set before the simple version is used for real reviews.
- **[Scope is decided per document, not per activity]** A reviewed document about several kinds of
  object (a regulation, a project report) can get `other` for a source document that fits some of its
  activities. → The verdict only drops to undetermined; nothing is hidden. The devdoc names the
  limitation, and activity-level scope is left to a later change if real reviews need it.
- **[The scope call is untested]** The tested failures were all in the per-activity call. → A task
  tests the scope prompt on the document pairs of records 818 and 825 (all expected `other`) and on at
  least one pair expected `same` or `broader`, before the code relies on it.
- **[Without verification, a strong verdict rests only on the quote checks and, with `scope_check`, the
  scope check]** → Accepted: this is the cost saving the user asked for. The existing verifier also
  let 25 wrong scope verdicts through on the test set.

## Migration Plan

- Deploy with the settings unset: behaviour unchanged.
- To use the simple version: set `simple_version = true` and `simple_version_prompt`, and optionally
  `scope_check = true` and `scope_prompt`, in `[reviewers.compliance]` of `doc-review.local.toml`;
  restart the API.
- Rollback: set `simple_version = false`, or remove it, and restart. Findings already saved stay
  readable, because they use the same tables and values.

## Open Questions

- Should the scope check also be offered to the full version? The full version made 25 compliant
  verdicts from another kind of object on the test set.
- Which model should the scope call use? It uses the reviewer's model and its three tries. Because it
  is called so rarely, reasoning would cost little; the scope test should say whether it is needed.

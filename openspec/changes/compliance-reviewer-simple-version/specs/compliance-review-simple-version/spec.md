## ADDED Requirements

### Requirement: Simple version setting
Compliance Review SHALL read `simple_version` (true or false) from `[reviewers.compliance]`. When it is
unset or false, the reviewer SHALL behave exactly as the full version. When it is true, the reviewer
SHALL replace the relevance check and the judgement with one combined call per activity, and SHALL make
no verification call. Collecting activities, merging duplicates, forming units, searching candidates,
the evidence window, the three tries and error handling SHALL stay as in the full version.

#### Scenario: Setting off
- **WHEN** `simple_version` is unset or false
- **THEN** the reviewer makes the relevance, judgement and verification calls as before, and its
  findings do not change

#### Scenario: Setting on
- **WHEN** `simple_version` is true and a unit has activities with candidates
- **THEN** the reviewer makes one call with `simple_version_prompt` for each such activity, and makes no
  relevance, judgement or verification call

### Requirement: Simple version configuration check
When `simple_version` is true, the reviewer SHALL require `simple_version_prompt`, `correction_prompt`,
`text_activity_prompt` and the correction and fallback model variables, and SHALL NOT require
`relevance_prompt`, `judgement_prompt` or `verifier_prompt`. When `scope_check` is true, it SHALL also
require `scope_prompt`. `scope_check` set to true while `simple_version` is not true SHALL be a
configuration error naming both settings. Every configuration problem SHALL be reported at once, and
the reviewer SHALL stop before it starts.

#### Scenario: Missing simple prompt
- **WHEN** `simple_version` is true and `simple_version_prompt` is unset
- **THEN** the reviewer stops before its first call, with an error naming `simple_version_prompt` in
  `[reviewers.compliance]`

#### Scenario: Full-version prompts not needed
- **WHEN** `simple_version` is true, the required settings are present, and `relevance_prompt`,
  `judgement_prompt` and `verifier_prompt` are unset
- **THEN** the reviewer starts

#### Scenario: Scope check without the simple version
- **WHEN** `scope_check` is true and `simple_version` is false
- **THEN** the reviewer stops before its first call, with an error naming `scope_check` and
  `simple_version`

### Requirement: Combined call per activity
The combined call SHALL send, after the prompt: the review header (reviewed document name and number,
assessment date, report language), the unit's evidence lines, the activity, and the activity's
candidates under keys c1, c2, and so on. One call SHALL hold at most 60 candidates; an activity with
more SHALL be split across calls. The answer SHALL give, for every candidate key, exactly one verdict:
`compliant`, `not_compliant`, `relevant` or `irrelevant`. A `compliant` or `not_compliant` entry SHALL
also give an analysis, a candidate quote, a document quote and the document lines the quote comes
from.

#### Scenario: Activity with 30 candidates
- **WHEN** an activity has 30 candidates
- **THEN** one combined call holds all 30 under keys c1 to c30

#### Scenario: Activity with more than 60 candidates
- **WHEN** an activity has 75 candidates
- **THEN** the reviewer makes two combined calls for it, and every candidate is in exactly one of them

### Requirement: Checking the combined answer
The reviewer SHALL reject an answer that leaves out a candidate key, answers an unknown key, or gives a
verdict outside the four values. It SHALL also reject a `compliant` or `not_compliant` entry that has
no analysis, whose candidate quote does not occur in the candidate's text, or whose document quote
does not occur in the evidence lines it names. It SHALL report every problem of one answer together,
naming the key and the field and saying what to return instead. A rejected answer SHALL get the three
tries with `correction_prompt`. If the third try is also wrong, every candidate of that call SHALL be
recorded with status `relevance_failed` and the error, and the run SHALL be marked failed.

#### Scenario: Quote not in the candidate
- **WHEN** an entry is `compliant` and its candidate quote does not occur in that candidate's text
- **THEN** the answer is rejected, and the correction request names the key and `candidate_quote`

#### Scenario: Missing key
- **WHEN** the answer has no entry for c7
- **THEN** the answer is rejected, and the correction request says that c7 needs a verdict

#### Scenario: All tries wrong
- **WHEN** all three tries of an activity's call give wrong answers
- **THEN** that activity's candidates are stored with status `relevance_failed` and the error, the
  other activities of the unit are still reviewed, and the run is marked failed

### Requirement: Storing simple verdicts
The reviewer SHALL store the simple verdicts in the existing candidate rows, without new columns or
verdict values:
- `irrelevant`: relevance answer `no`, no score, not kept, status `rejected`.
- `relevant`: relevance answer `yes`, no score, kept, status `judged`, verdict `undetermined`, no
  binding, and a note that the simple version does not judge it further.
- `compliant` or `not_compliant`: relevance answer `yes`, no score, kept, status `judged`, that verdict,
  binding `mandatory`, the analysis as summary, and the two quotes and lines as evidence.

#### Scenario: Irrelevant candidate
- **WHEN** the combined answer gives c4 `irrelevant`
- **THEN** c4's candidate row has relevance answer `no`, no score and status `rejected`, and carries no
  verdict

#### Scenario: Relevant candidate
- **WHEN** the combined answer gives c2 `relevant`
- **THEN** c2's candidate row is judged, with verdict `undetermined` and the simple-version note

#### Scenario: Compliant candidate
- **WHEN** the combined answer gives c3 `compliant`, with valid quotes and an analysis
- **THEN** c3's candidate row is judged, with verdict `compliant`, binding `mandatory`, the analysis as
  summary and both quotes as evidence

### Requirement: Optional per-document scope check
Compliance Review SHALL read `scope_check` (true or false) from `[reviewers.compliance]`; it applies only
when `simple_version` is true. When it is true, the reviewer SHALL check every `compliant` or
`not_compliant` verdict before keeping it. It SHALL ask with `scope_prompt` whether the candidate's
source document is written for the same kind of object as the reviewed document, for a broader class
that includes it, or for another kind (any other kind, including a narrower, a sibling or a closely
related one). The call SHALL send, for each of the two documents, its title, its number and its first
60 lines, and SHALL return both objects in the report language and one of `same`, `broader` or `other`.
The reviewer SHALL make this call at most once per pair of documents in a review, and only for source
documents that have a strong verdict. The call SHALL have the three tries.

#### Scenario: Same kind of object
- **WHEN** a candidate is `compliant`, and its source document's scope answer is `same` or `broader`
- **THEN** the verdict is stored as `compliant`

#### Scenario: Another kind of object
- **WHEN** a candidate is `compliant`, and its source document's scope answer is `other`
- **THEN** the candidate is stored as judged with verdict `undetermined`, its analysis as summary, and a
  note naming the source document's object and the reviewed document's object

#### Scenario: One call per pair of documents
- **WHEN** eight candidates from the same source document get `compliant` verdicts in different units
  of one review
- **THEN** the reviewer makes one scope call for that pair of documents, and applies its answer to all
  eight

#### Scenario: No strong verdict
- **WHEN** no candidate from a source document gets `compliant` or `not_compliant`
- **THEN** the reviewer makes no scope call for that source document

#### Scenario: Scope check off
- **WHEN** `simple_version` is true and `scope_check` is unset or false
- **THEN** the reviewer makes no scope call, and stores strong verdicts as the combined call gave them

### Requirement: Scope check failures
The reviewer SHALL turn every strong verdict waiting on a pair of documents into `undetermined`, with a
note that the scope could not be checked, when the scope call for that pair fails after three tries. The error SHALL be
recorded with each finding concerned, and the run SHALL be marked failed. If a candidate's source
document is unknown, its strong verdict SHALL become `undetermined` with a note that the source
document is unknown.

#### Scenario: Scope call fails
- **WHEN** all three tries of a scope call fail
- **THEN** the strong verdicts on that source document are stored as `undetermined` with the note, and
  the run is marked failed

#### Scenario: Unknown source document
- **WHEN** a candidate with a `compliant` verdict has no source record ID
- **THEN** its verdict is stored as `undetermined` with a note that its source document is unknown

### Requirement: Recording the version of a run
The run settings stored with every finding SHALL include `simple_version` and `scope_check`. The
prompts recorded with the run SHALL be only those of the stages the run used: in the simple version
`detect`, `simple`, `correction`, and `scope` when the scope check is on.

#### Scenario: Simple run with scope check
- **WHEN** a run uses the simple version with the scope check
- **THEN** its findings' run settings have `simple_version` true and `scope_check` true, and its
  prompts list `detect`, `simple`, `correction` and `scope` only

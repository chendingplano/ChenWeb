package docreviews

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
)

// The simple version of Compliance Review (openspec compliance-reviewer-simple-version; devdoc
// 2026111201). One call per activity gives every candidate compliant, not_compliant, relevant or
// irrelevant, replacing the relevance check and the judgement; there is no verification. With
// scope_check, a compliant or not compliant verdict is kept only when one call per pair of
// documents finds that the candidate's source document is written for the reviewed document's kind
// of object, or a broader class that includes it.
const (
	// complianceSimpleMaxCandidates caps the candidates of one simple call. Most answers are one
	// word, so the judgement's 20-pair cap (set by its output size) does not apply.
	complianceSimpleMaxCandidates = 60
	// complianceScopeLines is how many opening lines of each document the scope call sees, each cut
	// to complianceScopeLineMax characters.
	complianceScopeLines   = 60
	complianceScopeLineMax = 300

	simpleRelevant   = "relevant"
	simpleIrrelevant = "irrelevant"
)

// complianceSimpleRequest is the input of a simple call, from the most shared part to the least: the
// review, the unit's evidence, then the activity and its candidates.
type complianceSimpleRequest struct {
	Review     complianceReviewContext        `json:"review"`
	Evidence   complianceEvidence             `json:"evidence"`
	Activity   map[string]any                 `json:"activity"`
	Candidates []complianceRelevanceCandidate `json:"candidates"`
}

// complianceSimpleAnswer is the model's answer for one candidate.
type complianceSimpleAnswer struct {
	Verdict           string
	Analysis          string
	CandidateQuote    string
	DocumentQuote     string
	DocumentLineStart int
	DocumentLineEnd   int
}

// reviewUnitSimple runs the simple call for every activity of the unit that found candidates and
// turns the answers into relevance decisions and verdicts, which complianceActivityRecords stores as
// it stores the full version's.
func (r *complianceReviewer) reviewUnitSimple(ctx context.Context, recordID int64, chunkIndex int, cfg ReviewerConfig, input chunkInput, s *complianceUnitState) {
	u := s.unit
	n := r.settings.EvidenceLines
	s.document, s.evidence, s.lines = complianceEvidenceWindow(input.inputJSON, u.LineStart-n, u.LineEnd+n)
	for _, m := range u.Members {
		found := s.found[m.ID]
		if len(found) == 0 {
			continue
		}
		var decisions []complianceRelevanceDecision
		var verdicts []complianceVerdict
		var failed error
		for start := 0; start < len(found); start += complianceSimpleMaxCandidates {
			batch := found[start:min(start+complianceSimpleMaxCandidates, len(found))]
			d, v, model, err := r.simpleCall(ctx, recordID, chunkIndex, cfg, s, m, batch)
			if err != nil {
				failed = err
				break
			}
			s.models["simple"] = model
			decisions, verdicts = append(decisions, d...), append(verdicts, v...)
		}
		if failed != nil {
			// One failed call fails the activity: all its candidates carry the error, none a verdict.
			s.failFor(m.ID, "%s: simple call: %v (MID-20261213-81)", m.Label, failed)
			s.relevanceErrs[m.ID] = fmt.Sprintf("simple call: %v (MID-20261213-82)", failed)
			continue
		}
		s.relevance = append(s.relevance, decisions...)
		for _, d := range decisions {
			if d.Kept {
				s.kept[m.ID] = append(s.kept[m.ID], d.ArtifactKey)
			}
		}
		s.verdicts = append(s.verdicts, verdicts...)
	}
	if r.settings.ScopeCheck {
		r.applyScopeCheck(ctx, recordID, chunkIndex, cfg, s)
	}
}

// simpleCall asks about one activity and up to complianceSimpleMaxCandidates of its candidates.
func (r *complianceReviewer) simpleCall(ctx context.Context, recordID int64, chunkIndex int, cfg ReviewerConfig, s *complianceUnitState,
	m *complianceMember, found []string) ([]complianceRelevanceDecision, []complianceVerdict, string, error) {
	keys := make([]string, len(found))
	cands := make([]complianceRelevanceCandidate, len(found))
	for i, artifact := range found {
		keys[i] = "c" + strconv.Itoa(i+1)
		c := s.pool[artifact]
		cands[i] = complianceRelevanceCandidate{Key: keys[i], Type: c.Type, DocNo: c.DocNo, Title: c.Title, Name: c.Name, Subject: c.Subject, Text: c.Text,
			complianceMetricFields: c.complianceMetricFields}
	}
	input, err := complianceRequestJSON(complianceSimpleRequest{
		Review:   complianceReviewContext{Document: s.document, AssessmentDate: r.assessmentDate, OutputLanguage: r.language},
		Evidence: s.evidence, Activity: complianceMemberView(m), Candidates: cands,
	})
	if err != nil {
		return nil, nil, "", err
	}
	var answers map[string]complianceSimpleAnswer
	p := r.prompts["simple"]
	_, model, err := r.callWithTries(ctx, cfg, complianceCall{
		Stage: "simple", PromptRef: p.Ref, PromptText: p.Text, Input: input, Schema: map[string]any{"type": "object"},
		RecordID: recordID, ChunkIndex: &chunkIndex, TaskFirst: true,
		Check: func(parsed map[string]any) error {
			var cerr error
			answers, cerr = checkComplianceSimple(parsed, keys, found, s.pool, s.lines)
			return cerr
		},
	})
	if err != nil {
		return nil, nil, "", err
	}
	decisions := make([]complianceRelevanceDecision, len(found))
	var verdicts []complianceVerdict
	counts := map[string]int{}
	for i, artifact := range found {
		a := answers[keys[i]]
		counts[a.Verdict]++
		kept := a.Verdict != simpleIrrelevant
		decisions[i] = complianceRelevanceDecision{ActivityID: m.ID, ArtifactKey: artifact, Relevant: "no", Kept: kept}
		if !kept {
			continue
		}
		decisions[i].Relevant = "yes"
		if a.Verdict == simpleRelevant {
			verdicts = append(verdicts, complianceVerdict{ActivityID: m.ID, ArtifactKey: artifact, Verdict: verdictUndetermined,
				DraftVerdict: simpleRelevant, Note: "Relevant; the simple version does not judge it further. (MID-20261213-44)"})
			continue
		}
		verdicts = append(verdicts, complianceVerdict{ActivityID: m.ID, ArtifactKey: artifact, Verdict: a.Verdict, DraftVerdict: a.Verdict,
			Binding: "mandatory", Summary: a.Analysis, CandidateQuote: a.CandidateQuote, DocumentQuote: a.DocumentQuote,
			DocumentLineStart: a.DocumentLineStart, DocumentLineEnd: a.DocumentLineEnd})
	}
	r.logger.Info("compliance simple call", "record_id", recordID, "activity", m.Label, "candidates", len(found),
		"compliant", counts[verdictCompliant], "not_compliant", counts[verdictNotCompliant], "relevant", counts[simpleRelevant],
		"irrelevant", counts[simpleIrrelevant], "model", model)
	return decisions, verdicts, model, nil
}

// checkComplianceSimple decodes one answer per candidate key and reports every problem at once,
// naming the candidate and the field. Strong verdicts go through the judgement's quote checks.
func checkComplianceSimple(parsed map[string]any, keys, found []string, pool map[string]*complianceCandidate, lines []complianceInputLine) (map[string]complianceSimpleAnswer, error) {
	answers := map[string]complianceSimpleAnswer{}
	expected := map[string]bool{}
	var problems []string
	for i, key := range keys {
		expected[key] = true
		obj, ok := parsed[key].(map[string]any)
		if !ok {
			problems = append(problems, fmt.Sprintf(`Candidate %s: no answer; return {"verdict": "compliant", "not_compliant", "relevant" or "irrelevant"}`, key))
			continue
		}
		var a complianceSimpleAnswer
		a.Verdict, _ = obj["verdict"].(string)
		if !complianceOneOf(a.Verdict, verdictCompliant, verdictNotCompliant, simpleRelevant, simpleIrrelevant) {
			problems = append(problems, fmt.Sprintf(`Candidate %s: verdict %v must be "compliant", "not_compliant", "relevant" or "irrelevant"`, key, complianceJSONValue(obj["verdict"])))
			continue
		}
		if a.Verdict == verdictCompliant || a.Verdict == verdictNotCompliant {
			a.Analysis, _ = obj["analysis"].(string)
			a.CandidateQuote, _ = obj["candidate_quote"].(string)
			a.DocumentQuote, _ = obj["document_quote"].(string)
			a.DocumentLineStart = complianceIntField(obj["document_line_start"])
			a.DocumentLineEnd = complianceIntField(obj["document_line_end"])
			if strings.TrimSpace(a.Analysis) == "" {
				problems = append(problems, fmt.Sprintf("Candidate %s: %s needs analysis: what the candidate requires, what the evidence states and why that meets or conflicts with it", key, a.Verdict))
			}
			v := complianceVerdict{Verdict: a.Verdict, Binding: "mandatory", Summary: "-", CandidateQuote: a.CandidateQuote,
				DocumentQuote: a.DocumentQuote, DocumentLineStart: a.DocumentLineStart, DocumentLineEnd: a.DocumentLineEnd}
			problems = append(problems, checkComplianceVerdict("Candidate "+key, &v, pool[found[i]], pool, lines)...)
		}
		answers[key] = a
	}
	var extra []string
	for key := range parsed {
		if !expected[key] {
			extra = append(extra, key)
		}
	}
	sort.Strings(extra)
	for _, key := range extra {
		problems = append(problems, fmt.Sprintf("%s is not a candidate key; answer only %s through %s", key, keys[0], keys[len(keys)-1]))
	}
	if len(problems) > 0 {
		return nil, errors.New(strings.Join(problems, "\n"))
	}
	return answers, nil
}

// complianceIntField reads a whole number the model may write as a number or a digit string.
func complianceIntField(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	}
	return 0
}

// ---------------------------------------------------------------- scope check

// complianceScopeDocument is what the scope call sees of one document.
type complianceScopeDocument struct {
	Title string  `json:"title"`
	DocNo string  `json:"doc_no"`
	Lines [][]any `json:"lines"`
}

type complianceScopeAnswer struct {
	ReviewedObject string
	SourceObject   string
	Reason         string
	Scope          string // same, broader or other
}

// complianceScopeEntry is the scope answer of one pair of documents, filled once per review.
type complianceScopeEntry struct {
	once   sync.Once
	answer complianceScopeAnswer
	model  string
	err    error
}

// applyScopeCheck keeps a compliant or not compliant verdict only when its candidate's source
// document covers the reviewed document's kind of object (scope same or broader). Any other answer,
// a failed scope call or an unknown source document makes the verdict undetermined with a note.
func (r *complianceReviewer) applyScopeCheck(ctx context.Context, recordID int64, chunkIndex int, cfg ReviewerConfig, s *complianceUnitState) {
	reported := map[string]bool{} // activity ID + record ID
	for i := range s.verdicts {
		v := &s.verdicts[i]
		if v.Verdict != verdictCompliant && v.Verdict != verdictNotCompliant {
			continue
		}
		c := s.pool[v.ArtifactKey]
		if c == nil || c.RecordID <= 0 {
			v.Verdict, v.Note = verdictUndetermined, "The candidate's source document is unknown, so its scope could not be checked. (MID-20261213-55)"
			continue
		}
		e := r.scopeOf(ctx, recordID, c.RecordID, chunkIndex, cfg)
		if e.err != nil {
			v.Verdict, v.Note = verdictUndetermined, "The scope of the candidate's document could not be checked. (MID-20261213-60)"
			if key := fmt.Sprintf("%s/%d", v.ActivityID, c.RecordID); !reported[key] {
				reported[key] = true
				s.failFor(v.ActivityID, "scope check of record %d: %v (MID-20261213-63)", c.RecordID, e.err)
			}
			continue
		}
		s.models["scope"] = e.model
		if e.answer.Scope == "other" {
			v.Verdict = verdictUndetermined
			v.Note = fmt.Sprintf("The candidate's document is written for %s, not %s. (MID-20261213-70)", e.answer.SourceObject, e.answer.ReviewedObject)
		}
	}
}

// scopeOf returns the scope answer of a pair of documents, calling the model the first time the pair
// is needed in this reviewer and reusing the answer (or the error) after that.
func (r *complianceReviewer) scopeOf(ctx context.Context, reviewedID, sourceID int64, chunkIndex int, cfg ReviewerConfig) *complianceScopeEntry {
	v, _ := r.scopes.LoadOrStore(fmt.Sprintf("%d:%d", reviewedID, sourceID), &complianceScopeEntry{})
	e := v.(*complianceScopeEntry)
	e.once.Do(func() { e.answer, e.model, e.err = r.scopeCall(ctx, reviewedID, sourceID, chunkIndex, cfg) })
	return e
}

func (r *complianceReviewer) scopeCall(ctx context.Context, reviewedID, sourceID int64, chunkIndex int, cfg ReviewerConfig) (complianceScopeAnswer, string, error) {
	reviewed, err := r.scopeDocument(ctx, reviewedID)
	if err != nil {
		return complianceScopeAnswer{}, "", err
	}
	source, err := r.scopeDocument(ctx, sourceID)
	if err != nil {
		return complianceScopeAnswer{}, "", err
	}
	input, err := complianceRequestJSON(map[string]any{"output_language": r.language, "reviewed": reviewed, "source": source})
	if err != nil {
		return complianceScopeAnswer{}, "", err
	}
	var answer complianceScopeAnswer
	p := r.prompts["scope"]
	_, model, err := r.callWithTries(ctx, cfg, complianceCall{
		Stage: "scope", PromptRef: p.Ref, PromptText: p.Text, Input: input, Schema: map[string]any{"type": "object"},
		RecordID: reviewedID, ChunkIndex: &chunkIndex, TaskFirst: true,
		Check: func(parsed map[string]any) error {
			var cerr error
			answer, cerr = checkComplianceScope(parsed)
			return cerr
		},
	})
	if err != nil {
		return complianceScopeAnswer{}, "", err
	}
	r.logger.Info("compliance scope check", "record_id", reviewedID, "source_record_id", sourceID, "scope", answer.Scope,
		"reviewed_object", answer.ReviewedObject, "source_object", answer.SourceObject, "model", model)
	return answer, model, nil
}

// checkComplianceScope decodes the scope answer and reports every problem at once, naming the field.
func checkComplianceScope(parsed map[string]any) (complianceScopeAnswer, error) {
	var a complianceScopeAnswer
	var problems []string
	for field, dst := range map[string]*string{"reviewed_object": &a.ReviewedObject, "source_object": &a.SourceObject, "reason": &a.Reason} {
		if *dst, _ = parsed[field].(string); strings.TrimSpace(*dst) == "" {
			problems = append(problems, fmt.Sprintf("%s is missing or empty; give it as a short text", field))
		}
	}
	if a.Scope, _ = parsed["scope"].(string); !complianceOneOf(a.Scope, "same", "broader", "other") {
		problems = append(problems, fmt.Sprintf(`scope %v must be "same", "broader" or "other"`, complianceJSONValue(parsed["scope"])))
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return complianceScopeAnswer{}, errors.New(strings.Join(problems, "\n"))
	}
	return a, nil
}

// complianceScopeDocumentFromDB reads a document's title and number from kb.inputs and its opening
// lines through the canonical record lines (module 20261124-02).
func complianceScopeDocumentFromDB(ctx context.Context, db *sql.DB, recordID int64) (complianceScopeDocument, error) {
	var d complianceScopeDocument
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(title, ''), COALESCE(doc_no, '') FROM kb.inputs WHERE id = $1`, recordID).Scan(&d.Title, &d.DocNo); err != nil {
		return d, fmt.Errorf("load record %d for the scope check: %w (MID-20261213-40)", recordID, err)
	}
	lines, err := docprocessing.LoadRecordLinesByID(ctx, db, recordID)
	if err != nil {
		return d, fmt.Errorf("load the lines of record %d for the scope check: %w (MID-20261213-44)", recordID, err)
	}
	d.Lines = [][]any{{"line_number", "line_type", "content"}}
	for _, l := range lines {
		if len(d.Lines) > complianceScopeLines {
			break
		}
		content := []rune(l.Content)
		if len(content) > complianceScopeLineMax {
			content = content[:complianceScopeLineMax]
		}
		d.Lines = append(d.Lines, []any{l.LineNo, l.LineType, string(content)})
	}
	return d, nil
}

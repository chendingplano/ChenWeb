package docreviews

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// complianceJudgementMaxPairs caps the activity–candidate pairs of one judgement or verification
// call, so a large activity group (a table can give dozens of metrics on overlapping lines) does not
// overrun the model's output limit. A larger unit is judged in several calls.
const complianceJudgementMaxPairs = 20

// complianceVerdict is one activity–candidate verdict, from the judgement call and then the numeric
// comparison and the verifier.
type complianceVerdict struct {
	ActivityID        string             `json:"activity_id"`
	ArtifactKey       string             `json:"artifact_key"`
	Verdict           string             `json:"verdict"`
	Binding           string             `json:"binding"`
	Summary           string             `json:"summary"`
	CandidateQuote    string             `json:"candidate_quote"`
	DocumentQuote     string             `json:"document_quote"`
	DocumentLineStart int                `json:"document_line_start"`
	DocumentLineEnd   int                `json:"document_line_end"`
	Numeric           *complianceNumeric `json:"numeric,omitempty"`
	NumericResult     string             `json:"numeric_result,omitempty"`
	DraftVerdict      string             `json:"draft_verdict,omitempty"`
	Verification      string             `json:"verification,omitempty"`
	// Note says why the verdict became undetermined (numbers or verifier).
	Note string `json:"note,omitempty"`
}

type complianceCheck struct {
	ActivityID  string `json:"activity_id"`
	ArtifactKey string `json:"artifact_key"`
	Valid       bool   `json:"valid"`
	Reason      string `json:"reason"`
}

// complianceUnitState collects what reviewing one unit produced, for its finding.
type complianceUnitState struct {
	unit      *complianceUnit
	pool      map[string]*complianceCandidate
	kept      map[string][]string // activity ID -> kept candidate keys
	traces    []complianceRetrievalTrace
	relevance []complianceRelevanceDecision
	verdicts  []complianceVerdict
	checks    []complianceCheck
	models    map[string]string
	// errs are errors of the whole unit; memberErrs those of one activity (by activity ID). Each
	// activity's finding carries the unit's errors and its own.
	errs       []string
	memberErrs map[string][]string
	// found, relevanceErrs and judgeErrs keep what a failed call left, so the candidate
	// rows carry the failure: each activity's found candidates and its relevance error, and
	// the error of each pair whose judgement batch failed.
	found         map[string][]string
	relevanceErrs map[string]string
	judgeErrs     map[string]string
	// document, evidence and lines are what the judgement and verification see of the reviewed
	// document: its doc_context line and the unit's evidence window (see complianceEvidenceWindow).
	document string
	evidence complianceEvidence
	lines    []complianceInputLine
}

// complianceUnitRequest is the input of a judgement or verification call. Its fields run from the
// most shared to the least: the review (every call of the review), the evidence (every call of the
// unit), then this call's activities, candidates and draft verdicts. With the prompt as the system
// message (TaskFirst), calls that share a review or a unit share a cacheable prefix.
type complianceUnitRequest struct {
	Review     complianceReviewContext `json:"review"`
	Evidence   complianceEvidence      `json:"evidence"`
	Activities []map[string]any        `json:"activities"`
	Candidates []*complianceCandidate  `json:"candidates"`
	Verdicts   []complianceVerdict     `json:"verdicts,omitempty"`
}

type complianceReviewContext struct {
	Document       string `json:"document"`
	AssessmentDate string `json:"assessment_date"`
	OutputLanguage string `json:"output_language"`
}

// complianceEvidence is the part of the chunk a unit is judged on, in the chunk's compact form: a
// header row, then one row per line.
type complianceEvidence struct {
	Lines [][]any `json:"lines"`
}

// complianceEvidenceWindow cuts lines start..end out of the chunk input. It returns the document's
// doc_context line, the rows for the model and the lines for the quote checks. The window cannot
// reach past the chunk, whose input is all the reviewer holds. Rows are decoded so they are written
// again without the HTML escaping of the chunk envelope.
func complianceEvidenceWindow(inputJSON string, start, end int) (string, complianceEvidence, []complianceInputLine) {
	var env struct {
		DocContext string  `json:"doc_context"`
		Lines      [][]any `json:"lines"`
	}
	if err := json.Unmarshal([]byte(inputJSON), &env); err != nil {
		// A chunk without a doc_context line arrives as the bare table.
		env.DocContext = ""
		if json.Unmarshal([]byte(inputJSON), &env.Lines) != nil {
			return "", complianceEvidence{}, nil
		}
	}
	if len(env.Lines) < 2 {
		return env.DocContext, complianceEvidence{}, nil
	}
	numCol, contentCol := -1, -1
	for i, h := range env.Lines[0] {
		switch h {
		case "line_number":
			numCol = i
		case "content":
			contentCol = i
		}
	}
	if numCol < 0 || contentCol < 0 {
		return env.DocContext, complianceEvidence{}, nil
	}
	ev := complianceEvidence{Lines: [][]any{env.Lines[0]}}
	var lines []complianceInputLine
	for _, row := range env.Lines[1:] {
		if len(row) <= numCol || len(row) <= contentCol {
			continue
		}
		n, _ := row[numCol].(float64)
		if int(n) < start || int(n) > end {
			continue
		}
		c, _ := row[contentCol].(string)
		ev.Lines = append(ev.Lines, row)
		lines = append(lines, complianceInputLine{LineNumber: int(n), Content: c})
	}
	return env.DocContext, ev, lines
}

// complianceRequestJSON writes a call's input without HTML escaping, so "<" and "&" in the document
// and the candidates reach the model as written, not as < and &.
func complianceRequestJSON(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimRight(buf.String(), "\n"), nil
}

func (s *complianceUnitState) fail(format string, args ...any) {
	s.errs = append(s.errs, fmt.Sprintf(format, args...))
}

// failFor records an error of one activity of the unit.
func (s *complianceUnitState) failFor(activityID, format string, args ...any) {
	if s.memberErrs == nil {
		s.memberErrs = map[string][]string{}
	}
	s.memberErrs[activityID] = append(s.memberErrs[activityID], fmt.Sprintf(format, args...))
}

// reviewUnit reviews one text activity or activity group and returns one finding per activity. It
// never returns an error: a failure is recorded in the error message of the findings it affects and
// the reviewer moves on.
func (r *complianceReviewer) reviewUnit(ctx context.Context, recordID int64, chunkIndex int, cfg ReviewerConfig, input chunkInput, u *complianceUnit) []ReviewFinding {
	s := &complianceUnitState{unit: u, pool: map[string]*complianceCandidate{}, kept: map[string][]string{}, models: map[string]string{},
		found: map[string][]string{}, relevanceErrs: map[string]string{}, judgeErrs: map[string]string{}}
	exclude, err := r.excludeIDs(ctx, recordID)
	if err != nil {
		s.fail("excluded records: %v", err)
		return r.unitFindings(s, cfg)
	}
	found := s.found
	for _, m := range u.Members {
		res, err := r.searchMember(ctx, exclude, m, s.pool)
		s.traces = append(s.traces, res.Traces...)
		if err != nil {
			s.failFor(m.ID, "%s: %v", m.Label, err)
			continue
		}
		found[m.ID] = res.Found
	}
	if err := r.loadCandidateTexts(ctx, s.pool); err != nil {
		s.fail("%v", err)
		return r.unitFindings(s, cfg)
	}
	if r.settings.SimpleVersion {
		r.reviewUnitSimple(ctx, recordID, chunkIndex, cfg, input, s)
		return r.unitFindings(s, cfg)
	}
	for _, m := range u.Members {
		if len(found[m.ID]) == 0 {
			continue
		}
		kept, decisions, model, err := r.checkRelevance(ctx, recordID, chunkIndex, cfg, m, found[m.ID], s.pool)
		if err != nil {
			s.failFor(m.ID, "%s: %v", m.Label, err)
			s.relevanceErrs[m.ID] = fmt.Sprintf("relevance check: %v", err)
			continue
		}
		s.models["relevance"] = model
		s.relevance = append(s.relevance, decisions...)
		if len(kept) > 0 {
			s.kept[m.ID] = kept
		}
	}
	if len(s.kept) == 0 {
		return r.unitFindings(s, cfg)
	}
	n := r.settings.EvidenceLines
	s.document, s.evidence, s.lines = complianceEvidenceWindow(input.inputJSON, u.LineStart-n, u.LineEnd+n)
	var pairs []string
	for _, m := range u.Members {
		for _, k := range s.kept[m.ID] {
			pairs = append(pairs, m.ID+"\x00"+k)
		}
	}
	for _, batch := range complianceBatches(pairs, complianceJudgementMaxPairs) {
		verdicts, model, err := r.judge(ctx, recordID, chunkIndex, cfg, s, batch, false)
		if err != nil {
			counts := map[string]int{}
			for _, pair := range batch {
				s.judgeErrs[pair] = fmt.Sprintf("judgement: %v", err)
				id, _, _ := strings.Cut(pair, "\x00")
				counts[id]++
			}
			for _, m := range u.Members {
				if n := counts[m.ID]; n > 0 {
					s.failFor(m.ID, "judgement of %d candidate(s): %v", n, err)
				}
			}
			continue
		}
		s.models["judgement"] = model
		for i := range verdicts {
			verdicts[i].DraftVerdict = verdicts[i].Verdict
			applyComplianceNumeric(&verdicts[i])
		}
		s.verdicts = append(s.verdicts, verdicts...)
	}
	r.verify(ctx, recordID, chunkIndex, cfg, s)
	return r.unitFindings(s, cfg)
}

// complianceBatches splits pairs into consecutive batches of at most n.
func complianceBatches(pairs []string, n int) [][]string {
	var out [][]string
	for len(pairs) > n {
		out = append(out, pairs[:n])
		pairs = pairs[n:]
	}
	if len(pairs) > 0 {
		out = append(out, pairs)
	}
	return out
}

func complianceKeySet(pairs []string) map[string]bool {
	keys := make(map[string]bool, len(pairs))
	for _, p := range pairs {
		keys[p] = true
	}
	return keys
}

// unitRequest is the input of a judgement or verification call: the review, the unit's evidence,
// the unit's activities, each with the candidate keys of the given pairs (all kept candidates when
// keys is nil), and those candidates.
func (r *complianceReviewer) unitRequest(s *complianceUnitState, keys map[string]bool) complianceUnitRequest {
	acts := make([]map[string]any, 0, len(s.unit.Members))
	for _, m := range s.unit.Members {
		var candKeys []string
		for _, k := range s.kept[m.ID] {
			if keys == nil || keys[m.ID+"\x00"+k] {
				candKeys = append(candKeys, k)
			}
		}
		if len(candKeys) == 0 {
			continue
		}
		v := complianceMemberView(m)
		v["candidate_keys"] = candKeys
		acts = append(acts, v)
	}
	var cands []*complianceCandidate
	seen := map[string]bool{}
	for _, a := range acts {
		for _, k := range a["candidate_keys"].([]string) {
			if !seen[k] {
				seen[k] = true
				cands = append(cands, s.pool[k])
			}
		}
	}
	return complianceUnitRequest{
		Review:   complianceReviewContext{Document: s.document, AssessmentDate: r.assessmentDate, OutputLanguage: r.language},
		Evidence: s.evidence, Activities: acts, Candidates: cands,
	}
}

// judge asks for a verdict on each pair. Unless followUp is set, an answer whose only problem is
// missing pairs is kept, and one follow-up request asks for just those pairs (ChenWeb#136); the
// follow-up's answer must be complete.
func (r *complianceReviewer) judge(ctx context.Context, recordID int64, chunkIndex int, cfg ReviewerConfig, s *complianceUnitState, pairs []string, followUp bool) ([]complianceVerdict, string, error) {
	input, err := complianceRequestJSON(r.unitRequest(s, complianceKeySet(pairs)))
	if err != nil {
		return nil, "", err
	}
	var verdicts []complianceVerdict
	var missing []string
	p := r.prompts["judgement"]
	_, model, err := r.callWithTries(ctx, cfg, complianceCall{
		Stage: "judgement", PromptRef: p.Ref, PromptText: p.Text, Input: input, Schema: complianceJudgementSchema(),
		RecordID: recordID, ChunkIndex: &chunkIndex, TaskFirst: true,
		Check: func(parsed map[string]any) error {
			var cerr error
			verdicts, missing, cerr = checkComplianceJudgementPartial(parsed, s, pairs, s.lines, !followUp)
			return cerr
		},
	})
	if err != nil {
		return nil, "", err
	}
	if len(missing) > 0 {
		r.logger.Info("compliance judgement left out pairs; asking for them alone (MID-20261213-13)", "record_id", recordID,
			"chunk", chunkIndex, "pairs", len(pairs), "missing", len(missing), "loc", "MID-20261213-13")
		more, _, err := r.judge(ctx, recordID, chunkIndex, cfg, s, missing, true)
		if err != nil {
			return nil, "", fmt.Errorf("follow-up for %d pair(s) without a verdict: %w (ChenWeb#136) (MID-20261213-17)", len(missing), err)
		}
		verdicts = append(verdicts, more...)
	}
	return verdicts, model, nil
}

// checkComplianceJudgement decodes the verdicts and reports every problem at once, naming the
// activity, the candidate and the field.
func checkComplianceJudgement(parsed map[string]any, s *complianceUnitState, order []string, lines []complianceInputLine) ([]complianceVerdict, error) {
	verdicts, _, err := checkComplianceJudgementPartial(parsed, s, order, lines, false)
	return verdicts, err
}

// checkComplianceJudgementPartial is checkComplianceJudgement that, with allowMissing, accepts an
// answer whose only problem is pairs without a verdict and returns those pairs (ChenWeb#136).
func checkComplianceJudgementPartial(parsed map[string]any, s *complianceUnitState, order []string, lines []complianceInputLine, allowMissing bool) ([]complianceVerdict, []string, error) {
	verdicts, err := complianceArray[complianceVerdict](parsed, "verdicts")
	if err != nil {
		return nil, nil, fmt.Errorf("%v; return {\"verdicts\":[...]} with one entry per activity and candidate key", err)
	}
	expected := complianceKeySet(order)
	got := map[string]bool{}
	var problems []string
	for i, v := range verdicts {
		pair := v.ActivityID + "\x00" + v.ArtifactKey
		where := fmt.Sprintf("Verdict %d (activity %s, candidate %s)", i+1, v.ActivityID, v.ArtifactKey)
		if !expected[pair] {
			problems = append(problems, fmt.Sprintf("%s: this pair was not asked for; judge only the candidate_keys listed under each activity", where))
			continue
		}
		if got[pair] {
			problems = append(problems, fmt.Sprintf("%s: repeated; return exactly one verdict per pair", where))
			continue
		}
		got[pair] = true
		problems = append(problems, checkComplianceVerdict(where, &verdicts[i], s.pool[v.ArtifactKey], s.pool, lines)...)
		if verdicts[i].Binding == "" {
			verdicts[i].Binding = "none"
		}
	}
	var missing, missingProblems []string
	for _, pair := range order {
		if got[pair] {
			continue
		}
		missing = append(missing, pair)
		id, key, _ := strings.Cut(pair, "\x00")
		var others []string
		for _, o := range order {
			if oid, okey, _ := strings.Cut(o, "\x00"); okey == key && oid != id {
				others = append(others, oid)
			}
		}
		if len(others) > 0 {
			missingProblems = append(missingProblems, fmt.Sprintf("Activity %s, candidate %s: no verdict; %s is also listed under activity %s, and each activity needs its own verdict; return one for activity %s (ChenWeb#136) (MID-20261213-72)", id, key, key, strings.Join(others, ", "), id))
		} else {
			missingProblems = append(missingProblems, fmt.Sprintf("Activity %s, candidate %s: no verdict; return one", id, key))
		}
	}
	if len(problems) == 0 && len(missing) > 0 && allowMissing && len(got) > 0 {
		return verdicts, missing, nil
	}
	problems = append(problems, missingProblems...)
	if len(problems) > 0 {
		return nil, nil, errors.New(strings.Join(problems, "\n"))
	}
	return verdicts, nil, nil
}

// pool holds every candidate of the call, so a quote taken from another candidate can be named.
func checkComplianceVerdict(where string, v *complianceVerdict, c *complianceCandidate, pool map[string]*complianceCandidate, lines []complianceInputLine) []string {
	var problems []string
	if !complianceOneOf(v.Verdict, verdictCompliant, verdictCompatible, verdictNotCompliant, verdictUndetermined, verdictUnqualified) {
		problems = append(problems, fmt.Sprintf("%s: verdict %q is not one of compliant, compatible, not_compliant, undetermined, unqualified", where, v.Verdict))
	}
	if !complianceOneOf(v.Binding, "mandatory", "recommendation", "none", "") {
		problems = append(problems, fmt.Sprintf("%s: binding %q is not one of mandatory, recommendation, none", where, v.Binding))
	}
	if strings.TrimSpace(v.Summary) == "" {
		problems = append(problems, fmt.Sprintf("%s: summary is empty; write what the candidate requires, whether it applies and what the document states", where))
	}
	strong := v.Verdict == verdictCompliant || v.Verdict == verdictNotCompliant
	if strong && v.Binding != "mandatory" {
		problems = append(problems, fmt.Sprintf("%s: %s needs binding mandatory; a recommendation or a candidate with no requirement is compatible, undetermined or unqualified", where, v.Verdict))
	}
	if strong && strings.TrimSpace(v.CandidateQuote) == "" {
		problems = append(problems, fmt.Sprintf("%s: %s needs candidate_quote, the exact candidate text that states the requirement", where, v.Verdict))
	}
	if strong && strings.TrimSpace(v.DocumentQuote) == "" {
		problems = append(problems, fmt.Sprintf("%s: %s needs document_quote, the exact evidence text that shows what the document states, with its lines", where, v.Verdict))
	}
	// compatible says the candidate states a requirement that may apply, and a binding says what that
	// requirement is: both need the candidate text that states it. A bare name states none.
	if v.Verdict == verdictCompatible && !complianceOneOf(v.Binding, "mandatory", "recommendation") {
		problems = append(problems, fmt.Sprintf("%s: compatible needs binding mandatory or recommendation, because it says the candidate's requirement may apply; a candidate that states no requirement is unqualified with binding none", where))
	}
	if q := strings.TrimSpace(v.CandidateQuote); complianceOneOf(v.Binding, "mandatory", "recommendation") {
		switch {
		case q == "" && !strong: // a strong verdict without a quote is reported above
			problems = append(problems, fmt.Sprintf("%s: binding %s needs candidate_quote, the exact candidate text that states the duty or limit; if the candidate states none, set binding none and verdict unqualified", where, v.Binding))
		case q != "" && c != nil && c.Name != "" && complianceLooseText(q) == complianceLooseText(c.Name):
			problems = append(problems, fmt.Sprintf("%s: candidate_quote %q is only the candidate's name, which states no requirement; quote the text that states the duty or limit, or set binding none and verdict unqualified", where, complianceCap(q, 120)))
		}
	}
	if q := strings.TrimSpace(v.CandidateQuote); q != "" && c != nil && !complianceCandidateQuoteMatches(c.Text, q) {
		// Say what went wrong, not only that it did: a retry told just "copy it exactly" repeats the
		// same quote (ChenWeb#131).
		owner, line := complianceQuoteOwner(q, c, pool), complianceClosestLine(c.Text, q)
		if owner != "" && line != "" {
			problems = append(problems, fmt.Sprintf("%s: candidate_quote %q is text of candidate %s, not of %s; the closest line of %s is “%s”: judge %s on that text and copy it character for character (ChenWeb#131) (MID-20261213-27)", where, complianceCap(q, 120), owner, c.Key, c.Key, complianceCap(line, 200), c.Key))
		} else if owner != "" {
			problems = append(problems, fmt.Sprintf("%s: candidate_quote %q is text of candidate %s, not of %s; judge %s on its own text only: quote the %s sentence that states the requirement, or if it states none for this activity, set binding none and verdict unqualified (ChenWeb#131) (MID-20261213-29)", where, complianceCap(q, 120), owner, c.Key, c.Key, c.Key))
		} else if line != "" {
			problems = append(problems, fmt.Sprintf("%s: candidate_quote %q differs from the candidate's text, whose closest line is “%s”; copy the quote character for character from that line (ChenWeb#131) (MID-20261213-31)", where, complianceCap(q, 120), complianceCap(line, 200)))
		} else {
			problems = append(problems, fmt.Sprintf("%s: candidate_quote %q does not occur in the candidate's text; copy it exactly from the candidate (ChenWeb#130)", where, complianceCap(q, 120)))
		}
	}
	if q := strings.TrimSpace(v.DocumentQuote); q != "" {
		if !strong && v.DocumentLineStart <= 0 && v.DocumentLineEnd <= 0 {
			for _, l := range lines {
				if complianceQuoteInLines([]complianceInputLine{l}, l.LineNumber, l.LineNumber, q, true) == nil {
					v.DocumentLineStart = l.LineNumber
					v.DocumentLineEnd = l.LineNumber
					break
				}
			}
		}
		if err := complianceQuoteInLines(lines, v.DocumentLineStart, v.DocumentLineEnd, q, true); err != nil {
			if strong {
				problems = append(problems, fmt.Sprintf("%s: document_quote %v; copy it exactly from the evidence lines and give their numbers (ChenWeb#130)", where, err))
			} else {
				// The quote is optional here: move it to the one line that holds it, or remove it,
				// rather than reject every verdict of the answer for it (ChenWeb#135).
				complianceRepairOptionalQuote(v, q, lines)
			}
		}
	}
	return problems
}

// complianceRepairOptionalQuote sets the document_quote of a verdict that does not need one to the
// only evidence line that holds it, or removes the quote and its lines when no line or several do.
func complianceRepairOptionalQuote(v *complianceVerdict, q string, lines []complianceInputLine) {
	at, n := 0, 0
	for _, l := range lines {
		if complianceQuoteInLines([]complianceInputLine{l}, l.LineNumber, l.LineNumber, q, true) == nil {
			at, n = l.LineNumber, n+1
		}
	}
	if n == 1 {
		v.DocumentLineStart, v.DocumentLineEnd = at, at
		return
	}
	v.DocumentQuote, v.DocumentLineStart, v.DocumentLineEnd = "", 0, 0
}

func complianceJudgementSchema() map[string]any {
	return map[string]any{
		"type":     "object",
		"required": []any{"verdicts"},
		"properties": map[string]any{
			"verdicts": map[string]any{"type": "array", "items": map[string]any{
				"type":     "object",
				"required": []any{"activity_id", "artifact_key", "verdict", "summary"},
				"properties": map[string]any{
					"activity_id":  map[string]any{"type": "string"},
					"artifact_key": map[string]any{"type": "string"},
					"verdict":      map[string]any{"type": "string", "enum": []any{verdictCompliant, verdictCompatible, verdictNotCompliant, verdictUndetermined, verdictUnqualified}},
					"binding":      map[string]any{"type": "string", "enum": []any{"mandatory", "recommendation", "none"}},
					"summary":      map[string]any{"type": "string"},
				},
			}},
		},
	}
}

// applyComplianceNumeric lets the quantity-comparison module decide a verdict that carries quantities.
func applyComplianceNumeric(v *complianceVerdict) {
	if v.Numeric == nil || v.Binding != "mandatory" || strings.TrimSpace(v.CandidateQuote) == "" || strings.TrimSpace(v.DocumentQuote) == "" ||
		!complianceOneOf(v.Verdict, verdictCompliant, verdictCompatible, verdictNotCompliant) {
		return
	}
	status, reason := checkComplianceNumeric(*v.Numeric)
	v.NumericResult = status + ": " + reason
	switch status {
	case "supported":
		v.Verdict = verdictCompliant
	case "contradicted":
		v.Verdict = verdictNotCompliant
	default:
		v.Verdict = verdictUndetermined
		v.Note = "The quantities could not be compared: " + reason
	}
}

// verify checks every compliant and not compliant verdict. A rejected verdict, or every strong
// verdict when the verification call fails, becomes undetermined with the reason as note.
func (r *complianceReviewer) verify(ctx context.Context, recordID int64, chunkIndex int, cfg ReviewerConfig, s *complianceUnitState) {
	var strong []complianceVerdict
	for _, v := range s.verdicts {
		if v.Verdict == verdictCompliant || v.Verdict == verdictNotCompliant {
			strong = append(strong, v)
		}
	}
	for start := 0; start < len(strong); start += complianceJudgementMaxPairs {
		r.verifyBatch(ctx, recordID, chunkIndex, cfg, s, strong[start:min(start+complianceJudgementMaxPairs, len(strong))])
	}
}

func (r *complianceReviewer) verifyBatch(ctx context.Context, recordID int64, chunkIndex int, cfg ReviewerConfig, s *complianceUnitState, strong []complianceVerdict) {
	keys := map[string]bool{}
	for _, v := range strong {
		keys[v.ActivityID+"\x00"+v.ArtifactKey] = true
	}
	in := r.unitRequest(s, keys)
	in.Verdicts = strong
	input, err := complianceRequestJSON(in)
	if err == nil {
		var checks []complianceCheck
		p := r.prompts["verify"]
		var model string
		_, model, err = r.callWithTries(ctx, cfg, complianceCall{
			Stage: "verify", PromptRef: p.Ref, PromptText: p.Text, Input: input, Schema: complianceVerifierSchema(),
			RecordID: recordID, ChunkIndex: &chunkIndex, TaskFirst: true,
			Check: func(parsed map[string]any) error {
				var cerr error
				checks, cerr = checkComplianceChecks(parsed, keys)
				return cerr
			},
		})
		if err == nil {
			s.models["verify"] = model
			s.checks = append(s.checks, checks...)
			byPair := map[string]complianceCheck{}
			for _, c := range checks {
				byPair[c.ActivityID+"\x00"+c.ArtifactKey] = c
			}
			for i := range s.verdicts {
				c, ok := byPair[s.verdicts[i].ActivityID+"\x00"+s.verdicts[i].ArtifactKey]
				if !ok {
					continue
				}
				s.verdicts[i].Verification = c.Reason
				if !c.Valid {
					s.verdicts[i].Verdict = verdictUndetermined
					s.verdicts[i].Note = "Verification rejected the verdict: " + c.Reason
				}
			}
			return
		}
	}
	failed := map[string]bool{}
	for _, v := range strong {
		if !failed[v.ActivityID] {
			failed[v.ActivityID] = true
			s.failFor(v.ActivityID, "verification: %v", err)
		}
	}
	for i := range s.verdicts {
		if keys[s.verdicts[i].ActivityID+"\x00"+s.verdicts[i].ArtifactKey] {
			s.verdicts[i].Verdict = verdictUndetermined
			s.verdicts[i].Note = "The verdict could not be verified."
		}
	}
}

func checkComplianceChecks(parsed map[string]any, keys map[string]bool) ([]complianceCheck, error) {
	checks, err := complianceArray[complianceCheck](parsed, "checks")
	if err != nil {
		return nil, fmt.Errorf("%v; return {\"checks\":[...]} with one entry per draft verdict", err)
	}
	got := map[string]bool{}
	var problems []string
	for i, c := range checks {
		pair := c.ActivityID + "\x00" + c.ArtifactKey
		where := fmt.Sprintf("Check %d (activity %s, candidate %s)", i+1, c.ActivityID, c.ArtifactKey)
		switch {
		case !keys[pair]:
			problems = append(problems, where+": no such draft verdict; check only the supplied verdicts")
		case got[pair]:
			problems = append(problems, where+": repeated; return exactly one check per verdict")
		case strings.TrimSpace(c.Reason) == "":
			problems = append(problems, where+": reason is empty; say why the verdict holds or what is wrong")
		}
		got[pair] = true
	}
	var missing []string
	for pair := range keys {
		if !got[pair] {
			id, key, _ := strings.Cut(pair, "\x00")
			missing = append(missing, fmt.Sprintf("Activity %s, candidate %s: no check; return one", id, key))
		}
	}
	sort.Strings(missing)
	problems = append(problems, missing...)
	if len(problems) > 0 {
		return nil, errors.New(strings.Join(problems, "\n"))
	}
	return checks, nil
}

func complianceVerifierSchema() map[string]any {
	return map[string]any{
		"type":     "object",
		"required": []any{"checks"},
		"properties": map[string]any{
			"checks": map[string]any{"type": "array", "items": map[string]any{
				"type":     "object",
				"required": []any{"activity_id", "artifact_key", "valid", "reason"},
				"properties": map[string]any{
					"activity_id":  map[string]any{"type": "string"},
					"artifact_key": map[string]any{"type": "string"},
					"valid":        map[string]any{"type": "boolean"},
					"reason":       map[string]any{"type": "string"},
				},
			}},
		},
	}
}

// unitFindings writes one finding per activity of the unit. The unit is judged together, but each
// activity's finding holds only that activity's searches, candidates, verdicts and errors.
func (r *complianceReviewer) unitFindings(s *complianceUnitState, cfg ReviewerConfig) []ReviewFinding {
	if len(s.unit.Members) <= 1 {
		s.errs = append(s.errs, s.memberErrs[firstMemberID(s.unit)]...)
		return []ReviewFinding{r.unitFinding(s, cfg)}
	}
	out := make([]ReviewFinding, 0, len(s.unit.Members))
	for _, m := range s.unit.Members {
		out = append(out, r.unitFinding(s.forMember(m), cfg))
	}
	return out
}

func firstMemberID(u *complianceUnit) string {
	if len(u.Members) == 0 {
		return ""
	}
	return u.Members[0].ID
}

// forMember is the part of a reviewed unit that belongs to one of its activities.
func (s *complianceUnitState) forMember(m *complianceMember) *complianceUnitState {
	pairOf := func(key string) bool { id, _, _ := strings.Cut(key, "\x00"); return id == m.ID }
	one := &complianceUnitState{
		unit: &complianceUnit{Members: []*complianceMember{m}, LineStart: m.LineStart, LineEnd: m.LineEnd},
		pool: s.pool, models: s.models, document: s.document, evidence: s.evidence, lines: s.lines,
		kept: map[string][]string{}, found: map[string][]string{}, relevanceErrs: map[string]string{}, judgeErrs: map[string]string{},
		errs: append(append([]string(nil), s.errs...), s.memberErrs[m.ID]...),
	}
	if k, ok := s.kept[m.ID]; ok {
		one.kept[m.ID] = k
	}
	if f, ok := s.found[m.ID]; ok {
		one.found[m.ID] = f
	}
	if e, ok := s.relevanceErrs[m.ID]; ok {
		one.relevanceErrs[m.ID] = e
	}
	for pair, e := range s.judgeErrs {
		if pairOf(pair) {
			one.judgeErrs[pair] = e
		}
	}
	for _, t := range s.traces {
		if t.ActivityID == m.ID {
			one.traces = append(one.traces, t)
		}
	}
	for _, d := range s.relevance {
		if d.ActivityID == m.ID {
			one.relevance = append(one.relevance, d)
		}
	}
	for _, v := range s.verdicts {
		if v.ActivityID == m.ID {
			one.verdicts = append(one.verdicts, v)
		}
	}
	for _, c := range s.checks {
		if c.ActivityID == m.ID {
			one.checks = append(one.checks, c)
		}
	}
	return one
}

// unitFinding writes one finding for a unit of one activity: an assessment when there are verdicts, "no
// grounding" when nothing was left to judge, and "incomplete" when an error stopped the review
// before any verdict. Its activities, searches, candidates and verdicts go to its compliance
// record (openspec compliance-review-storage); the description holds only finding-level text.
func (r *complianceReviewer) unitFinding(s *complianceUnitState, cfg ReviewerConfig) ReviewFinding {
	u := s.unit
	label := u.label()
	f := ReviewFinding{
		Pass: "P5", Aspect: "compliance", Severity: "info", ResultKind: "compliance_activity",
		Location: fmt.Sprintf("%d-%d", u.LineStart, u.LineEnd), LineStart: u.LineStart, LineEnd: u.LineEnd,
		ModelName: cfg.ModelName, Evidence: complianceUnitEvidence(u), ErrorMsg: strings.Join(s.errs, "\n"),
	}
	if len(u.Members) > 0 && u.Members[0].Kind != "text" {
		f.ArtifactID = u.Members[0].ArtifactID
	}
	switch {
	case len(s.verdicts) > 0:
		f.FindingType, f.ResultKind = "compliance_assessment", "compliance_assessment"
		f.Language = r.language
		f.Title = "Compliance assessment: " + label
		for _, v := range s.verdicts {
			if v.Verdict == verdictNotCompliant {
				f.Severity = "medium"
			}
		}
	case len(s.errs) > 0:
		f.FindingType = "compliance_incomplete"
		f.Title = "Compliance review incomplete: " + label
		f.Description = "The review of this activity stopped because of an error; see the error message."
	default:
		f.FindingType = "compliance_no_grounding"
		f.Title = "Activity with no grounding candidates found: " + label
		f.Description = "No candidate was left after the knowledge-base search and the relevance check. " +
			"This does not mean the activity is unregulated."
	}
	stageModels := map[string]string{}
	for stage, m := range s.models {
		stageModels[stage] = m
	}
	f.Compliance = &complianceRecord{Run: r.runContext(cfg), Activities: complianceActivityRecords(s), StageModels: stageModels}
	return f
}

// complianceRecordVersion is the reviewer output version of normalized findings; legacy
// findings stored version 3 in metadata.artifact_fields.
const complianceRecordVersion = 4

// runContext is the configuration every finding of this review shares.
func (r *complianceReviewer) runContext(cfg ReviewerConfig) *complianceRunContext {
	prompts := map[string]string{"detect": cfg.PromptRef}
	for stage, p := range r.prompts {
		prompts[stage] = p.Ref
	}
	st := r.settings
	return &complianceRunContext{
		AssessmentDate: r.assessmentDate, SchemaVersion: complianceRecordVersion, Prompts: prompts,
		Models: map[string]string{"primary": cfg.ModelName, "correction": r.correction.model, "fallback": r.fallback.model},
		Settings: map[string]any{"max_search_candidates": st.MaxSearchCandidates,
			"max_cited_documents": st.MaxCitedDocuments, "max_metrics": st.MaxMetrics, "max_provisions": st.MaxProvisions,
			"relevance_min_score": st.RelevanceMinScore, "evidence_lines": st.EvidenceLines, "output_language": r.language,
			"simple_version": st.SimpleVersion, "scope_check": st.ScopeCheck},
	}
}

// complianceActivityRecords turns a reviewed unit into activity records. Candidates are
// numbered for display across the finding: judged ones in verdict display order, then the
// others in activity and relevance order.
func complianceActivityRecords(s *complianceUnitState) []complianceActivityRecord {
	pairKey := func(activity, key string) string { return activity + "\x00" + key }
	verdictOf := map[string]int{}
	for i, v := range s.verdicts {
		verdictOf[pairKey(v.ActivityID, v.ArtifactKey)] = i
	}
	displayOf := map[string]int{}
	for i, v := range orderComplianceVerdicts(s.verdicts) {
		displayOf[pairKey(v.ActivityID, v.ArtifactKey)] = i
	}
	checkOf := map[string]complianceCheck{}
	for _, c := range s.checks {
		checkOf[pairKey(c.ActivityID, c.ArtifactKey)] = c
	}
	next := len(s.verdicts)
	out := make([]complianceActivityRecord, 0, len(s.unit.Members))
	for _, m := range s.unit.Members {
		a := complianceActivityRecord{LocalLabel: m.ID, Kind: m.Kind, Label: m.Label, LineStart: m.LineStart, LineEnd: m.LineEnd,
			SourceText: m.Text, Details: complianceMemberDetails(m)}
		if m.Kind == "metric" || m.Kind == "provision" {
			a.SourceType, a.SourceID, a.SourceRowID = m.Kind, m.ArtifactID, m.RowID
		}
		for _, t := range s.traces {
			if t.ActivityID == m.ID {
				a.Searches = append(a.Searches, complianceSearchFromTrace(t))
			}
		}
		add := func(key string, cand complianceCandidateRecord) {
			c := s.pool[key]
			if c != nil {
				cand.Type, cand.ID, cand.RecordID, cand.Title, cand.Cosine = c.Type, c.ID, c.RecordID, c.Title, c.Cosine
			} else {
				cand.Type, cand.ID, _ = strings.Cut(key, "/")
			}
			pair := pairKey(m.ID, key)
			if i, ok := verdictOf[pair]; ok {
				v := s.verdicts[i]
				order := i
				cand.Status, cand.Verdict, cand.Binding, cand.Summary, cand.Note = candidateJudged, v.Verdict, v.Binding, v.Summary, v.Note
				cand.JudgementOrder = &order
				cand.DisplayOrder = displayOf[pair]
				cand.Evidence = complianceVerdictEvidence(v, checkOf[pair], c)
			} else {
				if cand.Status == "" {
					cand.Status = candidatePending
				}
				if msg, ok := s.judgeErrs[pair]; ok && cand.Kept {
					cand.Status, cand.Error = candidateJudgementFailed, msg
				}
				cand.DisplayOrder = next
				next++
			}
			a.Candidates = append(a.Candidates, cand)
		}
		for _, d := range s.relevance {
			if d.ActivityID != m.ID {
				continue
			}
			cand := complianceCandidateRecord{RelevanceAnswer: d.Relevant, RelevanceScore: d.Score, Kept: d.Kept}
			if !d.Kept {
				cand.Status = candidateRejected
			}
			add(d.ArtifactKey, cand)
		}
		if msg, failed := s.relevanceErrs[m.ID]; failed {
			for _, key := range s.found[m.ID] {
				add(key, complianceCandidateRecord{Status: candidateRelevanceFailed, Error: msg})
			}
		}
		out = append(out, a)
	}
	return out
}

// complianceMemberDetails holds an activity's variable fields: the structured text activity
// (without its source text, which the activity row keeps), duplicate locations, cited
// documents and the document-level flag.
func complianceMemberDetails(m *complianceMember) map[string]any {
	d := map[string]any{}
	if len(m.Copies) > 0 {
		d["copies"] = m.Copies
	}
	if len(m.CitedDocs) > 0 {
		d["cited_documents"] = m.CitedDocs
	}
	if m.Activity != nil {
		var ta map[string]any
		if b, err := json.Marshal(m.Activity); err == nil && json.Unmarshal(b, &ta) == nil {
			delete(ta, "source_text")
			d["text_activity"] = ta
		}
	}
	return d
}

func complianceSearchFromTrace(t complianceRetrievalTrace) complianceSearchRecord {
	filters := map[string]any{"artifact_types": t.ArtifactTypes, "excluded_record_ids": t.ExcludedRecordIDs}
	if len(t.RecordIDs) > 0 {
		filters["record_ids"] = t.RecordIDs
	}
	return complianceSearchRecord{Purpose: t.Purpose, Query: t.Query, Reference: t.Reference, CitedDocument: t.CitedDocument,
		Keywords: t.Keywords, Filters: filters, Limit: t.Limit, PotentiallyTruncated: t.PotentiallyTruncated, Results: t.Results}
}

// complianceVerdictEvidence is what a judged candidate shows when it is expanded: the quotes,
// the numeric check, the draft verdict, the verification and an excerpt of the candidate text
// as the reviewer saw it.
func complianceVerdictEvidence(v complianceVerdict, check complianceCheck, c *complianceCandidate) map[string]any {
	e := map[string]any{}
	set := func(k, val string) {
		if val != "" {
			e[k] = val
		}
	}
	set("candidate_quote", v.CandidateQuote)
	set("document_quote", v.DocumentQuote)
	if v.DocumentLineStart > 0 {
		e["document_line_start"], e["document_line_end"] = v.DocumentLineStart, v.DocumentLineEnd
	}
	if v.Numeric != nil {
		e["numeric"] = v.Numeric
	}
	set("numeric_result", v.NumericResult)
	set("draft_verdict", v.DraftVerdict)
	if check.Reason != "" {
		e["verification"] = map[string]any{"valid": check.Valid, "reason": check.Reason}
	} else if v.Verification != "" {
		e["verification"] = map[string]any{"reason": v.Verification}
	}
	if c != nil {
		set("candidate_excerpt", complianceCap(c.Text, 300))
	}
	return e
}

func complianceUnitEvidence(u *complianceUnit) string {
	var parts []string
	for _, m := range u.Members {
		parts = append(parts, complianceCap(m.Text, 400))
	}
	return strings.Join(parts, "\n")
}

// complianceUncheckedFinding reports the activities the limits, or missing lines, left unchecked.
func complianceUncheckedFinding(p *compliancePlan, s complianceSettings, input chunkInput, model string) (ReviewFinding, bool) {
	if p.UncheckedMetrics == 0 && p.UncheckedProvisions == 0 && p.WithoutLines == 0 {
		return ReviewFinding{}, false
	}
	var b strings.Builder
	if p.UncheckedMetrics > 0 || p.UncheckedProvisions > 0 {
		fmt.Fprintf(&b, "%d metric(s) and %d provision(s) were not checked: at most %d metrics (max_metrics) and %d provisions (max_provisions) are checked, the first in the order they appear.\n",
			p.UncheckedMetrics, p.UncheckedProvisions, s.MaxMetrics, s.MaxProvisions)
	}
	if p.WithoutLines > 0 {
		fmt.Fprintf(&b, "%d metric(s) or provision(s) have no source lines and were not checked.\n", p.WithoutLines)
	}
	extra := map[string]any{"unchecked_metrics": p.UncheckedMetrics, "unchecked_provisions": p.UncheckedProvisions,
		"without_lines": p.WithoutLines, "max_metrics": s.MaxMetrics, "max_provisions": s.MaxProvisions}
	return ReviewFinding{Pass: "P5", Aspect: "compliance", Severity: "info", FindingType: "compliance_unchecked", ResultKind: "compliance_unchecked",
		Title: "Activities not checked because of limits", Description: b.String(), ModelName: model,
		Location: fmt.Sprintf("%d-%d", input.startLine, input.endLine), LineStart: input.startLine, LineEnd: input.endLine,
		Compliance: &complianceRecord{Extra: extra}}, true
}

// complianceDetectFailureFinding reports that the text activities of a chunk could not be found.
func complianceDetectFailureFinding(input chunkInput, err error, model string) ReviewFinding {
	label := fmt.Sprintf("text activities of lines %d-%d", input.startLine, input.endLine)
	return ReviewFinding{Pass: "P5", Aspect: "compliance", Severity: "info", FindingType: "compliance_incomplete", ResultKind: "compliance_activity",
		Title: "Compliance review incomplete: " + label, ModelName: model, ErrorMsg: err.Error(),
		Description: "The " + label + " could not be found because of an error; see the error message. Their metrics and provisions were still reviewed.",
		Location:    fmt.Sprintf("%d-%d", input.startLine, input.endLine), LineStart: input.startLine, LineEnd: input.endLine,
		Compliance: &complianceRecord{}}
}

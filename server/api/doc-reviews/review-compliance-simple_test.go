package docreviews

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/chendingplano/deepdoc/server/api/searchengine"
)

// Tests of the simple version of Compliance Review (openspec compliance-reviewer-simple-version).

const simpleEvidence = "Keep logs for 30 days."

// newSimpleRig is a test rig in simple mode: answer answers every stage, scope answers the scope
// stage by source document title (a missing title fails the call).
func newSimpleRig(t *testing.T, scopeCheck bool, answer func(stage, input string) (map[string]any, error), results func(req searchengine.Request) []searchengine.Result) *complianceTestRig {
	t.Helper()
	rig := newComplianceTestRig(t, answer, results)
	rig.r.settings.SimpleVersion, rig.r.settings.ScopeCheck = true, scopeCheck
	rig.r.prompts = map[string]compliancePrompt{
		"simple":     {Text: "simple", Ref: "prompt-simple.md"},
		"scope":      {Text: "scope", Ref: "prompt-scope.md"},
		"correction": {Text: "Problems:\n{{errors}}\nPrevious answer:\n{{previous_answer}}", Ref: "prompt-correction.md"},
	}
	rig.r.scopeDocument = func(_ context.Context, id int64) (complianceScopeDocument, error) {
		return complianceScopeDocument{Title: fmt.Sprintf("Doc %d", id), DocNo: fmt.Sprintf("N-%d", id)}, nil
	}
	rig.store.rows = []complianceArtifactRow{{Kind: "provision", RowID: 1, ArtifactID: "7_prv_1", Label: "logs", LineStart: 1, LineEnd: 1, DupKey: "l"}}
	return rig
}

// simpleAnswer answers a simple input (its leading JSON; a correction request appends text): each
// candidate gets verdictOf(its text); a strong verdict quotes the candidate's whole text and the
// first evidence line.
func simpleAnswer(input string, verdictOf func(text string) string) map[string]any {
	var in struct {
		Evidence struct {
			Lines [][]any `json:"lines"`
		} `json:"evidence"`
		Candidates []struct {
			Key  string `json:"key"`
			Text string `json:"text"`
		} `json:"candidates"`
	}
	_ = json.NewDecoder(strings.NewReader(input)).Decode(&in)
	line := float64(1)
	if len(in.Evidence.Lines) > 1 {
		line, _ = in.Evidence.Lines[1][1].(float64)
	}
	out := map[string]any{}
	for _, c := range in.Candidates {
		v := verdictOf(c.Text)
		e := map[string]any{"verdict": v}
		if v == verdictCompliant || v == verdictNotCompliant {
			e["candidate_quote"], e["document_quote"] = c.Text, simpleEvidence
			e["document_line_start"], e["document_line_end"], e["analysis"] = line, line, "analysis of "+c.Text
		}
		out[c.Key] = e
	}
	return out
}

// scopeBySource answers a scope input with the scope listed for the source document's title.
func scopeBySource(input string, scopes map[string]string) (map[string]any, error) {
	var in struct {
		Source struct {
			Title string `json:"title"`
		} `json:"source"`
	}
	_ = json.NewDecoder(strings.NewReader(input)).Decode(&in)
	scope, ok := scopes[in.Source.Title]
	if !ok {
		return nil, fmt.Errorf("no scope for %s", in.Source.Title)
	}
	return map[string]any{"reviewed_object": "R-object", "source_object": "S-object of " + in.Source.Title, "reason": "r", "scope": scope}, nil
}

func simpleResults(results ...searchengine.Result) func(searchengine.Request) []searchengine.Result {
	return func(searchengine.Request) []searchengine.Result { return results }
}

func candidateByID(f ReviewFinding, id string) complianceCandidateRecord {
	for _, c := range candidatesOf(f) {
		if c.ID == id {
			return c
		}
	}
	return complianceCandidateRecord{}
}

// One simple call per activity replaces the relevance check, the judgement and the verification; its
// four verdicts are stored in the existing candidate rows.
func TestComplianceSimpleStoresEachVerdict(t *testing.T) {
	verdicts := map[string]string{"Logs shall be kept for 30 days.": verdictCompliant, "Logs should be encrypted.": simpleRelevant, "Fish labels.": simpleIrrelevant}
	answer := func(stage, input string) (map[string]any, error) {
		switch stage {
		case "detect":
			return map[string]any{"activities": []any{}}, nil
		case "simple":
			return simpleAnswer(input, func(text string) string { return verdicts[text] }), nil
		}
		return nil, fmt.Errorf("unexpected stage %s", stage)
	}
	rig := newSimpleRig(t, false, answer, simpleResults(
		complianceResult("provision", "2_prv_1", 2, "Logs shall be kept for 30 days."),
		complianceResult("provision", "2_prv_2", 2, "Logs should be encrypted."),
		complianceResult("provision", "3_prv_1", 3, "Fish labels.")))
	fs, err := rig.r.processChunk(context.Background(), 7, 0, complianceTestCfg, complianceChunk(1, simpleEvidence))
	if err != nil {
		t.Fatal(err)
	}
	for _, stage := range []string{"relevance", "judgement", "verify", "scope"} {
		if n := len(rig.primary.calls(stage)); n != 0 {
			t.Errorf("%s calls = %d, want none in the simple version", stage, n)
		}
	}
	calls := rig.primary.calls("simple")
	if len(calls) != 1 {
		t.Fatalf("simple calls = %d, want one for the activity", len(calls))
	}
	in := calls[0]
	if r, e, a, c := strings.Index(in, `"review"`), strings.Index(in, `"evidence"`), strings.Index(in, `"activity"`), strings.Index(in, `"candidates"`); !(r >= 0 && r < e && e < a && a < c) {
		t.Errorf("simple input = %s, want review, evidence, activity, candidates in that order", in)
	}
	if !strings.Contains(in, `"key":"c3"`) || !strings.Contains(in, simpleEvidence) {
		t.Errorf("simple input = %s, want the candidates under c1..c3 and the evidence", in)
	}
	f, ok := findingOfType(fs, "compliance_assessment")
	if !ok {
		t.Fatalf("findings = %+v, want an assessment", fs)
	}
	if c := candidateByID(f, "2_prv_1"); c.Status != candidateJudged || c.Verdict != verdictCompliant || c.Binding != "mandatory" ||
		c.Summary != "analysis of Logs shall be kept for 30 days." || c.RelevanceAnswer != "yes" || c.RelevanceScore != nil || !c.Kept {
		t.Errorf("compliant candidate = %+v", c)
	}
	if c := candidateByID(f, "2_prv_2"); c.Status != candidateJudged || c.Verdict != verdictUndetermined || !strings.Contains(c.Note, "simple version") || !c.Kept {
		t.Errorf("relevant candidate = %+v", c)
	}
	if c := candidateByID(f, "3_prv_1"); c.Status != candidateRejected || c.Verdict != "" || c.RelevanceAnswer != "no" || c.RelevanceScore != nil || c.Kept {
		t.Errorf("irrelevant candidate = %+v", c)
	}
	if f.Compliance.StageModels["simple"] != "primary-model" {
		t.Errorf("stage models = %v", f.Compliance.StageModels)
	}
	if s := f.Compliance.Run.Settings; s["simple_version"] != true || s["scope_check"] != false {
		t.Errorf("run settings = %v, want simple_version true and scope_check false", s)
	}
	if p := f.Compliance.Run.Prompts; p["simple"] != "prompt-simple.md" || p["relevance"] != "" || p["judgement"] != "" || p["verify"] != "" {
		t.Errorf("run prompts = %v, want only the stages used", p)
	}
}

// An activity with more than 60 candidates is split across calls; 30 fit in one.
func TestComplianceSimpleSplitsLargeCandidateLists(t *testing.T) {
	for _, tc := range []struct{ n, calls int }{{30, 1}, {75, 2}} {
		var results []searchengine.Result
		for i := 0; i < tc.n; i++ {
			results = append(results, complianceResult("provision", fmt.Sprintf("2_prv_%d", i), 2, fmt.Sprintf("Rule %d.", i)))
		}
		answer := func(stage, input string) (map[string]any, error) {
			if stage == "detect" {
				return map[string]any{"activities": []any{}}, nil
			}
			return simpleAnswer(input, func(string) string { return simpleRelevant }), nil
		}
		rig := newSimpleRig(t, false, answer, simpleResults(results...))
		rig.r.settings.MaxSearchCandidates = 100
		fs, err := rig.r.processChunk(context.Background(), 7, 0, complianceTestCfg, complianceChunk(1, simpleEvidence))
		if err != nil {
			t.Fatal(err)
		}
		if got := len(rig.primary.calls("simple")); got != tc.calls {
			t.Errorf("%d candidates: %d simple calls, want %d", tc.n, got, tc.calls)
		}
		f, _ := findingOfType(fs, "compliance_assessment")
		if got := len(judgedOf(f)); got != tc.n {
			t.Errorf("%d candidates: %d judged, want every candidate once", tc.n, got)
		}
	}
}

// A wrong answer gets one correction request naming every problem: the missing key and the quote
// that is not in the candidate.
func TestComplianceSimpleWrongAnswerIsCorrected(t *testing.T) {
	good := func(stage, input string) (map[string]any, error) {
		if stage == "detect" {
			return map[string]any{"activities": []any{}}, nil
		}
		return simpleAnswer(input, func(string) string { return verdictCompliant }), nil
	}
	rig := newSimpleRig(t, false, good, simpleResults(
		complianceResult("provision", "2_prv_1", 2, "Logs shall be kept for 30 days."),
		complianceResult("provision", "2_prv_2", 2, "Logs shall be kept on site.")))
	rig.primary.answer = func(stage, input string) (map[string]any, error) {
		if stage == "detect" {
			return map[string]any{"activities": []any{}}, nil
		}
		return map[string]any{"c1": map[string]any{"verdict": "compliant", "candidate_quote": "Logs are deleted daily.", "document_quote": simpleEvidence,
			"document_line_start": float64(1), "document_line_end": float64(1), "analysis": "a"}}, nil
	}
	fs, err := rig.r.processChunk(context.Background(), 7, 0, complianceTestCfg, complianceChunk(1, simpleEvidence))
	if err != nil {
		t.Fatal(err)
	}
	corr := rig.corr.calls("simple")
	if len(corr) != 1 || !strings.Contains(corr[0], "Candidate c2: no answer") || !strings.Contains(corr[0], "Candidate c1: candidate_quote") {
		t.Fatalf("correction requests = %q, want one naming c2's missing answer and c1's quote", corr)
	}
	f, _ := findingOfType(fs, "compliance_assessment")
	if judgedIDs(f) == "" || f.ErrorMsg != "" {
		t.Errorf("finding = %+v, want the corrected verdicts and no error", f)
	}
}

// Three wrong answers fail the activity: its candidates carry the error, and the finding records it.
func TestComplianceSimpleAllTriesFailing(t *testing.T) {
	wrong := func(stage, input string) (map[string]any, error) {
		if stage == "detect" {
			return map[string]any{"activities": []any{}}, nil
		}
		return map[string]any{"c1": map[string]any{"verdict": "maybe"}}, nil
	}
	rig := newSimpleRig(t, false, wrong, simpleResults(complianceResult("provision", "2_prv_1", 2, "Logs shall be kept.")))
	fs, err := rig.r.processChunk(context.Background(), 7, 0, complianceTestCfg, complianceChunk(1, simpleEvidence))
	if err != nil {
		t.Fatalf("an activity's error must not stop the reviewer: %v", err)
	}
	f, ok := findingOfType(fs, "compliance_incomplete")
	if !ok || !strings.Contains(f.ErrorMsg, "simple call") {
		t.Fatalf("findings = %+v, want an incomplete finding naming the simple call", fs)
	}
	if c := candidatesOf(f); len(c) != 1 || c[0].Status != candidateRelevanceFailed || !strings.Contains(c[0].Error, "simple call") || c[0].Verdict != "" {
		t.Errorf("candidates = %+v, want relevance_failed with the error", c)
	}
	if len(rig.failed) != 3 {
		t.Errorf("failed calls = %d, want one per try", len(rig.failed))
	}
}

// The scope check is made once per pair of documents and applied to every strong verdict on that
// source document: other lowers the verdict, same keeps it.
func TestComplianceSimpleScopeCheck(t *testing.T) {
	scopes := map[string]string{"Doc 2": "other", "Doc 3": "same"}
	answer := func(stage, input string) (map[string]any, error) {
		switch stage {
		case "detect":
			return map[string]any{"activities": []any{}}, nil
		case "simple":
			return simpleAnswer(input, func(string) string { return verdictCompliant }), nil
		case "scope":
			return scopeBySource(input, scopes)
		}
		return nil, fmt.Errorf("unexpected stage %s", stage)
	}
	rig := newSimpleRig(t, true, answer, simpleResults(
		complianceResult("provision", "2_prv_1", 2, "Logs shall be kept for 30 days."),
		complianceResult("provision", "2_prv_2", 2, "Logs shall be kept on site."),
		complianceResult("provision", "3_prv_1", 3, "Logs shall be kept.")))
	rig.store.rows = append(rig.store.rows, complianceArtifactRow{Kind: "provision", RowID: 2, ArtifactID: "7_prv_2", Label: "logs again", LineStart: 5, LineEnd: 5, DupKey: "l2"})
	var fs []ReviewFinding
	for _, chunk := range []chunkInput{complianceChunk(1, simpleEvidence), complianceChunk(5, simpleEvidence)} {
		out, err := rig.r.processChunk(context.Background(), 7, 0, complianceTestCfg, chunk)
		if err != nil {
			t.Fatal(err)
		}
		fs = append(fs, out...)
	}
	if n := len(rig.primary.calls("scope")); n != 2 {
		t.Errorf("scope calls = %d, want one per source document across both chunks", n)
	}
	var seen int
	for _, f := range fs {
		if f.FindingType != "compliance_assessment" {
			continue
		}
		seen++
		for _, id := range []string{"2_prv_1", "2_prv_2"} {
			if c := candidateByID(f, id); c.Verdict != verdictUndetermined || !strings.Contains(c.Note, "S-object of Doc 2") || !strings.Contains(c.Note, "R-object") ||
				c.Summary == "" {
				t.Errorf("%s = %+v, want undetermined with a note naming both objects and its analysis kept", id, c)
			}
		}
		if c := candidateByID(f, "3_prv_1"); c.Verdict != verdictCompliant {
			t.Errorf("3_prv_1 = %+v, want compliant (scope same)", c)
		}
		if f.Compliance.StageModels["scope"] != "primary-model" || f.Compliance.Run.Settings["scope_check"] != true {
			t.Errorf("stage models %v, settings %v", f.Compliance.StageModels, f.Compliance.Run.Settings)
		}
	}
	if seen != 2 {
		t.Errorf("assessments = %d, want one per chunk", seen)
	}
}

// No strong verdict, no scope call; the scope check off makes no call and keeps the verdict.
func TestComplianceSimpleScopeCheckOnlyWhenNeeded(t *testing.T) {
	for _, tc := range []struct {
		name       string
		scopeCheck bool
		verdict    string
		want       string
	}{
		{"no strong verdict", true, simpleRelevant, verdictUndetermined},
		{"scope check off", false, verdictCompliant, verdictCompliant},
	} {
		answer := func(stage, input string) (map[string]any, error) {
			switch stage {
			case "detect":
				return map[string]any{"activities": []any{}}, nil
			case "simple":
				return simpleAnswer(input, func(string) string { return tc.verdict }), nil
			}
			return nil, fmt.Errorf("unexpected stage %s", stage)
		}
		rig := newSimpleRig(t, tc.scopeCheck, answer, simpleResults(complianceResult("provision", "2_prv_1", 2, "Logs shall be kept for 30 days.")))
		fs, err := rig.r.processChunk(context.Background(), 7, 0, complianceTestCfg, complianceChunk(1, simpleEvidence))
		if err != nil {
			t.Fatal(err)
		}
		if n := len(rig.primary.calls("scope")); n != 0 {
			t.Errorf("%s: scope calls = %d, want none", tc.name, n)
		}
		f, _ := findingOfType(fs, "compliance_assessment")
		if c := candidateByID(f, "2_prv_1"); c.Verdict != tc.want {
			t.Errorf("%s: verdict = %q, want %q", tc.name, c.Verdict, tc.want)
		}
	}
}

// A failed scope call or an unknown source document makes the strong verdict undetermined with a
// note; the failed call is recorded with the finding.
func TestComplianceSimpleScopeCheckFailures(t *testing.T) {
	answer := func(stage, input string) (map[string]any, error) {
		switch stage {
		case "detect":
			return map[string]any{"activities": []any{}}, nil
		case "simple":
			return simpleAnswer(input, func(string) string { return verdictCompliant }), nil
		case "scope":
			return nil, errors.New("provider down")
		}
		return nil, fmt.Errorf("unexpected stage %s", stage)
	}
	rig := newSimpleRig(t, true, answer, simpleResults(
		complianceResult("provision", "2_prv_1", 2, "Logs shall be kept for 30 days."),
		complianceResult("provision", "0_prv_1", 0, "Logs shall be kept.")))
	fs, err := rig.r.processChunk(context.Background(), 7, 0, complianceTestCfg, complianceChunk(1, simpleEvidence))
	if err != nil {
		t.Fatal(err)
	}
	f, _ := findingOfType(fs, "compliance_assessment")
	if c := candidateByID(f, "2_prv_1"); c.Verdict != verdictUndetermined || !strings.Contains(c.Note, "could not be checked") {
		t.Errorf("failed scope call: candidate = %+v", c)
	}
	if c := candidateByID(f, "0_prv_1"); c.Verdict != verdictUndetermined || !strings.Contains(c.Note, "unknown") {
		t.Errorf("unknown source: candidate = %+v", c)
	}
	if !strings.Contains(f.ErrorMsg, "scope check of record 2") {
		t.Errorf("error = %q, want the scope failure recorded", f.ErrorMsg)
	}
	if n := len(rig.primary.calls("scope")); n != 1 {
		t.Errorf("scope calls = %d, want one (the unknown source makes none)", n)
	}
}

// Concurrent units needing the same pair of documents share one scope call.
func TestComplianceScopeOfCallsOncePerPair(t *testing.T) {
	answer := func(stage, input string) (map[string]any, error) {
		return scopeBySource(input, map[string]string{"Doc 2": "same"})
	}
	rig := newSimpleRig(t, true, answer, simpleResults())
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if e := rig.r.scopeOf(context.Background(), 7, 2, 0, complianceTestCfg); e.err != nil || e.answer.Scope != "same" {
				t.Errorf("scope entry = %+v", e)
			}
		}()
	}
	wg.Wait()
	if n := len(rig.primary.calls("scope")); n != 1 {
		t.Errorf("scope calls = %d, want 1", n)
	}
}

// The scope answer needs both objects, a reason and one of the three scopes; every problem is named.
func TestCheckComplianceScopeNamesEveryProblem(t *testing.T) {
	_, err := checkComplianceScope(map[string]any{"scope": "maybe"})
	for _, want := range []string{"reviewed_object", "source_object", "reason", `scope "maybe"`} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to name %s", err, want)
		}
	}
}

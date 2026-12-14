package docreviews

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/chendingplano/deepdoc/server/api/llmusage"
	"github.com/chendingplano/deepdoc/server/api/searchengine"
	llmclients "github.com/chendingplano/shared/go/api/llm"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

// ---- fakes ----

// complianceFakeModel behaves like the shared structured client for one model: it gets the answer
// from answer, runs the contract's check, and returns the same error kinds.
type complianceFakeModel struct {
	mu     sync.Mutex
	name   string
	answer func(stage, input string) (map[string]any, error)
	// relevance answers the relevance stage, so a test that replaces answer keeps it.
	relevance func(input string) (map[string]any, error)
	inputs    map[string][]string // stage -> inputs received
	docFirst  map[string][]bool   // stage -> DocumentFirst of each input received
}

func (f *complianceFakeModel) ExtractJSON(context.Context, llmclients.JSONExtractionInput) (map[string]any, error) {
	return nil, errors.New("not used")
}

func (f *complianceFakeModel) ExtractStructuredJSON(_ context.Context, in llmclients.JSONExtractionInput, contract llmclients.StructuredOutputContract) (*llmclients.StructuredOutputResult, error) {
	stage := strings.TrimPrefix(in.CallReason, "review_compliance_")
	f.mu.Lock()
	if f.inputs == nil {
		f.inputs = map[string][]string{}
		f.docFirst = map[string][]bool{}
	}
	f.inputs[stage] = append(f.inputs[stage], in.InputText)
	f.docFirst[stage] = append(f.docFirst[stage], in.DocumentFirst)
	f.mu.Unlock()
	answer := f.answer
	if stage == "relevance" && f.relevance != nil {
		answer = func(_, input string) (map[string]any, error) { return f.relevance(input) }
	}
	payload, err := answer(stage, in.InputText)
	if err != nil {
		return nil, &llmclients.StructuredOutputError{Kind: llmclients.ErrStructuredOutputProvider, Err: err}
	}
	raw, _ := json.Marshal(payload)
	if contract.CheckParsed != nil {
		if cerr := contract.CheckParsed(payload); cerr != nil {
			inner := &llmclients.StructuredOutputError{Kind: llmclients.ErrStructuredOutputCheckFailed, Err: cerr, Raw: string(raw)}
			return nil, &llmclients.StructuredOutputError{Kind: llmclients.ErrStructuredOutputRetriesExhausted, Err: inner, Raw: string(raw)}
		}
	}
	return &llmclients.StructuredOutputResult{Parsed: payload, Raw: string(raw)}, nil
}

func (f *complianceFakeModel) calls(stage string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.inputs[stage]...)
}

type complianceFakeStore struct {
	missing  []string
	rows     []complianceArtifactRow
	mentions map[int64][]complianceMention
	metrics  map[string]complianceMetricCandidate
}

func (s *complianceFakeStore) ProcessorProblems(context.Context, int64) ([]string, error) {
	return s.missing, nil
}
func (s *complianceFakeStore) ArtifactRows(context.Context, int64) ([]complianceArtifactRow, error) {
	return append([]complianceArtifactRow(nil), s.rows...), nil
}
func (s *complianceFakeStore) Mentions(_ context.Context, id int64) ([]complianceMention, error) {
	return s.mentions[id], nil
}
func (s *complianceFakeStore) MetricCandidates(_ context.Context, ids []string) (map[string]complianceMetricCandidate, error) {
	out := map[string]complianceMetricCandidate{}
	for _, id := range ids {
		if m, ok := s.metrics[id]; ok {
			out[id] = m
		}
	}
	return out, nil
}

// ---- helpers ----

func complianceChunk(start int, contents ...string) chunkInput {
	rows := [][]any{{"flag", "line_number", "page_number", "line_type", "content"}}
	for i, c := range contents {
		rows = append(rows, []any{"n", start + i, 1, "paragraph", c})
	}
	b, _ := json.Marshal(map[string]any{"doc_context": "D", "lines": rows})
	return chunkInput{inputJSON: string(b), startLine: start, endLine: start + len(contents) - 1}
}

func complianceResult(typ, id string, record int64, text string) searchengine.Result {
	return searchengine.Result{ArtifactType: typ, ArtifactID: id, InputRecordID: record, Snippet: text, SourceTitle: "Doc " + id}
}

type complianceTestRig struct {
	r       *complianceReviewer
	primary *complianceFakeModel
	corr    *complianceFakeModel
	fall    *complianceFakeModel
	store   *complianceFakeStore
	// relScores is the relevance score every model gives a candidate, by candidate text; unlisted
	// candidates score 9.
	relScores map[string]int
	mu        sync.Mutex
	searches  []searchengine.Request
	failed    []llmusage.FailedCall
}

func newComplianceTestRig(t *testing.T, answer func(stage, input string) (map[string]any, error), results func(req searchengine.Request) []searchengine.Result) *complianceTestRig {
	t.Helper()
	rig := &complianceTestRig{store: &complianceFakeStore{}, relScores: map[string]int{}}
	relevance := func(input string) (map[string]any, error) { return rig.relevanceAnswer(input), nil }
	rig.primary = &complianceFakeModel{name: "primary", answer: answer, relevance: relevance}
	rig.corr = &complianceFakeModel{name: "correction", answer: answer, relevance: relevance}
	rig.fall = &complianceFakeModel{name: "fallback", answer: answer, relevance: relevance}
	rig.r = &complianceReviewer{
		client:     rig.primary,
		correction: complianceTry{client: rig.corr, model: "correction-model", label: "correction"},
		fallback:   complianceTry{client: rig.fall, model: "fallback-model", label: "fallback"},
		logger:     loggerutil.CreateDefaultLogger("TEST_COMPLIANCE"),
		store:      rig.store,
		prompts: map[string]compliancePrompt{
			"relevance": {Text: "rel", Ref: "prompt-rel.md"},
			"judgement": {Text: "judge", Ref: "prompt-judge.md"}, "verify": {Text: "verify", Ref: "prompt-verify.md"},
			"correction": {Text: "Problems:\n{{errors}}\nPrevious answer:\n{{previous_answer}}", Ref: "prompt-correction.md"},
		},
		settings:       complianceSettingsFrom(ReviewAspectConfig{}),
		assessmentDate: "2026-11-22",
		search: func(_ context.Context, req searchengine.Request) (*searchengine.Response, error) {
			rig.mu.Lock()
			rig.searches = append(rig.searches, req)
			rig.mu.Unlock()
			return &searchengine.Response{Results: results(req)}, nil
		},
		recordFailed: func(_ context.Context, call llmusage.FailedCall) {
			rig.mu.Lock()
			rig.failed = append(rig.failed, call)
			rig.mu.Unlock()
		},
	}
	return rig
}

// relevanceAnswer answers a relevance input (its leading JSON; a correction request appends text):
// every candidate gets its score from relScores (9 when unlisted), and "yes" when the score is 5 or more.
func (rig *complianceTestRig) relevanceAnswer(input string) map[string]any {
	var in struct {
		Candidates []struct {
			Key  string `json:"key"`
			Text string `json:"text"`
		} `json:"candidates"`
	}
	_ = json.NewDecoder(strings.NewReader(input)).Decode(&in)
	out := map[string]any{}
	rig.mu.Lock()
	defer rig.mu.Unlock()
	for _, c := range in.Candidates {
		score, ok := rig.relScores[c.Text]
		if !ok {
			score = 9
		}
		relevant := "no"
		if score >= 5 {
			relevant = "yes"
		}
		out[c.Key] = map[string]any{"relevant": relevant, "score": float64(score)}
	}
	return out
}

var complianceTestCfg = ReviewerConfig{ModelName: "primary-model", PromptText: "detect", PromptRef: "prompt-detect.md"}

func noActivities(stage, _ string) (map[string]any, error) {
	if stage == "detect" {
		return map[string]any{"activities": []any{}}, nil
	}
	return nil, fmt.Errorf("unexpected stage %s", stage)
}

// judgeAll returns a verdict for every activity–candidate pair listed in a judgement input:
// compatible and mandatory, quoting the candidate's whole text, unless verdict overrides fields.
func judgeAll(input string, verdict func(activityID, key string) map[string]any) map[string]any {
	var in struct {
		Activities []struct {
			ID   string   `json:"activity_id"`
			Keys []string `json:"candidate_keys"`
		} `json:"activities"`
		Candidates []struct {
			Key  string `json:"artifact_key"`
			Text string `json:"text"`
		} `json:"candidates"`
	}
	_ = json.Unmarshal([]byte(input), &in)
	texts := map[string]string{}
	for _, c := range in.Candidates {
		texts[c.Key] = c.Text
	}
	var out []any
	for _, a := range in.Activities {
		for _, k := range a.Keys {
			v := map[string]any{"activity_id": a.ID, "artifact_key": k, "verdict": "compatible", "binding": "mandatory", "summary": "s", "candidate_quote": texts[k]}
			if verdict != nil {
				for kk, vv := range verdict(a.ID, k) {
					v[kk] = vv
				}
			}
			out = append(out, v)
		}
	}
	return map[string]any{"verdicts": out}
}

func findingOfType(fs []ReviewFinding, typ string) (ReviewFinding, bool) {
	for _, f := range fs {
		if f.FindingType == typ {
			return f, true
		}
	}
	return ReviewFinding{}, false
}

// judgedOf returns a finding's judged candidates in display order.
func judgedOf(f ReviewFinding) []complianceCandidateRecord {
	var out []complianceCandidateRecord
	for _, c := range candidatesOf(f) {
		if c.Status == candidateJudged {
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].DisplayOrder < out[j].DisplayOrder })
	return out
}

// candidatesOf returns every candidate row of a finding, activity by activity.
func candidatesOf(f ReviewFinding) []complianceCandidateRecord {
	if f.Compliance == nil {
		return nil
	}
	var out []complianceCandidateRecord
	for _, a := range f.Compliance.Activities {
		out = append(out, a.Candidates...)
	}
	return out
}

func judgedIDs(f ReviewFinding) string {
	var ids []string
	for _, c := range judgedOf(f) {
		ids = append(ids, c.ID)
	}
	return strings.Join(ids, ",")
}

// ---- prerequisites and configuration ----

func TestCompliancePrerequisiteMissingStopsReview(t *testing.T) {
	rig := newComplianceTestRig(t, noActivities, func(searchengine.Request) []searchengine.Result { return nil })
	rig.store.missing = []string{complianceProcessorProblem(complianceProvisionsProcessor, true, "failed", "model timeout")}
	_, err := rig.r.processChunk(context.Background(), 7, 0, complianceTestCfg, complianceChunk(1, "a"))
	if err == nil || !strings.Contains(err.Error(), `extract_provisions ended with status "failed": model timeout`) {
		t.Fatalf("err = %v, want it to name extract_provisions, its status and its error", err)
	}
	if len(rig.primary.calls("detect")) != 0 {
		t.Error("no model call may run when a prerequisite is missing")
	}
}

func TestComplianceConfigErrorStopsEveryChunk(t *testing.T) {
	rig := newComplianceTestRig(t, noActivities, func(searchengine.Request) []searchengine.Result { return nil })
	rig.r.configErr = errors.New("compliance: configuration incomplete: DOC_REVIEWER_FALLBACK_MODEL_NAME is not set")
	if _, err := rig.r.processChunk(context.Background(), 7, 3, complianceTestCfg, complianceChunk(1, "a")); err == nil || !strings.Contains(err.Error(), "DOC_REVIEWER_FALLBACK_MODEL_NAME") {
		t.Fatalf("err = %v", err)
	}
}

func TestComplianceConfigureNamesEverythingMissing(t *testing.T) {
	for _, env := range []string{envComplianceCorrectionModel, envComplianceFallbackModel} {
		t.Setenv(env, "")
	}
	r := &complianceReviewer{client: &complianceFakeModel{}, logger: loggerutil.CreateDefaultLogger("TEST_COMPLIANCE")}
	err := r.configure(ReviewAspectConfig{})
	if err == nil {
		t.Fatal("configure accepted an empty configuration")
	}
	for _, want := range []string{"text_activity_prompt", "relevance_prompt", "judgement_prompt", "verifier_prompt", "correction_prompt",
		envComplianceCorrectionModel, envComplianceFallbackModel} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not name %s: %v", want, err)
		}
	}
}

// The simple version needs simple_version_prompt (and scope_prompt with scope_check) but none of the
// full version's relevance, judgement and verifier prompts.
func TestComplianceConfigureSimpleVersion(t *testing.T) {
	for _, env := range []string{envComplianceCorrectionModel, envComplianceFallbackModel} {
		t.Setenv(env, "")
	}
	r := &complianceReviewer{client: &complianceFakeModel{}, logger: loggerutil.CreateDefaultLogger("TEST_COMPLIANCE")}
	err := r.configure(ReviewAspectConfig{SimpleVersion: true, ScopeCheck: true})
	if err == nil {
		t.Fatal("configure accepted an empty simple-version configuration")
	}
	for _, want := range []string{"text_activity_prompt", "simple_version_prompt", "scope_prompt", "correction_prompt"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not name %s: %v", want, err)
		}
	}
	for _, unwanted := range []string{"relevance_prompt", "judgement_prompt", "verifier_prompt"} {
		if strings.Contains(err.Error(), unwanted) {
			t.Errorf("simple version must not require %s: %v", unwanted, err)
		}
	}
	err = r.configure(ReviewAspectConfig{SimpleVersion: true})
	if err == nil || strings.Contains(err.Error(), "scope_prompt") {
		t.Errorf("without scope_check: err = %v, want no scope_prompt requirement", err)
	}
}

// scope_check without simple_version is a configuration error naming both settings.
func TestComplianceScopeCheckNeedsSimpleVersion(t *testing.T) {
	r := &complianceReviewer{client: &complianceFakeModel{}, logger: loggerutil.CreateDefaultLogger("TEST_COMPLIANCE")}
	err := r.configure(ReviewAspectConfig{ScopeCheck: true})
	if err == nil || !strings.Contains(err.Error(), "scope_check") || !strings.Contains(err.Error(), "simple_version") {
		t.Errorf("err = %v, want it to name scope_check and simple_version", err)
	}
}

// The shipped doc-review.local.toml names an existing prompt file for every compliance prompt key,
// the correction prompt holds its placeholders and the effort is normal.
func TestShippedConfigNamesEveryCompliancePrompt(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	raw, err := os.ReadFile(filepath.Join(root, "doc-review.local.toml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := parseDocReviewConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	rc := cfg.Reviewers["compliance"]
	keys := map[string]string{"text_activity_prompt": rc.TextActivityPrompt, "relevance_prompt": rc.RelevancePrompt,
		"judgement_prompt": rc.JudgementPrompt, "verifier_prompt": rc.VerifierPrompt, "correction_prompt": rc.CorrectionPrompt,
		"simple_version_prompt": rc.SimpleVersionPrompt, "scope_prompt": rc.ScopePrompt}
	for key, file := range keys {
		if file == "" {
			t.Errorf("[reviewers.compliance] %s is not set", key)
			continue
		}
		text, err := os.ReadFile(filepath.Join(root, "prompts", file))
		if err != nil {
			t.Errorf("[reviewers.compliance] %s: %v", key, err)
			continue
		}
		switch key {
		case "correction_prompt":
			if !strings.Contains(string(text), "{{errors}}") || !strings.Contains(string(text), "{{previous_answer}}") {
				t.Errorf("%s lacks {{errors}} or {{previous_answer}}", file)
			}
		}
	}
	s := complianceSettingsFrom(rc)
	if s.MaxSearchCandidates != 30 || s.MaxCitedDocuments != 0 || s.MaxMetrics != 100 || s.MaxProvisions != 100 || s.RelevanceMinScore != 3 || s.EvidenceLines != 10 {
		t.Errorf("shipped settings = %+v", s)
	}
}

// effort sets the relevance cut-off: normal (the default) keeps score 3 and up, high keeps 2 and up.
func TestComplianceEffortSetsRelevanceCutOff(t *testing.T) {
	for effort, want := range map[string]int{"": 3, "normal": 3, "high": 2} {
		if got := complianceSettingsFrom(ReviewAspectConfig{Effort: effort}).RelevanceMinScore; got != want {
			t.Errorf("effort %q: minimum score = %d, want %d", effort, got, want)
		}
	}
	_, err := parseDocReviewConfig([]byte("[reviewers.compliance]\neffort = \"max\"\n"))
	if err == nil || !strings.Contains(err.Error(), "effort") || !strings.Contains(err.Error(), "normal") || !strings.Contains(err.Error(), "high") {
		t.Errorf("effort = max: err = %v, want it to name effort and the allowed values", err)
	}
}

// The compliance block names its main prompt text_activity_prompt; the old prompt key is refused,
// and text_activity_prompt becomes the resolved prompt.
func TestComplianceTextActivityPromptSetting(t *testing.T) {
	_, err := parseDocReviewConfig([]byte("[reviewers.compliance]\nprompt = \"p.md\"\n"))
	if err == nil || !strings.Contains(err.Error(), "text_activity_prompt") {
		t.Errorf("prompt in [reviewers.compliance]: err = %v, want it to name text_activity_prompt", err)
	}
	cfg, err := parseDocReviewConfig([]byte("[reviewers.compliance]\ntext_activity_prompt = \"ta.md\"\n[reviewers.clarity]\nprompt = \"c.md\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.ResolveReviewer("compliance", "P5").PromptRef; got != "ta.md" {
		t.Errorf("compliance prompt = %q, want ta.md", got)
	}
	if got := cfg.ResolveReviewer("clarity", "P1").PromptRef; got != "c.md" {
		t.Errorf("clarity prompt = %q, want c.md (other reviewers keep prompt)", got)
	}
}

func TestParseDocReviewConfigRejectsBadComplianceSizes(t *testing.T) {
	if _, err := parseDocReviewConfig([]byte("[reviewers.compliance]\nmax_search_candidates = 0\n")); err == nil || !strings.Contains(err.Error(), "max_search_candidates") {
		t.Errorf("max_search_candidates = 0: err = %v", err)
	}
	if _, err := parseDocReviewConfig([]byte("[reviewers.compliance]\nmax_metrics = -1\n")); err == nil || !strings.Contains(err.Error(), "max_metrics") {
		t.Errorf("max_metrics = -1: err = %v", err)
	}
	if _, err := parseDocReviewConfig([]byte("[reviewers.compliance]\nevidence_lines = -1\n")); err == nil || !strings.Contains(err.Error(), "evidence_lines") {
		t.Errorf("evidence_lines = -1: err = %v", err)
	}
	cfg, err := parseDocReviewConfig([]byte("[reviewers.compliance]\nmax_cited_documents = 2\nmax_provisions = 0\nevidence_lines = 0\n"))
	if err != nil {
		t.Fatal(err)
	}
	if s := complianceSettingsFrom(cfg.Reviewers["compliance"]); s.MaxCitedDocuments != 2 || s.MaxProvisions != 0 || s.MaxSearchCandidates != 30 || s.EvidenceLines != 0 {
		t.Errorf("settings = %+v", s)
	}
	if s := complianceSettingsFrom(ReviewAspectConfig{}); s.EvidenceLines != 10 {
		t.Errorf("default evidence_lines = %d, want 10", s.EvidenceLines)
	}
}

// ---- activities ----

func TestBuildCompliancePlanMergesCopiesAndAppliesLimits(t *testing.T) {
	rows := []complianceArtifactRow{
		{Kind: "metric", RowID: 3, ArtifactID: "9_mtc_3", Label: "temperature", LineStart: 20, LineEnd: 20, DupKey: "Temperature|5-10|°C|"},
		{Kind: "metric", RowID: 1, ArtifactID: "9_mtc_1", Label: "temperature", LineStart: 10, LineEnd: 10, DupKey: "temperature | 5-10 | °C |"},
		{Kind: "metric", RowID: 2, ArtifactID: "9_mtc_2", Label: "pressure", LineStart: 12, LineEnd: 12, DupKey: "pressure|2|kPa|"},
		{Kind: "metric", RowID: 4, ArtifactID: "9_mtc_4", Label: "no lines", LineStart: 0, DupKey: "x"},
		{Kind: "provision", RowID: 5, ArtifactID: "9_prv_1", Label: "seal", LineStart: 10, LineEnd: 11, DupKey: "The container shall be sealed."},
		{Kind: "provision", RowID: 6, ArtifactID: "9_prv_2", Label: "label", LineStart: 30, LineEnd: 30, DupKey: "Label it."},
	}
	mentions := []complianceMention{{Name: "GB/T 1234", LineStart: 11, LineEnd: 11, TargetRecordID: 55}}
	p := buildCompliancePlan(rows, mentions, complianceSettings{MaxMetrics: 1, MaxProvisions: 1})
	if len(p.Members) != 2 {
		t.Fatalf("members = %+v, want the first metric and the first provision", p.Members)
	}
	m := p.Members[0]
	if m.Kind != "metric" || m.RowID != 1 || len(m.Copies) != 1 || m.Copies[0].RowID != 3 {
		t.Errorf("first metric = %+v, want row 1 with row 3 as its copy", m)
	}
	if p.Members[1].Kind != "provision" || p.Members[1].RowID != 5 || len(p.Members[1].CitedDocs) != 1 || p.Members[1].CitedDocs[0].RecordID != 55 {
		t.Errorf("provision = %+v, want row 5 citing record 55", p.Members[1])
	}
	if p.UncheckedMetrics != 1 || p.UncheckedProvisions != 1 || p.WithoutLines != 1 {
		t.Errorf("unchecked metrics=%d provisions=%d without lines=%d, want 1 1 1", p.UncheckedMetrics, p.UncheckedProvisions, p.WithoutLines)
	}
}

func TestBuildComplianceUnitsGroupsOverlappingLines(t *testing.T) {
	members := []*complianceMember{
		{Kind: "provision", Label: "p", LineStart: 5, LineEnd: 6},
		{Kind: "metric", Label: "m1", LineStart: 6, LineEnd: 6},
		{Kind: "metric", Label: "m2", LineStart: 9, LineEnd: 9},
	}
	texts := []complianceActivity{{Activity: "t", SourceText: "x", LineStart: 7, LineEnd: 7}}
	units := buildComplianceUnits(members, texts)
	if len(units) != 3 {
		t.Fatalf("units = %d, want group(p,m1), text, m2", len(units))
	}
	if len(units[0].Members) != 2 || units[0].Members[0].ID != "a1" || units[0].Members[1].ID != "a2" || units[0].LineStart != 5 || units[0].LineEnd != 6 {
		t.Errorf("group = %+v", units[0])
	}
	if units[1].Members[0].Kind != "text" || units[2].Members[0].Label != "m2" {
		t.Errorf("unit order = %s, %s", units[1].Members[0].Label, units[2].Members[0].Label)
	}
}

// A metric left out by max_metrics is not reviewed, but the detect call still sees it, and a text
// activity on its lines is dropped.
func TestComplianceDetectSeesUncheckedMetrics(t *testing.T) {
	answer := func(stage, input string) (map[string]any, error) {
		switch stage {
		case "detect":
			return map[string]any{"activities": []any{
				map[string]any{"activity": "restates unchecked metric", "line_start": 3.0, "line_end": 3.0, "object": "o"},
			}}, nil
		case "judgement":
			return judgeAll(input, nil), nil
		}
		return nil, fmt.Errorf("unexpected stage %s", stage)
	}
	rig := newComplianceTestRig(t, answer, func(req searchengine.Request) []searchengine.Result {
		return []searchengine.Result{complianceResult("metric", "2_mtc_1", 2, "temperature 5-10")}
	})
	rig.r.settings.MaxMetrics = 1
	rig.store.rows = []complianceArtifactRow{
		{Kind: "metric", RowID: 1, ArtifactID: "7_mtc_1", Label: "checked metric", LineStart: 1, LineEnd: 1, DupKey: "a"},
		{Kind: "metric", RowID: 2, ArtifactID: "7_mtc_2", Label: "unchecked metric", LineStart: 3, LineEnd: 3, DupKey: "b"},
	}
	fs, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "l1", "l2", "l3"))
	if err != nil {
		t.Fatal(err)
	}
	if in := rig.primary.calls("detect"); len(in) != 1 || !strings.Contains(in[0], `"label":"unchecked metric"`) || !strings.Contains(in[0], `"label":"checked metric"`) {
		t.Errorf("detect input = %v, want both metrics in existing_activities", in)
	}
	for _, f := range fs {
		if strings.Contains(f.Title, "restates unchecked metric") || strings.Contains(f.Title, "unchecked metric") {
			t.Errorf("finding %q: the unchecked metric must be neither reviewed nor returned as a text activity", f.Title)
		}
	}
	if len(rig.searches) != 1 {
		t.Errorf("searches = %d, want only the checked metric's", len(rig.searches))
	}
}

func TestComplianceDetectSeesMetricsAndDropsCoveredTextActivities(t *testing.T) {
	answer := func(stage, input string) (map[string]any, error) {
		switch stage {
		case "detect":
			return map[string]any{"activities": []any{
				map[string]any{"activity": "covered", "line_start": 3.0, "line_end": 4.0, "object": "o"},
				map[string]any{"activity": "kept", "line_start": 6.0, "line_end": 6.0, "object": "o"},
			}}, nil
		case "judgement":
			return judgeAll(input, nil), nil
		}
		return nil, fmt.Errorf("unexpected stage %s", stage)
	}
	rig := newComplianceTestRig(t, answer, func(req searchengine.Request) []searchengine.Result {
		return []searchengine.Result{complianceResult("provision", "2_prv_1", 2, "Containers shall be sealed.")}
	})
	rig.store.rows = []complianceArtifactRow{{Kind: "provision", RowID: 1, ArtifactID: "7_prv_1", Label: "seal", Text: "seal text", LineStart: 3, LineEnd: 4, DupKey: "seal"}}
	fs, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "l1", "l2", "l3", "l4", "l5", "l6"))
	if err != nil {
		t.Fatal(err)
	}
	if in := rig.primary.calls("detect"); len(in) != 1 || !strings.Contains(in[0], `"existing_activities":[{`) || !strings.Contains(in[0], `"kind":"provision"`) {
		t.Errorf("detect input = %v, want existing_activities with the provision", in)
	}
	var labels []string
	for _, f := range fs {
		labels = append(labels, f.Title)
	}
	joined := strings.Join(labels, " | ")
	if strings.Contains(joined, "covered") || !strings.Contains(joined, "kept") || !strings.Contains(joined, "seal") {
		t.Errorf("findings = %s, want the provision and the uncovered text activity only", joined)
	}
}

// The latest kb.inputs.status entry decides: success passes; never run, failed and still running
// are each described.
func TestComplianceProcessorProblem(t *testing.T) {
	cases := []struct {
		found          bool
		status, errMsg string
		want           string
	}{
		{true, "success", "", ""},
		{false, "", "", "extract_provisions has not run"},
		{true, "failed", " quota exceeded ", `extract_provisions ended with status "failed": quota exceeded`},
		{true, "active", "", `extract_provisions ended with status "active"`},
	}
	for _, c := range cases {
		if got := complianceProcessorProblem(complianceProvisionsProcessor, c.found, c.status, c.errMsg); got != c.want {
			t.Errorf("found=%t status=%q: got %q, want %q", c.found, c.status, got, c.want)
		}
	}
}

func TestParseComplianceActivitiesReportsEveryProblem(t *testing.T) {
	in := complianceChunk(5, "A", "B")
	_, err := parseComplianceActivities(map[string]any{"activities": []any{
		map[string]any{"activity": "", "line_start": 5.0, "line_end": 5.0},
		map[string]any{"activity": "x", "line_start": 50.0, "line_end": 50.0},
		map[string]any{"activity": "y", "source_text": "not there", "line_start": 5.0, "line_end": 5.0},
	}}, in)
	if err == nil {
		t.Fatal("malformed activities accepted")
	}
	for _, want := range []string{"activity 1", "activity 2", "activity 3"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not report %s: %v", want, err)
		}
	}
}

func TestComplianceDerivedEvidenceFromCompactInput(t *testing.T) {
	acts, err := parseComplianceActivities(map[string]any{"activities": []any{
		map[string]any{"activity": "x", "line_start": 5.0, "line_end": 6.0},
	}}, complianceChunk(5, "A", "B"))
	if err != nil || len(acts) != 1 || acts[0].SourceText != "A\nB" {
		t.Fatalf("derived evidence = %+v, err %v", acts, err)
	}
	bare := `[["flag","line_number","page_number","line_type","content"],["n",402,44,"paragraph","A"],["n",403,44,"paragraph","B"]]`
	acts, err = parseComplianceActivities(map[string]any{"activities": []any{
		map[string]any{"activity": "x", "line_start": 402.0, "line_end": 403.0},
	}}, chunkInput{inputJSON: bare})
	if err != nil || len(acts) != 1 || acts[0].SourceText != "A\nB" {
		t.Fatalf("bare compact input = %+v, err %v", acts, err)
	}
}

// ChenWeb#61: image rows are omitted from the request; derived evidence must cite
// the text actually supplied, without extending a citation beyond the passage.
func TestComplianceDerivedEvidenceOmittedImageEndpoints(t *testing.T) {
	lines := []Line{
		{LineNo: 448, LineType: "image", Content: "diagram-before.png"},
		{LineNo: 449, LineType: "heading", Content: "Equipment checks"},
		{LineNo: 450, LineType: "paragraph", Content: "Check the equipment regularly."},
		{LineNo: 451, LineType: "image", Content: "diagram-middle.png"},
		{LineNo: 452, LineType: "paragraph", Content: "Record the results."},
		{LineNo: 453, LineType: "image", Content: "diagram-after.png"},
	}
	input := buildChunkInputs(lines, "Example", 200)[0]
	for _, tc := range []struct {
		name       string
		start, end int
		quote      string
		wantError  bool
	}{
		{"trailing image", 449, 453, "", false},
		{"leading image", 448, 452, "", false},
		{"both images", 448, 453, "", false},
		{"interior image", 449, 452, "", false},
		{"only image", 453, 453, "", true},
		{"before passage", 447, 452, "", true},
		{"after passage", 449, 454, "", true},
		{"reversed", 453, 449, "", true},
		{"explicit missing endpoint", 449, 453, "Equipment checks", true},
		{"fabricated quote", 449, 452, "Invented text", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			activity := map[string]any{"activity": "check_equipment", "line_start": float64(tc.start), "line_end": float64(tc.end)}
			if tc.quote != "" {
				activity["source_text"] = tc.quote
			}
			acts, err := parseComplianceActivities(map[string]any{"activities": []any{activity}}, input)
			if tc.wantError {
				if err == nil {
					t.Fatal("invalid citation accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(acts) != 1 || acts[0].LineStart != 449 || acts[0].LineEnd != 452 || acts[0].SourceText != "Equipment checks\nCheck the equipment regularly.\nRecord the results." {
				t.Fatalf("derived activity = %+v", acts)
			}
		})
	}
}

func TestParseComplianceQueryBilingualKeywords(t *testing.T) {
	q, ok := parseComplianceQuery([]any{map[string]any{"en": "log", "zh": "日志"}, "retention", map[string]any{"en": "log"}})
	if !ok || q.Text != "log 日志 retention" || len(q.Keywords) != 3 {
		t.Fatalf("query = %+v ok=%v", q, ok)
	}
}

// ---- search ----

func TestComplianceSearchesEachKindWithItsOwnLimit(t *testing.T) {
	answer := func(stage, input string) (map[string]any, error) {
		switch stage {
		case "detect":
			return map[string]any{"activities": []any{map[string]any{"activity": "store fish", "line_start": 3.0, "line_end": 3.0, "object": "fish",
				"search_queries": []any{[]any{"fish", "鱼"}}, "cited_docs": []any{"GB/T 1234"}}}}, nil
		case "judgement":
			return judgeAll(input, nil), nil
		}
		return nil, fmt.Errorf("unexpected stage %s", stage)
	}
	rig := newComplianceTestRig(t, answer, func(req searchengine.Request) []searchengine.Result {
		return []searchengine.Result{complianceResult(req.Filters.ArtifactTypes[0], "2_x_1", 2, "text")}
	})
	rig.r.settings.MaxSearchCandidates = 7
	rig.r.duplicateIDs = func(_ context.Context, id int64) ([]int64, error) { return []int64{id, 198}, nil }
	rig.store.rows = []complianceArtifactRow{
		{Kind: "metric", RowID: 1, ArtifactID: "7_mtc_1", Label: "temperature", LineStart: 1, LineEnd: 1, DupKey: "t"},
		{Kind: "provision", RowID: 2, ArtifactID: "7_prv_1", Label: "seal", LineStart: 2, LineEnd: 2, DupKey: "x"},
	}
	fs, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "t", "x", "fish are kept in tanks"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rig.searches) != 3 {
		t.Fatalf("searches = %d, want one per activity (cited documents are off by default)", len(rig.searches))
	}
	for _, req := range rig.searches {
		if len(req.Filters.ExcludeRecordIDs) != 2 || req.Filters.ExcludeRecordIDs[1] != 198 {
			t.Errorf("exclude = %v, want the record and its copy", req.Filters.ExcludeRecordIDs)
		}
		switch {
		case req.Query.Ref != nil && req.Query.Ref.Type == "metric":
			// A metric activity searches metrics and provisions.
			if req.Query.Ref.ID != "7_mtc_1" || strings.Join(req.Filters.ArtifactTypes, ",") != "metric,provision" || req.Options.Limit != 7 {
				t.Errorf("metric search = %+v", req)
			}
		case req.Query.Ref != nil:
			// A provision activity searches provisions and metrics.
			if req.Query.Ref.ID != "7_prv_1" || strings.Join(req.Filters.ArtifactTypes, ",") != "provision,metric" || req.Options.Limit != 7 {
				t.Errorf("provision search = %+v", req)
			}
		default:
			if strings.Join(req.Filters.ArtifactTypes, ",") != "provision,metric,chunk" || req.Options.Limit != 7 || len(req.Criteria.Keywords) != 2 {
				t.Errorf("text search = %+v", req)
			}
		}
	}
	for _, f := range fs {
		if strings.Contains(f.Title, "store fish") {
			cited, _ := f.Compliance.Activities[0].Details["cited_documents"].([]complianceCitedDoc)
			if len(cited) != 1 || cited[0].Name != "GB/T 1234" {
				t.Errorf("cited documents = %v, want [GB/T 1234]", cited)
			}
		}
	}
	f, _ := findingOfType(fs, "compliance_assessment")
	searches := f.Compliance.Activities[0].Searches
	if len(searches) == 0 || len(searches[0].Filters["excluded_record_ids"].([]int64)) != 2 || searches[0].Limit == 0 {
		t.Errorf("stored searches = %+v", searches)
	}
}

func TestComplianceCitedDocumentsSearchedWithinTheLimit(t *testing.T) {
	answer := func(stage, input string) (map[string]any, error) {
		if stage == "judgement" {
			return judgeAll(input, nil), nil
		}
		return map[string]any{"activities": []any{}}, nil
	}
	rig := newComplianceTestRig(t, answer, func(req searchengine.Request) []searchengine.Result {
		if len(req.Filters.RecordIDs) == 1 {
			return []searchengine.Result{complianceResult("provision", "55_prv_9", 55, "cited")}
		}
		r := complianceResult("provision", "2_prv_1", 2, "found")
		r.SourceLineSpans = json.RawMessage(`["40-41"]`)
		return []searchengine.Result{r}
	})
	rig.r.settings.MaxCitedDocuments = 1
	rig.store.rows = []complianceArtifactRow{{Kind: "provision", RowID: 1, ArtifactID: "7_prv_1", Label: "seal", LineStart: 1, LineEnd: 1, DupKey: "s"}}
	// The candidate cites record 55 on its own lines; the activity cites nothing.
	rig.store.mentions = map[int64][]complianceMention{2: {{Name: "GB/T 5", LineStart: 41, LineEnd: 41, TargetRecordID: 55}}}
	fs, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "seal"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rig.searches) != 2 || len(rig.searches[1].Filters.RecordIDs) != 1 || rig.searches[1].Filters.RecordIDs[0] != 55 {
		t.Fatalf("searches = %+v, want the activity search then one search of record 55", rig.searches)
	}
	f, _ := findingOfType(fs, "compliance_assessment")
	if !strings.Contains(judgedIDs(f), "55_prv_9") {
		t.Errorf("the referenced document's passage was not judged: %s", judgedIDs(f))
	}
	if s := f.Compliance.Activities[0].Searches; len(s) != 2 || s[1].Purpose != "candidate_reference" {
		t.Errorf("searches = %+v, want the activity search and the candidate's reference", s)
	}
}

// ---- relevance, judgement, numbers, verification ----

func TestComplianceRelevanceRemovesUnrelatedCandidates(t *testing.T) {
	var judged string
	answer := func(stage, input string) (map[string]any, error) {
		switch stage {
		case "detect":
			return map[string]any{"activities": []any{}}, nil
		case "judgement":
			judged = input
			return judgeAll(input, nil), nil
		}
		return nil, fmt.Errorf("unexpected stage %s", stage)
	}
	rig := newComplianceTestRig(t, answer, func(req searchengine.Request) []searchengine.Result {
		return []searchengine.Result{complianceResult("provision", "2_prv_1", 2, "sealed containers"), complianceResult("provision", "3_prv_1", 3, "frozen fish labels")}
	})
	rig.relScores["frozen fish labels"] = 1
	rig.store.rows = []complianceArtifactRow{{Kind: "provision", RowID: 1, ArtifactID: "7_prv_1", Label: "seal", LineStart: 1, LineEnd: 1, DupKey: "s"}}
	fs, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "seal"))
	if err != nil {
		t.Fatal(err)
	}
	// One relevance call for the activity, with every candidate under its own key.
	calls := rig.primary.calls("relevance")
	if len(calls) != 1 || !strings.Contains(calls[0], `"key":"c1"`) || !strings.Contains(calls[0], `"key":"c2"`) ||
		!strings.Contains(calls[0], "sealed containers") || !strings.Contains(calls[0], "frozen fish labels") {
		t.Fatalf("relevance calls = %q, want one listing both candidates", calls)
	}
	if strings.Contains(judged, "3_prv_1") || !strings.Contains(judged, "2_prv_1") {
		t.Errorf("judgement input = %s, want only the relevant candidate", judged)
	}
	f, _ := findingOfType(fs, "compliance_assessment")
	if judgedIDs(f) != "2_prv_1" || f.Description != "" {
		t.Errorf("judged = %s, description %q; want only 2_prv_1 and no description", judgedIDs(f), f.Description)
	}
	cands := candidatesOf(f)
	if len(cands) != 2 || !cands[0].Kept || cands[1].Kept || cands[1].Status != candidateRejected ||
		cands[1].RelevanceScore == nil || *cands[1].RelevanceScore != 1 || cands[1].RelevanceAnswer != "no" || cands[1].Verdict != "" {
		t.Errorf("stored candidates = %+v", cands)
	}
	if f.Compliance.StageModels["relevance"] != "primary-model" || f.Compliance.Run.Models["primary"] != "primary-model" {
		t.Errorf("stage models = %v, run models %v", f.Compliance.StageModels, f.Compliance.Run.Models)
	}
	if c := f.Compliance; len(c.Activities) != 1 || c.Activities[0].LocalLabel != "a1" || c.Activities[0].SourceID != "7_prv_1" || c.Activities[0].SourceType != "provision" {
		t.Errorf("activities = %+v", c.Activities)
	}

	// When nothing is relevant the finding says no candidate was found.
	rig.relScores["sealed containers"] = 2
	rig.r.plans = sync.Map{}
	fs, _ = rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "seal"))
	if _, ok := findingOfType(fs, "compliance_no_grounding"); !ok {
		t.Errorf("findings = %+v, want no grounding", fs)
	}
}

// The search index holds only a metric's name. The relevance check and the judgement get the
// metric's name, subject and source text, and its document's number and title, instead.
func TestComplianceMetricCandidatesCarryTheirSourceText(t *testing.T) {
	answer := func(stage, input string) (map[string]any, error) {
		switch stage {
		case "detect":
			return map[string]any{"activities": []any{}}, nil
		case "judgement":
			return judgeAll(input, nil), nil
		}
		return nil, fmt.Errorf("unexpected stage %s", stage)
	}
	rig := newComplianceTestRig(t, answer, func(searchengine.Request) []searchengine.Result {
		return []searchengine.Result{
			{ArtifactType: "metric", ArtifactID: "2_mtc_1", InputRecordID: 2, Snippet: "heating capacity"},
			{ArtifactType: "metric", ArtifactID: "3_mtc_1", InputRecordID: 3, Snippet: "heating capacity"},
		}
	})
	upper := 110.0
	rig.store.metrics = map[string]complianceMetricCandidate{
		"2_mtc_1": {Name: "heating capacity", Subject: "heat pump unit", Context: "In tests C, D and E the heating capacity shall not exceed 110% of the required load.",
			DocNo: "STD 2-2020", Title: "Heat pump units",
			complianceMetricFields: complianceMetricFields{Clause: "B.2 Seasonal tests", ValueClass: "requirement", RangeType: "upper_bound", Value: "110",
				Max: &upper, Unit: "%", Condition: "tests C, D and E", Frame: map[string][]string{"method": {"STD 9"}}}},
		// No source text: the index text stays.
		"3_mtc_1": {Name: "heating capacity", Subject: "unit", DocNo: "STD 3-2021", Title: "Multi-split units"},
	}
	rig.store.rows = []complianceArtifactRow{{Kind: "metric", RowID: 1, ArtifactID: "7_mtc_1", Label: "heating capacity", Text: "heating capacity 105%", LineStart: 1, LineEnd: 1, DupKey: "h"}}
	if _, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "heating capacity 105%")); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`"doc_no":"STD 2-2020","title":"Heat pump units","name":"heating capacity","subject":"heat pump unit","text":"In tests C, D and E the heating capacity shall not exceed 110% of the required load.",` +
			`"clause":"B.2 Seasonal tests","value_class":"requirement","range_type":"upper_bound","value":"110","max":110,"unit":"%","condition":"tests C, D and E","frame":{"method":["STD 9"]}`,
		`"doc_no":"STD 3-2021","title":"Multi-split units","name":"heating capacity","subject":"unit","text":"heating capacity"`,
	}
	rel := rig.primary.calls("relevance")
	if len(rel) != 1 {
		t.Fatalf("relevance calls = %d, want 1", len(rel))
	}
	judge := rig.primary.calls("judgement")
	if len(judge) != 1 {
		t.Fatalf("judgement calls = %d, want 1", len(judge))
	}
	for _, w := range want {
		if !strings.Contains(rel[0], w) {
			t.Errorf("relevance input lacks %s\ninput: %s", w, rel[0])
		}
		if !strings.Contains(judge[0], w) {
			t.Errorf("judgement input lacks %s\ninput: %s", w, judge[0])
		}
	}
	// The model never sees internal record numbers, which it can mistake for the reviewed document.
	if strings.Contains(rel[0], "record_id") || strings.Contains(judge[0], "record_id") {
		t.Errorf("record_id reached the model:\n%s\n%s", rel[0], judge[0])
	}
}

// High effort keeps a candidate that scores 2; normal effort removes it.
func TestComplianceRelevanceHighEffortKeepsScoreTwo(t *testing.T) {
	answer := func(stage, input string) (map[string]any, error) {
		if stage == "judgement" {
			return judgeAll(input, nil), nil
		}
		return map[string]any{"activities": []any{}}, nil
	}
	rig := newComplianceTestRig(t, answer, func(searchengine.Request) []searchengine.Result {
		return []searchengine.Result{complianceResult("provision", "2_prv_1", 2, "sealed containers")}
	})
	rig.relScores["sealed containers"] = 2
	rig.store.rows = []complianceArtifactRow{{Kind: "provision", RowID: 1, ArtifactID: "7_prv_1", Label: "seal", LineStart: 1, LineEnd: 1, DupKey: "s"}}
	for effort, want := range map[string]string{"normal": "compliance_no_grounding", "high": "compliance_assessment"} {
		rig.r.settings = complianceSettingsFrom(ReviewAspectConfig{Effort: effort})
		rig.r.plans = sync.Map{}
		fs, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "seal"))
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := findingOfType(fs, want); !ok {
			t.Errorf("effort %s: findings = %+v, want %s", effort, fs, want)
		}
	}
}

// A wrong relevance answer goes to the correction model with every problem named.
func TestComplianceRelevanceWrongAnswerIsCorrected(t *testing.T) {
	answer := func(stage, input string) (map[string]any, error) {
		if stage == "judgement" {
			return judgeAll(input, nil), nil
		}
		return map[string]any{"activities": []any{}}, nil
	}
	rig := newComplianceTestRig(t, answer, func(searchengine.Request) []searchengine.Result {
		return []searchengine.Result{complianceResult("provision", "2_prv_1", 2, "sealed containers"), complianceResult("provision", "3_prv_1", 3, "frozen fish labels")}
	})
	rig.store.rows = []complianceArtifactRow{{Kind: "provision", RowID: 1, ArtifactID: "7_prv_1", Label: "seal", LineStart: 1, LineEnd: 1, DupKey: "s"}}
	rig.primary.relevance = func(string) (map[string]any, error) {
		return map[string]any{"c1": map[string]any{"relevant": "maybe", "score": float64(12)}, "c9": map[string]any{"relevant": "no", "score": float64(0)}}, nil
	}
	fs, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "seal"))
	if err != nil {
		t.Fatal(err)
	}
	corr := rig.corr.calls("relevance")
	if len(corr) != 1 {
		t.Fatalf("correction relevance calls = %d, want 1", len(corr))
	}
	for _, want := range []string{"Candidate c1: relevant", "Candidate c1: score 12", "Candidate c2: no answer", "c9 is not a candidate key"} {
		if !strings.Contains(corr[0], want) {
			t.Errorf("correction request lacks %q:\n%s", want, corr[0])
		}
	}
	f, ok := findingOfType(fs, "compliance_assessment")
	if !ok || f.ErrorMsg != "" || judgedIDs(f) != "2_prv_1,3_prv_1" {
		t.Fatalf("findings = %+v, judged %s", fs, judgedIDs(f))
	}
	if len(rig.failed) != 1 || rig.failed[0].Operation != "review_compliance_relevance" || rig.failed[0].Outcome != llmusage.FailedCallRecovered {
		t.Errorf("failed tries = %+v", rig.failed)
	}
}

func TestComplianceJudgementCheckReportsEveryProblem(t *testing.T) {
	s := &complianceUnitState{
		unit: &complianceUnit{Members: []*complianceMember{{ID: "a1"}, {ID: "a2"}, {ID: "a3"}}},
		pool: map[string]*complianceCandidate{"provision/1": {Key: "provision/1", Text: "Logs shall be kept for six months."}, "metric/2": {Key: "metric/2", Text: "t ≤ 5 mm"},
			"metric/3": {Key: "metric/3", Name: "heating capacity", Text: "heating capacity"}},
		kept: map[string][]string{"a1": {"provision/1", "metric/2"}, "a2": {"provision/1"}, "a3": {"metric/3", "provision/1"}},
	}
	lines := []complianceInputLine{{LineNumber: 3, Content: "Logs are kept for 30 days."}}
	pairs := []string{"a1\x00provision/1", "a1\x00metric/2", "a2\x00provision/1", "a3\x00metric/3", "a3\x00provision/1"}
	_, err := checkComplianceJudgement(map[string]any{"verdicts": []any{
		map[string]any{"activity_id": "a1", "artifact_key": "provision/1", "verdict": "not_compliant", "binding": "mandatory", "summary": "s",
			"candidate_quote": "kept for six months", "document_quote": ""},
		map[string]any{"activity_id": "a1", "artifact_key": "metric/2", "verdict": "compliant", "binding": "recommendation", "summary": "s",
			"candidate_quote": "not in text", "document_quote": "Logs are kept", "document_line_start": 3, "document_line_end": 3},
		map[string]any{"activity_id": "a9", "artifact_key": "provision/1", "verdict": "compatible", "binding": "none", "summary": "s"},
		// A bare name states no requirement, so it cannot carry a binding.
		map[string]any{"activity_id": "a3", "artifact_key": "metric/3", "verdict": "compatible", "binding": "mandatory", "summary": "s", "candidate_quote": "heating capacity"},
		// compatible claims a requirement that may apply: it needs a binding and a quote of it.
		map[string]any{"activity_id": "a3", "artifact_key": "provision/1", "verdict": "compatible", "binding": "none", "summary": "s"},
	}}, s, pairs, lines)
	if err == nil {
		t.Fatal("judgement accepted")
	}
	for _, want := range []string{"needs document_quote", "needs binding mandatory", "does not occur in the candidate", "was not asked for", "Activity a2, candidate provision/1: no verdict",
		`activity a3, candidate metric/3): candidate_quote "heating capacity" is only the candidate's name`,
		"activity a3, candidate provision/1): compatible needs binding mandatory or recommendation"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in: %v", want, err)
		}
	}
	// A binding without a quote of the requirement is wrong too.
	_, err = checkComplianceJudgement(map[string]any{"verdicts": []any{
		map[string]any{"activity_id": "a2", "artifact_key": "provision/1", "verdict": "compatible", "binding": "mandatory", "summary": "s"},
	}}, s, []string{"a2\x00provision/1"}, lines)
	if err == nil || !strings.Contains(err.Error(), "binding mandatory needs candidate_quote") {
		t.Errorf("binding without a quote: err = %v", err)
	}
	// A correct answer passes; quotes may differ in spacing and punctuation.
	v, err := checkComplianceJudgement(map[string]any{"verdicts": []any{
		map[string]any{"activity_id": "a1", "artifact_key": "provision/1", "verdict": "not_compliant", "binding": "mandatory", "summary": "s",
			"candidate_quote": "kept for six months", "document_quote": "Logs are kept for 30 days", "document_line_start": 3, "document_line_end": 3},
		map[string]any{"activity_id": "a1", "artifact_key": "metric/2", "verdict": "unqualified", "summary": "s"},
		map[string]any{"activity_id": "a2", "artifact_key": "provision/1", "verdict": "compatible", "binding": "mandatory", "summary": "s", "candidate_quote": "Logs shall be kept"},
		map[string]any{"activity_id": "a3", "artifact_key": "metric/3", "verdict": "unqualified", "binding": "none", "summary": "s"},
		map[string]any{"activity_id": "a3", "artifact_key": "provision/1", "verdict": "unqualified", "summary": "s"},
	}}, s, pairs, lines)
	if err != nil || len(v) != 5 {
		t.Fatalf("valid judgement rejected: %v", err)
	}
	// A missing binding is accepted for a verdict that does not need one, and read as none.
	if v[1].Binding != "none" {
		t.Errorf("missing binding = %q, want none", v[1].Binding)
	}
}

func TestComplianceNumbersDecideTheVerdict(t *testing.T) {
	q := func(op, value, unit string) complianceQuantity {
		return complianceQuantity{Operator: op, Value: value, Unit: unit}
	}
	num := func(doc complianceQuantity) *complianceNumeric {
		return &complianceNumeric{Property: "clearance", QuantityKind: "Length", ConditionsMatch: true, MethodsMatch: true, BasisMatch: true,
			Required: q("<=", "5", "mm"), Documented: doc}
	}
	base := complianceVerdict{Verdict: verdictCompatible, Binding: "mandatory", CandidateQuote: "c", DocumentQuote: "d"}
	ok := base
	ok.Numeric = num(q("<=", "0.4", "cm"))
	applyComplianceNumeric(&ok)
	if ok.Verdict != verdictCompliant {
		t.Errorf("stricter limit: %+v", ok)
	}
	bad := base
	bad.Numeric = num(q("<=", "8", "mm"))
	applyComplianceNumeric(&bad)
	if bad.Verdict != verdictNotCompliant {
		t.Errorf("weaker limit: %+v", bad)
	}
	unknown := base
	unknown.Numeric = num(q("<=", "2", "parsec-ish"))
	applyComplianceNumeric(&unknown)
	if unknown.Verdict != verdictUndetermined || unknown.Note == "" {
		t.Errorf("unsupported unit: %+v", unknown)
	}
	rec := base
	rec.Binding = "recommendation"
	rec.Numeric = num(q("<=", "8", "mm"))
	applyComplianceNumeric(&rec)
	if rec.Verdict != verdictCompatible {
		t.Errorf("a recommendation must not be decided by numbers: %+v", rec)
	}
}

func TestComplianceVerifierRejectionLowersVerdict(t *testing.T) {
	answer := func(stage, input string) (map[string]any, error) {
		switch stage {
		case "detect":
			return map[string]any{"activities": []any{}}, nil
		case "judgement":
			return judgeAll(input, func(string, string) map[string]any {
				return map[string]any{"verdict": "not_compliant", "candidate_quote": "six months", "document_quote": "30 days", "document_line_start": 1, "document_line_end": 1}
			}), nil
		case "verify":
			return map[string]any{"checks": []any{map[string]any{"activity_id": "a1", "artifact_key": "provision/2_prv_1", "valid": false, "reason": "different logs"}}}, nil
		}
		return nil, fmt.Errorf("unexpected stage %s", stage)
	}
	rig := newComplianceTestRig(t, answer, func(searchengine.Request) []searchengine.Result {
		return []searchengine.Result{complianceResult("provision", "2_prv_1", 2, "Keep logs for six months.")}
	})
	rig.store.rows = []complianceArtifactRow{{Kind: "provision", RowID: 1, ArtifactID: "7_prv_1", Label: "logs", LineStart: 1, LineEnd: 1, DupKey: "l"}}
	fs, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "Keep logs for 30 days."))
	if err != nil {
		t.Fatal(err)
	}
	f, _ := findingOfType(fs, "compliance_assessment")
	judged := judgedOf(f)
	if f.Severity != "info" || len(judged) != 1 || judged[0].Verdict != verdictUndetermined || !strings.Contains(judged[0].Note, "different logs") {
		t.Fatalf("finding = %+v, judged %+v", f, judged)
	}
	if v, _ := judged[0].Evidence["verification"].(map[string]any); v["valid"] != false || judged[0].Evidence["draft_verdict"] != verdictNotCompliant {
		t.Errorf("evidence = %+v, want the rejected verification and the draft verdict", judged[0].Evidence)
	}
	if f.Description != "" || judged[0].RecordID != 2 || judged[0].JudgementOrder == nil {
		t.Errorf("description %q, judged %+v", f.Description, judged[0])
	}
	// The verification puts its prompt in the system message too, and sees the evidence, not the chunk.
	verify := rig.primary.calls("verify")
	if len(verify) != 1 || len(rig.primary.docFirst["verify"]) != 1 || rig.primary.docFirst["verify"][0] ||
		!strings.Contains(verify[0], `"evidence":`) || !strings.Contains(verify[0], `"verdicts":`) || strings.Contains(verify[0], `"chunk"`) {
		t.Errorf("verify calls = %q, DocumentFirst = %v", verify, rig.primary.docFirst["verify"])
	}
}

func TestComplianceVerifiedNotCompliantIsMedium(t *testing.T) {
	answer := func(stage, input string) (map[string]any, error) {
		switch stage {
		case "detect":
			return map[string]any{"activities": []any{}}, nil
		case "judgement":
			return judgeAll(input, func(string, string) map[string]any {
				return map[string]any{"verdict": "not_compliant", "candidate_quote": "six months", "document_quote": "30 days", "document_line_start": 1, "document_line_end": 1}
			}), nil
		case "verify":
			return map[string]any{"checks": []any{map[string]any{"activity_id": "a1", "artifact_key": "provision/2_prv_1", "valid": true, "reason": "ok"}}}, nil
		}
		return nil, fmt.Errorf("unexpected stage %s", stage)
	}
	rig := newComplianceTestRig(t, answer, func(searchengine.Request) []searchengine.Result {
		return []searchengine.Result{complianceResult("provision", "2_prv_1", 2, "Keep logs for six months.")}
	})
	rig.store.rows = []complianceArtifactRow{{Kind: "provision", RowID: 1, ArtifactID: "7_prv_1", Label: "logs", LineStart: 1, LineEnd: 1, DupKey: "l"}}
	fs, _ := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "Keep logs for 30 days."))
	if f, _ := findingOfType(fs, "compliance_assessment"); f.Severity != "medium" {
		t.Errorf("severity = %q, want medium", f.Severity)
	}
}

// ---- three tries and errors ----

func TestComplianceCorrectionModelFixesAWrongAnswer(t *testing.T) {
	rig := newComplianceTestRig(t, nil, func(searchengine.Request) []searchengine.Result {
		return []searchengine.Result{complianceResult("provision", "2_prv_1", 2, "Keep logs.")}
	})
	rig.primary.answer = func(stage, input string) (map[string]any, error) {
		if stage == "detect" {
			return map[string]any{"activities": []any{}}, nil
		}
		return map[string]any{"verdicts": []any{}}, nil // misses the pair
	}
	rig.corr.answer = func(stage, input string) (map[string]any, error) {
		return judgeAll(strings.SplitN(input, "\n\nProblems:", 2)[0], nil), nil
	}
	rig.store.rows = []complianceArtifactRow{{Kind: "provision", RowID: 1, ArtifactID: "7_prv_1", Label: "logs", LineStart: 1, LineEnd: 1, DupKey: "l"}}
	fs, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "Keep logs."))
	if err != nil {
		t.Fatal(err)
	}
	f, ok := findingOfType(fs, "compliance_assessment")
	if !ok || f.ErrorMsg != "" {
		t.Fatalf("findings = %+v", fs)
	}
	in := rig.corr.calls("judgement")
	if len(in) != 1 || !strings.Contains(in[0], "Problems:\nActivity a1, candidate provision/2_prv_1: no verdict") || !strings.Contains(in[0], "Previous answer:\n{\"verdicts\":[]}") {
		t.Errorf("correction request = %v", in)
	}
	if len(rig.failed) != 1 || rig.failed[0].Attempt != 1 || rig.failed[0].Outcome != llmusage.FailedCallRecovered || rig.failed[0].FallbackModel != "correction-model" || rig.failed[0].Aspect != "compliance" {
		t.Errorf("failed calls = %+v", rig.failed)
	}
	if len(rig.fall.calls("judgement")) != 0 {
		t.Error("the fallback model must not be called after the correction model succeeded")
	}
}

func TestComplianceAllTriesFailingRecordsTheErrorAndContinues(t *testing.T) {
	wrong := func(stage, input string) (map[string]any, error) {
		if stage == "detect" {
			return map[string]any{"activities": []any{}}, nil
		}
		return map[string]any{"verdicts": []any{}}, nil
	}
	rig := newComplianceTestRig(t, wrong, func(searchengine.Request) []searchengine.Result {
		return []searchengine.Result{complianceResult("provision", "2_prv_1", 2, "Keep logs.")}
	})
	rig.store.rows = []complianceArtifactRow{
		{Kind: "provision", RowID: 1, ArtifactID: "7_prv_1", Label: "logs", LineStart: 1, LineEnd: 1, DupKey: "l"},
		{Kind: "metric", RowID: 2, ArtifactID: "", Label: "unindexed", LineStart: 2, LineEnd: 2, DupKey: "u"},
	}
	fs, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "Keep logs.", "t = 5"))
	if err != nil {
		t.Fatalf("an activity's error must not stop the reviewer: %v", err)
	}
	var incomplete []ReviewFinding
	for _, f := range fs {
		if f.FindingType == "compliance_incomplete" {
			incomplete = append(incomplete, f)
		}
	}
	if len(incomplete) != 2 {
		t.Fatalf("findings = %+v, want two incomplete findings (judgement failed; metric not indexed)", fs)
	}
	for _, f := range incomplete {
		if f.ErrorMsg == "" {
			t.Errorf("incomplete finding without error: %+v", f)
		}
	}
	// The pair whose judgement failed keeps its row, with the failure.
	if c := candidatesOf(incomplete[0]); len(c) != 1 || c[0].Status != candidateJudgementFailed || !strings.Contains(c[0].Error, "judgement") || c[0].Verdict != "" {
		t.Errorf("candidates of the failed judgement = %+v", c)
	}
	if len(rig.failed) != 3 || rig.failed[2].Attempt != 3 || rig.failed[2].Model != "fallback-model" || rig.failed[0].Outcome != llmusage.FailedCallFailed {
		t.Errorf("failed calls = %+v", rig.failed)
	}
	// Identical wrong answers produce identical correction requests.
	if c, fb := rig.corr.calls("judgement"), rig.fall.calls("judgement"); len(c) != 1 || len(fb) != 1 || c[0] != fb[0] {
		t.Errorf("correction and fallback requests differ")
	}
}

func TestComplianceProviderFailureSendsTheOriginalInput(t *testing.T) {
	rig := newComplianceTestRig(t, nil, func(searchengine.Request) []searchengine.Result { return nil })
	rig.primary.answer = func(string, string) (map[string]any, error) { return nil, errors.New("timeout") }
	rig.corr.answer = func(string, string) (map[string]any, error) { return map[string]any{"activities": []any{}}, nil }
	if _, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "x")); err != nil {
		t.Fatal(err)
	}
	p, c := rig.primary.calls("detect"), rig.corr.calls("detect")
	if len(p) != 1 || len(c) != 1 || p[0] != c[0] {
		t.Errorf("after a provider failure the correction model must get the original input")
	}
}

func TestComplianceDetectFailureIsRecordedAndMetricsStillReviewed(t *testing.T) {
	answer := func(stage, input string) (map[string]any, error) {
		if stage == "detect" {
			return nil, errors.New("provider down")
		}
		return judgeAll(input, nil), nil
	}
	rig := newComplianceTestRig(t, answer, func(searchengine.Request) []searchengine.Result {
		return []searchengine.Result{complianceResult("metric", "2_mtc_1", 2, "t ≤ 5")}
	})
	rig.store.rows = []complianceArtifactRow{{Kind: "metric", RowID: 1, ArtifactID: "7_mtc_1", Label: "t", LineStart: 1, LineEnd: 1, DupKey: "t"}}
	fs, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "t = 4"))
	if err != nil {
		t.Fatal(err)
	}
	if f, ok := findingOfType(fs, "compliance_incomplete"); !ok || !strings.Contains(f.Title, "text activities of lines 1-1") || f.ErrorMsg == "" {
		t.Errorf("findings = %+v", fs)
	}
	if _, ok := findingOfType(fs, "compliance_assessment"); !ok {
		t.Error("the metric was not reviewed")
	}
}

func TestComplianceUncheckedFindingComesWithTheFirstChunk(t *testing.T) {
	rig := newComplianceTestRig(t, noActivities, func(searchengine.Request) []searchengine.Result { return nil })
	rig.r.settings.MaxMetrics = 0
	rig.store.rows = []complianceArtifactRow{{Kind: "metric", RowID: 1, ArtifactID: "7_mtc_1", Label: "t", LineStart: 1, LineEnd: 1, DupKey: "t"}}
	fs, err := rig.r.processChunk(context.Background(), 7, 0, complianceTestCfg, complianceChunk(1, "x"))
	if err != nil {
		t.Fatal(err)
	}
	f, ok := findingOfType(fs, "compliance_unchecked")
	if !ok || !strings.Contains(f.Description, "1 metric(s) and 0 provision(s) were not checked") {
		t.Fatalf("findings = %+v", fs)
	}
	fs, _ = rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "x"))
	if _, ok := findingOfType(fs, "compliance_unchecked"); ok {
		t.Error("only the first chunk reports unchecked activities")
	}
}

func TestApplyFindingProcStatusFailsOnlyTheAspectWithErrors(t *testing.T) {
	fs := []ReviewFinding{
		{Aspect: "compliance", Title: "a"},
		{Aspect: "compliance", Title: "b", ErrorMsg: "search failed"},
		{Aspect: "grammar_spelling", Title: "c"},
	}
	errs := applyFindingProcStatus(fs)
	if fs[0].ProcStatus != "failed" || fs[1].ProcStatus != "failed" || fs[2].ProcStatus != "success" {
		t.Errorf("statuses = %s %s %s", fs[0].ProcStatus, fs[1].ProcStatus, fs[2].ProcStatus)
	}
	var unitErr *reviewerExecutionError
	if len(errs) != 1 || !errors.As(errs[0], &unitErr) || unitErr.Aspect != "compliance" || !strings.Contains(errs[0].Error(), "search failed") {
		t.Errorf("errors = %v", errs)
	}
}

func TestComplianceProblemsUnwrapsTheCheckMessage(t *testing.T) {
	inner := &llmclients.StructuredOutputError{Kind: llmclients.ErrStructuredOutputCheckFailed, Err: errors.New("Verdict 1: summary is empty"), Raw: "{}"}
	err := &llmclients.StructuredOutputError{Kind: llmclients.ErrStructuredOutputRetriesExhausted, Err: inner, Raw: "{}"}
	if got := complianceProblems(err); got != "Verdict 1: summary is empty" {
		t.Errorf("problems = %q", got)
	}
	if !complianceWrongAnswer(err) || complianceWrongAnswer(&llmclients.StructuredOutputError{Kind: llmclients.ErrStructuredOutputProvider, Err: errors.New("x")}) {
		t.Error("wrong-answer classification")
	}
}

func TestComplianceLargeGroupIsJudgedInBatches(t *testing.T) {
	answer := func(stage, input string) (map[string]any, error) {
		switch stage {
		case "detect":
			return map[string]any{"activities": []any{}}, nil
		case "judgement":
			return judgeAll(input, nil), nil
		}
		return nil, fmt.Errorf("unexpected stage %s", stage)
	}
	rig := newComplianceTestRig(t, answer, func(req searchengine.Request) []searchengine.Result {
		var out []searchengine.Result
		for i := 0; i < 15; i++ {
			out = append(out, complianceResult("metric", fmt.Sprintf("%s_c%d", req.Query.Ref.ID, i), 2, "limit"))
		}
		return out
	})
	// Three metrics on overlapping lines: one group, 45 activity–candidate pairs.
	for i := 1; i <= 3; i++ {
		rig.store.rows = append(rig.store.rows, complianceArtifactRow{Kind: "metric", RowID: int64(i), ArtifactID: fmt.Sprintf("7_mtc_%d", i),
			Label: fmt.Sprintf("m%d", i), LineStart: 1, LineEnd: 2, DupKey: fmt.Sprintf("m%d", i)})
	}
	fs, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "a", "b"))
	if err != nil {
		t.Fatal(err)
	}
	if calls := rig.primary.calls("judgement"); len(calls) != 3 {
		t.Errorf("judgement calls = %d, want 3 (at most %d pairs each)", len(calls), complianceJudgementMaxPairs)
	}
	// The group is judged together, but each activity has its own finding.
	var assessed []ReviewFinding
	for _, f := range fs {
		if f.FindingType == "compliance_assessment" {
			assessed = append(assessed, f)
		}
	}
	if len(assessed) != 3 {
		t.Fatalf("assessment findings = %d, want 3 (one per activity)", len(assessed))
	}
	for i, f := range assessed {
		if len(judgedOf(f)) != 15 || f.ErrorMsg != "" {
			t.Errorf("finding %d = %d verdicts, error %q", i, len(judgedOf(f)), f.ErrorMsg)
		}
		if c := f.Compliance.counts(); c.Activities != 1 || c.Judged != 15 || c.Selected != 15 || c.Relevant != 15 {
			t.Errorf("finding %d counts = %+v", i, c)
		}
	}
}

func TestComplianceJudgementWritesInReportLanguage(t *testing.T) {
	answer := func(stage, input string) (map[string]any, error) {
		if stage == "judgement" {
			return judgeAll(input, nil), nil
		}
		return map[string]any{"activities": []any{}}, nil
	}
	rig := newComplianceTestRig(t, answer, func(searchengine.Request) []searchengine.Result {
		return []searchengine.Result{complianceResult("provision", "2_prv_1", 2, "seal")}
	})
	rig.r.language = "zh"
	rig.store.rows = []complianceArtifactRow{{Kind: "provision", RowID: 1, ArtifactID: "7_prv_1", Label: "seal", LineStart: 1, LineEnd: 1, DupKey: "s"}}
	fs, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "seal"))
	if err != nil {
		t.Fatal(err)
	}
	calls := rig.primary.calls("judgement")
	if len(calls) != 1 || !strings.Contains(calls[0], `"output_language":"zh"`) {
		t.Fatalf("judgement inputs = %v, want one with output_language zh", calls)
	}
	if f, ok := findingOfType(fs, "compliance_assessment"); !ok || f.Language != "zh" {
		t.Fatalf("assessment finding language = %q, want zh", f.Language)
	}
}

// The judgement sees the unit's lines plus evidence_lines before and after, not the whole chunk,
// after the fixed prompt, with the review first and the activities and candidates last. A document
// quote from outside those lines is removed from a verdict that does not need one (ChenWeb#135).
func TestComplianceJudgementSeesOnlyTheEvidenceWindow(t *testing.T) {
	rig := newComplianceTestRig(t, nil, func(searchengine.Request) []searchengine.Result {
		return []searchengine.Result{complianceResult("provision", "2_prv_1", 2, "Keep logs for six months.")}
	})
	rig.primary.answer = func(stage, input string) (map[string]any, error) {
		if stage == "detect" {
			return map[string]any{"activities": []any{}}, nil
		}
		return judgeAll(input, func(string, string) map[string]any {
			return map[string]any{"document_quote": "line 30 text", "document_line_start": 30, "document_line_end": 30}
		}), nil
	}
	rig.corr.answer = func(stage, input string) (map[string]any, error) {
		return judgeAll(strings.SplitN(input, "\n\nProblems:", 2)[0], nil), nil
	}
	rig.r.settings.EvidenceLines = 3
	rig.store.rows = []complianceArtifactRow{{Kind: "provision", RowID: 1, ArtifactID: "7_prv_1", Label: "logs", LineStart: 20, LineEnd: 20, DupKey: "l"}}
	var contents []string
	for i := 1; i <= 40; i++ {
		contents = append(contents, fmt.Sprintf("line %d text", i))
	}
	fs, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, contents...))
	if err != nil {
		t.Fatal(err)
	}
	judge := rig.primary.calls("judgement")
	if len(judge) != 1 {
		t.Fatalf("judgement calls = %d, want 1", len(judge))
	}
	in := judge[0]
	for _, want := range []string{`"line 17 text"`, `"line 20 text"`, `"line 23 text"`} {
		if !strings.Contains(in, want) {
			t.Errorf("judgement input lacks %s", want)
		}
	}
	for _, unwanted := range []string{`"line 16 text"`, `"line 24 text"`, `"line 30 text"`, `"chunk"`} {
		if strings.Contains(in, unwanted) {
			t.Errorf("judgement input holds %s", unwanted)
		}
	}
	if !strings.HasPrefix(in, `{"review":{"document":"D","assessment_date":"2026-11-22","output_language":""},"evidence":{"lines":[["flag","line_number","page_number","line_type","content"],["n",17,1,"paragraph","line 17 text"]`) {
		t.Errorf("judgement input does not start with the review and the evidence:\n%s", in)
	}
	if a, c := strings.Index(in, `"activities":`), strings.Index(in, `"candidates":`); a < 0 || c < a {
		t.Errorf("want activities, then candidates, after the evidence:\n%s", in)
	}
	if corr := rig.corr.calls("judgement"); len(corr) != 0 {
		t.Fatalf("correction requests = %q, want none: the optional quote outside the evidence lines is removed", corr)
	}
	if f, ok := findingOfType(fs, "compliance_assessment"); !ok || f.ErrorMsg != "" {
		t.Fatalf("findings = %+v", fs)
	}
	// The prompt is the system message and the data the user message for the relevance check and
	// the judgement; finding text activities keeps the document first, as every chunk reviewer does.
	for stage, want := range map[string]bool{"relevance": false, "judgement": false, "detect": true} {
		got := rig.primary.docFirst[stage]
		if len(got) == 0 {
			t.Errorf("%s: no call", stage)
		}
		for _, df := range got {
			if df != want {
				t.Errorf("%s: DocumentFirst = %v, want %v", stage, df, want)
			}
		}
	}
}

// A verdict that quotes only a metric's name as its requirement is a wrong answer; the correction
// request says so and a corrected answer (unqualified, binding none) is accepted.
func TestComplianceNameOnlyQuoteIsCorrected(t *testing.T) {
	rig := newComplianceTestRig(t, nil, func(searchengine.Request) []searchengine.Result {
		return []searchengine.Result{{ArtifactType: "metric", ArtifactID: "2_mtc_10", InputRecordID: 2, Snippet: "heating capacity"}}
	})
	rig.store.metrics = map[string]complianceMetricCandidate{"2_mtc_10": {Name: "heating capacity", Subject: "unit", DocNo: "STD 2-2022", Title: "Multi-split units",
		Context: "If the heating capacity exceeds 110% of the required load, COP is calculated by formula A.6."}}
	rig.primary.answer = func(stage, input string) (map[string]any, error) {
		if stage == "detect" {
			return map[string]any{"activities": []any{}}, nil
		}
		return judgeAll(input, func(string, string) map[string]any { return map[string]any{"candidate_quote": "heating capacity"} }), nil
	}
	rig.corr.answer = func(stage, input string) (map[string]any, error) {
		return judgeAll(strings.SplitN(input, "\n\nProblems:", 2)[0], func(string, string) map[string]any {
			return map[string]any{"verdict": "unqualified", "binding": "none", "candidate_quote": ""}
		}), nil
	}
	rig.store.rows = []complianceArtifactRow{{Kind: "metric", RowID: 1, ArtifactID: "7_mtc_1", Label: "heating capacity", LineStart: 1, LineEnd: 1, DupKey: "h"}}
	fs, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "The heating capacity Qj is interpolated between test points."))
	if err != nil {
		t.Fatal(err)
	}
	corr := rig.corr.calls("judgement")
	if len(corr) != 1 || !strings.Contains(corr[0], `candidate_quote "heating capacity" is only the candidate's name`) {
		t.Fatalf("correction requests = %q", corr)
	}
	f, ok := findingOfType(fs, "compliance_assessment")
	if j := judgedOf(f); !ok || f.ErrorMsg != "" || len(j) != 1 || j[0].Verdict != verdictUnqualified {
		t.Fatalf("finding = %+v, judged %+v", f, j)
	}
	if len(rig.failed) != 1 || rig.failed[0].Outcome != llmusage.FailedCallRecovered {
		t.Errorf("failed tries = %+v", rig.failed)
	}
}

// A relevance call goes through the three tries; when all fail, the activity records the error.
func TestComplianceRelevanceUsesThreeTries(t *testing.T) {
	answer := func(stage, input string) (map[string]any, error) {
		if stage == "judgement" {
			return judgeAll(input, nil), nil
		}
		return map[string]any{"activities": []any{}}, nil
	}
	rig := newComplianceTestRig(t, answer, func(searchengine.Request) []searchengine.Result {
		return []searchengine.Result{complianceResult("provision", "2_prv_1", 2, "seal")}
	})
	rig.store.rows = []complianceArtifactRow{{Kind: "provision", RowID: 1, ArtifactID: "7_prv_1", Label: "seal", LineStart: 1, LineEnd: 1, DupKey: "s"}}
	dropped := func(string) (map[string]any, error) { return nil, errors.New("connection reset by peer") }
	rig.primary.relevance = dropped
	fs, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "seal"))
	if err != nil {
		t.Fatal(err)
	}
	if f, ok := findingOfType(fs, "compliance_assessment"); !ok || f.ErrorMsg != "" || len(rig.corr.calls("relevance")) != 1 {
		t.Fatalf("findings = %+v, correction relevance calls = %d", fs, len(rig.corr.calls("relevance")))
	}
	// When all three tries fail, the activity records the error.
	rig.corr.relevance = dropped
	rig.fall.relevance = dropped
	rig.r.plans = sync.Map{}
	fs, _ = rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "seal"))
	f, ok := findingOfType(fs, "compliance_incomplete")
	if !ok || !strings.Contains(f.ErrorMsg, "relevance") || !strings.Contains(f.ErrorMsg, "connection reset") {
		t.Fatalf("findings = %+v", fs)
	}
	// The found candidate is recorded as sent to a relevance check that failed.
	if c := candidatesOf(f); len(c) != 1 || c[0].Status != candidateRelevanceFailed || !strings.Contains(c[0].Error, "connection reset") || c[0].ID != "2_prv_1" {
		t.Errorf("candidates = %+v", c)
	}
}

// Exercise the real structured client and usage sink boundary so corrections
// link persisted event IDs, rather than a shared client's mutable last usage.
type complianceUsageSink struct {
	records []llmclients.UsageCaptureRecord
}

func (s *complianceUsageSink) Capture(_ context.Context, record llmclients.UsageCaptureRecord) (string, error) {
	s.records = append(s.records, record)
	return fmt.Sprintf("llm-attempt-%d", len(s.records)), nil
}

func TestComplianceRetryUsageLinks(t *testing.T) {
	for _, tc := range []struct {
		name        string
		answers     []string
		wantFailure bool
	}{
		{"primary succeeds", []string{"ok"}, false},
		{"correction succeeds", []string{"one", "ok"}, false},
		{"third succeeds", []string{"one", "two", "ok"}, false},
		{"all fail", []string{"one", "two", "three"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests []map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				requests = append(requests, body)
				if len(requests) > len(tc.answers) {
					t.Error("unexpected extra request")
					w.WriteHeader(500)
					return
				}
				answer, _ := json.Marshal(map[string]any{"answer": tc.answers[len(requests)-1]})
				fmt.Fprintf(w, `{"id":"provider-%d","choices":[{"message":{"content":%q}}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`, len(requests), string(answer))
			}))
			defer srv.Close()
			sink := &complianceUsageSink{}
			previous := llmclients.DefaultUsageCaptureSink
			llmclients.DefaultUsageCaptureSink = sink
			defer func() { llmclients.DefaultUsageCaptureSink = previous }()
			client := &llmclients.OpenAIJSONClient{BaseURL: srv.URL, HTTPClient: srv.Client(), ModelName: "primary-model", ThinkingType: "enabled"}
			modelsPath := filepath.Join(t.TempDir(), "models.toml")
			models := fmt.Sprintf("[retry-test]\nhost = 'cloud'\nmodel_name = 'retry-model'\napi_key = 'test'\nbase_url = %q\nthinking_type = 'enabled'\n", srv.URL)
			if err := os.WriteFile(modelsPath, []byte(models), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("MODEL_DEF_FILE", modelsPath)
			t.Setenv(envComplianceCorrectionModel, "retry-test")
			t.Setenv(envComplianceFallbackModel, "retry-test")
			rig := newComplianceTestRig(t, nil, func(searchengine.Request) []searchengine.Result { return nil })
			rig.r.client = client
			var err error
			rig.r.correction, err = complianceTryFromEnv(envComplianceCorrectionModel, "correction")
			if err != nil {
				t.Fatal(err)
			}
			rig.r.fallback, err = complianceTryFromEnv(envComplianceFallbackModel, "fallback")
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = rig.r.callWithTries(context.Background(), complianceTestCfg, complianceCall{
				Stage: "detect", PromptText: "Return the answer", PromptRef: "test", Input: "block",
				Schema: map[string]any{"type": "object", "required": []any{"answer"}},
				Check: func(parsed map[string]any) error {
					if parsed["answer"] != "ok" {
						return fmt.Errorf("reject %v", parsed["answer"])
					}
					return nil
				},
			})
			if (err != nil) != tc.wantFailure {
				t.Fatalf("unexpected chain result: %v", err)
			}
			if len(requests) != len(tc.answers) || len(sink.records) != len(requests) {
				t.Fatalf("requests=%d events=%d", len(requests), len(sink.records))
			}
			for i, record := range sink.records {
				// The correction and fallback tries run without thinking (ChenWeb#132).
				wantThinking := "enabled"
				if i >= 1 {
					wantThinking = "disabled"
				}
				thinking, _ := requests[i]["thinking"].(map[string]any)
				if thinking["type"] != wantThinking {
					t.Errorf("attempt %d thinking = %v, want %s", i+1, thinking, wantThinking)
				}
				succeeded := i == len(tc.answers)-1 && !tc.wantFailure
				if i == 0 {
					if strings.Contains(record.ErrorMessage, "correcting call:") {
						t.Error("primary has retry note")
					}
				} else {
					note := fmt.Sprintf("correcting call: llm-attempt-%d", i)
					if succeeded && record.ErrorMessage != note {
						t.Errorf("successful retry note = %q", record.ErrorMessage)
					}
					if !succeeded && !strings.HasSuffix(record.ErrorMessage, "\n"+note) {
						t.Errorf("failed retry lacks note: %q", record.ErrorMessage)
					}
					if record.Metadata["correcting_call_id"] != fmt.Sprintf("llm-attempt-%d", i) {
						t.Errorf("retry metadata = %v", record.Metadata)
					}
				}
				if !succeeded && (!strings.Contains(record.ErrorMessage, "reject "+tc.answers[i]) || record.RawResponse == "") {
					t.Errorf("failed event lost its answer/error: %+v", record)
				}
				if record.InputTokens != 10 || record.OutputTokens != 2 || len(record.InputBody) == 0 || len(record.OutputBody) == 0 {
					t.Error("event lost usage or bodies")
				}
			}
			if len(requests) == 3 {
				b, _ := json.Marshal(requests[2])
				if !strings.Contains(string(b), "reject two") {
					t.Errorf("third request must correct the second answer: %s", b)
				}
			}
		})
	}
}

func TestComplianceQuoteNormalizationAndTableRowMatch(t *testing.T) {
	lines := []complianceInputLine{
		{LineNumber: 10, Content: `Noise level shall not exceed $+3\mathrm{dB(A)}$ under rated load.`},
		{LineNumber: 20, Content: "20#h0: Mode | Air Temp | Water Flow\n20#r1: Mode: Cooling | Air Temp: 35 | Water Flow: 1.5"},
		{LineNumber: 30, Content: "30#h0: Capacity W | Noise dB(A)\n30#r1: 7000 | 60"},
	}
	s := &complianceUnitState{
		unit: &complianceUnit{Members: []*complianceMember{{ID: "a1"}}},
		pool: map[string]*complianceCandidate{
			"chunk/1":  {Key: "chunk/1", Text: "[10] 4.1 Types:\n[11] -- single;\n[12] -- dual."},
			"chunk/2":  {Key: "chunk/2", Text: `[20 eq] \mathrm{COP}_{\mathrm{bin}} = \frac{\mathrm{COP}_{\mathrm{DC}}}{C_D}\tag{B.1}`},
			"metric/1": {Key: "metric/1", Text: "Table 2\n[r3] Type: A | Mode: Cooling | COP: 2.50"},
		},
		kept: map[string][]string{"a1": {"chunk/1", "chunk/2", "metric/1"}},
	}

	parsed := map[string]any{
		"verdicts": []any{
			map[string]any{
				"activity_id": "a1", "artifact_key": "chunk/1", "verdict": "compliant", "binding": "mandatory",
				"summary": "matches", "candidate_quote": "4.1 Types:\n-- single;\n-- dual.",
				"document_quote": "Noise level shall not exceed +3dB(A) under rated load.", "document_line_start": 10, "document_line_end": 10,
			},
			map[string]any{
				"activity_id": "a1", "artifact_key": "chunk/2", "verdict": "compatible", "binding": "mandatory",
				"summary": "formula matches", "candidate_quote": `COP_{bin} = \frac{COP_{DC}}{C_D}`,
				"document_quote": "20#r1: Mode: Cooling | Water Flow: 1.5",
			},
			map[string]any{
				"activity_id": "a1", "artifact_key": "metric/1", "verdict": "compliant", "binding": "mandatory",
				"summary": "table subset and header prefix match", "candidate_quote": "[r3] Type: A | COP: 2.50",
				"document_quote": "30#r1: 7000 | Noise dB(A): 60", "document_line_start": 30, "document_line_end": 30,
			},
		},
	}
	verdicts, err := checkComplianceJudgement(parsed, s, []string{"a1\x00chunk/1", "a1\x00chunk/2", "a1\x00metric/1"}, lines)
	if err != nil {
		t.Fatalf("expected all normalized/table quotes to pass, got: %v", err)
	}
	if verdicts[1].DocumentLineStart != 20 || verdicts[1].DocumentLineEnd != 20 {
		t.Errorf("expected compatible document_quote lines resolved to 20-20, got %d-%d", verdicts[1].DocumentLineStart, verdicts[1].DocumentLineEnd)
	}

	// Fabricated cell value must still be rejected.
	bad := map[string]any{
		"verdicts": []any{
			map[string]any{
				"activity_id": "a1", "artifact_key": "metric/1", "verdict": "compliant", "binding": "mandatory",
				"summary": "wrong value", "candidate_quote": "[r3] Type: A | COP: 9.99",
				"document_quote": "30#r1: 7000 | Noise dB(A): 60", "document_line_start": 30, "document_line_end": 30,
			},
		},
	}
	if _, err := checkComplianceJudgement(bad, s, []string{"a1\x00metric/1"}, lines); err == nil {
		t.Fatal("expected fabricated table cell value to be rejected")
	}
}

func TestComplianceRelevanceIgnoresExtraKeyWhenComplete(t *testing.T) {
	parsed := map[string]any{
		"c1": map[string]any{"relevant": "yes", "score": float64(8)},
		"c2": map[string]any{"relevant": "no", "score": float64(1)},
		"c3": map[string]any{"relevant": "no", "score": float64(0)},
	}
	ans, err := checkComplianceRelevance(parsed, []string{"c1", "c2"})
	if err != nil {
		t.Fatalf("expected extra key c3 to be ignored when c1..c2 are valid, got: %v", err)
	}
	if len(ans) != 2 || ans["c1"].Score != 8 || ans["c2"].Relevant != "no" {
		t.Fatalf("unexpected answers: %+v", ans)
	}
}

// ---- benchmark documents (openspec benchmark-documents) ----

func TestComplianceExcludesBenchmarkDocuments(t *testing.T) {
	r := &complianceReviewer{
		duplicateIDs: func(_ context.Context, id int64) ([]int64, error) { return []int64{id, 198}, nil },
		benchmarkIDs: func(context.Context) ([]int64, error) { return []int64{900, 901}, nil },
	}
	ids, err := r.excludeIDs(context.Background(), 818)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(ids) != "[818 198 900 901]" {
		t.Errorf("excluded = %v, want the record, its copy and every benchmark record", ids)
	}

	// A benchmark document can be reviewed; the other benchmark records are excluded from it.
	ids, err = r.excludeIDs(context.Background(), 900)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(ids) != "[900 198 901]" {
		t.Errorf("excluded = %v, want the benchmark record once and the other benchmark record", ids)
	}
}

func TestComplianceBenchmarkLookupFailureFailsTheUnit(t *testing.T) {
	answer := func(stage, input string) (map[string]any, error) {
		if stage == "detect" {
			return map[string]any{"activities": []any{map[string]any{"activity": "store fish", "line_start": 3.0, "line_end": 3.0, "object": "fish",
				"search_queries": []any{[]any{"fish"}}}}}, nil
		}
		return nil, fmt.Errorf("unexpected stage %s", stage)
	}
	rig := newComplianceTestRig(t, answer, func(req searchengine.Request) []searchengine.Result { return nil })
	rig.r.benchmarkIDs = func(context.Context) ([]int64, error) { return nil, errors.New("relation does not exist") }
	fs, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "t", "x", "fish are kept in tanks"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rig.searches) != 0 {
		t.Errorf("searches = %d, want none when the benchmark lookup fails", len(rig.searches))
	}
	failed := false
	for _, f := range fs {
		if strings.Contains(f.ErrorMsg, "relation does not exist") {
			failed = true
		}
	}
	if !failed {
		t.Errorf("findings = %+v, want the failed lookup recorded", fs)
	}
}

// A rejected candidate_quote tells the next try what went wrong (ChenWeb#131): which other
// candidate the text came from, or the closest line of the candidate to copy.
func TestComplianceCandidateQuoteRetryIsSpecific(t *testing.T) {
	s := &complianceUnitState{
		pool: map[string]*complianceCandidate{
			"chunk/1":  {Key: "chunk/1", Text: "[380 h2] A.4.3 用积分式电功率计测量耗电量。\n[381 h2] A.4.4 每 $5\\mathrm{min}$ 测量一次温差。"},
			"chunk/2":  {Key: "chunk/2", Text: "[166] 保护元件不应动作；\n[168] -风机运行噪声应不大于额定值的 $90\\%$ 。\n[169 h2] 5.4.10 低温运行"},
			"metric/3": {Key: "metric/3", Text: "A.7.1.1 用采集阶段 $35\\mathrm{min}$ 内制热量的平均值作为平均制热量。"},
		},
	}
	verdict := func(key, quote string) map[string]any {
		return map[string]any{"activity_id": "a1", "artifact_key": key, "verdict": "compatible", "binding": "mandatory",
			"summary": "s", "candidate_quote": quote}
	}
	check := func(key, quote string) string {
		_, err := checkComplianceJudgement(map[string]any{"verdicts": []any{verdict(key, quote)}}, s, []string{"a1\x00" + key}, nil)
		if err == nil {
			t.Fatalf("quote %q for %s accepted", quote, key)
		}
		return err.Error()
	}

	// Another candidate's sentence under this candidate's key: name the owner.
	msg := check("chunk/1", "A.7.1.1 用采集阶段 $35\\mathrm{min}$ 内制热量的平均值作为平均制热量。")
	for _, want := range []string{"is text of candidate metric/3, not of chunk/1", "judge chunk/1 on its own text only", "verdict unqualified", "(ChenWeb#131)", "(MID-20261213-29)"} {
		if !strings.Contains(msg, want) {
			t.Errorf("owner message lacks %q: %s", want, msg)
		}
	}

	// Two characters swapped: show the closest line, without its line prefix.
	msg = check("chunk/2", "——风机运行噪声不应大于额定值的 90%。")
	for _, want := range []string{"closest line is “-风机运行噪声应不大于额定值的 $90\\%$ 。”", "character for character", "(MID-20261213-31)"} {
		if !strings.Contains(msg, want) {
			t.Errorf("closest-line message lacks %q: %s", want, msg)
		}
	}

	// A sister candidate words the same limit differently and the model quoted it: name the owner
	// and show this candidate's own closest line.
	s.pool["chunk/4"] = &complianceCandidate{Key: "chunk/4", Text: "[170] ——风机运行噪声不应大于额定值的 90%。"}
	msg = check("chunk/2", "——风机运行噪声不应大于额定值的 90%。")
	for _, want := range []string{"is text of candidate chunk/4, not of chunk/2", "the closest line of chunk/2 is “-风机运行噪声应不大于额定值的 $90\\%$ 。”", "(MID-20261213-27)"} {
		if !strings.Contains(msg, want) {
			t.Errorf("owner+closest message lacks %q: %s", want, msg)
		}
	}
	delete(s.pool, "chunk/4")

	// Nothing close anywhere: the general message stays.
	msg = check("chunk/2", "机组应在出厂前完成全部型式试验并出具报告。")
	if !strings.Contains(msg, "does not occur in the candidate's text") || strings.Contains(msg, "closest line") || strings.Contains(msg, "is text of candidate") {
		t.Errorf("unrelated quote: %s", msg)
	}
}

func TestComplianceSubstringDistance(t *testing.T) {
	for _, tc := range []struct {
		q, s string
		want int
	}{
		{"abc", "xxabcxx", 0},
		{"abdc", "xxabcdxx", 1}, // adjacent swap
		{"abxc", "abc", 1},
		{"abc", "", 3},
	} {
		if got := complianceSubstringDistance([]rune(tc.q), []rune(tc.s)); got != tc.want {
			t.Errorf("distance(%q, %q) = %d, want %d", tc.q, tc.s, got, tc.want)
		}
	}
}

// The correction and fallback tries run without thinking (ChenWeb#132).
func TestComplianceTryThinking(t *testing.T) {
	for label, want := range map[string]string{"primary": "", "correction": "disabled", "fallback": "disabled"} {
		if got := complianceTryThinking(label); got != want {
			t.Errorf("complianceTryThinking(%q) = %q, want %q", label, got, want)
		}
	}
}

// A table-row quote may label its row "[r2]" without a colon, as the activity and metric texts do,
// and still leave out middle cells (ChenWeb#133).
func TestComplianceTableRowQuoteBracketLabel(t *testing.T) {
	line := "122#h2: Mode | Mode | Indoor dry | Indoor wet | Outdoor dry\n" +
		"122#r1: Mode: Cooling | Mode: Max | Indoor dry: 32 | Indoor wet: 23 | Outdoor dry: 43\n" +
		"122#r2: Mode: Cooling | Mode: Min | Indoor dry: 21 | Indoor wet: 15 | Outdoor dry: 18"
	lines := []complianceInputLine{{LineNumber: 122, Content: line}}
	for _, tc := range []struct {
		quote string
		ok    bool
	}{
		{"[r2] Mode: Cooling | Mode: Min | Outdoor dry: 18", true},
		{"[r2]: Mode: Cooling | Mode: Min | Outdoor dry: 18", true},
		{"122#r2: Mode: Cooling | Outdoor dry: 18", true},
		{"[r1] Mode: Cooling | Mode: Min | Outdoor dry: 18", false}, // cells of r2 under the label r1
		{"[r2] Mode: Cooling | Mode: Min | Outdoor dry: 19", false}, // a value not in the row
	} {
		err := complianceQuoteInLines(lines, 122, 122, tc.quote, true)
		if (err == nil) != tc.ok {
			t.Errorf("quote %q: err = %v, want accepted = %v", tc.quote, err, tc.ok)
		}
	}
	// Candidate rows use the same label form.
	if !complianceCandidateQuoteMatches("Table 1\n[r2] Mode: Cooling | Mode: Min | Outdoor dry: 18", "[r2] Mode: Cooling | Outdoor dry: 18") {
		t.Error("candidate row quote with [r2] label rejected")
	}
}

// Three forms of correct quotes the check used to reject (ChenWeb#134).
func TestComplianceQuoteFormsAccepted(t *testing.T) {
	// A degree sign written as ℃ matches the LaTeX $18^{\circ}$ C of the line.
	lines := []complianceInputLine{{LineNumber: 175, Content: "5.4.2 During defrost the supply air below  $18^{\\circ}$ C lasts at most 1 min, and $a \\times b \\le 5$."}}
	for _, q := range []string{"During defrost the supply air below 18 ℃ lasts at most 1 min", "a × b ≤ 5"} {
		if err := complianceQuoteInLines(lines, 175, 175, q, true); err != nil {
			t.Errorf("quote %q: %v", q, err)
		}
	}
	if err := complianceQuoteInLines(lines, 175, 175, "supply air below 19 ℃", true); err == nil {
		t.Error("a different temperature was accepted")
	}

	// A table title line, then a row with cells left out.
	cand := "Table 4 Noise limits in dB\n[r1] Capacity kW: ≤14 | Type A: 65 | Type B: 67 | Type C: 69"
	if !complianceCandidateQuoteMatches(cand, "Table 4 Noise limits in dB\n[r1] Capacity kW: ≤14 | Type B: 67") {
		t.Error("title line plus row subset rejected")
	}
	if complianceCandidateQuoteMatches(cand, "Table 5 Other limits\n[r1] Capacity kW: ≤14 | Type B: 67") {
		t.Error("a title that is not in the text was accepted")
	}
	if complianceCandidateQuoteMatches(cand, "Table 4 Noise limits in dB\n[r1] Capacity kW: ≤14 | Type B: 68") {
		t.Error("a wrong cell value after the title was accepted")
	}

	// An elided quote: every part is real text, in order.
	list := "Heaters tested by 6.4.7 shall meet: … a) protection does not trip; … b) defrost works; … c) total defrost time stays below 20 % of the run."
	for q, want := range map[string]bool{
		"Heaters tested by 6.4.7 shall meet: … c) total defrost time stays below 20 % of the run": true,
		"Heaters tested by 6.4.7 shall meet: ... b) defrost works":                                true,
		"c) total defrost time stays below 20 % … Heaters tested by 6.4.7":                        false, // out of order
		"Heaters tested by 6.4.7 shall meet: … d) noise stays below 60 dB":                        false, // part not in the text
		"Heaters tested by 6.4.7 shall meet: … b)":                                                false, // a part shorter than four letters or digits
	} {
		if got := complianceCandidateQuoteMatches(list, q); got != want {
			t.Errorf("elided quote %q: accepted = %v, want %v", q, got, want)
		}
	}
	lines = []complianceInputLine{{LineNumber: 10, Content: "Units shall be tested at rated load, then at minimum load, and the results recorded."}}
	if err := complianceQuoteInLines(lines, 10, 10, "Units shall be tested at rated load … the results recorded", true); err != nil {
		t.Errorf("elided document quote: %v", err)
	}
}

// A wrong optional document_quote on a verdict that is neither compliant nor not compliant is
// moved to the one line that holds it, or else removed; it no longer rejects the answer
// (ChenWeb#135). Strong verdicts still need a quote that matches.
func TestComplianceOptionalDocumentQuoteRepaired(t *testing.T) {
	lines := []complianceInputLine{
		{LineNumber: 90, Content: "3.10"},
		{LineNumber: 100, Content: "4.1.1 Units are classed by function: cooling only, heat pump."},
		{LineNumber: 101, Content: "4.1.2 Units are classed by indoor unit type: floor, wall, ceiling."},
	}
	check := func(verdict, quote string, start int) (complianceVerdict, []string) {
		v := complianceVerdict{ActivityID: "a1", ArtifactKey: "provision/1", Verdict: verdict, Binding: "none", Summary: "s",
			DocumentQuote: quote, DocumentLineStart: start, DocumentLineEnd: start}
		if verdict == verdictCompliant {
			v.Binding, v.CandidateQuote = "mandatory", "Keep logs"
		}
		c := &complianceCandidate{Key: "provision/1", Text: "Keep logs for six months."}
		problems := checkComplianceVerdict("Verdict 1", &v, c, map[string]*complianceCandidate{c.Key: c}, lines)
		return v, problems
	}

	// Right text, wrong line: moved to the only line that holds it.
	v, problems := check(verdictUnqualified, "Units are classed by indoor unit type", 90)
	if len(problems) != 0 || v.DocumentLineStart != 101 || v.DocumentLineEnd != 101 || v.DocumentQuote == "" {
		t.Errorf("relocate: problems=%v lines=%d-%d quote=%q", problems, v.DocumentLineStart, v.DocumentLineEnd, v.DocumentQuote)
	}
	// Text that is on no line (two lines run together): removed.
	v, problems = check(verdictUnqualified, "4.1.1 Units are classed by indoor unit type:", 90)
	if len(problems) != 0 || v.DocumentQuote != "" || v.DocumentLineStart != 0 || v.DocumentLineEnd != 0 {
		t.Errorf("drop: problems=%v lines=%d-%d quote=%q", problems, v.DocumentLineStart, v.DocumentLineEnd, v.DocumentQuote)
	}
	// Text on more than one line is ambiguous: removed rather than guessed.
	v, problems = check(verdictCompatible, "Units are classed by", 90)
	if v.DocumentQuote != "" {
		t.Errorf("ambiguous quote kept at lines %d-%d (problems %v)", v.DocumentLineStart, v.DocumentLineEnd, problems)
	}
	// A strong verdict still needs a quote that matches its lines.
	_, problems = check(verdictCompliant, "4.1.1 Units are classed by indoor unit type:", 100)
	if len(problems) != 1 || !strings.Contains(problems[0], "document_quote does not match lines 100-100") {
		t.Errorf("strong verdict: problems = %v", problems)
	}
}

// When an answer's only problem is a missing pair, its verdicts are kept and a follow-up request
// asks for just the missing pair; the correction model is not called (ChenWeb#136).
func TestComplianceJudgementAsksOnlyForMissingPairs(t *testing.T) {
	rig := newComplianceTestRig(t, nil, func(searchengine.Request) []searchengine.Result {
		return []searchengine.Result{
			complianceResult("provision", "2_prv_1", 2, "Keep logs for six months."),
			complianceResult("provision", "2_prv_2", 2, "Keep logs in a locked room."),
		}
	})
	judgements := 0
	rig.primary.answer = func(stage, input string) (map[string]any, error) {
		if stage == "detect" {
			return map[string]any{"activities": []any{}}, nil
		}
		ans := judgeAll(input, nil)
		if stage == "judgement" {
			judgements++
			if vs := ans["verdicts"].([]any); judgements == 1 && len(vs) == 2 {
				ans["verdicts"] = vs[:1] // the first answer leaves out the second pair
			}
		}
		return ans, nil
	}
	rig.corr.answer = func(stage, input string) (map[string]any, error) {
		return judgeAll(strings.SplitN(input, "\n\nProblems:", 2)[0], nil), nil
	}
	rig.store.rows = []complianceArtifactRow{{Kind: "provision", RowID: 1, ArtifactID: "7_prv_1", Label: "logs", LineStart: 1, LineEnd: 1, DupKey: "l"}}
	fs, err := rig.r.processChunk(context.Background(), 7, 1, complianceTestCfg, complianceChunk(1, "Logs are kept for six months in a locked room."))
	if err != nil {
		t.Fatal(err)
	}
	judge := rig.primary.calls("judgement")
	if len(judge) != 2 {
		t.Fatalf("judgement calls = %d, want 2 (the batch, then the missing pair)", len(judge))
	}
	if !strings.Contains(judge[1], `"candidate_keys":["provision/2_prv_2"]`) || strings.Contains(judge[1], `"provision/2_prv_1"`) {
		t.Errorf("follow-up request should hold only the missing pair:\n%s", judge[1])
	}
	if corr := rig.corr.calls("judgement"); len(corr) != 0 {
		t.Errorf("correction calls = %d, want 0", len(corr))
	}
	if f, ok := findingOfType(fs, "compliance_assessment"); !ok || f.ErrorMsg != "" {
		t.Fatalf("findings = %+v", fs)
	}
}

// A missing pair whose candidate is also listed under another activity says so (ChenWeb#136).
func TestComplianceMissingSharedPairMessage(t *testing.T) {
	s := &complianceUnitState{pool: map[string]*complianceCandidate{"provision/1": {Key: "provision/1", Text: "Keep logs."}}}
	parsed := map[string]any{"verdicts": []any{
		map[string]any{"activity_id": "a1", "artifact_key": "provision/1", "verdict": "unqualified", "summary": "s"},
	}}
	_, err := checkComplianceJudgement(parsed, s, []string{"a1\x00provision/1", "a2\x00provision/1"}, nil)
	if err == nil || !strings.Contains(err.Error(), "Activity a2, candidate provision/1: no verdict; provision/1 is also listed under activity a1, and each activity needs its own verdict") {
		t.Errorf("err = %v", err)
	}
}

// A group of activities on overlapping lines is judged together, but each activity gets its own
// finding with only its own candidates, verdicts and errors.
func TestComplianceGroupWritesOneFindingPerActivity(t *testing.T) {
	r := &complianceReviewer{client: &complianceFakeModel{}, logger: loggerutil.CreateDefaultLogger("TEST_COMPLIANCE")}
	members := []*complianceMember{
		{ID: "a1", Kind: "metric", Label: "电源电压", LineStart: 108, LineEnd: 108, ArtifactID: "818_mtc_1"},
		{ID: "a2", Kind: "metric", Label: "额定频率", LineStart: 108, LineEnd: 108, ArtifactID: "818_mtc_2"},
		{ID: "a3", Kind: "provision", Label: "电源要求", LineStart: 107, LineEnd: 108, ArtifactID: "818_prv_1"},
	}
	s := &complianceUnitState{
		unit:   &complianceUnit{Members: members, LineStart: 107, LineEnd: 108},
		pool:   map[string]*complianceCandidate{"metric/9": {Key: "metric/9", Text: "50 Hz"}, "provision/8": {Key: "provision/8", Text: "220 V"}},
		models: map[string]string{"judgement": "m"},
		kept:   map[string][]string{"a1": {"provision/8"}, "a2": {"metric/9"}},
		relevance: []complianceRelevanceDecision{
			{ActivityID: "a1", ArtifactKey: "provision/8", Kept: true}, {ActivityID: "a2", ArtifactKey: "metric/9", Kept: true},
		},
		verdicts: []complianceVerdict{
			{ActivityID: "a1", ArtifactKey: "provision/8", Verdict: verdictNotCompliant},
			{ActivityID: "a2", ArtifactKey: "metric/9", Verdict: verdictCompliant},
		},
		traces: []complianceRetrievalTrace{{ActivityID: "a1", Purpose: "activity"}, {ActivityID: "a2", Purpose: "activity"}, {ActivityID: "a3", Purpose: "activity"}},
	}
	s.failFor("a3", "电源要求: search failed")
	fs := r.unitFindings(s, ReviewerConfig{ModelName: "m"})
	if len(fs) != 3 {
		t.Fatalf("findings = %d, want one per activity", len(fs))
	}
	want := []struct{ title, typ, sev, artifact, loc string }{
		{"Compliance assessment: 电源电压", "compliance_assessment", "medium", "818_mtc_1", "108-108"},
		{"Compliance assessment: 额定频率", "compliance_assessment", "info", "818_mtc_2", "108-108"},
		{"Compliance review incomplete: 电源要求", "compliance_incomplete", "info", "818_prv_1", "107-108"},
	}
	for i, w := range want {
		f := fs[i]
		if f.Title != w.title || f.FindingType != w.typ || f.Severity != w.sev || f.ArtifactID != w.artifact || f.Location != w.loc {
			t.Errorf("finding %d = %q %s %s %s %s, want %+v", i, f.Title, f.FindingType, f.Severity, f.ArtifactID, f.Location, w)
		}
		acts := f.Compliance.Activities
		if len(acts) != 1 || acts[0].Label != members[i].Label || len(acts[0].Searches) != 1 {
			t.Fatalf("finding %d activities = %+v", i, acts)
		}
		if i < 2 && (len(acts[0].Candidates) != 1 || acts[0].Candidates[0].Status != candidateJudged) {
			t.Errorf("finding %d candidates = %+v", i, acts[0].Candidates)
		}
	}
	if fs[0].ErrorMsg != "" || fs[1].ErrorMsg != "" || !strings.Contains(fs[2].ErrorMsg, "search failed") {
		t.Errorf("errors = %q / %q / %q; want only the provision's", fs[0].ErrorMsg, fs[1].ErrorMsg, fs[2].ErrorMsg)
	}
}

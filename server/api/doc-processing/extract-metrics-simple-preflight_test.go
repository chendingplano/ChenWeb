package docprocessing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	llmclients "github.com/chendingplano/shared/go/api/llm"
)

func preflightInputLines(t *testing.T, input string) []lineForLLM {
	t.Helper()
	var envelope struct {
		Lines json.RawMessage `json:"lines"`
	}
	if strings.HasPrefix(input, "{") {
		if err := json.Unmarshal([]byte(input), &envelope); err != nil {
			t.Fatal(err)
		}
		input = string(envelope.Lines)
	}
	var lines []lineForLLM
	if err := json.Unmarshal([]byte(input), &lines); err == nil {
		return lines
	}
	var compact [][]any
	if err := json.Unmarshal([]byte(input), &compact); err != nil {
		t.Fatal(err)
	}
	for _, row := range compact[1:] {
		lines = append(lines, lineForLLM{Flag: row[0].(string), LineNumber: int(row[1].(float64)), Content: row[4].(string)})
	}
	return lines
}

func preflightTable(rows int) string {
	var b strings.Builder
	b.WriteString(`<table><tr><td>材料</td><td>长度 mm</td><td>宽度 mm</td><td>高度 mm</td></tr>`)
	for i := 1; i <= rows; i++ {
		fmt.Fprintf(&b, `<tr><td>材料%d</td><td>%d</td><td>%d</td><td>%d</td></tr>`, i, i, i+10, i+20)
	}
	b.WriteString(`</table>`)
	return b.String()
}

func TestSimplePreflightSplitsBeforeFirstCall(t *testing.T) {
	for _, version := range []string{"v1", "v2"} {
		t.Run(version, func(t *testing.T) {
			seen := map[string]int{}
			ext := &simpleMetricsExtractor{respond: func(_ int, in llmclients.JSONExtractionInput) (map[string]any, error) {
				var rows []any
				count := 0
				for _, line := range preflightInputLines(t, in.InputText) {
					if line.Flag != "n" || line.LineNumber != 20 {
						continue
					}
					if !strings.Contains(line.Content, "20#h0:") {
						t.Error("table header lost")
					}
					for _, row := range strings.Split(line.Content, "\n") {
						id, _, _ := strings.Cut(row, ":")
						if !strings.HasPrefix(id, "20#r") {
							continue
						}
						seen[id]++
						count++
						rows = append(rows, map[string]any{"n": id, "s": "材料", "v": "1", "l": []any{"20"}, "t": []any{id}})
					}
				}
				if count == 6 {
					t.Error("the full dense table was sent before splitting")
				}
				if !strings.Contains(in.InputText, "表1") || !strings.Contains(in.InputText, "ambient condition") {
					t.Error("caption/prose context lost")
				}
				return map[string]any{"lang": "zh", "m": rows}, nil
			}}
			p := makeTestSimpleMetricsProcessor(ext, &fakeMetricsStore{}, nil)
			p.RelationPromptRef = "prompt-extract-metric-simple-" + version + ".md"
			p.RelationModelCfg.MaxOutputTokens = 1500
			chunk := Chunk{SeqNo: 2, Lines: []MarkedLine{simpleLine("o", 18, "paragraph", "ambient condition"), simpleLine("n", 19, "table-caption", "表1"), simpleLine("n", 20, "table", preflightTable(6))}}
			res, err := p.extractSimpleChunk(context.Background(), 813, chunk, "document", 1)
			if err != nil {
				t.Fatal(err)
			}
			if len(ext.inputs) <= 1 || len(res.rows) != 6 {
				t.Fatalf("calls=%d rows=%d", len(ext.inputs), len(res.rows))
			}
			for i := 1; i <= 6; i++ {
				if seen[fmt.Sprintf("20#r%d", i)] != 1 {
					t.Fatalf("row ownership=%v", seen)
				}
			}
			for i, row := range res.rows {
				if row["candidate_id"] != fmt.Sprintf("2_%d", i+1) {
					t.Errorf("candidate_id=%v", row["candidate_id"])
				}
				if !strings.Contains(asString(row["threshold_or_target"]), "材料") {
					t.Error("source expansion lost original table")
				}
			}
		})
	}
}

func TestSimplePreflightSmallChunkUnchanged(t *testing.T) {
	chunk := Chunk{SeqNo: 1, Lines: []MarkedLine{simpleLine("n", 20, "table", preflightTable(2))}}
	ext := &simpleMetricsExtractor{respond: func(_ int, in llmclients.JSONExtractionInput) (map[string]any, error) {
		if in.InputText != canonicalChunkInputText(chunk.Lines, "") {
			t.Error("small chunk changed")
		}
		return map[string]any{"m": []any{}}, nil
	}}
	p := makeTestSimpleMetricsProcessor(ext, &fakeMetricsStore{}, nil)
	p.RelationModelCfg.MaxOutputTokens = 100000
	if _, err := p.extractSimpleChunk(context.Background(), 813, chunk, "", 1); err != nil {
		t.Fatal(err)
	}
	if len(ext.inputs) != 1 {
		t.Fatalf("calls=%d", len(ext.inputs))
	}
}

func TestSimplePreflightTruncationSplitsSingleTableLine(t *testing.T) {
	ext := &simpleMetricsExtractor{respond: func(n int, _ llmclients.JSONExtractionInput) (map[string]any, error) {
		if n == 1 {
			return nil, fmt.Errorf("wrapped: %w", llmclients.ErrStructuredOutputTruncated)
		}
		return map[string]any{"m": []any{}}, nil
	}}
	p := makeTestSimpleMetricsProcessor(ext, &fakeMetricsStore{}, nil)
	p.RelationModelCfg.MaxOutputTokens = 100000
	_, err := p.extractSimpleChunk(context.Background(), 813, Chunk{SeqNo: 1, Lines: []MarkedLine{simpleLine("n", 20, "table", preflightTable(4))}}, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(ext.inputs) != 3 {
		t.Fatalf("calls=%d, want initial call and two row groups", len(ext.inputs))
	}
}

func TestSimplePreflightCancellationDiscardsSiblings(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ext := &simpleMetricsExtractor{respond: func(_ int, _ llmclients.JSONExtractionInput) (map[string]any, error) {
		cancel()
		return map[string]any{"m": []any{map[string]any{"n": "length", "v": "1", "l": []any{"20"}, "t": []any{"20#r1"}}}}, nil
	}}
	p := makeTestSimpleMetricsProcessor(ext, &fakeMetricsStore{}, nil)
	p.RelationModelCfg.MaxOutputTokens = 1500
	res, err := p.extractSimpleChunk(ctx, 813, Chunk{SeqNo: 1, Lines: []MarkedLine{simpleLine("n", 20, "table", preflightTable(6))}}, "", 1)
	if !errors.Is(err, context.Canceled) || !res.empty() {
		t.Fatalf("result=%+v err=%v", res, err)
	}
	if len(ext.inputs) != 1 {
		t.Fatalf("calls=%d after cancellation", len(ext.inputs))
	}
}

func TestSimplePreflightPreservesMergedCellsNotesAndRowOwnership(t *testing.T) {
	table := `<table><tr><th>材料</th><th>长度 mm</th><th>宽度 mm</th></tr>` +
		`<tr><td rowspan="2">共用材料</td><td>1</td><td>11</td></tr>` +
		`<tr><td>2</td><td>12</td></tr><tr><td>另一材料</td><td>3</td><td>13</td></tr>` +
		`<tr><td colspan="3">注：最大温度为100 ℃。</td></tr></table>`
	chunk := Chunk{SeqNo: 3, Lines: []MarkedLine{simpleLine("n", 20, "table", table)}}
	normal := map[string]int{}
	contextNotes := 0
	ext := &simpleMetricsExtractor{respond: func(_ int, in llmclients.JSONExtractionInput) (map[string]any, error) {
		for _, line := range preflightInputLines(t, in.InputText) {
			if line.Flag == "o" && strings.Contains(line.Content, "20#r4:") {
				contextNotes++
			}
			if line.Flag != "n" {
				continue
			}
			for _, row := range strings.Split(line.Content, "\n") {
				id, _, _ := strings.Cut(row, ":")
				if strings.HasPrefix(id, "20#r") {
					normal[id]++
				}
				if id == "20#r2" && !strings.Contains(row, "共用材料") {
					t.Error("rowspan label lost")
				}
			}
		}
		// Deliberately return all rows, including context-only rows, every time.
		var metrics, excluded []any
		for i := 1; i <= 4; i++ {
			ref := fmt.Sprintf("20#r%d", i)
			metrics = append(metrics, map[string]any{"n": ref, "s": "材料", "v": "1", "l": []any{"20"}, "t": []any{ref}})
			excluded = append(excluded, map[string]any{"n": ref, "r": "term_definition", "l": []any{"20"}, "t": []any{ref}})
		}
		return map[string]any{"m": metrics, "x": excluded}, nil
	}}
	p := makeTestSimpleMetricsProcessor(ext, &fakeMetricsStore{}, nil)
	p.RelationModelCfg.MaxOutputTokens = 1400
	res, err := p.extractSimpleChunk(context.Background(), 813, chunk, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.rows) != 4 || len(res.dropped) != 4 || contextNotes == 0 {
		t.Fatalf("metrics=%d excluded=%d contextNotes=%d", len(res.rows), len(res.dropped), contextNotes)
	}
	for i := 1; i <= 4; i++ {
		if normal[fmt.Sprintf("20#r%d", i)] != 1 {
			t.Fatalf("normal rows=%v", normal)
		}
	}
	if !strings.Contains(asString(res.rows[1]["threshold_or_target"]), "20#r2: 共用材料") {
		t.Errorf("source=%v", res.rows[1]["threshold_or_target"])
	}
	if chunk.Lines[0].Line.Content != table || chunk.Lines[0].Mark != "n" {
		t.Fatal("original source mutated")
	}
}

func TestSimplePreflightMissingOrInvalidCitationFailsAtomically(t *testing.T) {
	for _, kind := range []string{"missing", "invalid"} {
		t.Run(kind, func(t *testing.T) {
			ext := &simpleMetricsExtractor{respond: func(n int, _ llmclients.JSONExtractionInput) (map[string]any, error) {
				row := map[string]any{"n": "length", "v": "1", "l": []any{"20"}, "t": []any{"20#r1"}}
				key := "m"
				if n == 2 {
					if kind == "invalid" {
						row["t"] = []any{"20#r999"}
					} else {
						delete(row, "t")
					}
				}
				payload := map[string]any{"m": []any{}}
				payload[key] = []any{row}
				return payload, nil
			}}
			p := makeTestSimpleMetricsProcessor(ext, &fakeMetricsStore{}, nil)
			p.RelationModelCfg.MaxOutputTokens = 1500
			res, err := p.extractSimpleChunk(context.Background(), 813, Chunk{SeqNo: 1, Lines: []MarkedLine{simpleLine("n", 20, "table", preflightTable(3))}}, "", 1)
			if err == nil || !res.empty() || len(ext.inputs) != 2 {
				t.Fatalf("result=%+v error=%v calls=%d", res, err, len(ext.inputs))
			}
		})
	}
}

func TestSimplePreflightBoundedTruncationAndIndivisibleLine(t *testing.T) {
	for _, tc := range []struct{ rows, calls int }{{1, 1}, {32, 4}} {
		ext := &simpleMetricsExtractor{respond: func(_ int, _ llmclients.JSONExtractionInput) (map[string]any, error) {
			return nil, llmclients.ErrLLMResponseTruncated
		}}
		p := makeTestSimpleMetricsProcessor(ext, &fakeMetricsStore{}, nil)
		p.RelationModelCfg.MaxOutputTokens = 1000000
		res, err := p.extractSimpleChunk(context.Background(), 813, Chunk{SeqNo: 1, Lines: []MarkedLine{simpleLine("n", 20, "table", preflightTable(tc.rows))}}, "", 1)
		if !errors.Is(err, llmclients.ErrLLMResponseTruncated) || !res.empty() || len(ext.inputs) != tc.calls {
			t.Fatalf("rows=%d result=%+v err=%v calls=%d", tc.rows, res, err, len(ext.inputs))
		}
	}
}

func TestSimplePreflightBudgetsAndCountsActualCalls(t *testing.T) {
	work := newMetricSimpleWork([]MarkedLine{simpleLine("n", 20, "table", preflightTable(30))})
	for _, limit := range []int{0, 2000, 100000} {
		parts, budget := work.plan(limit)
		if limit > 0 && budget != limit/2 {
			t.Errorf("budget=%d limit=%d", budget, limit)
		}
		if limit == 0 && budget != 2048 {
			t.Errorf("unconfigured cap budget=%d", budget)
		}
		for _, part := range parts {
			if len(part.units) > 1 && part.estimate() > budget {
				t.Errorf("estimate=%d budget=%d", part.estimate(), budget)
			}
		}
	}
	if estimateMetricSimpleOutput("1 2 3 4", "long column header") <= estimateMetricSimpleOutput("1", "x") {
		t.Error("width/density and labels ignored")
	}
	ext := &simpleMetricsExtractor{respond: func(n int, _ llmclients.JSONExtractionInput) (map[string]any, error) {
		if n == 1 {
			return nil, llmclients.ErrLLMResponseTruncated
		}
		return map[string]any{"m": []any{}}, nil
	}}
	p := makeTestSimpleMetricsProcessor(ext, &fakeMetricsStore{}, nil)
	p.RelationModelCfg.MaxOutputTokens = 100000
	p.simpleWarmupWait = 0
	res, err := p.extractMetricsSimple(context.Background(), 813, []Chunk{{SeqNo: 1, Lines: work.source}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.LLMCallCount != 3 {
		t.Errorf("calls=%d, want failed parent plus successful halves", res.LLMCallCount)
	}
}

func TestSimplePreflightKeepsSectionOrderAndQualifyingCitations(t *testing.T) {
	table := `<table><tr><th>项目</th><th>值</th></tr>` +
		`<tr><td colspan="2">分类 A；试验温度20 ℃</td></tr><tr><td>长度</td><td>1</td></tr>` +
		`<tr><td colspan="2">分类 B；试验温度30 ℃</td></tr><tr><td>长度</td><td>2</td></tr></table>`
	work := newMetricSimpleWork([]MarkedLine{simpleLine("o", 10, "table", preflightTable(1)), simpleLine("n", 20, "table", table)})
	var selected metricSimpleUnit
	for _, unit := range work.units {
		if unit.rowID == "r2" {
			selected = unit
		}
	}
	s := metricSimpleSelection{work, []metricSimpleUnit{selected}}
	input := markedLinesToJSON(s.lines())
	if !(strings.Index(input, "20#r1:") < strings.Index(input, "20#r2:") && strings.Index(input, "20#r2:") < strings.Index(input, "20#r3:")) {
		t.Errorf("section order lost: %s", input)
	}
	for _, refs := range [][]any{{"20#r1", "20#r2"}, {"10#r1", "20#r2"}} {
		accept, err := s.accepts(map[string]any{"t": refs}, []string{"20"})
		if !accept || err != nil {
			t.Errorf("refs=%v accept=%t err=%v", refs, accept, err)
		}
	}
	if !newSimpleChunkLines(s.sourceLines(s.lines())).hasNormalLine([]string{"20"}) {
		t.Fatal("trailing overlap note hid the normal segment")
	}
}

func TestSimplePreflightRecoversAfterOverlapTableCitationRetries(t *testing.T) {
	contextTable := `<table><tr><th>Item</th><th>Value</th></tr>` +
		`<tr><td>Context-only limit</td><td>900</td></tr>` +
		`<tr><td colspan="2">Note: testing is at room temperature.</td></tr></table>`
	work := newMetricSimpleWork([]MarkedLine{
		simpleLine("o", 256, "table", contextTable),
		simpleLine("o", 257, "table", preflightTable(1)),
		simpleLine("o", 258, "paragraph", "test conditions"),
		simpleLine("n", 259, "table", preflightTable(2)),
	})
	selection := metricSimpleSelection{work, work.units[:1]}
	var mu sync.Mutex
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) == 0 {
			t.Errorf("invalid request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		message := request.Messages[len(request.Messages)-1].Content
		input, _, _ := strings.Cut(message, "\n\nRetry instructions:")
		mu.Lock()
		requests = append(requests, input)
		mu.Unlock()
		refs := []string{"259#r1", "256#r2", "257#r1"}
		value := "1"
		// Mirror the production error: cite an overlap data row as the metric
		// evidence while claiming the selected table in the source line field.
		if strings.Contains(input, "Context-only limit") {
			refs = []string{"256#r1"}
			value = "900"
		}
		payload, _ := json.Marshal(map[string]any{"lang": "en", "m": []any{
			map[string]any{"n": "length", "s": "material", "v": value, "l": []string{"259"}, "t": refs},
		}})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{
			map[string]any{"message": map[string]any{"content": string(payload)}},
		}})
	}))
	defer server.Close()
	client := &llmclients.OpenAIJSONClient{BaseURL: server.URL, APIKey: "test-key", HTTPClient: server.Client()}
	p := makeTestSimpleMetricsProcessor(client, &fakeMetricsStore{}, nil)
	p.RelationPromptRef = "prompt-extract-metric-simple-v2.md"
	chunk := Chunk{SeqNo: 37, Lines: work.source}
	res, err := p.extractSimpleSelection(context.Background(), 440, chunk, selection, "", 1, 0, "_s5")
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 4 || res.calls != 2 || len(res.rows) != 1 || res.rows[0]["metric_value"] != "1" {
		t.Fatalf("requests=%d result=%+v", len(requests), res)
	}
	for _, input := range requests[:3] {
		if !strings.Contains(input, "Context-only limit") {
			t.Fatal("full overlap context lost during ordinary retries")
		}
	}
	for _, text := range []string{"256#h0:", "256#r2:", "257#r1:", "test conditions", "259#r1:"} {
		if !strings.Contains(requests[3], text) {
			t.Errorf("recovery request lost %q", text)
		}
	}
	if strings.Contains(requests[3], "256#r1:") || strings.Contains(requests[3], "259#r2:") {
		t.Fatal("recovery request includes data outside its scope")
	}
	refs := res.rows[0]["source_table_rows"].([]TableRowRef)
	if len(refs) != 3 {
		t.Errorf("qualifying citations lost: %v", refs)
	}
}

func TestSimplePreflightDropsOverlapValuesOnlyForAccountedNonQuantitativeNote(t *testing.T) {
	for _, tc := range []struct {
		name, note                   string
		includeSetAside, wantSuccess bool
	}{
		{"accounted note", "注1:破折号表示不适用。", true, true},
		{"unaccounted note", "注1:破折号表示不适用。", false, false},
		{"numeric note", "注1:限值为5。", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work := newMetricSimpleWork([]MarkedLine{
				simpleLine("o", 10, "table", `<table><tr><th>item</th><th>value</th></tr><tr><td>other</td><td>9</td></tr></table>`),
				simpleLine("n", 20, "table", `<table><tr><th>item</th><th>value</th></tr><tr><td>owned</td><td>3</td></tr><tr><td colspan="2">`+tc.note+`</td></tr></table>`),
			})
			var unit metricSimpleUnit
			for _, u := range work.units {
				if u.rowID == "r2" {
					unit = u
				}
			}
			selection := metricSimpleSelection{work: work, units: []metricSimpleUnit{unit}}
			setAside := []any{}
			if tc.includeSetAside {
				setAside = append(setAside, map[string]any{"n": "note", "l": []any{"20"}, "t": []any{"20#r2"}, "r": "term_definition"})
			}
			payload := map[string]any{"lang": "zh", "m": []any{map[string]any{"n": "other", "v": "9", "l": []any{"20"}, "t": []any{"10#r1"}}}, "x": setAside}
			idx := newSimpleChunkLines(selection.sourceLines(selection.lines()))
			if err := selection.checkCitations(payload, idx); (err == nil) != tc.wantSuccess {
				t.Fatalf("structured check error=%v", err)
			}
			if len(payload["m"].([]any)) != 1 {
				t.Fatal("structured check mutated the response")
			}
			ext := &simpleMetricsExtractor{respond: func(_ int, _ llmclients.JSONExtractionInput) (map[string]any, error) { return payload, nil }}
			p := makeTestSimpleMetricsProcessor(ext, &fakeMetricsStore{}, nil)
			res, err := p.callSimpleChunkSelection(context.Background(), 1, Chunk{SeqNo: 1, Lines: work.source}, selection.lines(), "", 1, "", &selection)
			if (err == nil) != tc.wantSuccess {
				t.Fatalf("result=%+v error=%v", res, err)
			}
			if tc.wantSuccess && (len(res.rows) != 0 || len(res.dropped) != 1) {
				t.Fatalf("result=%+v", res)
			}
		})
	}
}

// Record 383, chunk 229 (ChenWeb#29): in a split table segment the model cited only a
// header row for an item (a set-aside then; set-asides are now owned by the table's first
// segment, see TestSimplePreflightSetAsideAboutTableHeaderHasOneOwner, so a metric is used here). The row-citation check ran after the structured call
// returned, so the whole segment failed without a retry. It must run as CheckParsed: the
// primary is retried with text naming the item, and the segment's rows are kept.
func TestSimplePreflightRetriesPrimaryOnHeaderOnlyCitation(t *testing.T) {
	var (
		mu     sync.Mutex
		bodies []string
		bad    = true
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(body, &req); err != nil || len(req.Messages) == 0 {
			t.Errorf("request: %v", err)
			return
		}
		input, _, retry := strings.Cut(req.Messages[len(req.Messages)-1].Content, "\n\nRetry instructions:")
		mu.Lock()
		bodies = append(bodies, string(body))
		addBad := bad && !retry
		bad = bad && retry // only the first segment's first answer cites the header alone
		mu.Unlock()
		var metrics []any
		for _, line := range preflightInputLines(t, input) {
			if line.Flag != "n" || line.LineNumber != 20 {
				continue
			}
			for _, row := range strings.Split(line.Content, "\n") {
				if id, _, _ := strings.Cut(row, ":"); strings.HasPrefix(id, "20#r") {
					metrics = append(metrics, map[string]any{"n": id, "s": "材料", "v": "1", "l": []any{"20"}, "t": []any{id}})
				}
			}
		}
		payload := map[string]any{"lang": "zh", "m": metrics}
		if addBad {
			metrics = append(metrics, map[string]any{"n": "尺寸档位", "s": "材料", "v": "1", "l": []any{"20"}, "t": []any{"20#h0"}})
			payload["m"] = metrics
		}
		content, _ := json.Marshal(payload)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": string(content)}}}})
	}))
	defer srv.Close()

	client := &llmclients.OpenAIJSONClient{BaseURL: srv.URL, APIKey: "test-key", HTTPClient: srv.Client()}
	p := makeTestSimpleMetricsProcessor(client, &fakeMetricsStore{}, nil)
	p.RelationModelCfg.MaxOutputTokens = 1500
	chunk := Chunk{SeqNo: 229, Lines: []MarkedLine{simpleLine("n", 20, "table", preflightTable(6))}}
	res, err := p.extractSimpleChunk(context.Background(), 383, chunk, "", 1)
	if err != nil {
		t.Fatalf("extractSimpleChunk: %v", err)
	}
	if len(res.rows) != 6 {
		t.Fatalf("rows=%d, want all 6 rows kept after the retry", len(res.rows))
	}
	retries := 0
	for _, b := range bodies {
		if strings.Contains(b, "Retry instructions:") {
			retries++
			if !strings.Contains(b, "尺寸档位") || !strings.Contains(b, "20#h0") {
				t.Errorf("retry request does not name the item and its citation: %s", b)
			}
		}
	}
	if retries != 1 {
		t.Fatalf("retries=%d of %d requests, want exactly one", retries, len(bodies))
	}
}

func TestSimplePreflightRetainsExplicitRowCitationsInLineField(t *testing.T) {
	// Production record 468 put precise citations in l and omitted t.
	row := map[string]any{
		"n": "教育培训总分", "s": "饮料制造企业", "v": "48", "u": "分",
		"k": "requirement", "r": "exact", "l": []any{"916#r1", "916#r2"},
	}
	work := newMetricSimpleWork([]MarkedLine{simpleLine("n", 916, "table", preflightTable(4))})
	first := metricSimpleSelection{work, work.units[:2]}
	second := metricSimpleSelection{work, work.units[2:]}
	spans := normalizeSourceLineSpans(row["l"])
	if owned, err := first.accepts(row, spans); err != nil || !owned {
		t.Fatalf("first segment owns the cited rows: owned=%t error=%v", owned, err)
	}
	if owned, err := second.accepts(row, spans); err != nil || owned {
		t.Fatalf("second segment must omit the same rows: owned=%t error=%v", owned, err)
	}

	expanded := expandSimpleMetricRow(row, newSimpleChunkLines(work.source))
	refs, _ := expanded["source_table_rows"].([]TableRowRef)
	if len(refs) != 1 || refs[0].Line != 916 || strings.Join(refs[0].Rows, ",") != "r1,r2" {
		t.Fatalf("expected both explicit source rows in the normalized metric, got %+v", refs)
	}

	row["t"] = []any{"916#r999"}
	if _, err := first.accepts(row, spans); err == nil {
		t.Fatal("explicit invalid t must fail even when l has usable row citations")
	}
}

// Prod record 419, chunk 263: set-aside items about a table's own header or column range
// ("表C.1温度列范围") cite header rows or no row. They have no data row to own them, so
// retries can never fix them. The segment holding the table's first unit keeps the item;
// the others drop it, so it is recorded once. Metrics keep the strict data-row rule.
func TestSimplePreflightSetAsideAboutTableHeaderHasOneOwner(t *testing.T) {
	work := newMetricSimpleWork([]MarkedLine{simpleLine("n", 20, "table", preflightTable(4))})
	first := metricSimpleSelection{work, work.units[:2]}
	second := metricSimpleSelection{work, work.units[2:]}
	for name, item := range map[string]map[string]any{
		"no t":        {"n": "表C.1温度列范围", "r": "term_definition", "l": []any{"20"}},
		"header only": {"n": "表C.1温度列范围", "r": "term_definition", "l": []any{"20"}, "t": []any{"20#h0"}},
	} {
		payload := func(s metricSimpleSelection) error {
			return s.checkCitations(map[string]any{"x": []any{item}}, newSimpleChunkLines(s.lines()))
		}
		if err := payload(first); err != nil {
			t.Errorf("%s: first segment: %v", name, err)
		}
		if err := payload(second); err != nil {
			t.Errorf("%s: second segment: %v", name, err)
		}
		if ok, err := first.acceptsSetAside(item, []string{"20"}); !ok || err != nil {
			t.Errorf("%s: owner accept=%t err=%v", name, ok, err)
		}
		if ok, err := second.acceptsSetAside(item, []string{"20"}); ok || err != nil {
			t.Errorf("%s: non-owner accept=%t err=%v", name, ok, err)
		}
	}
	metric := map[string]any{"n": "x", "v": "1", "l": []any{"20"}, "t": []any{"20#h0"}}
	if _, err := first.accepts(metric, []string{"20"}); err == nil {
		t.Error("a metric citing only a header must still be rejected")
	}
}

func TestSimplePreflightGivesMergedMetricParagraphOneOwner(t *testing.T) {
	html := `<table><tr><td>Item</td><td colspan="3">Quoted requirements</td><td>Location</td></tr>
<tr><td rowspan="2"></td><td colspan="3">Keep 2 exits; for a small room keep 1 exit and limit occupancy to 20 people.</td><td></td></tr>
<tr><td>Size</td><td>Class</td><td>Distance</td><td>Section 5</td></tr>
<tr><td>Example</td><td>Medium</td><td>A</td><td>30</td><td>Section 6</td></tr></table>`
	work := newMetricSimpleWork([]MarkedLine{simpleLine("n", 20, "table", html)})
	citation := map[string]any{"t": []any{"20#h1"}}
	owner := metricSimpleSelection{work: work, units: work.units[:1]}
	other := metricSimpleSelection{work: work, units: work.units[1:]}
	if owned, err := owner.accepts(citation, []string{"20"}); err != nil || !owned {
		t.Fatalf("first fragment should own the paragraph, got %t, %v", owned, err)
	}
	if owned, err := other.accepts(citation, []string{"20"}); err != nil || owned {
		t.Fatalf("later fragment should recognize the citation without owning it, got %t, %v", owned, err)
	}
	for _, line := range other.lines() {
		if line.Mark == "n" && strings.Contains(line.Line.Content, "20#h1:") {
			t.Fatal("later fragment shows the paragraph as normal input")
		}
	}
	context := buildTableMetricContext(newTableLineIndex([]Line{{LineNo: 20, LineType: "table", Content: html}}), map[string]any{
		"source_line_spans": []string{"20"}, "source_table_rows": simpleMetricRowRefs(citation),
		"metric_name": "occupancy", "metric_value": "20", "unit": "people",
	})
	if len(context.Refs) != 1 || !containsString(context.Refs[0].Rows, "h1") || !strings.Contains(context.Context, "20 people") {
		t.Fatalf("saved context must retain the paragraph citation: %+v", context)
	}
}

func TestSimplePreflightQuantitativeHeaderOwnership(t *testing.T) {
	lines := []MarkedLine{simpleLine("n", 20, "table", `<table><tr><td rowspan="4"></td><td>Post</td><td>3.00</td></tr><tr><td>Beam</td><td>2.00</td></tr><tr><td>Floor</td><td>1.50</td></tr><tr><td>Roof</td><td>1.00</td></tr><tr><td>Wall</td><td>0.50</td></tr></table>`)}
	work := newMetricSimpleWork(lines)
	for _, id := range []string{"h0", "h1", "h2"} {
		raw := map[string]any{"n": "rating", "v": "2.00", "l": []any{"20"}, "t": []any{"20#" + id}}
		owners := 0
		for _, unit := range work.units {
			accept, err := (metricSimpleSelection{work, []metricSimpleUnit{unit}}).accepts(raw, []string{"20"})
			if err != nil {
				t.Fatalf("%s rejected: %v", id, err)
			}
			if accept {
				owners++
			}
		}
		if owners != 1 {
			t.Fatalf("%s has %d owners", id, owners)
		}
	}
}

func TestSimplePreflightOpeningQuantitativeParagraphOwnership(t *testing.T) {
	lines := []MarkedLine{simpleLine("n", 20, "table", `<table><tr><td rowspan="5"></td><td colspan="2">Air supply shall be 30 m3/h; use 40 m3/h for clean rooms.</td></tr><tr><td>Season</td><td>Temperature</td></tr><tr><td>Winter</td><td>20~24</td></tr><tr><td>Summer</td><td>25~28</td></tr><tr><td>Other</td><td>10~15</td></tr></table>`)}
	work := newMetricSimpleWork(lines)
	raw := map[string]any{"n": "Air supply", "v": "30", "l": []any{"20"}, "t": []any{"20#h0"}}
	owners := 0
	for _, unit := range work.units {
		accept, err := (metricSimpleSelection{work, []metricSimpleUnit{unit}}).accepts(raw, []string{"20"})
		if err != nil {
			t.Fatal(err)
		}
		if accept {
			owners++
		}
	}
	if owners != 1 {
		t.Fatalf("opening paragraph has %d owners", owners)
	}
}

func TestSimplePreflightInfersUniqueParagraphQuantity(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		rows := `<tr><td colspan="2">Output shall be 120 kW; use at most 20% for larger units.</td></tr>`
		if duplicate {
			rows += rows
		}
		work := newMetricSimpleWork([]MarkedLine{simpleLine("n", 20, "table", `<table><tr><td>Name</td><td>Value</td></tr><tr><td>A</td><td>10</td></tr>`+rows+`</table>`)})
		raw := map[string]any{"n": "Output", "v": "120", "u": "kW", "l": []any{"20"}}
		owners := 0
		for _, unit := range work.units {
			accept, err := (metricSimpleSelection{work, []metricSimpleUnit{unit}}).accepts(raw, []string{"20"})
			if duplicate {
				if err == nil {
					t.Fatal("ambiguous paragraph was accepted")
				}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			if accept {
				owners++
			}
		}
		if !duplicate && owners != 1 {
			t.Fatalf("got %d owners", owners)
		}
	}
}

func TestSimplePreflightInfersPercentParagraph(t *testing.T) {
	work := newMetricSimpleWork([]MarkedLine{simpleLine("n", 20, "table", `<table><tr><td>Name</td><td>Value</td></tr><tr><td>A</td><td>10</td></tr><tr><td colspan="2">Use 120 kW; larger units shall use at most 20%.</td></tr></table>`)})
	raw := map[string]any{"v": "20%", "u": "%", "l": []any{"20"}}
	owners := 0
	for _, unit := range work.units {
		yes, err := (metricSimpleSelection{work, []metricSimpleUnit{unit}}).accepts(raw, []string{"20"})
		if err != nil {
			t.Fatal(err)
		}
		if yes {
			owners++
		}
	}
	if owners != 1 {
		t.Fatalf("got %d owners", owners)
	}
}

func TestSimplePreflightCheckDoesNotChangePayload(t *testing.T) {
	work := newMetricSimpleWork([]MarkedLine{simpleLine("n", 20, "table", `<table><tr><td>Name</td><td>Value</td></tr><tr><td>A</td><td>10</td></tr><tr><td colspan="2">Use 120 kW; larger units use at most 20%.</td></tr></table>`)})
	raw := map[string]any{"n": "Output", "v": "120", "u": "kW", "l": []any{"20"}}
	payload := map[string]any{"m": []any{raw}}
	before, _ := json.Marshal(payload)
	selection := metricSimpleSelection{work, work.units[:1]}
	if err := selection.checkCitations(payload, newSimpleChunkLines(work.source)); err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(payload)
	if string(before) != string(after) {
		t.Fatal("CheckParsed changed the model response")
	}
}

func TestSimpleCitationCheckDoesNotSkipOmittedLines(t *testing.T) {
	work := newMetricSimpleWork([]MarkedLine{simpleLine("n", 20, "table", `<table><tr><th>Item</th><th>Value</th></tr><tr><td>device</td><td>7 W</td></tr><tr><td>other</td><td>9 W</td></tr></table>`)})
	selection := metricSimpleSelection{work: work, units: work.units[:1]}
	idx := newSimpleChunkLines(work.source)
	for _, key := range []string{"m", "x"} {
		row := map[string]any{"n": "power", "v": "7", "u": "W", "t": []any{"20#r0"}, "r": "no_value"}
		before, _ := json.Marshal(row)
		err := selection.checkCitations(map[string]any{key: []any{row}}, idx)
		if err == nil {
			t.Fatalf("%s bypassed validation without l", key)
		}
		if !strings.Contains(err.Error(), "20#r1") || !strings.Contains(err.Error(), "source") {
			t.Errorf("missing actionable labels: %v", err)
		}
		after, _ := json.Marshal(row)
		if string(before) != string(after) {
			t.Fatal("validation mutated response")
		}
	}
	row := map[string]any{"n": "power", "v": "7", "u": "W", "t": []any{"20#r1"}}
	if err := selection.checkCitations(map[string]any{"m": []any{row}}, idx); err != nil {
		t.Fatal(err)
	}
	got := expandSimpleMetricRow(row, idx)
	if fmt.Sprint(got["source_line_spans"]) != "[20]" {
		t.Fatalf("valid table-only citation lost: %#v", got["source_line_spans"])
	}
}

func TestSimpleMissingLineCitationGetsCorrectedBySamePrimary(t *testing.T) {
	work := newMetricSimpleWork([]MarkedLine{simpleLine("n", 20, "table", `<table><tr><th>Item</th><th>Value</th></tr><tr><td>device</td><td>7 W</td></tr><tr><td>other</td><td>9 W</td></tr></table>`)})
	selection := metricSimpleSelection{work: work, units: work.units[:1]}
	contract := metricsSimpleExtractionContract()
	contract.CheckParsed = func(p map[string]any) error { return selection.checkCitations(p, newSimpleChunkLines(work.source)) }
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model    string
			Messages []struct{ Content string }
		}
		json.NewDecoder(r.Body).Decode(&req)
		if req.Model != "primary-model" {
			t.Errorf("changed model: %s", req.Model)
		}
		answer := `{"m":[{"n":"power","v":"7","u":"W","t":["20#r0"]}]}`
		if requests > 0 {
			text := req.Messages[len(req.Messages)-1].Content
			if !strings.Contains(text, "20#r1") || !strings.Contains(text, "20#r0") || !strings.Contains(text, "include its table line in l") {
				t.Errorf("missing targeted correction: %s", text)
			}
			answer = `{"m":[{"n":"power","v":"7","u":"W","t":["20#r1"]}]}`
		}
		requests++
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": answer}}}})
	}))
	defer srv.Close()
	client := &llmclients.OpenAIJSONClient{BaseURL: srv.URL, HTTPClient: srv.Client()}
	result, err := client.ExtractStructuredJSON(context.Background(), llmclients.JSONExtractionInput{ModelName: "primary-model", PromptText: "extract", InputText: "input", UserID: "test-user"}, contract)
	if err != nil || requests != 2 || result == nil {
		t.Fatalf("requests=%d err=%v result=%v", requests, err, result)
	}
}

func TestSimpleCitationsAcceptRedundantProseLine(t *testing.T) {
	for _, typ := range []string{"paragraph", "table-footnote"} {
		t.Run(typ, func(t *testing.T) {
			lines := []MarkedLine{simpleLine("n", 74, typ, "Sample part mass must be at least 12 kg.")}
			work := newMetricSimpleWork(lines)
			sel := metricSimpleSelection{work: work, units: work.units}
			raw := map[string]any{"n": "mass", "s": "sample part", "v": "12", "u": "kg", "r": "lower_bound", "k": "requirement", "l": []any{"74"}, "t": []any{"74"}}
			payload := map[string]any{"m": []any{raw}}
			if err := sel.checkCitations(payload, newSimpleChunkLines(lines)); err != nil {
				t.Fatal(err)
			}
			row := expandSimpleMetricRow(raw, newSimpleChunkLines(lines))
			if len(tableRowRefsFromValue(row["source_table_rows"])) != 0 {
				t.Fatal("invented table provenance")
			}
			if got := simpleMetricLineSpans(raw); len(got) != 1 || got[0] != "74" {
				t.Fatalf("lost prose source: %v", got)
			}
			for _, bad := range []string{"75", "74#r1"} {
				raw["t"] = []any{bad}
				if err := sel.checkCitations(payload, newSimpleChunkLines(lines)); err == nil {
					t.Fatalf("accepted %s", bad)
				}
			}
		})
	}
	lines := []MarkedLine{simpleLine("n", 74, "table", `<table><tr><th>mass kg</th></tr><tr><td>12</td></tr></table>`)}
	work := newMetricSimpleWork(lines)
	sel := metricSimpleSelection{work: work, units: work.units}
	if err := sel.checkCitations(map[string]any{"m": []any{map[string]any{"l": []any{"74"}, "t": []any{"74"}}}}, newSimpleChunkLines(lines)); err == nil {
		t.Fatal("accepted table number without row")
	}
}

func TestDropCopiedOverlapMetricsKeepsAssignedResults(t *testing.T) {
	lines := []MarkedLine{simpleLine("o", 20, "table", "20#h0: name | value\n20#r1: old | 900"), simpleLine("n", 21, "table", "21#h0: name | value\n21#r1: new | 12"), simpleLine("n", 22, "paragraph", "Support the old quantity.")}
	idx := newSimpleChunkLines(lines)
	payload := wireMap(t, `{"m":[{"n":"old","v":"900","l":["21"],"t":["20#r1"]},{"n":"new","v":"12","l":["21"],"t":["21#r1"]}]}`)
	before, _ := json.Marshal(payload)
	fixed := dropCopiedOverlapMetrics(payload, idx)
	if got := len(fixed["m"].([]any)); got != 1 {
		t.Fatalf("kept %d, want assigned metric only", got)
	}
	after, _ := json.Marshal(payload)
	if string(before) != string(after) {
		t.Fatal("mutated captured response")
	}
	only := map[string]any{"m": payload["m"].([]any)[:1]}
	if len(dropCopiedOverlapMetrics(only, idx)["m"].([]any)) != 1 {
		t.Fatal("suppressed needed correction")
	}
	raw := payload["m"].([]any)[0].(map[string]any)
	for _, label := range []string{"20#r99", "21#r1"} {
		raw["t"] = []any{label}
		if len(dropCopiedOverlapMetrics(payload, idx)["m"].([]any)) != 2 {
			t.Fatalf("discarded %s", label)
		}
	}
	raw["t"] = []any{"20#r1"}
	raw["l"] = []any{"22"}
	if len(dropCopiedOverlapMetrics(payload, idx)["m"].([]any)) != 2 {
		t.Fatal("discarded normal prose evidence")
	}
}

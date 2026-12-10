package docprocessing

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTableMetricHeaderEscapedPercent(t *testing.T) {
	lines := []Line{{LineNo: 10, LineType: "table", Content: `<table><tr><td>Pressure drift</td><td> $\leqslant \pm 2\%$ </td></tr><tr><td>Other</td><td>3</td></tr></table>`}}
	m := map[string]any{"metric_name": "Pressure drift", "metric_value": "±2", "metric_unit": "%", "source_line_spans": []string{"10"}, "source_table_rows": []TableRowRef{{Line: 10, Rows: []string{"h0"}}}}
	r := buildTableMetricContext(newTableLineIndex(lines), m)
	if len(r.Refs) != 1 || strings.Join(r.Refs[0].Cells, ",") != "h0:c2" || !strings.Contains(r.Context, `\%`) {
		t.Fatalf("escaped percent not matched with original evidence: %+v", r)
	}
}

func TestTableMetricHeaderValueWithSeparateUnit(t *testing.T) {
	for _, tc := range []struct{ name, unit, first, second, want string }{
		{"Wastewater", "m3/item", "≤3.2", "≤3.6", "h0:c3"},
		{"Wrong name", "m3/item", "≤3.2", "≤3.6", ""},
		{"Wastewater", "kg/item", "≤3.2", "≤3.6", ""},
		{"Wastewater", "m3/item", "≤3.2", "≤3.2", ""},
	} {
		html := `<table><tr><td>Wastewater</td><td>m3/item</td><td>` + tc.first + `</td><td>` + tc.second + `</td></tr></table>`
		grid, err := ParseTableGrid(html)
		if err != nil {
			t.Fatal(err)
		}
		cells, _ := tableMetricHeaderQuantity(grid.Headers[0], map[string]any{"metric_name": tc.name, "metric_value": "3.2", "metric_unit": tc.unit})
		if strings.Join(cells, ",") != tc.want {
			t.Fatalf("%+v: cells=%v", tc, cells)
		}
	}
}

func TestTableMetricHeaderSplitLabelAndAttachedUnit(t *testing.T) {
	grid, err := ParseTableGrid(`<table><tr><td>durability/grade</td><td>fade</td><td>≥4</td></tr></table>`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, unit, want string }{
		{"durabilityfade", "grade", "h0:c3"},
		{"durabilitystain", "grade", ""},
		{"durabilityfade", "percent", ""},
	} {
		cells, _ := tableMetricHeaderQuantity(grid.Headers[0], map[string]any{"metric_name": tc.name, "metric_value": "4", "metric_unit": tc.unit})
		if strings.Join(cells, ",") != tc.want {
			t.Fatalf("%+v: cells=%v", tc, cells)
		}
	}
}

func TestTableMetricHeaderCombinedNameValue(t *testing.T) {
	for _, tc := range []struct{ html, name, value, want string }{
		{`<table><tr><td>部件数 3 组件 2~4</td></tr></table>`, "部件数", "3", "h0:c1"},
		{`<table><tr><td>部件数 3 组件 2~4</td></tr></table>`, "组件数", "2~4", "h0:c1"},
		{`<table><tr><td>杂质含量 $\leqslant 0.2$</td></tr></table>`, "杂质含量", "0.2", "h0:c1"},
		{`<table><tr><td>部件数 30</td></tr></table>`, "部件数", "3", ""},
		{`<table><tr><td>部件数 3</td><td>部件数 3</td></tr></table>`, "部件数", "3", ""},
	} {
		grid, err := ParseTableGrid(tc.html)
		if err != nil {
			t.Fatal(err)
		}
		cells, _ := tableMetricHeaderQuantity(grid.Headers[0], map[string]any{"metric_name": tc.name, "metric_value": tc.value})
		if strings.Join(cells, ",") != tc.want {
			t.Fatalf("%+v: cells=%v", tc, cells)
		}
	}
}

func TestSingleRowTableKeepsAmbiguousValueAtRowLevel(t *testing.T) {
	lines := []Line{{LineNo: 10, LineType: "table", Content: `<table><tr><td>range A</td><td>≤10</td><td>≤10</td></tr></table>`}}
	idx := newTableLineIndex(lines)
	metric := map[string]any{"metric_name": "screen result", "metric_value": "10", "metric_unit": "%", "source_line_spans": []string{"10"}, "source_table_rows": []TableRowRef{{Line: 10, Rows: []string{"h0"}}}}
	r := buildTableMetricContext(idx, metric)
	if len(r.Refs) != 1 || strings.Join(r.Refs[0].Rows, ",") != "h0" || len(r.Refs[0].Cells) != 0 || r.Context == "" {
		t.Fatalf("expected row only: %+v", r)
	}
	metric["metric_value"] = "1"
	if r := buildTableMetricContext(idx, metric); r.Context != "" {
		t.Fatalf("numeric prefix matched: %+v", r)
	}
}

func TestHeaderNumericPairWithFootnoteMarker(t *testing.T) {
	for _, tc := range []struct{ html, value, want string }{
		{`<table><tr><td> $1.2/2.4^a$ </td><td> $4.8/9.6^a$ </td></tr></table>`, "1.2/2.4", "h0:c1"},
		{`<table><tr><td> $1.2/2.4^a$ </td><td> $1.2/2.4^b$ </td></tr></table>`, "1.2/2.4", ""},
		{`<table><tr><td> $1.2/2.40^a$ </td></tr></table>`, "1.2/2.4", ""},
	} {
		grid, err := ParseTableGrid(tc.html)
		if err != nil {
			t.Fatal(err)
		}
		cells, _ := tableMetricHeaderQuantity(grid.Headers[0], map[string]any{"metric_value": tc.value, "metric_unit": "kg/t"})
		if strings.Join(cells, ",") != tc.want {
			t.Fatalf("%+v: cells=%v", tc, cells)
		}
	}
}

func TestCitedMonthlyInspectionPeriod(t *testing.T) {
	lines := []Line{{LineNo: 9, LineType: "table-caption", Content: "维护检查周期"}, {LineNo: 10, LineType: "table", Content: `<table><tr><td>装置功能</td><td>月</td></tr><tr><td>其他功能</td><td>月</td></tr></table>`}}
	metric := map[string]any{"metric_name": "装置功能检查周期", "metric_value": "1", "metric_unit": "次/月", "source_line_spans": []string{"10"}, "source_table_rows": []TableRowRef{{Line: 10, Rows: []string{"h0"}}}}
	r := buildTableMetricContext(newTableLineIndex(lines), metric)
	if len(r.Refs) != 1 || strings.Join(r.Refs[0].Cells, ",") != "h0:c2" {
		t.Fatalf("monthly period: %+v", r)
	}
	lines[0].Content = "维护记录"
	if r := buildTableMetricContext(newTableLineIndex(lines), metric); len(r.Refs) > 0 && strings.Join(r.Refs[0].Cells, ",") == "h0:c2" {
		t.Fatalf("caption does not establish period: %+v", r)
	}
}

// record416Lines mirrors record 416 lines 113–117: prose, caption, image, table, heading.
func record416Lines() []Line {
	return []Line{
		{LineNo: 113, PageNo: 6, LineType: "paragraph", Content: "易腐垃圾及其他垃圾的主要处理模式见表1。"},
		{LineNo: 114, PageNo: 6, LineType: "table-caption", Content: "表1 易腐垃圾及其他垃圾主要处理模式"},
		{LineNo: 115, PageNo: 6, LineType: "table-image", Content: "images/b1af.jpg"},
		{LineNo: 116, PageNo: 6, LineType: "table", Content: record416Table1},
		{LineNo: 117, PageNo: 7, LineType: "heading-2", Content: "9.3 易腐垃圾处理管理要求"},
	}
}

func TestBuildTableMetricContext_Record416SpecificEnergy(t *testing.T) {
	idx := newTableLineIndex(record416Lines())
	m := map[string]any{
		"metric_id":         "416_mtc_31",
		"metric_name":       "比能耗",
		"source_line_spans": []any{"116"},
		"context":           "表1 易腐垃圾及其他垃圾主要处理模式 易腐垃圾-机器成肥",
	}
	res := buildTableMetricContext(idx, m)
	if res.Outcome != tableRowsFromEvidence {
		t.Fatalf("outcome = %q, want evidence", res.Outcome)
	}
	want := "表1 易腐垃圾及其他垃圾主要处理模式\n[r1] 序号: 1 | 垃圾类型: 易腐垃圾 | 处理模式: 机器成肥 | 技术要求: 采用机械成肥设备，经破碎预处理、好氧堆肥发酵和除杂，处理易腐垃圾。设备应明确主体工艺、比能耗、发酵周期等运行技术参数以及菌种来源要求，堆肥发酵过程符合CJJ 52无害化要求。 | 适用范围: 人口密度高，有机肥需求量较大的农村地区。"
	if res.Context != want {
		t.Fatalf("context =\n%s\nwant\n%s", res.Context, want)
	}
	if len(res.Refs) != 1 || res.Refs[0].Line != 116 || strings.Join(res.Refs[0].Rows, ",") != "r1" || len(res.Refs[0].RowHash["r1"]) != 12 {
		t.Fatalf("refs = %+v", res.Refs)
	}
	for _, other := range []string{"太阳能辅助堆肥", "厌氧产沼发酵", "卫生填埋"} {
		if strings.Contains(res.Context, other) {
			t.Errorf("stored context contains neighbor row text %q", other)
		}
	}
}

func TestBuildTableMetricContext_EvidenceTieIsNotAWinner(t *testing.T) {
	// "易腐垃圾" appears in r1, r2 and r3 — not a single winner. The table has 5 data
	// rows, so it falls through to the whole table.
	idx := newTableLineIndex(record416Lines())
	res := buildTableMetricContext(idx, map[string]any{"metric_name": "易腐垃圾", "source_line_spans": []any{"116"}})
	if res.Outcome != tableRowsWholeTable || len(res.Refs[0].Rows) != 5 {
		t.Fatalf("outcome=%q refs=%+v, want whole_table with 5 rows", res.Outcome, res.Refs)
	}
}

func TestBuildTableMetricContext_Record404CombinedRowAndColumnName(t *testing.T) {
	const table = `<table><tr><td>试验参数</td><td>平均变动幅度</td><td>最大变动幅度</td></tr><tr><td>空气干球温度</td><td>±0.3°C</td><td>±0.5°C</td></tr><tr><td>空气湿球温度</td><td>±0.3°C</td><td>±0.5°C</td></tr><tr><td>热源侧流体进出口温度/给水进水温度</td><td>±0.3°C</td><td>±0.5°C</td></tr><tr><td>蒸汽压力</td><td>±1.5%</td><td>±3%</td></tr><tr><td>热源侧流体流量/使用侧蒸汽流量</td><td>±5%</td><td>±5%</td></tr></table>`
	grid, err := ParseTableGrid(table)
	if err != nil {
		t.Fatal(err)
	}
	broad := TableRowRef{Line: 214, RowHash: map[string]string{}}
	for _, row := range grid.Rows {
		broad.Rows = append(broad.Rows, row.ID)
		broad.RowHash[row.ID] = row.Hash
	}
	for _, tc := range []struct {
		name, html, value string
		refs              []TableRowRef
		want              string
	}{
		{name: "omitted citation", html: table, value: "±0.3", want: "r2:c2"},
		{name: "saved whole-table citation", html: table, value: "±0.3", refs: []TableRowRef{broad}, want: "r2:c2"},
		{name: "disagreeing value", html: table, value: "±0.5"},
		{name: "wrong unit", html: table, value: "±0.3%"},
		{name: "ambiguous cell", html: strings.Replace(table, "空气干球温度", "空气湿球温度", 1), value: "±0.3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx := newTableLineIndex([]Line{{LineNo: 214, PageNo: 15, LineType: "table", Content: tc.html}})
			metric := map[string]any{
				"metric_name": "空气湿球温度平均变动幅度", "metric_value": tc.value, "metric_unit": "°C",
				"source_line_spans": []string{"214"}, "source_table_rows": tc.refs,
			}
			res := buildTableMetricContext(idx, metric)
			if len(res.Refs) != 1 || strings.Join(res.Refs[0].Cells, ",") != tc.want {
				t.Fatalf("outcome=%s refs=%+v, want cell %q", res.Outcome, res.Refs, tc.want)
			}
			if tc.want != "" && (res.Outcome != tableRowsFromEvidence || strings.Join(res.Refs[0].Rows, ",") != "r2" || res.Refs[0].RowHash["r2"] != "b2149d425984") {
				t.Fatalf("outcome=%s refs=%+v, want evidence at row r2 with its hash", res.Outcome, res.Refs)
			}
			metric["source_table_rows"] = res.Refs
			if replay := buildTableMetricContext(idx, metric); len(replay.Refs) != 1 || strings.Join(replay.Refs[0].Cells, ",") != tc.want || replay.Context != res.Context {
				t.Fatalf("replay changed citation or context: %+v", replay)
			}
		})
	}
}

func TestBuildTableMetricContext_LLMRowsUsedWhenEvidenceMissing(t *testing.T) {
	idx := newTableLineIndex(record416Lines())
	m := map[string]any{
		"metric_name":       "处理能力", // not in any cell
		"source_line_spans": []any{"116"},
		"source_table_rows": tableRowRefsFromValue([]any{"116#r3", "116#r9"}),
	}
	res := buildTableMetricContext(idx, m)
	if res.Outcome != tableRowsFromLLM || strings.Join(res.Refs[0].Rows, ",") != "r3" {
		t.Fatalf("outcome=%q refs=%+v, want llm_rows [r3] (r9 dropped)", res.Outcome, res.Refs)
	}
}

func TestBuildTableMetricContext_CitedFullWidthHeaderNote(t *testing.T) {
	const table = `<table><tr><td colspan="2">测量按GB/T 4980-2025进行,基准声功率: $1\times 10^{-12}\mathrm{W}$</td></tr><tr><td>项目</td><td>测量工况</td></tr><tr><td>转速</td><td></td></tr></table>`
	idx := newTableLineIndex([]Line{{LineNo: 452, PageNo: 29, LineType: "table", Content: table}})
	metric := map[string]any{
		"metric_name":       "基准声功率",
		"metric_value":      "1×10^-12",
		"metric_unit":       "W",
		"source_line_spans": []string{"452"},
		"source_table_rows": []TableRowRef{{Line: 452, Rows: []string{"h0"}}},
	}
	res := buildTableMetricContext(idx, metric)
	if len(res.Refs) != 1 || strings.Join(res.Refs[0].Rows, ",") != "h0" ||
		!strings.Contains(res.Context, "基准声功率") {
		t.Fatalf("cited note lost: %+v", res)
	}
	metric["metric_name"] = "排气压力"
	res = buildTableMetricContext(idx, metric)
	if len(res.Refs) != 1 || strings.Join(res.Refs[0].Rows, ",") != "r1" {
		t.Fatalf("unrelated note selected: %+v", res)
	}
}

func TestBuildTableMetricContext_StoredRefsWinWhenHashMatches(t *testing.T) {
	idx := newTableLineIndex(record416Lines())
	g, _ := ParseTableGrid(record416Table1)
	r4, _ := g.Row("r4")
	m := map[string]any{
		"metric_name":       "比能耗", // evidence would pick r1
		"source_line_spans": []any{"116"},
		"source_table_rows": []TableRowRef{{Line: 116, Rows: []string{"r4"}, RowHash: map[string]string{"r4": r4.Hash}}},
	}
	if res := buildTableMetricContext(idx, m); res.Outcome != tableRowsFromStoredRefs || res.Refs[0].Rows[0] != "r4" {
		t.Fatalf("got %+v, want stored r4", res)
	}
	// A stale hash is ignored and evidence decides.
	m["source_table_rows"] = []TableRowRef{{Line: 116, Rows: []string{"r4"}, RowHash: map[string]string{"r4": "000000000000"}}}
	if res := buildTableMetricContext(idx, m); res.Outcome != tableRowsFromEvidence || res.Refs[0].Rows[0] != "r1" {
		t.Fatalf("stale hash: got %+v, want evidence r1", res)
	}
}

func TestBuildTableMetricContext_StoredRefFollowsHashWhenRowIDMoved(t *testing.T) {
	// Before rowspan headers were recognised, record 753 表2's SC1 row was r2. Its
	// hash still names the SC1 row, which is now r1; the ID r2 now names SC2.
	table := `<table><tr><td rowspan="2">标准工况条件</td><td>tAl</td><td>Δt1</td><td>Δtsub</td></tr>` +
		`<tr><td>°C</td><td>K</td><td>K</td></tr>` +
		`<tr><td>SC1</td><td>25</td><td>15</td><td>≤3</td></tr>` +
		`<tr><td>SC2</td><td>25</td><td>10</td><td>≤3</td></tr></table>`
	idx := newTableLineIndex([]Line{{LineNo: 176, PageNo: 12, LineType: "table", Content: table}})
	m := map[string]any{
		"metric_name":       "空气进口温度 tAl", // not in any cell; value 25 ties SC1/SC2
		"metric_value":      "25",
		"source_line_spans": []any{"176"},
		"source_table_rows": []TableRowRef{{Line: 176, Rows: []string{"r2"}, RowHash: map[string]string{"r2": tableRowHash([]string{"SC1", "25", "15", "≤3"})}}},
	}
	if res := buildTableMetricContext(idx, m); res.Outcome != tableRowsFromStoredRefs || strings.Join(res.Refs[0].Rows, ",") != "r1" {
		t.Fatalf("got outcome=%q refs=%+v, want stored_refs [r1]", res.Outcome, res.Refs)
	}
}

func TestBuildTableMetricContext_UnmatchedLargeTableKeepsLLMContext(t *testing.T) {
	var b strings.Builder
	b.WriteString("<table><tr><td>项目</td><td>值</td></tr>")
	for i := 0; i < 8; i++ {
		b.WriteString("<tr><td>项</td><td>1</td></tr>")
	}
	b.WriteString("</table>")
	lines := []Line{{LineNo: 5, LineType: "table", Content: b.String()}}
	metrics := []map[string]any{{"metric_name": "温度", "source_line_spans": []any{"5"}, "context": "LLM text"}}
	counts := applyTableMetricContexts(lines, metrics, nil, 1)
	if counts[tableRowsUnmatched] != 1 || metrics[0]["context"] != "LLM text" || metrics[0]["source_table_rows"] != nil {
		t.Fatalf("counts=%v metric=%v", counts, metrics[0])
	}
}

func TestBuildTableMetricContext_LengthCaps(t *testing.T) {
	long := strings.Repeat("长", 600)
	h := "<table><tr><td>a</td><td>b</td></tr><tr><td>温度</td><td>" + long + "</td></tr></table>"
	idx := newTableLineIndex([]Line{{LineNo: 3, LineType: "table", Content: h}})
	res := buildTableMetricContext(idx, map[string]any{"metric_name": "温度", "source_line_spans": []any{"3"}})
	if !strings.HasSuffix(res.Context, "…") || utf8.RuneCountInString(res.Context) > tableContextMaxTotalRunes {
		t.Fatalf("context not capped: %d runes", utf8.RuneCountInString(res.Context))
	}
	if strings.Contains(res.Context, strings.Repeat("长", tableContextMaxCellRunes)) {
		t.Fatal("cell not capped at 400 runes")
	}
}

func TestApplyTableMetricContexts_NonTableMetricUntouched(t *testing.T) {
	metrics := []map[string]any{{"metric_name": "比能耗", "source_line_spans": []any{"113"}, "context": "prose"}}
	counts := applyTableMetricContexts(record416Lines(), metrics, nil, 416)
	if len(counts) != 0 || metrics[0]["context"] != "prose" {
		t.Fatalf("counts=%v metric=%v", counts, metrics[0])
	}
}

func TestApplyTableMetricContexts_ProseAndTableKeepsLLMContextFirst(t *testing.T) {
	metrics := []map[string]any{{"metric_name": "比能耗", "source_line_spans": []any{"113:116"}, "context": "见表1"}}
	applyTableMetricContexts(record416Lines(), metrics, nil, 416)
	ctx := asString(metrics[0]["context"])
	if !strings.HasPrefix(ctx, "见表1\n表1 易腐垃圾") || metrics[0]["metric_context"] != ctx {
		t.Fatalf("context = %q", ctx)
	}
}

func TestTableRowRefs_ParseMergeAndSQL(t *testing.T) {
	refs := tableRowRefsFromValue([]any{"116#r3", "116#r1", "bad", "116#x1", "90#h0", "116#r1"})
	bs, _ := json.Marshal(refs)
	if string(bs) != `[{"line":90,"rows":["h0"]},{"line":116,"rows":["r1","r3"]}]` {
		t.Fatalf("refs = %s", bs)
	}
	if sourceTableRowsSQLValue(nil) != nil || sourceTableRowsSQLValue([]any{}) != nil {
		t.Fatal("empty refs must bind NULL")
	}
	stored := parseTableRowRefs(`[{"line":116,"rows":["r1"],"row_hash":{"r1":"abc"}}]`)
	merged := mergeTableRowRefs(append(stored, tableRowRefsFromValue([]any{"116#r2"})...))
	if len(merged) != 1 || strings.Join(merged[0].Rows, ",") != "r1,r2" || merged[0].RowHash["r1"] != "abc" {
		t.Fatalf("merged = %+v", merged)
	}
}

func TestMergeStaticMetric_UnionsTableRows(t *testing.T) {
	existing := map[string]any{"metric_id": "1_mtc_1", "source_table_rows": []TableRowRef{{Line: 116, Rows: []string{"r1"}}}}
	cand := map[string]any{"source_table_rows": []TableRowRef{{Line: 116, Rows: []string{"r2"}}}}
	merged := mergeStaticMetric(existing, cand)
	refs := tableRowRefsFromValue(merged["source_table_rows"])
	if len(refs) != 1 || strings.Join(refs[0].Rows, ",") != "r1,r2" {
		t.Fatalf("refs = %+v", refs)
	}
}

func TestBuildTableContextWindow_EdgeAndMiddle(t *testing.T) {
	refs := []TableRowRef{{Line: 116, Rows: []string{"r1"}}}
	w, ok := BuildTableContextWindow(116, record416Table1, "表1", refs, TableContextRadius)
	if !ok {
		t.Fatal("window not built")
	}
	var ids []string
	for _, r := range w.Rows {
		ids = append(ids, r.ID)
	}
	if strings.Join(ids, ",") != "h0,r1,r2" || !w.Rows[1].Matched || w.Rows[2].Matched || !w.Rows[0].Header {
		t.Fatalf("edge window rows = %v %+v", ids, w.Rows)
	}
	w, _ = BuildTableContextWindow(116, record416Table1, "", []TableRowRef{{Line: 116, Rows: []string{"r3"}}}, 1)
	ids = ids[:0]
	for _, r := range w.Rows {
		ids = append(ids, r.ID)
	}
	if strings.Join(ids, ",") != "h0,r2,r3,r4" {
		t.Fatalf("middle window rows = %v", ids)
	}
	if !strings.Contains(w.RenderNumbered(), "116#r3 (matched): 1 | 易腐垃圾 | 厌氧产沼发酵") {
		t.Fatalf("render = %s", w.RenderNumbered())
	}
	if _, ok := BuildTableContextWindow(116, record416Table1, "", []TableRowRef{{Line: 99, Rows: []string{"r1"}}}, 1); ok {
		t.Fatal("refs for another line must not build a window")
	}
}

func TestTableMetricContext_SearchDocumentExcludesNeighborRows(t *testing.T) {
	m := map[string]any{
		"metric_id":         "416_mtc_31",
		"metric_name":       "比能耗",
		"subject":           "机器成肥设备",
		"source_line_spans": []any{"116"},
		"context":           "表1 易腐垃圾及其他垃圾主要处理模式 易腐垃圾-机器成肥",
	}
	applyTableMetricContexts(record416Lines(), []map[string]any{m}, nil, 416)
	doc := buildMetricSearchDocument(m, false)
	if !strings.Contains(doc, "人口密度高，有机肥需求量较大的农村地区。") {
		t.Fatalf("search document lacks the matched row's 适用范围: %s", doc)
	}
	for _, neighbor := range []string{"太阳能辅助堆肥", "厌氧产沼发酵", "卫生填埋", "焚烧处理"} {
		if strings.Contains(doc, neighbor) {
			t.Errorf("search document contains neighbor row text %q", neighbor)
		}
	}
}

func TestApplyTableMetricContexts_ProseAndTableIsIdempotent(t *testing.T) {
	m := map[string]any{"metric_name": "比能耗", "source_line_spans": []any{"113:116"}, "context": "见表1"}
	applyTableMetricContexts(record416Lines(), []map[string]any{m}, nil, 416)
	first := asString(m["context"])
	applyTableMetricContexts(record416Lines(), []map[string]any{m}, nil, 416)
	if asString(m["context"]) != first {
		t.Fatalf("second run changed context:\n%s\n---\n%s", first, m["context"])
	}
}

func TestTableMetricContext_MultiLineCaptionAndFullWidthRow(t *testing.T) {
	h := `<table><tr><td>模式</td><td>袖带压力</td></tr><tr><td>新生儿模式</td><td>≤5 mmHg</td></tr><tr><td colspan="2">a 测定次数没有规定</td></tr></table>`
	lines := []Line{
		{LineNo: 90, LineType: "table-caption", Content: "表 1 电子数显指示表的主要尺寸"},
		{LineNo: 91, LineType: "table-caption", Content: "单位为毫米"},
		{LineNo: 92, LineType: "table-image", Content: "images/x.jpg"},
		{LineNo: 93, LineType: "table", Content: h},
	}
	idx := newTableLineIndex(lines)
	if got := idx.caption(93); got != "表 1 电子数显指示表的主要尺寸 单位为毫米" {
		t.Fatalf("caption = %q", got)
	}
	res := buildTableMetricContext(idx, map[string]any{"metric_name": "测定次数", "source_line_spans": []any{"93"}})
	if !strings.HasSuffix(res.Context, "\n[r2] a 测定次数没有规定") {
		t.Fatalf("full-width row rendered as %q", res.Context)
	}
	g, _ := ParseTableGrid(h)
	if !strings.HasSuffix(g.RenderNumbered(93), "93#r2: a 测定次数没有规定") {
		t.Fatalf("numbered = %q", g.RenderNumbered(93))
	}
	w, _ := BuildTableContextWindow(93, h, "", []TableRowRef{{Line: 93, Rows: []string{"r2"}}}, 1)
	last := w.Rows[len(w.Rows)-1]
	if !last.FullWidth || len(last.Cells) != 1 {
		t.Fatalf("window full-width row = %+v", last)
	}
}

// record804Table mirrors record 804 table 1 (GB 9448 护目镜遮光号): the metric's column is
// 最低遮光号, the first data row is r1.
const record804Table = `<table><tr><td>焊接方法</td><td>板厚mm</td><td>焊条尺寸mm</td><td>电弧电流A</td><td>最低遮光号</td><td>推荐遮光号</td></tr>` +
	`<tr><td>手工电弧焊</td><td>—</td><td>&lt;2.5</td><td>&lt;60</td><td>7</td><td>——</td></tr>` +
	`<tr><td>手工电弧焊</td><td>—</td><td>2.5~&lt;4</td><td>60~&lt;160</td><td>8</td><td>10</td></tr></table>`

func TestBuildTableMetricContext_CitesMetricColumnCell(t *testing.T) {
	idx := newTableLineIndex([]Line{{LineNo: 123, LineType: "table", Content: record804Table}})
	m := map[string]any{
		"metric_name":       "最低遮光号",
		"source_line_spans": []any{"123"},
		"source_table_rows": tableRowRefsFromValue([]any{"123#r1"}),
	}
	res := buildTableMetricContext(idx, m)
	if len(res.Refs) != 1 || strings.Join(res.Refs[0].Rows, ",") != "r1" || strings.Join(res.Refs[0].Cells, ",") != "r1:c5" {
		t.Fatalf("refs = %+v, want row r1 narrowed to cell r1:c5", res.Refs)
	}
}

func TestBuildTableMetricContext_NoColumnMatchKeepsRowOnly(t *testing.T) {
	idx := newTableLineIndex([]Line{{LineNo: 123, LineType: "table", Content: record804Table}})
	for _, name := range []string{"处理能力", "遮光号"} { // no header / two headers contain "遮光号"
		m := map[string]any{
			"metric_name":       name,
			"source_line_spans": []any{"123"},
			"source_table_rows": tableRowRefsFromValue([]any{"123#r1"}),
		}
		res := buildTableMetricContext(idx, m)
		if len(res.Refs) != 1 || len(res.Refs[0].Cells) != 0 || strings.Join(res.Refs[0].Rows, ",") != "r1" {
			t.Fatalf("name %q: refs = %+v, want row r1 without cells", name, res.Refs)
		}
	}
}

func TestBuildTableMetricContext_Record825MultilevelMetricColumns(t *testing.T) {
	body, err := os.ReadFile("testdata/record825-table-lines.txt")
	if err != nil {
		t.Fatal(err)
	}
	lines, err := ParseInputLines(body)
	if err != nil {
		t.Fatal(err)
	}
	idx := newTableLineIndex(lines)
	for _, tc := range []struct{ name, value, cell string }{
		{"COP", "2.90", "r1:c2"},
		{"COP", "1.50", "r1:c3"},
		{"COP", "4.20", "r1:c4"}, // 825_mtc_161
		{"AHPF", "2.80", "r1:c5"},
		{"AHPF", "2.40", "r1:c6"},
		{"COP", "3.20", ""}, // repeated across rows: retain the saved row
	} {
		t.Run(tc.name+tc.value, func(t *testing.T) {
			m := map[string]any{"metric_name": tc.name, "metric_value": tc.value,
				"source_line_spans": []any{"169"},
				"source_table_rows": []TableRowRef{{Line: 169, Rows: []string{"r1"}}}}
			res := buildTableMetricContext(idx, m)
			if len(res.Refs) != 1 || strings.Join(res.Refs[0].Rows, ",") != "r1" || strings.Join(res.Refs[0].Cells, ",") != tc.cell {
				t.Fatalf("refs = %+v, want r1 / %q", res.Refs, tc.cell)
			}
		})
	}
}

func TestBuildTableMetricContext_RepeatedMetricHeadersRequireUniqueValue(t *testing.T) {
	h := `<table><tr><td rowspan="2">类型</td><td colspan="2">COP</td></tr><tr><td>普通型</td><td>低温型</td></tr><tr><td>静态</td><td>3.20</td><td>3.20</td></tr></table>`
	idx := newTableLineIndex([]Line{{LineNo: 1, LineType: "table", Content: h}})
	for _, value := range []string{"3.20", "", "9.99"} {
		res := buildTableMetricContext(idx, map[string]any{"metric_name": "COP", "metric_value": value,
			"source_line_spans": []any{"1"}, "source_table_rows": []TableRowRef{{Line: 1, Rows: []string{"r1"}}}})
		if len(res.Refs) != 1 || len(res.Refs[0].Cells) != 0 {
			t.Fatalf("value %q: ambiguous columns should keep row: %+v", value, res.Refs)
		}
	}
}

func TestTableRowRefs_CellsParseAndMerge(t *testing.T) {
	refs := tableRowRefsFromValue([]any{map[string]any{
		"line": 123, "rows": []any{"r1"}, "cells": []any{"r1:c5", "r1:x9", "h0:c1"},
	}})
	if len(refs) != 1 || strings.Join(refs[0].Cells, ",") != "r1:c5" {
		t.Fatalf("refs = %+v, want only the valid data-row cell r1:c5", refs)
	}
	merged := mergeTableRowRefs(append(refs, TableRowRef{Line: 123, Rows: []string{"r1"}, Cells: []string{"r1:c5"}}))
	if len(merged) != 1 || len(merged[0].Cells) != 1 {
		t.Fatalf("merged = %+v, want one deduplicated cell", merged)
	}
}

// The count is in the full-width note, not the temperature row labelled 融霜工况.
func TestTableMetricContext_Record825DefrostFootnote(t *testing.T) {
	body, err := os.ReadFile("testdata/record825-table-lines.txt")
	if err != nil {
		t.Fatal(err)
	}
	lines, err := ParseInputLines(body)
	if err != nil {
		t.Fatal(err)
	}
	marked := make([]MarkedLine, len(lines))
	for i, l := range lines {
		marked[i] = MarkedLine{Mark: "n", Line: l}
	}
	raw := map[string]any{"n": "融霜次数", "v": "1", "u": "次", "c": "试验工况：融霜工况；运行期间", "l": []any{"157"}, "r": "lower_bound", "k": "requirement"}
	row := expandSimpleMetricRow(raw, newSimpleChunkLines(marked))
	if text := asString(row["threshold_or_target"]); !strings.Contains(text, "运行期间至少融霜1次") || strings.Contains(text, "157#r1:") {
		t.Errorf("threshold must contain the footnote without neighboring data rows: %s", text)
	}
	// Also recover already stored metrics with truncated whole-table context.
	row["source_table_rows"] = nil
	row["threshold_or_target"] = "157#h0: 试验工况 | 使用侧(热水侧)"
	res := buildTableMetricContext(newTableLineIndex(lines), row)
	if res.Outcome != tableRowsFromEvidence || len(res.Refs) != 1 || strings.Join(res.Refs[0].Rows, ",") != "r12" || !strings.Contains(res.Context, "运行期间至少融霜1次") {
		t.Fatalf("footnote not recovered: %+v", res)
	}
	if strings.Join(res.Refs[0].Cells, ",") != "r12:c1:nb" || strings.Contains(res.Context, "名义产水量") || strings.Contains(res.Context, "最低热源侧温度") {
		t.Fatalf("must cite and render note b alone: %+v", res)
	}
	// A saved whole-cell reference must also narrow without re-extraction.
	row["source_table_rows"] = res.Refs
	res = buildTableMetricContext(newTableLineIndex(lines), row)
	if strings.Join(res.Refs[0].Cells, ",") != "r12:c1:nb" {
		t.Fatalf("saved note lost: %+v", res)
	}
}

func TestTableNoteReferencesSurviveJSON(t *testing.T) {
	refs := parseTableRowRefs(`[{"line":157,"rows":["r12"],"cells":["r12:c1:nb","r12:c1:n!"],"row_hash":{"r12":"hash"}}]`)
	if len(refs) != 1 || strings.Join(refs[0].Cells, ",") != "r12:c1:nb" {
		t.Fatalf("note reference lost: %+v", refs)
	}
}

func TestTableMetricContext_Record825WetBulbValue(t *testing.T) {
	body, err := os.ReadFile("testdata/record825-table-lines.txt")
	if err != nil {
		t.Fatal(err)
	}
	lines, err := ParseInputLines(body)
	if err != nil {
		t.Fatal(err)
	}
	idx := newTableLineIndex(lines)
	g, _ := idx.grid(157)
	note, _ := g.Row("r12")
	for _, stored := range []bool{false, true} {
		m := map[string]any{
			"metric_name": "湿球温度", "metric_value": "1", "unit": "℃",
			"condition":         "试验工况：融霜工况；类型：普通型/低温型；侧：热源侧(空气侧)",
			"source_line_spans": []any{"157"},
		}
		if stored {
			m["source_table_rows"] = []TableRowRef{{Line: 157, Rows: []string{"r12"}, Cells: []string{"r12:c6"}, RowHash: map[string]string{"r12": note.Hash}}}
		}
		res := buildTableMetricContext(idx, m)
		if len(res.Refs) != 1 || strings.Join(res.Refs[0].Cells, ",") != "r7:c6" || strings.Join(res.Refs[0].Rows, ",") != "r7" {
			t.Fatalf("stored=%v: refs = %+v, want r7:c6", stored, res.Refs)
		}
		if strings.Contains(res.Context, "运行期间至少融霜1次") {
			t.Fatalf("context includes notes: %s", res.Context)
		}
	}
}

func TestTableMetricCellValueRequiresUniqueColumnValue(t *testing.T) {
	g, err := ParseTableGrid(record804Table)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, value string }{
		{"最低遮光号", ""},
		{"最低遮光号", "60"}, // occurs in another column only
		{"遮光号", "7"},    // ambiguous header
		{"不存在", "7"},
	} {
		if row, ok := matchTableMetricCellValue(g, map[string]any{"metric_name": tc.name, "metric_value": tc.value}, true); ok {
			t.Fatalf("%+v: unexpected row %+v", tc, row)
		}
	}
	g.Rows[1].Cells[4] = "7"
	if row, ok := matchTableMetricCellValue(g, map[string]any{"metric_name": "最低遮光号", "metric_value": "7"}, true); ok {
		t.Fatalf("duplicate column values must not pick a row: %+v", row)
	}
}

func TestTableMetricFootnoteRequiresCorroboration(t *testing.T) {
	for _, tc := range []struct {
		name, note, condition, value, unit string
		duplicate                          bool
	}{
		{name: "ambiguous notes", note: "运行期间至少融霜1次。", condition: "运行期间", value: "1", unit: "次", duplicate: true},
		{name: "wrong quantity", note: "运行期间至少融霜11次。", condition: "运行期间", value: "1", unit: "次"},
		{name: "missing condition", note: "运行期间至少融霜1次。", value: "1", unit: "次"},
		{name: "unrelated condition", note: "运行期间至少融霜1次。", condition: "低温环境", value: "1", unit: "次"},
		{name: "missing unit", note: "运行期间至少融霜1次。", condition: "运行期间", value: "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			note := "<tr><td colspan=\"2\">" + tc.note + "</td></tr>"
			table := "<table><tr><td>工况</td><td>温度</td></tr>" + note
			if tc.duplicate {
				table += note
			}
			g, err := ParseTableGrid(table + "</table>")
			if err != nil {
				t.Fatal(err)
			}
			if row, ok := matchTableMetricFootnote(g, map[string]any{"metric_value": tc.value, "unit": tc.unit, "condition": tc.condition}); ok {
				t.Fatalf("unexpected match: %+v", row)
			}
		})
	}
}

// Record 372, line 659 (ChenWeb#30): a key-value table names each parameter in its own
// cell. 出水温度 is also part of the label 模拟污垢修正后的出水温度 (r12) and of the formula
// note (r13), and 污垢系数 / 0.018 are in that note too, so evidence containment ties. The
// row whose cells equal the evidence must win the tie.
func TestBuildTableMetricContext_Record372KeyValueRowsTie(t *testing.T) {
	body, err := os.ReadFile("testdata/record372-table-line659.txt")
	if err != nil {
		t.Fatal(err)
	}
	lines, err := ParseInputLines(body)
	if err != nil {
		t.Fatal(err)
	}
	idx := newTableLineIndex(lines)
	// threshold_or_target as stored for 372_mtc_117 / 372_mtc_118: the LLM copied the rendered rows.
	stored := "659#h0: 参数名称 | 参数名称 | 符号 | 计算公式 | 数值 | 单位 / 659#r4: 设计输入 | 出水温度 | $T_{\\text{wl}}$ | — | 7 | °C / 659#r5: 设计输入 | 污垢系数 | $ff_{\\text{sp}}$ | — | 0.018 | m"
	for _, tc := range []struct{ name, value, threshold, row string }{
		{"出水温度", "7", stored, "r4"},     // 372_mtc_117
		{"污垢系数", "0.018", stored, "r5"}, // 372_mtc_118
		{"出水温度", "7", "", "r4"},
		{"模拟污垢修正后的出水温度", "6.81", "", "r12"},
	} {
		m := map[string]any{"metric_name": tc.name, "metric_value": tc.value, "threshold_or_target": tc.threshold,
			"source_line_spans": []any{"659"}}
		res := buildTableMetricContext(idx, m)
		if len(res.Refs) != 1 || strings.Join(res.Refs[0].Rows, ",") != tc.row || res.Outcome != tableRowsFromEvidence {
			t.Errorf("%s=%s: outcome %s refs %+v, want %s from evidence", tc.name, tc.value, res.Outcome, res.Refs, tc.row)
		}
	}
}

func TestTableMetricContext_Record422ScratchCount(t *testing.T) {
	const condition = "面积：0.1 m²"
	lines := []Line{
		{LineNo: 636, LineType: "paragraph", Content: `在 $0.1\mathrm{m}^2$ 面积内，产品表面缺陷不应超出表C.7的规定。`},
		{LineNo: 639, LineType: "table", Content: `<table><tr><th>序号</th><th>缺陷种类</th><th>允许范围</th></tr>
<tr><td>1</td><td>发纹状擦伤</td><td>不多于17处</td></tr>
<tr><td>2</td><td>轻划伤</td><td>不多于7处。仪器区内总长不超过50mm，非仪器区内总长不超过70mm</td></tr>
<tr><td>3</td><td>麻点</td><td>分散存在</td></tr></table>`},
	}
	raw := map[string]any{
		"n": "轻划伤数量", "v": "7", "u": "处", "r": "upper_bound", "c": condition,
		"l": []any{"636", "639"},
	}
	row := expandSimpleMetricRow(raw, newSimpleChunkLines([]MarkedLine{{Line: lines[0]}, {Line: lines[1]}}))
	refs := tableRowRefsFromValue(row["source_table_rows"])
	if len(refs) != 1 || refs[0].Line != 639 || strings.Join(refs[0].Rows, ",") != "r2" {
		t.Fatalf("source rows = %+v, want 639#r2", refs)
	}
	if row["condition"] != condition || !strings.Contains(asString(row["context"]), "面积内") ||
		strings.Contains(asString(row["threshold_or_target"]), "17处") {
		t.Fatalf("unexpected condition or evidence: %+v", row)
	}

	lines[1].Content = strings.Replace(lines[1].Content, "17处", "7处", 1)
	res := buildTableMetricContext(newTableLineIndex(lines), map[string]any{
		"metric_name": "轻划伤数量", "metric_value": "7", "unit": "处", "condition": condition,
		"source_line_spans": []string{"636", "639"},
	})
	if res.Outcome == tableRowsFromEvidence {
		t.Fatalf("matched an ambiguous quantity: %+v", res)
	}
}

func TestBuildTableMetricContext_Record404RepeatedValue(t *testing.T) {
	body, err := os.ReadFile("testdata/record404-table-line149.txt")
	if err != nil {
		t.Fatal(err)
	}
	lines, err := ParseInputLines(body)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, condition, wantCell string
	}{
		{"production alert", "机组类型：水源式（低温余热式）；工况类型：H3型", "r9:c4"},
		{"other row with same value", "机组类型:水源式(高温余热式); 工况类型:H4型", "r13:c4"},
		{"ambiguous", "机组类型：水源式", ""},
		{"conflicting", "机组类型：水源式（低温余热式）；工况类型：H4型", ""},
		{"wrong header", "工况类型：低温余热式；机组类型：H3型", ""},
		{"missing", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			metric := map[string]any{
				"metric_name": "性能系数", "metric_value": "1.2", "metric_unit": "kW/kW",
				"condition": tc.condition, "context": "extracted context",
				"source_line_spans": []string{"146", "149"},
			}
			counts := applyTableMetricContexts(lines, []map[string]any{metric}, nil, 404)
			refs := tableRowRefsFromValue(metric["source_table_rows"])
			if tc.wantCell == "" {
				if counts[tableRowsUnmatched] != 1 || len(refs) != 0 || metric["context"] != "extracted context" {
					t.Fatalf("want unmatched and original context, got %v, refs %+v, context %q", counts, refs, metric["context"])
				}
				return
			}
			if counts[tableRowsFromEvidence] != 1 || len(refs) != 1 ||
				refs[0].Line != 149 || strings.Join(refs[0].Cells, ",") != tc.wantCell ||
				len(refs[0].Rows) != 1 || refs[0].RowHash[refs[0].Rows[0]] == "" {
				t.Fatalf("want hashed evidence at 149#%s, got %v with refs %+v", tc.wantCell, counts, refs)
			}
		})
	}
}

func TestTableMetricContextPreservesHeaderQuantities(t *testing.T) {
	cases := []struct{ name, html, value, unit, want string }{
		{"form setting", `<table><tr><td>Test form</td><td>` + strings.Repeat("instrument ", 70) + `</td><td>settings: pressure=95 500 Pa; humidity=65%</td></tr>` + strings.Repeat(`<tr><td></td><td></td><td></td></tr>`, 7) + `</table>`, "95500", "Pa", "95 500 Pa"},
		{"header only observation", `<table><tr><td>Sample content</td><td>8.2</td><td>8.1</td></tr></table>`, "8.2", "%", "8.2"},
		{"heading tolerance", `<table><tr><td>Group</td><td>Speed $r/s$ $\pm 4r/s$</td></tr>` + strings.Repeat(`<tr><td>A</td><td>150</td></tr>`, 7) + `</table>`, "±4", "r/s", `\pm 4r/s`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			metric := map[string]any{"metric_name": "sample setting", "metric_value": tc.value, "metric_unit": tc.unit, "source_line_spans": []string{"10"}, "source_table_rows": []TableRowRef{{Line: 10, Rows: []string{"h0"}}}}
			res := buildTableMetricContext(newTableLineIndex([]Line{{LineNo: 10, LineType: "table", Content: tc.html}}), metric)
			if !strings.Contains(res.Context, tc.want) || len(res.Refs) != 1 || strings.Join(res.Refs[0].Rows, ",") != "h0" {
				t.Fatalf("header value missing: %#v", res)
			}
		})
	}
}

func TestTableMetricHeaderQuantityRequiresCompleteValue(t *testing.T) {
	row := TableRow{ID: "h0", Cells: []string{"Limit 14 Pa"}, Spans: []int{1}}
	for _, value := range []string{"4", "1"} {
		if cells, _ := tableMetricHeaderQuantity(row, map[string]any{"metric_value": value, "unit": "Pa"}); len(cells) > 0 {
			t.Fatalf("partial number %q matched", value)
		}
	}
}

func TestTableMetricContextUsesExplicitContinuation(t *testing.T) {
	for _, tc := range []struct {
		name, middle, value, row string
		want                     bool
	}{
		{"next page", "table-image", "25", "r1", true},
		{"intervening prose", "paragraph", "25", "r1", false},
		{"wrong value", "table-image", "99", "r1", false},
		{"missing row", "table-image", "25", "r9", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := []Line{{LineNo: 10, LineType: "table", Content: `<table><tr><td>Name</td><td>Distance</td></tr></table>`}, {LineNo: 11, LineType: tc.middle, Content: "continued"}, {LineNo: 12, LineType: "table", Content: `<table><tr><td>Name</td><td>Distance</td></tr><tr><td>Room A</td><td>25</td></tr></table>`}}
			metric := map[string]any{"source_line_spans": []string{"10"}, "source_table_rows": []TableRowRef{{Line: 12, Rows: []string{tc.row}}}, "metric_value": tc.value, "metric_name": "Distance"}
			res := buildTableMetricContext(newTableLineIndex(lines), metric)
			if tc.want {
				if len(res.Refs) != 1 || res.Refs[0].Line != 12 || res.Refs[0].RowHash["r1"] == "" || !containsString(normalizeSourceLineSpans(metric["source_line_spans"]), "12") {
					t.Fatalf("%+v, %+v", res, metric)
				}
			} else if len(res.Refs) > 0 {
				t.Fatalf("unsupported continuation accepted: %+v", res)
			}
		})
	}
}

func TestTableHeaderQuantityMatchesEveryCollectionMember(t *testing.T) {
	grid, _ := ParseTableGrid(`<table><tr><td>Power</td><td>40</td><td>55</td><td>75</td></tr></table>`)
	for _, kind := range []string{"alternatives", "required_points"} {
		metric := map[string]any{"metric_value": "40、55、75", "value_structure": map[string]any{"kind": kind, "values": []string{"40", "55", "75"}}}
		cells, _ := tableMetricHeaderQuantity(grid.Headers[0], metric)
		if strings.Join(cells, ",") != "h0:c2,h0:c3,h0:c4" {
			t.Fatalf("%s: %v", kind, cells)
		}
		metric["value_structure"] = map[string]any{"kind": kind, "values": []string{"40", "550"}}
		if cells, _ := tableMetricHeaderQuantity(grid.Headers[0], metric); len(cells) > 0 {
			t.Fatal("partial collection accepted")
		}
	}
}

func TestBuildTableMetricContextMatchesLatexFormulaCells(t *testing.T) {
	html := `<table>` +
		`<tr><td rowspan="3" colspan="2"></td><td> $\Psi = \delta_{\mathrm{f}}e + 1$ </td><td></td><td></td><td></td></tr>` +
		`<tr><td> $\beta = 1.33\delta_{\mathrm{f}}e + 1$ </td><td></td><td></td><td></td></tr>` +
		`<tr><td> $\gamma = \Psi /T$ </td><td></td><td></td><td></td></tr>` +
		`<tr><td rowspan="2">Limit</td><td rowspan="2">Calc</td><td> $\eta = \delta_{\mathrm{f}}^{3}/d_{1}$ </td><td></td><td></td><td></td></tr>` +
		`<tr><td> $\lambda = \gamma + \eta$ </td><td></td><td></td><td></td></tr>` +
		`<tr><td> $1.5[\sigma]_{\mathrm{f}}^{\mathrm{t}}$ or $2.5[\sigma]_{\mathrm{n}}^{\mathrm{t}}$ </td><td colspan="2">Axial stress $\sigma_{\mathrm{H}}$ MPa</td><td></td><td></td><td></td></tr>` +
		`<tr><td> $[\sigma]_{\mathrm{f}}^{\mathrm{t}} =$ </td><td colspan="2">Radial stress $\sigma_{\mathrm{R}}$ MPa</td><td></td><td></td><td></td></tr>` +
		`<tr><td> $[\sigma]_{\mathrm{f}}^{\mathrm{t}} =$ </td><td colspan="2">Hoop stress $\sigma_{\mathrm{T}}$ MPa</td><td></td><td></td><td></td></tr>` +
		`<tr><td> $[\sigma]_{\mathrm{f}}^{\mathrm{t}} =$ </td><td colspan="2">Combined stress MPa</td><td></td><td></td><td></td></tr>` +
		`<tr><td>Stiffness index $J \leqslant 1$ </td><td colspan="2"> $J = 52.14 V_1$ </td><td colspan="3"> $J = 52.14 V_2$ </td></tr>` +
		`<tr><td colspan="6">Note: substitute coefficients</td></tr>` +
		`</table>`
	idx := newTableLineIndex([]Line{{LineNo: 90, LineType: "table", Content: html}})

	m1 := map[string]any{
		"source_line_spans": []string{"90"},
		"metric_name":       "Axial stress limit",
		"metric_value":      "1.5[σ]ft or 2.5[σ]nt",
		"metric_unit":       "MPa",
	}
	r1 := buildTableMetricContext(idx, m1)
	if len(r1.Refs) != 1 || len(r1.Refs[0].Rows) != 1 || r1.Refs[0].Rows[0] != "r3" {
		t.Fatalf("expected row r3 for LaTeX expression metric, got %+v", r1)
	}

	m2 := map[string]any{
		"source_line_spans": []string{"90"},
		"metric_name":       "Stiffness index J",
		"metric_value":      "1",
	}
	r2 := buildTableMetricContext(idx, m2)
	if len(r2.Refs) != 1 || len(r2.Refs[0].Rows) != 1 || r2.Refs[0].Rows[0] != "r7" {
		t.Fatalf("expected row r7 for LaTeX symbol-in-name metric, got %+v", r2)
	}
}

func TestHeaderQuantitiesUseSourceWrittenForms(t *testing.T) {
	for _, tc := range []struct{ name, text, value, unit, subject string }{
		{"annual inspection", "每年由合格机构进行校验。", "1", "次/年", "sample equipment"},
		{"sample count", "应装三套有效部件。", "3", "套", "sample equipment"},
		{"sample ratio", "垂直度≤7/2000。", "7/2000", "ratio", "sample equipment"},
		{"sample duration", "运行6~8分钟。", "6~8", "min", "sample equipment"},
		{"压力偏移量", "精度:0.25 kPa/bit;偏移量:0;范围:0~100 kPa", "0", "kPa", "压力"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := TableRow{ID: "h0", Cells: []string{tc.subject, tc.text}, Spans: []int{1, 1}}
			metric := map[string]any{"metric_name": tc.name, "metric_value": tc.value, "unit": tc.unit, "metric_subject": tc.subject}
			if cells, _ := tableMetricHeaderQuantity(row, metric); len(cells) == 0 {
				t.Fatalf("source quantity not found: %s", tc.text)
			}
			metric["metric_value"] = "98"
			if cells, _ := tableMetricHeaderQuantity(row, metric); len(cells) > 0 {
				t.Fatal("matched wrong value")
			}
		})
	}
}

func TestMetricHeaderContinuationInheritsOnlyLabelsAndUnits(t *testing.T) {
	lines := []Line{
		{LineNo: 10, LineType: "table", Content: `<table><tr><th>property</th><th>unit</th><th>limit</th></tr><tr><td>noise</td><td>dB</td><td>daytime≤65</td></tr></table>`},
		{LineNo: 11, LineType: "table-image", Content: "next-page.png"},
		{LineNo: 12, LineType: "table", Content: `<table><tr><td></td><td></td><td>nighttime≤45</td></tr><tr><td>other</td><td>kg</td><td>≤9</td></tr></table>`},
	}
	metric := map[string]any{"metric_name": "noise", "metric_value": "45", "unit": "dB", "condition": "period: nighttime", "source_line_spans": []string{"12"}, "source_table_rows": []string{"12#h0"}}
	got := buildTableMetricContext(newTableLineIndex(lines), metric)
	if got.Context == "" || !strings.Contains(got.Context, "nighttime≤45") {
		t.Fatalf("continuation evidence missing: %+v", got)
	}
	metric["metric_value"] = "65"
	got = buildTableMetricContext(newTableLineIndex(lines), metric)
	if strings.Contains(got.Context, "nighttime≤45") && len(got.Refs) > 0 && len(got.Refs[0].Cells) > 0 {
		t.Fatal("inherited previous value as current evidence")
	}
	metric["metric_value"] = "45"
	metric["condition"] = "period: daytime"
	got = buildTableMetricContext(newTableLineIndex(lines), metric)
	if len(got.Refs) > 0 && len(got.Refs[0].Cells) > 0 {
		t.Fatal("matched conflicting period")
	}
}

func TestHeaderQuantityRejectsConflictingUnitsAndPeriods(t *testing.T) {
	for _, tc := range []struct{ text, value, unit, name, subject string }{
		{"每年两次校验。", "1", "次/年", "sample period", "sample"},
		{"每年2次校验。", "1", "次/年", "sample period", "sample"},
		{"运行6~8分钟。", "6~8", "s", "sample duration", "sample"},
		{"安装十三套装置。", "3", "套", "sample count", "sample"},
		{"精度:0.5 kPa/bit;偏移量:0", "0", "W", "压力偏移量", "压力"},
	} {
		row := TableRow{ID: "h0", Cells: []string{tc.subject, tc.text}, Spans: []int{1, 1}}
		if cells, _ := tableMetricHeaderQuantity(row, map[string]any{"metric_value": tc.value, "unit": tc.unit, "metric_name": tc.name, "metric_subject": tc.subject}); len(cells) > 0 {
			t.Errorf("matched unsupported quantity %s: %v", tc.text, cells)
		}
	}
}

package docprocessing

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	llmclients "github.com/chendingplano/shared/go/api/llm"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

const productV2Example = `{"v":2,"p":[` +
	`{"n":"垃圾桶","t":"eq","r":"use","d":"规定垃圾桶的清洁要求","s":[143,"150-151"],"o":"m","x":"垃圾桶应保持清洁。","cnd":["使用期间"],"exc":["临时容器"],"p":[{"n":"容量","v":"240","u":"L"},{"n":"数量","v":2}],"a":"村保洁员","q":0.95,"cr":"正文明确规定"},` +
	`{"n":"收集箱","c":"分类收集箱","t":"pc","r":"has","d":"收集箱包含内胆","s":["116#r2"],"o":"d","rp":[{"n":"内胆","r":"has"}],"q":0}]}`

// productV2Lines is the input those example spans resolve against, in the form
// a merged call sends it: table line 116 rendered as labeled rows.
var productV2Lines = productSourceLines{
	116: "116#h0: 名称 | 说明\n116#r1: 垃圾桶 | 240L\n116#r2: 收集箱 | 含内胆",
	143: "垃圾桶应保持清洁。",
	150: "第一行",
	151: "第二行",
}

func TestProductSchemaAcceptsOnlyEmptyRelatedProductNote(t *testing.T) {
	schema, err := compiledProductMergedV2Schema()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		note  string
		valid bool
	}{{`""`, true}, {`"important"`, false}, {`null`, false}} {
		var payload map[string]any
		wire := `{"v":2,"p":[{"n":"device","t":"eq","r":"use","d":"Use device","s":[10],"o":"m","q":1,"rp_note":` + tc.note + `}]}`
		if err := json.Unmarshal([]byte(wire), &payload); err != nil {
			t.Fatal(err)
		}
		if err := schema.Validate(payload); (err == nil) != tc.valid {
			t.Fatalf("note %s: %v", tc.note, err)
		}
	}
}

func decodeProductV2Test(t *testing.T, wire string, lines productSourceLines) []map[string]any {
	t.Helper()
	var raw map[string]any
	if err := json.Unmarshal([]byte(wire), &raw); err != nil {
		t.Fatal(err)
	}
	got, err := decodeProductMergedV2(raw, lines)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	items := got["products"].([]any)
	rows := make([]map[string]any, 0, len(items))
	for _, item := range items {
		rows = append(rows, item.(map[string]any))
	}
	return rows
}

func TestProductsV2AcceptsEmptyExtraction(t *testing.T) {
	if rows := decodeProductV2Test(t, `{"v":2,"p":[]}`, productV2Lines); len(rows) != 0 {
		t.Fatalf("expected successful empty extraction, got %#v", rows)
	}
}

func TestProductsV2DecodesFieldsAndDefaults(t *testing.T) {
	rows := decodeProductV2Test(t, productV2Example, productV2Lines)
	if len(rows) != 2 {
		t.Fatalf("rows=%d, want 2", len(rows))
	}
	want := []map[string]any{
		{
			"product_name": "垃圾桶", "canonical_name": "垃圾桶", "product_type": "equipment",
			"relation_type": "usage_condition", "relation_code": "use", "product_summary": "规定垃圾桶的清洁要求",
			"evidence_lines": []string{"143", "150-151"}, "evidence_quote": "垃圾桶应保持清洁。\n第一行\n第二行",
			"confidence": 0.95, "confidence_reason": "正文明确规定",
			"relation_details": map[string]any{
				"obligation_level": "mandatory", "requirement_text": "垃圾桶应保持清洁。",
				"conditions": []string{"使用期间"}, "exceptions": []string{"临时容器"},
				"thresholds_or_parameters": []any{
					map[string]any{"name": "容量", "value": "240", "unit": "L"},
					map[string]any{"name": "数量", "value": "2", "unit": ""},
				},
				"related_products":  []any{},
				"responsible_actor": "村保洁员",
			},
		},
		{
			"product_name": "收集箱", "canonical_name": "分类收集箱", "product_type": "product_class",
			"relation_type": "contains_product", "relation_code": "has", "product_summary": "收集箱包含内胆",
			"evidence_lines": []string{"116#r2"}, "evidence_quote": "收集箱 | 含内胆",
			"confidence": 0.0, "confidence_reason": "",
			"relation_details": map[string]any{
				"obligation_level": "descriptive", "requirement_text": "",
				"conditions": []string{}, "exceptions": []string{},
				"thresholds_or_parameters": []any{},
				"related_products":         []any{map[string]any{"product_name": "内胆", "relationship": "contains_product"}},
				"responsible_actor":        "",
			},
		},
	}
	for i := range want {
		if !reflect.DeepEqual(rows[i], want[i]) {
			t.Errorf("row %d\n got %#v\nwant %#v", i, rows[i], want[i])
		}
	}

	// The expanded rows feed the unchanged legacy normalizer.
	normalized := normalizeProductList([]any{rows[0], rows[1]})
	if normalized[0]["relation_summary"] != "规定垃圾桶的清洁要求" || normalized[0]["requirement_text"] != "垃圾桶应保持清洁。" ||
		normalized[0]["obligation_level"] != "mandatory" || normalized[1]["canonical_name"] != "分类收集箱" {
		t.Fatalf("normalizeProductList lost decoded fields: %#v", normalized)
	}
}

func TestProductsV2RebuildsEvidenceInSourceOrder(t *testing.T) {
	for _, tc := range []struct {
		spans string
		want  string
	}{
		{`["116#r2",143,"116#r1"]`, "垃圾桶 | 240L\n收集箱 | 含内胆\n垃圾桶应保持清洁。"},
		{`[116,"116#r1"]`, "名称 | 说明\n垃圾桶 | 240L\n收集箱 | 含内胆"},
		{`[143,143,"143-143"]`, "垃圾桶应保持清洁。"},
	} {
		wire := `{"v":2,"p":[{"n":"垃圾桶","t":"eq","r":"sc","d":"摘要","s":` + tc.spans + `,"o":"d","q":0.9}]}`
		row := decodeProductV2Test(t, wire, productV2Lines)[0]
		if row["evidence_quote"] != tc.want {
			t.Errorf("spans %s: evidence_quote=%q, want %q", tc.spans, row["evidence_quote"], tc.want)
		}
	}
}

func TestProductsV2RangeMayCrossImageLines(t *testing.T) {
	lines := productSourceLinesFromChunk([]MarkedLine{
		{Mark: "r", Line: Line{LineNo: 10, LineType: "paragraph", Content: "第一段"}},
		{Mark: "r", Line: Line{LineNo: 11, LineType: "image", Content: "img.png"}},
		{Mark: "o", Line: Line{LineNo: 12, LineType: "paragraph", Content: "第三段"}},
	})
	row := decodeProductV2Test(t, `{"v":2,"p":[{"n":"垃圾桶","t":"eq","r":"sc","d":"摘要","s":["10-12"],"o":"d","q":0.9}]}`, lines)[0]
	if row["evidence_quote"] != "第一段\n第三段" {
		t.Fatalf("evidence_quote=%q", row["evidence_quote"])
	}
	var raw map[string]any
	_ = json.Unmarshal([]byte(`{"v":2,"p":[{"n":"垃圾桶","t":"eq","r":"sc","d":"摘要","s":[11],"o":"d","q":0.9}]}`), &raw)
	if _, err := decodeProductMergedV2(raw, lines); err == nil {
		t.Fatal("a span on an image line, which is never sent, must be rejected")
	}
}

func TestProductsV2ResolvesRowsOfHTMLTables(t *testing.T) {
	lines := productSourceLinesFromChunk([]MarkedLine{{Mark: "r", Line: Line{
		LineNo: 116, LineType: "table",
		Content: "<table><tr><th>名称</th><th>容量</th></tr><tr><td>垃圾桶</td><td>240L</td></tr></table>",
	}}})
	row := decodeProductV2Test(t, `{"v":2,"p":[{"n":"垃圾桶","t":"eq","r":"sc","d":"摘要","s":["116#r1"],"o":"d","q":0.9}]}`, lines)[0]
	if row["evidence_quote"] != "垃圾桶 | 240L" {
		t.Fatalf("evidence_quote=%q, want the row's rendered cells", row["evidence_quote"])
	}
}

func TestProductsV2RejectsInvalidWireRecords(t *testing.T) {
	rowMutations := []func(map[string]any){
		func(r map[string]any) { delete(r, "s") },
		func(r map[string]any) { r["s"] = []any{} },
		func(r map[string]any) { r["s"] = nil },
		func(r map[string]any) { r["s"] = []any{143, "invalid"} },
		func(r map[string]any) { r["s"] = []any{"151-150"} },
		func(r map[string]any) { r["s"] = []any{142.5} },
		func(r map[string]any) { r["s"] = []any{0} },
		func(r map[string]any) { r["s"] = []any{999} },
		func(r map[string]any) { r["s"] = []any{"150-999"} },
		func(r map[string]any) { r["s"] = []any{"143#r1"} },
		func(r map[string]any) { r["s"] = []any{"116#r9"} },
		func(r map[string]any) { delete(r, "t") },
		func(r map[string]any) { r["t"] = "unk" },
		func(r map[string]any) { r["t"] = "equipment" },
		func(r map[string]any) { r["r"] = " " },
		func(r map[string]any) { delete(r, "o") },
		func(r map[string]any) { r["o"] = "x" },
		func(r map[string]any) { delete(r, "d") },
		func(r map[string]any) { r["d"] = "" },
		func(r map[string]any) { r["d"] = "  " },
		func(r map[string]any) { r["n"] = " " },
		func(r map[string]any) { delete(r, "q") },
		func(r map[string]any) { r["q"] = -0.1 },
		func(r map[string]any) { r["q"] = 1.1 },
		func(r map[string]any) { r["q"] = "0.9" },
		func(r map[string]any) { r["e"] = "quote" },
		func(r map[string]any) { r["evidence_quote"] = "quote" },
		func(r map[string]any) { r["product_summary_en"] = "translation" },
		func(r map[string]any) { r["relation_details"] = map[string]any{} },
		func(r map[string]any) { r["cnd"] = "使用期间" },
		func(r map[string]any) { r["p"] = []any{map[string]any{"n": "容量", "v": nil}} },
		func(r map[string]any) { r["p"] = []any{map[string]any{"n": "容量", "v": "240", "unit": "L"}} },
		func(r map[string]any) { r["rp"] = []any{map[string]any{"n": "内胆", "r": "cmp"}} },
		func(r map[string]any) { r["rp"] = []any{map[string]any{"r": "has"}} },
	}
	topMutations := []func(map[string]any){
		func(p map[string]any) { delete(p, "v") },
		func(p map[string]any) { p["v"] = 1 },
		func(p map[string]any) { delete(p, "p") },
		func(p map[string]any) { p["p"] = nil },
		func(p map[string]any) { p["products"] = []any{} },
	}
	check := func(i int, raw map[string]any) {
		t.Helper()
		got, err := decodeProductMergedV2(raw, productV2Lines)
		if err == nil || got != nil {
			t.Errorf("mutation %d accepted: %#v", i, raw)
		}
	}
	for i, mutate := range rowMutations {
		var raw map[string]any
		_ = json.Unmarshal([]byte(productV2Example), &raw)
		mutate(raw["p"].([]any)[0].(map[string]any))
		check(i, raw)
	}
	for i, mutate := range topMutations {
		var raw map[string]any
		_ = json.Unmarshal([]byte(productV2Example), &raw)
		mutate(raw)
		check(100+i, raw)
	}
}

// Prod record 382, chunk 14 (ChenWeb#28): line 264 is a figure legend paragraph, and the
// primary cited its numbered items as rows 264#r2 to 264#r10 in nine products. The check
// error is the primary's retry text, so it must name every invalid span, not only the first.
func TestProductsV2NamesEveryInvalidRowSpan(t *testing.T) {
	response, lines := loadProductsRecord382Chunk14(t)
	var payload map[string]any
	if err := json.Unmarshal([]byte(response), &payload); err != nil {
		t.Fatal(err)
	}
	_, err := decodeProductMergedV2(payload, lines)
	if err == nil {
		t.Fatal("decode accepted rows cited on a line without table rows")
	}
	for r := 2; r <= 10; r++ {
		if span := fmt.Sprintf(`"264#r%d"`, r); !strings.Contains(err.Error(), span) {
			t.Errorf("error does not name %s: %v", span, err)
		}
	}
	if !strings.Contains(err.Error(), "line 264 has no table rows, cite it as 264") {
		t.Errorf("error does not say how to cite line 264: %v", err)
	}
}

func TestProductsV2RetryNamesContinuationTableLabels(t *testing.T) {
	lines := productSourceLines{
		386: "386#h0: 10 |  | 卷筒 | 运转正常,无异常声响\n386#r1: 11 | 回转机构 | 开式齿轮 | 啮合良好;润滑良好",
	}
	// A genuinely absent row label still fails with the valid labels listed (ChenWeb#51).
	var payload map[string]any
	if err := json.Unmarshal([]byte(`{"v":2,"p":[{"n":"卷筒","t":"cmp","r":"perf","d":"要求卷筒运转正常、无异常声响。","s":["386#r9"],"o":"m","q":0.9}]}`), &payload); err != nil {
		t.Fatal(err)
	}
	_, err := decodeProductMergedV2(payload, lines)
	if err == nil {
		t.Fatal("decode accepted a row label absent from the input")
	}
	for _, label := range []string{"386#r9", "386#h0", "386#r1", "ChenWeb#51", "ChenWeb#86"} {
		if !strings.Contains(err.Error(), label) {
			t.Errorf("retry text does not name %s: %v", label, err)
		}
	}
	// r0 never exists in a 1-based TableGrid; repair unambiguously to h0 (ChenWeb#86).
	payload["p"].([]any)[0].(map[string]any)["s"] = []any{"386#r0"}
	repaired, err := decodeProductMergedV2(payload, lines)
	if err != nil {
		t.Fatalf("r0 repair failed: %v", err)
	}
	prod := repaired["products"].([]any)[0].(map[string]any)
	if got := prod["evidence_quote"]; got != "10 |  | 卷筒 | 运转正常,无异常声响" {
		t.Errorf("decoded evidence = %q", got)
	}
	if spans := prod["evidence_lines"].([]string); len(spans) != 1 || spans[0] != "386#h0" {
		t.Errorf("repaired spans = %v, want [386#h0]", spans)
	}
}

func TestProductsV2RepairsSideBySideSerialNumberRowCitations(t *testing.T) {
	lines := productSourceLines{
		625: strings.Join([]string{
			"625#h0: No. | Step | No. | Step",
			"625#r1: 1 | Pump pre-check | 5 | Motor check",
			"625#r2: 2 | Valve install | 6 | Pump other parts",
			"625#r3: 3 | Shaft align | 7 | Pump regulator",
			"625#r4: 4 | Base grouting |  | ",
		}, "\n"),
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(`{"v":2,"p":[{"n":"Pump","t":"eq","r":"sc","d":"Lists pump steps.","s":["625#r1","625#r6","625#r7"],"o":"d","q":0.9}]}`), &payload); err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeProductMergedV2(payload, lines)
	if err != nil {
		t.Fatalf("decodeProductMergedV2 failed: %v", err)
	}
	prod := decoded["products"].([]any)[0].(map[string]any)
	want := []string{"625#r1", "625#r2", "625#r3"}
	got := prod["evidence_lines"].([]string)
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("repaired spans = %v, want %v", got, want)
	}
	// A serial number not present in any repeated index column still fails.
	payload["p"].([]any)[0].(map[string]any)["s"] = []any{"625#r99"}
	if _, err := decodeProductMergedV2(payload, lines); err == nil {
		t.Fatal("expected error for nonexistent serial 625#r99")
	}
}

func TestProductsV2TreatsPackagingRequirementsAsHandling(t *testing.T) {
	lines := productSourceLines{123: "机组应外套塑料罩或防潮纸并应固定在包装箱内，其包装应符合GB/T13384的规定。"}
	rows := decodeProductV2Test(t, `{"v":2,"p":[
		{"n":"二氧化碳空气源热泵机组","t":"eq","r":"pkg","d":"机组应按规定包装。","s":[123],"o":"m","q":0.9},
		{"n":"包装箱","t":"pkg","r":"use","d":"包装箱用于固定机组。","s":[123],"o":"m","q":0.9}
	]}`, lines)
	if rows[0]["relation_code"] != "stor" || rows[0]["relation_type"] != "storage_requirement" {
		t.Fatalf("packaging requirement did not use the existing handling relation: %+v", rows[0])
	}
	if rows[1]["product_type"] != "packaging" || rows[1]["relation_code"] != "use" {
		t.Fatalf("packaging product type changed: %+v", rows[1])
	}
}

// loadProductsRecord382Chunk14 returns the primary's captured response and the lines
// the call sent, keyed by line number as productSourceLinesFromChunk builds them.
func loadProductsRecord382Chunk14(t *testing.T) (string, productSourceLines) {
	t.Helper()
	body, err := os.ReadFile("testdata/products-merged-record382-chunk14.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Response string            `json:"response"`
		Lines    map[string]string `json:"lines"`
	}
	if err := json.Unmarshal(body, &fixture); err != nil {
		t.Fatal(err)
	}
	lines := productSourceLines{}
	for k, v := range fixture.Lines {
		n, err := strconv.Atoi(k)
		if err != nil {
			t.Fatal(err)
		}
		lines[n] = v
	}
	return fixture.Response, lines
}

func TestProductsV2DoesNotMutateCapturedResponse(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(productV2Example), &raw); err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(raw)
	if _, err := decodeProductMergedV2(raw, productV2Lines); err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(raw)
	if string(before) != string(after) {
		t.Fatal("captured wire response was expanded in place")
	}
}

func TestProductsMergedPromptUsesV2(t *testing.T) {
	for ref, want := range map[string]bool{
		"prompt-extract-products-merged-v2.md":              true,
		"prompt-extract-products-merged-v3.md":              true,
		"prompt-extract-products-merged-v4.md":              true,
		"/srv/prompts/prompt-extract-products-merged-v2.md": true,
		"prompt-extract-products-merged-v1.md":              false,
		"":                                                  false,
	} {
		if got := productMergedPromptUsesV2(ref); got != want {
			t.Errorf("productMergedPromptUsesV2(%q)=%v, want %v", ref, got, want)
		}
	}
}

// v4 exists to stop the model putting a relation code in t, an obligation code
// in r, or an invented line number in s (ChenWeb#48, #65, #51). Keep those rules.
func TestProductsMergedPromptV4StatesCodeFieldRules(t *testing.T) {
	raw, err := os.ReadFile("../../../prompts/prompt-extract-products-merged-v4.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		"Keep The Three Code Fields Apart",
		`"t":"eq","r":"perf"`,
		"`\"r\":\"r\"`.",
		"never cite a line past the\n  last one in the input",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("prompt v4 lost rule %q", want)
		}
	}
}

func TestBuildCompactMergedProductsTaskPrompt_CarriesNoSchema(t *testing.T) {
	got := buildCompactMergedProductsTaskPrompt(9)
	for _, legacy := range []string{`"products"`, `"relation_type"`, "evidence_quote", "schema"} {
		if strings.Contains(got, legacy) {
			t.Fatalf("compact task prompt repeats the legacy schema (%s):\n%s", legacy, got)
		}
	}
	if !strings.Contains(got, "Block index: 9") {
		t.Fatalf("compact task prompt lost the block index:\n%s", got)
	}
}

func newCompactMergedTestProcessor(extractor LLMJSONExtractor) *ProductsProcessor {
	return &ProductsProcessor{
		Extractor:        extractor,
		Logger:           loggerutil.CreateDefaultLogger("MID_20261107_870"),
		Now:              time.Now,
		MergedPass:       true,
		MergedPromptText: "merged extract",
		MergedPromptRef:  "prompt-extract-products-merged-v2.md",
		MergedModelName:  "test",
		MergedModelCfg:   structureModelConfig{ModelName: "test"},
	}
}

var compactMergedTestChunk = Chunk{SeqNo: 3, Lines: []MarkedLine{
	{Mark: "r", Line: Line{LineNo: 143, PageNo: 1, LineType: "paragraph", Content: "垃圾桶应保持清洁。"}},
}}

const compactMergedTestResponse = `{"v":2,"p":[{"n":"垃圾桶","t":"eq","r":"use","d":"规定垃圾桶的清洁要求","s":[143],"o":"m","q":0.9}]}`

func wireMap(t *testing.T, wire string) map[string]any {
	t.Helper()
	var raw map[string]any
	if err := json.Unmarshal([]byte(wire), &raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestExtractProductsMergedForChunk_DecodesCompactV2(t *testing.T) {
	extractor := &fakeJSONExtractor{out: wireMap(t, compactMergedTestResponse)}
	p := newCompactMergedTestProcessor(extractor)
	block := chunksToBlocks([]Chunk{compactMergedTestChunk})[0]
	rows, _, _, err := p.extractProductsMergedForChunk(context.Background(), "evt", 0, 1, block, compactMergedTestChunk, "doc")
	if err != nil {
		t.Fatal(err)
	}
	if len(extractor.contractNames) != 1 || extractor.contractNames[0] != "chenweb_product_extraction_merged_v2" {
		t.Fatalf("contracts=%v, want the merged v2 contract", extractor.contractNames)
	}
	if len(rows) != 1 || rows[0]["relation_type"] != "usage_condition" || rows[0]["relation_summary"] != "规定垃圾桶的清洁要求" ||
		rows[0]["evidence_quote"] != "垃圾桶应保持清洁。" || !reflect.DeepEqual(rows[0]["evidence_lines"], []string{"143"}) {
		t.Fatalf("rows=%#v", rows)
	}
}

func TestExtractProductsMergedForChunk_CompactRejectsLegacyAndEmptyShortcut(t *testing.T) {
	for name, extractor := range map[string]*fakeJSONExtractor{
		"legacy response": {out: map[string]any{"products": []any{map[string]any{"product_name": "垃圾桶", "evidence_lines": []any{"143"}}}}},
		// isEmptyProductExtractionError turns this message into an empty success
		// for legacy prompts; a compact call must keep it an error.
		"empty-json shortcut": {err: errors.New("unexpected end of JSON input, json:{[]}")},
	} {
		t.Run(name, func(t *testing.T) {
			p := newCompactMergedTestProcessor(extractor)
			block := chunksToBlocks([]Chunk{compactMergedTestChunk})[0]
			rows, _, _, err := p.extractProductsMergedForChunk(context.Background(), "evt", 0, 1, block, compactMergedTestChunk, "doc")
			if err == nil || rows != nil {
				t.Fatalf("rows=%#v err=%v; a compact call must fail", rows, err)
			}
		})
	}
}

func TestExtractProductsMergedForChunk_CompactSpanErrorUsesFallback(t *testing.T) {
	badSpan := wireMap(t, strings.Replace(compactMergedTestResponse, `"s":[143]`, `"s":[999]`, 1))
	extractor := &fakeJSONExtractor{outs: []map[string]any{badSpan, wireMap(t, compactMergedTestResponse)}}
	p := newCompactMergedTestProcessor(extractor)
	p.FallbackModelName = "fallback"
	block := chunksToBlocks([]Chunk{compactMergedTestChunk})[0]
	rows, modelName, didFallback, err := p.extractProductsMergedForChunk(context.Background(), "evt", 0, 1, block, compactMergedTestChunk, "doc")
	if err != nil || len(rows) != 1 || modelName != "fallback" || !didFallback {
		t.Fatalf("rows=%d model=%q fallback=%v err=%v", len(rows), modelName, didFallback, err)
	}

	extractor = &fakeJSONExtractor{outs: []map[string]any{badSpan, badSpan}}
	p = newCompactMergedTestProcessor(extractor)
	p.FallbackModelName = "fallback"
	rows, _, _, err = p.extractProductsMergedForChunk(context.Background(), "evt", 0, 1, block, compactMergedTestChunk, "doc")
	if err == nil || rows != nil {
		t.Fatalf("both models cited a missing line: rows=%#v err=%v, want an error", rows, err)
	}
}

func TestExtractProductsMergedForChunk_TimeoutFallbackAlert21578(t *testing.T) {
	for _, fallbackSucceeds := range []bool{true, false} {
		t.Run(fmt.Sprintf("fallback succeeds=%t", fallbackSucceeds), func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			originalDB := ApiTypes.ProjectDBHandle
			ApiTypes.ProjectDBHandle = db
			t.Cleanup(func() { ApiTypes.ProjectDBHandle = originalDB })

			var primaryCalls, fallbackCalls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct{ Model string }
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					return
				}
				if request.Model == "test" {
					primaryCalls.Add(1)
					w.WriteHeader(http.StatusOK)
					w.(http.Flusher).Flush()
					<-r.Context().Done()
					return
				}
				fallbackCalls.Add(1)
				if !fallbackSucceeds {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"choices": []any{map[string]any{"message": map[string]any{"content": compactMergedTestResponse}}},
				})
			}))
			defer server.Close()

			client := &llmclients.OpenAIJSONClient{
				BaseURL: server.URL, APIKey: "test-key",
				HTTPClient: &http.Client{Timeout: 200 * time.Millisecond},
			}
			p := newCompactMergedTestProcessor(client)
			p.MergedPromptRef = "prompt-extract-products-merged-v3.md"
			p.FallbackModelName = "fallback"
			p.FallbackModelCfg = structureModelConfig{ModelName: "fallback"}
			block := chunksToBlocks([]Chunk{compactMergedTestChunk})[0]
			const chunkIndex = 6
			ctx := withLLMUserID(withLLMRunID(withLLMRecordID(context.Background(), 441), 3939), "test-user")
			var alerts []loggerutil.AlertRecord
			loggerutil.SetAlertSink(func(a loggerutil.AlertRecord) { alerts = append(alerts, a) })
			t.Cleanup(func() { loggerutil.SetAlertSink(nil) })

			if fallbackSucceeds {
				mock.ExpectExec("INSERT INTO kb.failed_llm_calls").
					WithArgs(int64(441), int64(3939), "extract products merged", p.MergedPromptRef, "test", "fallback", sqlmock.AnyArg(), "", chunkIndex).
					WillReturnResult(sqlmock.NewResult(1, 1))
			}
			rows, model, didFallback, err := p.extractProductsMergedForChunk(ctx, "evt", chunkIndex, 49, block, compactMergedTestChunk, "doc")
			if primaryCalls.Load() != 2 || fallbackCalls.Load() != 1 {
				t.Fatalf("calls: primary=%d fallback=%d, want 2 and 1", primaryCalls.Load(), fallbackCalls.Load())
			}
			if fallbackSucceeds {
				if err != nil || !didFallback || model != "fallback" || len(rows) != 1 || len(alerts) != 0 {
					t.Fatalf("recovery: rows=%d model=%q fallback=%v err=%v alerts=%v", len(rows), model, didFallback, err, alerts)
				}
			} else {
				if err == nil || didFallback {
					t.Fatalf("unrecovered call: model=%q fallback=%v err=%v", model, didFallback, err)
				}
				hasProductAlert := false
				for _, alert := range alerts {
					hasProductAlert = hasProductAlert || strings.HasPrefix(alert.Message, "primary products; retrying fallback model")
				}
				if !hasProductAlert {
					t.Fatal("missing product alert for unrecovered call")
				}
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestExtractProductsMergedForChunk_CompactStructuredRetry(t *testing.T) {
	for _, first := range []string{
		`{"products":[{"product_name":"垃圾桶","evidence_lines":["143"]}]}`,
		strings.Replace(compactMergedTestResponse, `"t":"eq"`, `"t":"equipment"`, 1),
		strings.Replace(compactMergedTestResponse, `"s":[143]`, `"s":[]`, 1),
	} {
		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			source := compactMergedTestResponse
			if requests.Add(1) == 1 {
				source = first
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": source}}}})
		}))
		client := &llmclients.OpenAIJSONClient{BaseURL: srv.URL, APIKey: "test-key", ModelName: "test", HTTPClient: srv.Client()}
		p := newCompactMergedTestProcessor(client)
		block := chunksToBlocks([]Chunk{compactMergedTestChunk})[0]
		rows, _, _, err := p.extractProductsMergedForChunk(context.Background(), "evt", 0, 1, block, compactMergedTestChunk, "doc")
		srv.Close()
		if err != nil || len(rows) != 1 || requests.Load() != 2 {
			t.Fatalf("first=%s: requests=%d rows=%d err=%v; nonconforming output must be retried", first, requests.Load(), len(rows), err)
		}
	}
}

type productsRun261Fixture struct {
	Calls []struct {
		Lines []struct {
			LineNumber int    `json:"line_number"`
			Content    string `json:"content"`
		} `json:"lines"`
		Response string `json:"response"`
	} `json:"calls"`
}

func invertProductCodes(codes map[string]string) map[string]string {
	out := make(map[string]string, len(codes))
	for code, value := range codes {
		out[value] = code
	}
	return out
}

// legacyMergedRowToV2 re-encodes one captured v1 merged row in the v2 wire
// format without dropping any value except the model quote.
func legacyMergedRowToV2(t *testing.T, row map[string]any) map[string]any {
	t.Helper()
	code := func(codes map[string]string, value any) string {
		c, ok := invertProductCodes(codes)[strings.TrimSpace(asString(value))]
		if !ok {
			t.Fatalf("captured value %q has no v2 code", asString(value))
		}
		return c
	}
	details, _ := row["relation_details"].(map[string]any)
	out := map[string]any{
		"n": strings.TrimSpace(asString(row["product_name"])),
		"t": code(productV2Types, row["product_type"]),
		"r": code(productV2Relations, row["relation_type"]),
		"d": strings.TrimSpace(asString(row["product_summary"])),
		"o": code(productV2Obligations, details["obligation_level"]),
		"q": row["confidence"],
	}
	if c := strings.TrimSpace(asString(row["canonical_name"])); c != "" && c != out["n"] {
		out["c"] = c
	}
	spans := []any{}
	for _, span := range toStringSlice(row["evidence_lines"]) {
		if n, ok := parsePositiveInt(span); ok {
			spans = append(spans, n)
		} else {
			spans = append(spans, span)
		}
	}
	out["s"] = spans
	for key, field := range map[string]string{"x": "requirement_text", "a": "responsible_actor"} {
		if v := strings.TrimSpace(asString(details[field])); v != "" {
			out[key] = v
		}
	}
	if reason := strings.TrimSpace(asString(row["confidence_reason"])); reason != "" {
		out["cr"] = reason
	}
	for key, field := range map[string]string{"cnd": "conditions", "exc": "exceptions"} {
		if v := toStringSlice(details[field]); len(v) > 0 {
			out[key] = v
		}
	}
	var params []any
	for _, item := range objectItemsFromValue(details["thresholds_or_parameters"]) {
		entry := map[string]any{"n": strings.TrimSpace(asString(item["name"])), "v": item["value"]}
		if unit := strings.TrimSpace(asString(item["unit"])); unit != "" {
			entry["u"] = unit
		}
		params = append(params, entry)
	}
	if len(params) > 0 {
		out["p"] = params
	}
	var related []any
	for _, item := range objectItemsFromValue(details["related_products"]) {
		related = append(related, map[string]any{"n": strings.TrimSpace(asString(item["product_name"])), "r": code(productV2RelatedRelationships, item["relationship"])})
	}
	if len(related) > 0 {
		out["rp"] = related
	}
	return out
}

func parsePositiveInt(s string) (int, bool) {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int(r-'0')
	}
	return n, s != "" && n > 0
}

// comparableProductRow is a normalized row with the fields whose meaning the
// wire format may not change, rendered through JSON so null and "" compare equal
// where the legacy normalizer already treats them alike.
func comparableProductRow(row map[string]any) string {
	params := []map[string]string{}
	for _, item := range objectItemsFromValue(row["parameters"]) {
		params = append(params, map[string]string{"name": strings.TrimSpace(asString(item["name"])), "value": strings.TrimSpace(asString(item["value"])), "unit": strings.TrimSpace(asString(item["unit"]))})
	}
	related := []map[string]string{}
	for _, item := range objectItemsFromValue(row["related_products"]) {
		related = append(related, map[string]string{"product_name": asString(item["product_name"]), "relationship": asString(item["relationship"])})
	}
	strs := func(v any) []string { return append([]string{}, toStringSlice(v)...) }
	canonical := firstNonEmptyTrimmed(asString(row["canonical_name"]), asString(row["product_name"]))
	bs, _ := json.Marshal([]any{
		row["product_name"], canonical, row["product_type"], row["relation_type"], row["relation_summary"],
		strs(row["evidence_lines"]), row["obligation_level"], row["requirement_text"], strs(row["conditions"]), strs(row["exceptions"]),
		params, related, row["responsible_actor"], row["confidence"], row["confidence_reason"],
	})
	return string(bs)
}

func TestProductsMergedV2Run261Replay(t *testing.T) {
	f, err := os.Open("testdata/products-merged-run-261.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var fixture productsRun261Fixture
	if err := json.NewDecoder(gz).Decode(&fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Calls) != 10 {
		t.Fatalf("calls=%d, want 10", len(fixture.Calls))
	}

	var legacyRows, compactRows []map[string]any
	var legacyChars, legacyBytes, compactChars, compactBytes int
	for i, call := range fixture.Calls {
		lines := productSourceLines{}
		for _, line := range call.Lines {
			lines[line.LineNumber] = line.Content
		}
		var legacy map[string]any
		if err := json.Unmarshal([]byte(call.Response), &legacy); err != nil {
			t.Fatal(err)
		}
		legacyItems, _ := legacy["products"].([]any)
		wireRows := make([]any, 0, len(legacyItems))
		for _, item := range legacyItems {
			wireRows = append(wireRows, legacyMergedRowToV2(t, item.(map[string]any)))
		}
		wire, _ := json.Marshal(map[string]any{"v": 2, "p": wireRows})
		original, _ := json.Marshal(legacy)
		legacyChars += utf8.RuneCount(original)
		legacyBytes += len(original)
		compactChars += utf8.RuneCount(wire)
		compactBytes += len(wire)

		decoded, err := decodeProductMergedV2(wireMap(t, string(wire)), lines)
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		legacyRows = append(legacyRows, normalizeProductList(legacyItems)...)
		compactRows = append(compactRows, normalizeProductList(decoded["products"].([]any))...)
	}
	if len(legacyRows) != 165 || len(compactRows) != len(legacyRows) {
		t.Fatalf("rows legacy=%d compact=%d, want 165 each", len(legacyRows), len(compactRows))
	}
	for i := range legacyRows {
		if got, want := comparableProductRow(compactRows[i]), comparableProductRow(legacyRows[i]); got != want {
			t.Errorf("row %d changed meaning\n got %s\nwant %s", i, got, want)
		}
		quote := asString(compactRows[i]["evidence_quote"])
		if quote == "" || strings.Contains(quote, "#r") || strings.Contains(quote, "#h") {
			t.Errorf("row %d: rebuilt evidence_quote %q must be the cited text without row labels", i, quote)
		}
	}
	if got, want := len(dedupeFinalProductRows(compactRows)), len(dedupeFinalProductRows(legacyRows)); got != want {
		t.Fatalf("Step B rows compact=%d legacy=%d", got, want)
	}
	t.Logf("run 261 merged output: %d -> %d characters (-%.1f%%), %d -> %d bytes (-%.1f%%)",
		legacyChars, compactChars, 100*(1-float64(compactChars)/float64(legacyChars)),
		legacyBytes, compactBytes, 100*(1-float64(compactBytes)/float64(legacyBytes)))
	if float64(compactChars) > 0.45*float64(legacyChars) {
		t.Fatalf("compact output %d characters is more than 45%% of legacy %d", compactChars, legacyChars)
	}
}

func TestProductsDefaultMergedPromptUsesCompactFormat(t *testing.T) {
	t.Setenv("EXTRACT_PRODUCT_MERGED_PROMPT", "")
	p := NewProductsProcessor(&fakeDocMetadataStore{}, &fakeProductsStore{}, &fakeJSONExtractor{}, nil)
	if !productMergedPromptUsesV2(p.MergedPromptRef) || p.MergedPromptErr != nil {
		t.Fatalf("default merged prompt %q (err %v) must be the compact v2 prompt", p.MergedPromptRef, p.MergedPromptErr)
	}
	if !strings.Contains(p.MergedPromptText, `{"v":2,"p":[`) {
		t.Fatal("default merged prompt text does not describe the v2 format")
	}
}

// TestProductsMergedV2PromptExampleDecodes keeps the prompt's own example in
// step with the decoder: a model copying its shape must not be rejected.
func TestProductsMergedV2PromptExampleDecodes(t *testing.T) {
	text, _, _, err := loadPromptByRef("../../../prompts/prompt-extract-products-merged-v2.md")
	if err != nil {
		t.Fatal(err)
	}
	_, after, ok := strings.Cut(text, "Example (line numbers must come from the actual input):\n\n```json\n")
	example, _, ok2 := strings.Cut(after, "\n```")
	if !ok || !ok2 {
		t.Fatal("prompt example not found")
	}
	rows := decodeProductV2Test(t, example, productSourceLines{143: "垃圾桶应每周清洗一次。", 116: "116#h0: 序号 | 名称\n116#r3: 3 | 易拉罐"})
	if len(rows) != 2 || rows[1]["evidence_quote"] != "3 | 易拉罐" {
		t.Fatalf("prompt example decoded to %#v", rows)
	}
}

func TestProductsV2GroundsAShiftedCitationOnTheNamingLine(t *testing.T) {
	lines := productSourceLinesFromChunk([]MarkedLine{
		{Mark: "r", Line: Line{LineNo: 40, LineType: "heading", Content: "B.1 Germination test"}},
		{Mark: "r", Line: Line{LineNo: 41, LineType: "paragraph", Content: "Shake the sample on a reciprocating shaker for 1 h."}},
		{Mark: "r", Line: Line{LineNo: 42, LineType: "paragraph", Content: "Hazardous waste"}},
		{Mark: "r", Line: Line{LineNo: 43, LineType: "paragraph", Content: "Household waste that harms health or the environment."}},
	})
	rows := decodeProductV2Test(t, `{"v":2,"p":[`+
		`{"n":"reciprocating shaker","t":"eq","r":"use","d":"s","s":[40],"o":"m","q":0.9},`+
		`{"n":"hazardous waste","t":"pc","r":"risk","d":"s","s":[43],"o":"d","q":0.9},`+
		`{"n":"shaker","t":"eq","r":"use","d":"s","s":[41],"o":"m","q":0.9},`+
		`{"n":"collection vehicles","t":"eq","r":"req","d":"s","s":[43],"o":"m","q":0.9}]}`, lines)
	cases := []struct {
		spans []string
		quote string
	}{
		// Cited one line early: the naming line is added, the citation kept.
		{[]string{"40", "41"}, "B.1 Germination test\nShake the sample on a reciprocating shaker for 1 h."},
		// A definition line under its term gains the term's line.
		{[]string{"43", "42"}, "Hazardous waste\nHousehold waste that harms health or the environment."},
		// Already grounded: unchanged.
		{[]string{"41"}, "Shake the sample on a reciprocating shaker for 1 h."},
		// Named nowhere nearby (an expanded conjunct, say): unchanged.
		{[]string{"43"}, "Household waste that harms health or the environment."},
	}
	for i, c := range cases {
		if got := toStringSlice(rows[i]["evidence_lines"]); !reflect.DeepEqual(got, c.spans) {
			t.Errorf("row %d evidence_lines=%v, want %v", i, got, c.spans)
		}
		if rows[i]["evidence_quote"] != c.quote {
			t.Errorf("row %d evidence_quote=%q, want %q", i, rows[i]["evidence_quote"], c.quote)
		}
	}
}

// Prod record 382, chunk 14: deepseek-v4-flash cited "264#r10", a row line 264
// does not have. The schema passed, so the span check ran only after the
// client returned, and the chunk went straight to the fallback model (dead,
// HTTP 403). A grounding failure must get the primary's own retries first.
func TestProductsMergedV2RetriesPrimaryOnUngroundedSpan(t *testing.T) {
	bad := strings.Replace(productV2Example, `"116#r2"`, `"116#r10"`, 1)
	var models []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		models = append(models, req.Model)
		content := productV2Example
		if len(models) == 1 {
			content = bad
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": content}}}})
	}))
	defer srv.Close()

	client := &llmclients.OpenAIJSONClient{BaseURL: srv.URL, APIKey: "test-key", HTTPClient: srv.Client()}
	p := NewProductsProcessor(nil, nil, client, loggerutil.CreateDefaultLogger("20261117-382"))
	p.FallbackModelName = "fallback-model"
	payload, model, _, err := p.extractProductPayloadWithFallback(context.Background(), "extract products merged", "input", "prompt",
		"prompt-extract-products-merged-v3.md", "primary-model", structureModelConfig{}, productV2Lines, nil)
	if err != nil {
		t.Fatalf("extractProductPayloadWithFallback: %v", err)
	}
	if model != "primary-model" || !reflect.DeepEqual(models, []string{"primary-model", "primary-model"}) {
		t.Fatalf("model=%q requests=%v; want the primary retried and no fallback call", model, models)
	}
	if rows := payload["products"].([]any); len(rows) != 2 {
		t.Fatalf("products=%d, want 2 from the retried response", len(rows))
	}
}

// Replays record 382's captured primary response (ChenWeb#28): the retry request
// must name all nine invented rows of line 264, so one corrected response passes.
func TestProductsMergedV2RetryNamesEveryInvalidSpan(t *testing.T) {
	response, lines := loadProductsRecord382Chunk14(t)
	fixed := regexp.MustCompile(`"264#r[0-9]+"`).ReplaceAllString(response, "264")
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
		content := fixed
		if len(bodies) == 1 {
			content = response
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": content}}}})
	}))
	defer srv.Close()

	client := &llmclients.OpenAIJSONClient{BaseURL: srv.URL, APIKey: "test-key", HTTPClient: srv.Client()}
	p := NewProductsProcessor(nil, nil, client, loggerutil.CreateDefaultLogger("20261117-382"))
	p.FallbackModelName = "fallback-model"
	payload, model, _, err := p.extractProductPayloadWithFallback(context.Background(), "extract products merged", "input", "prompt",
		"prompt-extract-products-merged-v3.md", "primary-model", structureModelConfig{}, lines, nil)
	if err != nil {
		t.Fatalf("extractProductPayloadWithFallback: %v", err)
	}
	if model != "primary-model" || len(bodies) != 2 {
		t.Fatalf("model=%q requests=%d; want one primary retry and no fallback call", model, len(bodies))
	}
	for r := 2; r <= 10; r++ {
		if span := fmt.Sprintf(`\"264#r%d\"`, r); !strings.Contains(bodies[1], span) {
			t.Errorf("retry request does not name %s", span)
		}
	}
	if rows := payload["products"].([]any); len(rows) != 12 {
		t.Fatalf("products=%d, want the 12 of the corrected response", len(rows))
	}
}

func TestProductsV2AcceptsSingleLineAndOmitsValuelessParameters(t *testing.T) {
	wire := `{"v":2,"p":[{"n":"Panel","t":"eq","r":"perf","d":"Panel rating","s":143,"o":"m","q":0.9,"p":[{"n":"current","u":"A"},{"n":"voltage","v":0,"u":"V"}]}]}`
	rows := decodeProductV2Test(t, wire, productSourceLines{143: "Panel rating: 0 V"})
	if want := []string{"143"}; !reflect.DeepEqual(rows[0]["evidence_lines"], want) {
		t.Fatalf("evidence_lines = %#v, want %v", rows[0]["evidence_lines"], want)
	}
	params := objectItemsFromValue(rows[0]["relation_details"].(map[string]any)["thresholds_or_parameters"])
	if len(params) != 1 || params[0]["name"] != "voltage" || params[0]["value"] != "0" {
		t.Fatalf("unexpected parameters: %#v", params)
	}
}

func TestProductsV2RecoversUnambiguousTypeFromSameProduct(t *testing.T) {
	wire := `{"v":2,"p":[{"n":"Panel","t":"eq","r":"use","d":"Panel use","s":[143],"o":"m","q":0.9},{"n":"Panel","t":"perf","r":"perf","d":"Panel rating","s":[144],"o":"m","q":0.9}]}`
	rows := decodeProductV2Test(t, wire, productSourceLines{143: "Use the panel.", 144: "The panel shall be rated at 12 V."})
	if rows[1]["product_type"] != "equipment" || rows[1]["relation_code"] != "perf" {
		t.Fatalf("type or relation lost: %#v", rows[1])
	}
}

func TestProductsV2RetryIdentifiesTypeAsSeparateFromRelation(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(`{"v":2,"p":[{"n":"Panel","t":"perf","r":"perf","d":"Panel rating","s":[143],"o":"m","q":0.9}]}`), &raw); err != nil {
		t.Fatal(err)
	}
	_, err := decodeProductMergedV2(raw, productSourceLines{143: "Panel rating."})
	if err == nil || !strings.Contains(err.Error(), `product 1 "Panel": t (product type) describes what the product is; r (relationship) describes its relationship`) {
		t.Fatalf("missing targeted retry guidance: %v", err)
	}
}

func TestProductsV2ExplainsCorrectedTypeWithoutConfusingRelation(t *testing.T) {
	rejected := wireMap(t, `{"v":2,"p":[{"n":"sample device","t":"sc","r":"sc","d":"Device scope","s":[10],"o":"d","q":1}]}`)
	accepted := wireMap(t, `{"v":2,"p":[{"n":"sample device","t":"sp","r":"sc","d":"Device scope","s":[10],"o":"d","q":1}]}`)
	description := describeProductCorrection(rejected, accepted)
	for _, want := range []string{`"sample device"`, `t (product type)="sc (scope)"`, `r (relationship)="sc (scope)"`, "valid relationship", `t (product type)="sp (specific product)"`, "specific product"} {
		if !strings.Contains(description, want) {
			t.Errorf("missing %q in explanation: %s", want, description)
		}
	}
	if got := describeProductCorrection(rejected, wireMap(t, `{"v":2,"p":[]}`)); got != "" {
		t.Fatalf("invented a correction for a dropped product: %s", got)
	}
	ambiguous := wireMap(t, `{"v":2,"p":[{"n":"sample device","t":"sp","r":"sc"},{"n":"sample device","t":"eq","r":"sc"}]}`)
	if got := describeProductCorrection(rejected, ambiguous); got != "" {
		t.Fatalf("claimed an ambiguous replacement: %s", got)
	}
}

func TestProductsV2AlertExplainsAcceptedTypeCorrectionAfterRetry(t *testing.T) {
	bad := `{"v":2,"p":[{"n":"sample device","t":"sc","r":"sc","d":"Device scope","s":[10],"o":"d","q":1}]}`
	good := strings.Replace(bad, `"t":"sc"`, `"t":"sp"`, 1)
	var alerts []loggerutil.AlertRecord
	loggerutil.SetAlertSink(func(record loggerutil.AlertRecord) {
		if strings.Contains(record.Message, "ChenWeb#117") {
			alerts = append(alerts, record)
		}
	})
	t.Cleanup(func() { loggerutil.SetAlertSink(nil) })
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(alerts) != 0 {
			t.Error("alert raised before correction finished")
		}
		body, _ := io.ReadAll(r.Body)
		answer := bad
		if requests > 0 {
			answer = good
			if !strings.Contains(string(body), "Replace t (product type)=") {
				t.Error("missing correction in retry")
			}
		}
		requests++
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": answer}}}})
	}))
	defer srv.Close()
	client := &llmclients.OpenAIJSONClient{BaseURL: srv.URL, HTTPClient: srv.Client()}
	p := NewProductsProcessor(nil, nil, client, loggerutil.CreateDefaultLogger("20261209-117"))
	_, err := p.extractProductPayload(context.Background(), client, "extract products merged", "input", "prompt", "test-prompt", "primary-model", productSourceLines{10: "sample device"})
	if err != nil {
		t.Fatal(err)
	}
	if requests != 2 || len(alerts) != 1 {
		t.Fatalf("requests=%d, alerts=%d", requests, len(alerts))
	}
	for _, want := range []string{`t (product type)="sc (scope)"`, `r (relationship)="sc (scope)"`, `t (product type)="sp (specific product)"`, "valid relationship", "The software sent correction instructions.", "Attempt 2 passed"} {
		if !strings.Contains(alerts[0].Message, want) {
			t.Errorf("alert missing %q: %s", want, alerts[0].Message)
		}
	}
	if alerts[0].Level != "WARN" || alerts[0].Attrs["retry_outcome"] != "recovered" {
		t.Fatalf("wrong outcome: %#v", alerts[0])
	}
}

func TestProductsV2RecoversOmittedRelationFromMisplacedType(t *testing.T) {
	wire := `{"v":2,"p":[{"n":"sample device","t":"eq","r":"sc","d":"Defines device","s":[10],"o":"d","q":1},{"n":"sample device","t":"perf","d":"Device must run quietly","s":[10],"o":"m","q":1}]}`
	rows := decodeProductV2Test(t, wire, productSourceLines{10: "sample device must run quietly"})
	if len(rows) != 2 || rows[1]["product_type"] != "equipment" || rows[1]["relation_type"] != "performance_requirement" {
		t.Fatalf("lost type or relation: %#v", rows)
	}
}

func TestProductsV2MissingRelationWithoutIndependentTypeRequestsCorrection(t *testing.T) {
	var raw map[string]any
	json.Unmarshal([]byte(`{"v":2,"p":[{"n":"sample device","t":"perf","d":"Device must run quietly","s":[10],"o":"m","q":1}]}`), &raw)
	_, err := decodeProductMergedV2(raw, productSourceLines{10: "sample device must run quietly"})
	if err == nil || !strings.Contains(err.Error(), "t (product type) describes what the product is") || !strings.Contains(err.Error(), "ChenWeb#48") {
		t.Fatalf("missing correction: %v", err)
	}
}

func TestProductsV2RecoversComparisonParameterKey(t *testing.T) {
	wire := `{"v":2,"p":[{"n":"sample part","t":"cmp","r":"perf","d":"Wear limit","s":[10],"o":"m","q":1,"p":[{"n":"wear","u":"%",">8":""}]}]}`
	rows := decodeProductV2Test(t, wire, productSourceLines{10: "sample part wear shall not exceed 8%"})
	params := rows[0]["relation_details"].(map[string]any)["thresholds_or_parameters"].([]any)
	if len(params) != 1 || params[0].(map[string]any)["value"] != ">8" {
		t.Fatalf("lost value: %#v", params)
	}
}

func TestProductsV2RejectsConflictingComparisonParameters(t *testing.T) {
	for _, param := range []string{`{"n":"wear","v":8,">9":""}`, `{"n":"wear",">8":"","<9":""}`, `{"n":"wear","unknown":""}`, `{"n":"wear",">8":"different"}`} {
		var raw map[string]any
		if err := json.Unmarshal([]byte(`{"v":2,"p":[{"n":"sample part","t":"cmp","r":"perf","d":"Wear limit","s":[10],"o":"m","q":1,"p":[`+param+`]}]}`), &raw); err != nil {
			t.Fatal(err)
		}
		if _, err := decodeProductMergedV2(raw, productSourceLines{10: "Wear limit"}); err == nil {
			t.Fatalf("accepted ambiguous parameter %s", param)
		}
	}
}

func TestProductsV2RetriesMisplacedObligationCode(t *testing.T) {
	for _, code := range []string{"p", "r"} {
		t.Run(code, func(t *testing.T) {
			wire := `{"v":2,"p":[{"n":"sample device","t":"eq","r":"` + code + `","d":"Device installation","s":[10],"o":"` + code + `","q":1}]}`
			var requests []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				requests = append(requests, string(body))
				content := wire
				if len(requests) > 1 {
					content = strings.Replace(wire, `"r":"`+code+`"`, `"r":"inst"`, 1)
				}
				json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": content}}}})
			}))
			defer srv.Close()
			client := &llmclients.OpenAIJSONClient{BaseURL: srv.URL, APIKey: "test", HTTPClient: srv.Client()}
			p := NewProductsProcessor(nil, nil, client, loggerutil.CreateDefaultLogger("20261123-165"))
			got, err := p.extractProductPayload(context.Background(), client, "extract products merged", "input", "prompt", "prompt-extract-products-merged-v3.md", "primary-model", productSourceLines{10: "sample device may be installed"})
			if err != nil {
				t.Fatal(err)
			}
			if len(requests) != 2 || !strings.Contains(requests[1], "ChenWeb#65") || !strings.Contains(requests[1], "obligation") || len(got["products"].([]any)) != 1 {
				t.Fatalf("missing correction or result: requests=%v result=%v", requests, got)
			}
		})
	}
}

func TestProductSpansDropsInvalidHeaderOnlyWithValidDataCitation(t *testing.T) {
	lines := productSourceLines{10: "10#h0: Name | Rating\n10#r1: Sample motor | 20 W"}
	spans, _, err := resolveProductV2Spans([]any{"10#h3", "10#r1"}, lines)
	if err != nil || strings.Join(spans, ",") != "10#r1" {
		t.Fatalf("%v, %v", spans, err)
	}
	for _, citations := range [][]any{{"10#h3"}, {"10#h3", "10#r9"}, {"10#r0", "10#r1"}} {
		if _, _, err := resolveProductV2Spans(citations, lines); err == nil {
			t.Fatalf("unsupported citations accepted: %v", citations)
		}
	}
}

func TestProductMissingLineCorrectionListsSuppliedNeighbours(t *testing.T) {
	_, _, err := resolveProductV2Spans([]any{10}, productSourceLines{9: "Before", 11: "After"})
	if err == nil || !strings.Contains(err.Error(), "nearby supplied lines: [9 11]") {
		t.Fatalf("%v", err)
	}
}

func TestProductMissingRangeEndCorrectionListsSuppliedNeighbours(t *testing.T) {
	_, _, err := resolveProductV2Spans([]any{"150-151"}, productSourceLines{148: "first", 149: "heading", 150: "last"})
	if err == nil || !strings.Contains(err.Error(), "line 151") || !strings.Contains(err.Error(), "nearby supplied lines: [149 150]") {
		t.Fatalf("%v", err)
	}
}

func TestProductMissingRangeEndRetriesSameModel(t *testing.T) {
	bad := `{"v":2,"p":[{"n":"device","t":"eq","r":"test","d":"Inspect device","s":[148,"150-151"],"o":"m","q":1}]}`
	good := strings.Replace(bad, `"150-151"`, `150`, 1)
	var requests []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests = append(requests, string(body))
		content := good
		if len(requests) == 1 {
			content = bad
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": content}}}})
	}))
	defer srv.Close()
	client := &llmclients.OpenAIJSONClient{BaseURL: srv.URL, APIKey: "test", HTTPClient: srv.Client()}
	p := NewProductsProcessor(nil, nil, client, loggerutil.CreateDefaultLogger("20261204-151"))
	result, err := p.extractProductPayload(context.Background(), client, "extract products merged", "input", "prompt", "prompt-extract-products-merged-v3.md", "primary-model", productSourceLines{148: "device", 149: "heading", 150: "device test"})
	if err != nil || len(requests) != 2 || !strings.Contains(requests[1], "nearby supplied lines: [149 150]") || len(result["products"].([]any)) != 1 {
		t.Fatalf("retry failed: requests=%d result=%v err=%v", len(requests), result, err)
	}
}

func TestProductsV2AlertExplainsAcceptedObligationCorrectionAfterRetry(t *testing.T) {
	bad := `{"v":2,"p":[{"n":"sample material","t":"mat","r":"r","d":"Recommended application","s":[10],"o":"r","q":1}]}`
	good := strings.Replace(bad, `"r":"r"`, `"r":"req"`, 1)
	var alerts []loggerutil.AlertRecord
	loggerutil.SetAlertSink(func(record loggerutil.AlertRecord) {
		if strings.Contains(record.Message, "ChenWeb#117") {
			alerts = append(alerts, record)
		}
	})
	t.Cleanup(func() { loggerutil.SetAlertSink(nil) })
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(alerts) != 0 {
			t.Error("alert emitted before final response")
		}
		body, _ := io.ReadAll(r.Body)
		answer := bad
		if requests > 0 {
			answer = good
			if !strings.Contains(string(body), "repeats the obligation code") {
				t.Error("missing targeted correction")
			}
		}
		requests++
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": answer}}}})
	}))
	defer srv.Close()
	client := &llmclients.OpenAIJSONClient{BaseURL: srv.URL, HTTPClient: srv.Client()}
	p := NewProductsProcessor(nil, nil, client, loggerutil.CreateDefaultLogger("20261209-165"))
	_, err := p.extractProductPayload(withLLMUserID(context.Background(), "test-user"), client, "extract products merged", "input", "prompt", "test-prompt", "primary-model", productSourceLines{10: "sample material application is recommended"})
	if err != nil {
		t.Fatal(err)
	}
	if requests != 2 || len(alerts) != 1 {
		t.Fatalf("requests=%d alerts=%d", requests, len(alerts))
	}
	for _, want := range []string{`r (relationship)="r (recommended)" was an obligation code`, `r (relationship)="req (requirement target)"`, `o (obligation)="r (recommended)" remained`, "Attempt 2 passed"} {
		if !strings.Contains(alerts[0].Message, want) {
			t.Errorf("missing %q: %s", want, alerts[0].Message)
		}
	}
	if alerts[0].Level != "WARN" || alerts[0].Attrs["retry_outcome"] != "recovered" {
		t.Fatalf("wrong outcome: %#v", alerts[0])
	}
}

func TestProductsV2ObligationCorrectionRequiresUnambiguousAcceptedRelation(t *testing.T) {
	for _, obligation := range []string{"p", "r"} {
		rejected := wireMap(t, `{"p":[{"n":"sample material","t":"mat","r":"`+obligation+`","o":"`+obligation+`"}]}`)
		valid := `{"n":"sample material","t":"mat","r":"req","o":"` + obligation + `"}`
		if got := describeProductCorrection(rejected, wireMap(t, `{"p":[`+valid+`]}`)); !strings.Contains(got, `r (relationship)="req (requirement target)"`) {
			t.Fatalf("missing correction: %s", got)
		}
		for _, answer := range []string{
			`{"p":[]}`,
			`{"p":[` + valid + `,{"n":"sample material","t":"mat","r":"use","o":"` + obligation + `"}]}`,
			`{"p":[{"n":"other material","t":"mat","r":"req","o":"` + obligation + `"}]}`,
			`{"p":[{"n":"sample material","t":"eq","r":"req","o":"` + obligation + `"}]}`,
			`{"p":[{"n":"sample material","t":"mat","r":"req","o":"m"}]}`,
		} {
			if got := describeProductCorrection(rejected, wireMap(t, answer)); got != "" {
				t.Fatalf("invented correction: %s", got)
			}
		}
	}
}

func TestProductsV2ExplainsCorrectedCitations(t *testing.T) {
	bad := wireMap(t, `{"p":[{"n":"sample device","t":"eq","r":"req","o":"m","s":[484]}]}`)
	good := wireMap(t, `{"p":[{"n":"sample device","t":"eq","r":"req","o":"m","s":[483]}]}`)
	got := describeProductCorrection(bad, good)
	for _, want := range []string{"source citations", "484", "483"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
	if got := describeProductCorrection(bad, wireMap(t, `{"p":[]}`)); got != "" {
		t.Errorf("claimed dropped product correction: %s", got)
	}
	if got := describeProductCorrection(bad, wireMap(t, `{"p":[{"n":"sample device","t":"eq","r":"req","o":"m","s":[483]},{"n":"sample device","t":"eq","r":"req","o":"m","s":[482]}]}`)); got != "" {
		t.Errorf("claimed ambiguous correction: %s", got)
	}
}

func TestProductsV2ExplainsCorrectionsWhenOtherFieldsAlsoChange(t *testing.T) {
	for _, tc := range []struct{ bad, good, want string }{
		{`{"p":[{"n":"sample device","t":"perf","o":"m","s":[10]}]}`, `{"p":[{"n":"sample device","t":"eq","r":"perf","o":"m","s":[10,11]}]}`, "omitted r"},
		{`{"p":[{"n":"sample material","t":"eq","r":"r","o":"r","s":[10]}]}`, `{"p":[{"n":"sample material","t":"pc","r":"req","o":"r","s":[10]}]}`, `r (relationship)="req (requirement target)"`},
		{`{"p":[{"n":"sample part","t":"eq","r":"test","o":"m","s":["20#r1"]}]}`, `{"p":[{"n":"sample part","t":"cmp","r":"test","o":"m","s":["20#h0"]}]}`, "20#h0"},
	} {
		if got := describeProductCorrection(wireMap(t, tc.bad), wireMap(t, tc.good)); !strings.Contains(got, tc.want) {
			t.Errorf("missing %q: %s", tc.want, got)
		}
	}
}

func TestProductObligationErrorExplainsCompactCodes(t *testing.T) {
	for code, meaning := range map[string]string{"p": "permitted", "r": "recommended"} {
		t.Run(code, func(t *testing.T) {
			payload := map[string]any{"v": 2, "p": []any{map[string]any{"n": "example pump", "t": "eq", "r": code, "d": "Example application", "s": []any{10}, "o": code, "q": 1}}}
			_, err := decodeProductMergedV2(payload, productSourceLines{10: "Example pump application"})
			if err == nil {
				t.Fatal("expected invalid relationship")
			}
			for _, want := range []string{`r (relationship)="` + code + ` (` + meaning + `)"`, "o (obligation)", "req (requirement target)"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("missing %q: %v", want, err)
				}
			}
		})
	}
}

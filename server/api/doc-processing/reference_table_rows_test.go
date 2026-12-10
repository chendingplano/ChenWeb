package docprocessing

import (
	"github.com/chendingplano/shared/go/api/loggerutil"
	"reflect"
	"strings"
	"testing"
)

func TestReferenceInSingleRowTableNote(t *testing.T) {
	lines := []Line{{LineNo: 390, LineType: "table", Content: `<table><tr><td>Notes: See STD 16297 and STD 14554 for limits.</td></tr></table>`}}
	mentions := []RefMention{
		{CitedRaw: "STD 16297", SourceLineSpans: []string{"390"}},
		{CitedRaw: "STD 14554", SourceLineSpans: []string{"390"}},
		{CitedRaw: "STD 1629", SourceLineSpans: []string{"390"}},
	}
	applyReferenceTableRows(lines, mentions, nil, 1)
	for i := 0; i < 2; i++ {
		if len(mentions[i].SourceTableRows) != 1 || !reflect.DeepEqual(mentions[i].SourceTableRows[0].Rows, []string{"h0"}) {
			t.Fatalf("mention %d has wrong provenance: %+v", i, mentions[i])
		}
	}
	if len(mentions[2].SourceTableRows) != 0 {
		t.Fatalf("prefix must not match: %+v", mentions[2])
	}
}

func TestReferenceTableRowsDistinctOccurrences(t *testing.T) {
	for _, form := range []string{"listed", "in_text"} {
		t.Run(form, func(t *testing.T) {
			row := func(id string) any {
				return map[string]any{
					"cited_raw": "ISO 9001", "mechanism": "standard_number", "ref_form": form,
					"list_kind": "normative", "source_line_spans": []any{"116"},
					"source_table_rows": []any{"116#" + id},
				}
			}
			raw := parseRefMentions(map[string]any{"references": []any{row("r1"), row("r2"), row("r1")}})
			got := assembleRefMentions(753, raw)
			if len(got) != 2 {
				t.Fatalf("got %d mentions, want two distinct table rows with overlap deduplicated", len(got))
			}
			if got[0].MentionKey == got[1].MentionKey {
				t.Fatal("distinct table rows have the same mention key")
			}
		})
	}
}

func TestReferenceTableRowsEvidenceAndHashes(t *testing.T) {
	lines := []Line{
		{LineNo: 115, LineType: "table-caption", Content: "Table 1 Standards"},
		{LineNo: 116, LineType: "table", Content: `<table><tr><th>Item</th><th>Standard</th></tr><tr><td>Fan</td><td>ISO 9001</td></tr><tr><td>Pump</td><td>ISO 9001</td></tr><tr><td>Motor</td><td>ISO 14001</td></tr></table>`},
		{LineNo: 117, LineType: "paragraph", Content: "See the standards above."},
	}
	cases := []struct {
		name         string
		spans        []string
		refs         []any
		cited        string
		wantRows     []string
		wantEvidence []string
	}{
		{"multiple rows and header", []string{"116"}, []any{"116#h0", "116#r1", "116#r2", "116#r99", "117#r1"}, "ISO 9001", []string{"h0", "r1", "r2"}, []string{"Table 1 Standards", "[h0]", "[r1] Item: Fan", "[r2] Item: Pump"}},
		{"evidence fallback", []string{"116"}, nil, "ISO 14001", []string{"r3"}, []string{"[r3] Item: Motor"}},
		{"mixed prose", []string{"116-117"}, []any{"116#r1"}, "ISO 9001", []string{"r1"}, []string{"See the standards above.", "[r1] Item: Fan"}},
		{"prose rejects row refs", []string{"117"}, []any{"116#r1"}, "ISO 9001", nil, []string{"See the standards above."}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			refs := tableRowRefsFromValue(c.refs)
			for i := range refs {
				refs[i].RowHash = map[string]string{"r1": "untrusted model hash"}
			}
			ms := []RefMention{{CitedRaw: c.cited, SourceLineSpans: c.spans, SourceTableRows: refs, Evidence: "See the standards above."}}
			applyReferenceTableRows(lines, ms, nil, 753)
			var rows []string
			for _, ref := range ms[0].SourceTableRows {
				rows = append(rows, ref.Rows...)
				for _, id := range ref.Rows {
					if len(ref.RowHash[id]) != 12 || ref.RowHash[id] == "untrusted model hash" {
						t.Fatalf("row %s has no system hash: %+v", id, ref)
					}
				}
			}
			if !reflect.DeepEqual(rows, c.wantRows) {
				t.Fatalf("rows=%v want %v", rows, c.wantRows)
			}
			for _, want := range c.wantEvidence {
				if !strings.Contains(ms[0].Evidence, want) {
					t.Fatalf("evidence %q missing %q", ms[0].Evidence, want)
				}
			}
			if c.name == "multiple rows and header" && strings.Contains(ms[0].Evidence, "Motor") {
				t.Fatal("evidence contains unrelated row")
			}
		})
	}
}

func TestReferenceTableRowsLargeTableUnmatched(t *testing.T) {
	html := "<table><tr><th>Item</th></tr>"
	for i := 0; i < 6; i++ {
		html += "<tr><td>Unrelated</td></tr>"
	}
	html += "</table>"
	ms := []RefMention{{CitedRaw: "ISO 9001", SourceLineSpans: []string{"116"}, SourceTableRows: []TableRowRef{{Line: 116, Rows: []string{"r99"}}}, Evidence: "Original evidence"}}
	applyReferenceTableRows([]Line{{LineNo: 116, LineType: "table", Content: html}}, ms, nil, 753)
	if len(ms[0].SourceTableRows) != 0 || ms[0].Evidence != "Original evidence" {
		t.Fatalf("unmatched rows must retain original evidence and no provenance: %+v", ms[0])
	}
}

func TestReferenceTableRowsKeyIgnoresHashesAndOrder(t *testing.T) {
	a := RefMention{InputRecordID: 753, SourceLineSpans: []string{"116"}, CitedRaw: "ISO 9001",
		SourceTableRows: []TableRowRef{{Line: 116, Rows: []string{"r2", "r1"}, RowHash: map[string]string{"r1": "old"}}}}
	b := a
	b.SourceTableRows = []TableRowRef{{Line: 116, Rows: []string{"r1", "r2"}, RowHash: map[string]string{"r1": "new"}}}
	if refMentionKey(a) != refMentionKey(b) {
		t.Fatal("row order and content hashes must not change occurrence identity")
	}
}

func TestReferenceTableRowsHeaderlessFirstListedEntry(t *testing.T) {
	html := "<table><tr><td>ISO 9001</td><td>Quality management</td></tr>"
	for i := 0; i < 7; i++ {
		html += "<tr><td>ISO 14001</td><td>Environmental management</td></tr>"
	}
	html += "</table>"
	lines := []Line{{LineNo: 51, LineType: "table", Content: html}}
	mentions := []RefMention{
		{RefForm: "listed", CitedRaw: "ISO 9001", SourceLineSpans: []string{"51"}, Evidence: "ISO 9001 | Quality management"},
		{RefForm: "listed", CitedRaw: "ISO 9001", SourceLineSpans: []string{"51"}, SourceTableRows: []TableRowRef{{Line: 51, Rows: []string{"r1"}}}},
	}
	applyReferenceTableRows(lines, mentions, nil, 1)
	for _, mention := range mentions {
		if refs := mention.SourceTableRows; len(refs) != 1 || !reflect.DeepEqual(refs[0].Rows, []string{"h0"}) {
			t.Fatalf("expected first row provenance, got %#v", refs)
		}
		if !strings.Contains(mention.Evidence, "Quality management") || strings.Contains(mention.Evidence, "ISO 14001") {
			t.Fatalf("incorrect reference evidence %q", mention.Evidence)
		}
	}
}

func TestListedReferenceHeaderWithListMarker(t *testing.T) {
	for _, prefix := range []string{"—", "–", "-", "•", "·", ""} {
		grid, err := ParseTableGrid(`<table><tr><td>` + prefix + `EX 41—93</td></tr><tr><td>EX 42—94</td></tr></table>`)
		if err != nil {
			t.Fatal(err)
		}
		if row, ok := listedReferenceHeaderRow(grid, "EX 41—93"); !ok || row.ID != "h0" {
			t.Fatalf("prefix %q: %+v, %t", prefix, row, ok)
		}
	}
	grid, _ := ParseTableGrid(`<table><tr><td>—EX 41—93</td></tr><tr><td>•EX 41—93</td></tr></table>`)
	if _, ok := listedReferenceHeaderRow(grid, "EX 41—93"); ok {
		t.Fatal("duplicate reference must remain ambiguous")
	}
}

func TestReferenceHeaderIdentifierDoesNotRequireListedForm(t *testing.T) {
	mentions := []RefMention{{CitedRaw: "EX 41—93", RefForm: "in_text", SourceLineSpans: []string{"20"}}}
	applyReferenceTableRows([]Line{{LineNo: 20, LineType: "table", Content: `<table><tr><td>—EX 41—93</td></tr><tr><td>—EX 42—94</td></tr></table>`}}, mentions, nil, 1)
	if len(mentions[0].SourceTableRows) != 1 || mentions[0].SourceTableRows[0].Rows[0] != "h0" {
		t.Fatalf("%+v", mentions)
	}
}

func TestReferenceContinuationTableMatchesHeaderAndDataRowByPipeEvidence(t *testing.T) {
	html := `<table>` +
		`<tr><td>1.1</td><td>Opening check</td><td></td><td>2.1</td><td>STD-1/B2 has differing requirements (cf. STD-2).</td></tr>` +
		`<tr><td>1.2</td><td>Middle check</td><td></td><td>2.2</td><td>STD-1/B2 has differing requirements.</td></tr>` +
		`<tr><td>1.3</td><td>Third check</td><td></td><td>2.3</td><td>STD-1/B2 has differing requirements.</td></tr>` +
		`<tr><td>1.4</td><td>Fourth check</td><td></td><td>2.4</td><td>STD-1/B2 has differing requirements.</td></tr>` +
		`<tr><td>1.5</td><td>Fifth check</td><td></td><td>2.5</td><td>STD-1/B2 has differing requirements.</td></tr>` +
		`<tr><td>1.6</td><td>Sixth check</td><td></td><td>2.6</td><td>STD-1/B2 has differing requirements.</td></tr>` +
		`<tr><td>1.7</td><td>Final check</td><td></td><td>2.7</td><td>STD-1/B2 has differing requirements.</td></tr>` +
		`</table>`
	mentions := []RefMention{
		{
			CitedRaw:        "STD-1/B2",
			RefForm:         "in_text",
			Evidence:        "1.1 | Opening check |  | 2.1 | STD-1/B2 has differing requirements (cf. STD-2).",
			SourceLineSpans: []string{"50"},
		},
		{
			CitedRaw:        "STD-2",
			RefForm:         "in_text",
			Evidence:        "1.1 | Opening check |  | 2.1 | STD-1/B2 has differing requirements (cf. STD-2).",
			SourceLineSpans: []string{"50"},
		},
		{
			CitedRaw:        "STD-1/B2",
			RefForm:         "in_text",
			Evidence:        "1.7 | Final check |  | 2.7 | STD-1/B2 has differing requirements.",
			SourceLineSpans: []string{"50"},
		},
	}
	applyReferenceTableRows([]Line{{LineNo: 50, LineType: "table", Content: html}}, mentions, nil, 1)
	wantRows := []string{"h0", "h0", "r6"}
	for i, want := range wantRows {
		if len(mentions[i].SourceTableRows) != 1 || len(mentions[i].SourceTableRows[0].Rows) != 1 || mentions[i].SourceTableRows[0].Rows[0] != want {
			t.Fatalf("mention[%d] got %+v, want row %s", i, mentions[i].SourceTableRows, want)
		}
	}
}

func TestInternalTablePointerUsesItsCitedProseEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, prose, cited             string
		internal, inTable, wantWarning bool
	}{
		{"whole-table target", "See Table 7 for the test items.", "Table 7", true, false, false},
		{"different table number", "See Table 70 for the test items.", "Table 7", true, false, true},
		{"missing prose evidence", "Read the test items below.", "Table 7", true, false, true},
		{"external reference", "See Table 7 for the test items.", "Table 7", false, false, true},
		{"reference in a table", "Read the items below.", "Table 7", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			table := `<table><tr><th>item</th></tr>`
			for i := 0; i < 7; i++ {
				text := "unrelated item"
				if i == 0 && tc.inTable {
					text = "Table 7"
				}
				table += `<tr><td>` + text + `</td></tr>`
			}
			table += `</table>`
			lines := []Line{{LineNo: 10, LineType: "paragraph", Content: tc.prose}, {LineNo: 11, LineType: "table-caption", Content: "Table 7 Test items"}, {LineNo: 12, LineType: "table", Content: table}}
			mentions := []RefMention{{CitedRaw: tc.cited, Internal: tc.internal, Mechanism: "structural_reference", TargetSubtypeLabel: "table", SourceLineSpans: []string{"10-12"}, Evidence: tc.prose}}
			warnings := 0
			loggerutil.SetAlertSink(func(r loggerutil.AlertRecord) {
				if strings.Contains(r.Message, "no row match") {
					warnings++
				}
			})
			defer loggerutil.SetAlertSink(nil)
			applyReferenceTableRows(lines, mentions, loggerutil.CreateDefaultLogger("20261209-120"), 1)
			if (warnings > 0) != tc.wantWarning {
				t.Fatalf("warnings=%d wantWarning=%t", warnings, tc.wantWarning)
			}
			if tc.inTable && len(mentions[0].SourceTableRows) == 0 {
				t.Fatal("table occurrence lost its row")
			}
			if !tc.inTable && mentions[0].Evidence != tc.prose {
				t.Fatal("prose evidence changed")
			}
		})
	}
}

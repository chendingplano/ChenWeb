package docprocessing

import (
	"strings"
	"testing"
)

// A table that continues on the next page without repeating its header makes the
// parser treat the first data row as a header. That row can carry the unit inside
// the label cell, "name(unit) | ≤ value", and a one-character metric name.
func TestHeaderRowLabelWithParenthesizedUnit(t *testing.T) {
	lines := []Line{
		{LineNo: 57, LineType: "table-caption", Content: "Table 2 sample indicators"},
		{LineNo: 59, LineType: "table", Content: `<table><tr><td>item</td><td>requirement</td></tr><tr><td>汞(mg/kg)</td><td>≤ 1</td></tr></table>`},
		{LineNo: 60, LineType: "table-image", Content: "page_5_table_1.jpg"},
		{LineNo: 61, LineType: "table", Content: `<table><tr><td>镉(mg/kg)</td><td>≤ 5</td></tr><tr><td>砷(mg/kg)</td><td>≤ 2</td></tr><tr><td>菌落总数(CFU/g)</td><td>≤ 1000</td></tr></table>`},
	}
	for _, tc := range []struct {
		name, value, unit string
		wantCell          string // "" = the row must not be cited
	}{
		{"镉", "5", "mg/kg", "h0:c2"},
		{"镉", "2", "mg/kg", ""},  // 2 belongs to the next row
		{"镉", "5", "g/kg", ""},   // wrong unit
		{"镉", "5", "CFU/g", ""},  // unit of another row
		{"铅", "5", "mg/kg", ""},  // wrong name
		{"镉铬", "5", "mg/kg", ""}, // longer name that merely contains the label
	} {
		metric := map[string]any{"metric_name": tc.name, "metric_value": tc.value, "metric_unit": tc.unit,
			"source_line_spans": []string{"61"}, "source_table_rows": []string{"61#h0"}}
		got := buildTableMetricContext(newTableLineIndex(lines), metric)
		cited := ""
		if len(got.Refs) > 0 && len(got.Refs[0].Cells) > 0 {
			cited = strings.Join(got.Refs[0].Cells, ",")
		}
		if cited != tc.wantCell {
			t.Fatalf("%+v: cited cells %q, outcome %q, ctx %q", tc, cited, got.Outcome, got.Context)
		}
		if tc.wantCell != "" && (!strings.Contains(got.Context, "镉(mg/kg)") || !strings.Contains(got.Context, "[h0:c2] ≤ 5") || strings.Contains(got.Context, "砷")) {
			t.Fatalf("%+v: context lacks the cited row: %q", tc, got.Context)
		}
	}
}

func TestHeaderRowLabelWithParenthesizedUnitLatexSymbol(t *testing.T) {
	lines := []Line{
		{LineNo: 62, LineType: "table", Content: `<table><tr><td>镉(mg/kg)</td><td>$\leqslant$ 5</td></tr><tr><td>砷(mg/kg)</td><td>$\leqslant$ 2</td></tr></table>`},
	}
	metric := map[string]any{"metric_name": "镉", "metric_value": "5", "metric_unit": "mg/kg",
		"source_line_spans": []string{"62"}, "source_table_rows": []string{"62#h0"}}
	got := buildTableMetricContext(newTableLineIndex(lines), metric)
	if len(got.Refs) != 1 || strings.Join(got.Refs[0].Cells, ",") != "h0:c2" {
		t.Fatalf("outcome %q refs %+v ctx %q", got.Outcome, got.Refs, got.Context)
	}
}

package docprocessing

import (
	"strings"
	"testing"
)

func citedHeaderCells(lines []Line, lineNo, rowID string, metric map[string]any) string {
	metric["source_line_spans"] = []string{lineNo}
	metric["source_table_rows"] = []string{lineNo + "#" + rowID}
	got := buildTableMetricContext(newTableLineIndex(lines), metric)
	if len(got.Refs) == 0 {
		return ""
	}
	return strings.Join(got.Refs[0].Cells, ",")
}

// A ratio value such as 3000:1 sits in a cell with a comparator, "≥3000:1".
func TestHeaderRatioValueWithComparator(t *testing.T) {
	lines := []Line{{LineNo: 264, LineType: "table", Content: `<table><tr><td></td><td>contrast</td><td>≥3000:1</td><td></td></tr><tr><td rowspan="2">processing</td><td>bit depth</td><td>16</td><td></td></tr><tr><td>gray levels</td><td>65536</td><td></td></tr></table>`}}
	for _, tc := range []struct{ value, unit, want string }{
		{"3000:1", "ratio", "h0:c3"},
		{"4000:1", "ratio", ""},
		{"300:1", "ratio", ""},
		{"3000:1", "%", ""},
	} {
		got := citedHeaderCells(lines, "264", "h0", map[string]any{"metric_name": "contrast", "metric_value": tc.value, "metric_unit": tc.unit})
		if got != tc.want {
			t.Fatalf("%+v: cited %q", tc, got)
		}
	}
}

// A value without a unit ("-") is a bare number behind a comparator, and the row's own
// labels carry the condition.
func TestHeaderUnitlessLimitNeedsRowCondition(t *testing.T) {
	lines := []Line{
		{LineNo: 88, LineType: "table", Content: `<table><tr><td colspan="2">area</td><td>plane</td><td>glare value</td></tr><tr><td rowspan="2">living room</td><td>general</td><td rowspan="2">0.75m plane</td><td>-</td></tr><tr><td>reading</td><td>&lt;19</td></tr></table>`},
		{LineNo: 89, LineType: "table-image", Content: "p.jpg"},
		{LineNo: 90, LineType: "table", Content: `<table><tr><td rowspan="2">bedroom</td><td>general</td><td rowspan="2">0.75m plane</td><td>-</td></tr><tr><td>bedside, reading</td><td>&lt;19</td></tr><tr><td rowspan="2">kitchen</td><td>general</td><td>0.75m plane</td><td>-</td></tr><tr><td>counter</td><td>surface</td><td>&lt;19</td></tr></table>`},
	}
	for _, tc := range []struct{ value, unit, condition, want string }{
		{"19", "-", "area: bedroom; activity: bedside, reading; plane: 0.75m plane", "h1:c4"},
		{"19", "-", "area: bedroom", "h1:c4"},
		{"20", "-", "area: bedroom", ""},
		{"19", "-", "area: kitchen", ""},
		{"19", "-", "", ""},
		{"19", "mm", "area: bedroom", ""},
	} {
		got := citedHeaderCells(lines, "90", "h1", map[string]any{"metric_name": "glare value", "metric_value": tc.value, "metric_unit": tc.unit, "condition": tc.condition})
		if got != tc.want {
			t.Fatalf("%+v: cited %q", tc, got)
		}
	}
}

// A continuation table without a header writes limits as prose ("not greater than 1.0").
// The grade columns are named only in the previous page's header.
func TestHeaderProseLimitsUsePreviousPageColumns(t *testing.T) {
	lines := []Line{
		{LineNo: 58, LineType: "table", Content: `<table><tr><td colspan="4">item</td><td colspan="3">index</td></tr><tr><td colspan="2">defect</td><td>unit</td><td>size</td><td>superior</td><td>first</td><td>qualified</td></tr><tr><td colspan="2">deformation</td><td>height,mm</td><td>plate</td><td>1.0</td><td>1.5</td><td>2.0</td></tr></table>`},
		{LineNo: 59, LineType: "table-image", Content: "p.jpg"},
		{LineNo: 60, LineType: "table", Content: `<table><tr><td rowspan="4"></td><td rowspan="4"></td><td>small</td><td>不大于1.0</td><td>不大于1.5</td><td>不大于2.0</td></tr><tr><td>medium</td><td>不大于1.5</td><td>不大于2.0</td><td>不大于2.5</td></tr><tr><td>large</td><td>不大于2.0</td><td>不大于3.0</td><td>不大于3.0</td></tr><tr><td>extra</td><td>不大于长径的1.0%</td><td>不大于长径的1.3%</td><td>不大于长径的1.5%</td></tr></table>`},
	}
	type tc struct{ value, size, grade, unit, row, want string }
	for _, c := range []tc{
		{"1.0", "small", "superior", "mm", "h0", "h0:c4"},
		{"1.5", "small", "first", "mm", "h0", "h0:c5"},
		{"2.0", "small", "qualified", "mm", "h0", "h0:c6"},
		{"1.5", "medium", "superior", "mm", "h1", "h1:c4"},
		{"2.5", "medium", "qualified", "mm", "h1", "h1:c6"},
		{"2.0", "large", "superior", "mm", "h2", "h2:c4"},
		{"3.0", "large", "first", "mm", "h2", "h2:c5"},     // two cells say 3.0: the grade picks one
		{"3.0", "large", "qualified", "mm", "h2", "h2:c6"}, // two cells say 3.0: the grade picks one
		{"1.0", "small", "first", "mm", "h0", ""},          // 1.0 is the superior column
		{"1.0", "medium", "superior", "mm", "h0", ""},      // right value, wrong size
		{"1.0", "medium", "superior", "mm", "h1", ""},      // wrong size row
		{"1.0", "small", "superior", "kg", "h0", ""},       // unit never appears in the tables
		{"1.0", "small", "", "mm", "h0", "h0:c4"},          // size alone still identifies one cell
		{"3.0", "large", "", "mm", "h2", ""},               // size alone leaves two cells
		{"1.0", "", "", "mm", "h0", ""},                    // no condition at all
	} {
		cond := ""
		if c.size != "" {
			cond = "size: " + c.size
		}
		if c.grade != "" {
			cond += "; grade: " + c.grade
		}
		got := citedHeaderCells(lines, "60", c.row, map[string]any{"metric_name": "deformation", "metric_value": c.value, "metric_unit": c.unit, "condition": cond})
		if got != c.want {
			t.Fatalf("%+v: cited %q", c, got)
		}
	}
}

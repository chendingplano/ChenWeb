package docprocessing

import (
	"fmt"
	"regexp"
	"strings"
)

// A table that continues on the next page without its column titles makes the
// parser label the first rows of the continuation as headers. Their limits are
// often a bare number behind a comparison sign or limit phrase, with no unit:
// "<19", "不大于1.0" (ChenWeb#127, ChenWeb#128).

const tableLimitPhrases = `(?:不大于|不小于|不超过|不少于|不多于|不低于|不高于|≤|≥|<|>)?`

// previousTableGrid returns the adjacent table above lineNo, skipping only the
// image and caption lines a page break leaves between two parts of one table.
func (idx *tableLineIndex) previousTableGrid(lineNo int) (*TableGrid, bool) {
	for n := lineNo - 1; n >= lineNo-8 && n > 0; n-- {
		line, exists := idx.byNo[n]
		if !exists {
			continue
		}
		if line.LineType == "table-image" || line.LineType == "image" || line.LineType == "table-caption" {
			continue
		}
		return idx.grid(n)
	}
	return nil, false
}

func tableGridText(g *TableGrid) string {
	if g == nil {
		return ""
	}
	var b strings.Builder
	for _, r := range append(append([]TableRow(nil), g.Headers...), g.Rows...) {
		b.WriteString(strings.Join(r.Cells, ""))
	}
	return normalizeTableMatchText(b.String())
}

// metricLimitCells finds the one cell of a cited header row that states the
// metric's limit without a unit. Every condition the metric names must appear in
// the row or in the cell's column title, taken from the end of the previous page's
// header, aligned from the right. Zero or several matching cells cite nothing.
func (idx *tableLineIndex) metricLimitCells(lineNo int, g *TableGrid, row TableRow, metric map[string]any) ([]string, string) {
	value := normalizeTableMatchText(asString(metric["metric_value"]))
	if !tableMetricScalarPattern.MatchString(value) {
		return nil, ""
	}
	var qualifiers []string
	for _, clause := range strings.FieldsFunc(asString(metric["condition"]), func(r rune) bool { return r == ';' || r == '；' }) {
		if _, after, ok := strings.Cut(strings.NewReplacer("：", ":").Replace(clause), ":"); ok {
			clause = after
		}
		if q := normalizeTableMatchText(clause); q != "" {
			qualifiers = append(qualifiers, q)
		}
	}
	if len(qualifiers) == 0 {
		return nil, ""
	}
	previous, _ := idx.previousTableGrid(lineNo)
	unit := normalizeTableMatchText(firstNonEmptyTrimmed(asString(metric["unit"]), asString(metric["metric_unit"])))
	if unit != "" && unit != "-" && unit != "—" && unit != "无" {
		if !strings.Contains(tableGridText(g)+tableGridText(previous), unit) {
			return nil, ""
		}
	}
	var labels []string
	if previous != nil && len(previous.Columns) >= len(row.Cells) {
		labels = previous.Columns[len(previous.Columns)-len(row.Cells):]
	}
	rowText := normalizeTableMatchText(strings.Join(row.Cells, ""))
	limit := regexp.MustCompile(`^` + tableLimitPhrases + regexp.QuoteMeta(value) + `$`)
	var matched []int
	for i, cell := range row.Cells {
		if i < len(row.Spans) && row.Spans[i] == 0 || !limit.MatchString(normalizeTableMatchText(cell)) {
			continue
		}
		label := ""
		if i < len(labels) {
			label = normalizeTableMatchText(labels[i])
		}
		all := true
		for _, q := range qualifiers {
			all = all && (strings.Contains(rowText, q) || (label != "" && strings.Contains(label, q)))
		}
		if all {
			matched = append(matched, i)
		}
	}
	if len(matched) != 1 {
		return nil, ""
	}
	id := fmt.Sprintf("%s:c%d", row.ID, matched[0]+1)
	var shown []string
	for i, cell := range row.Cells {
		if strings.TrimSpace(cell) != "" && !(i < len(row.Spans) && row.Spans[i] == 0) && i != matched[0] {
			shown = append(shown, cell)
		}
	}
	text := "[" + row.ID + "] " + truncateRunesEllipsis(strings.Join(shown, " | "), tableContextMaxCellRunes) + "\n[" + id + "] " + row.Cells[matched[0]]
	return []string{id}, text
}

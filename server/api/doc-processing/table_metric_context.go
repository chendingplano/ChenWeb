package docprocessing

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"golang.org/x/text/unicode/norm"
)

// TableRowRef records which logical rows of a table line an artifact came from
// (kb.metrics.source_table_rows and kb.ref_mentions.source_table_rows). Row IDs are TableGrid IDs ("r1", "h0"); RowHash is
// always computed by the system from the grid, never taken from the LLM, so a stale
// reference (the table was reparsed and the row changed) can be detected.
type TableRowRef struct {
	Line    int               `json:"line"`
	Rows    []string          `json:"rows"`
	Cells   []string          `json:"cells,omitempty"` // "r1:c5" or "r12:c1:nb": a cell or labelled note, highlighted instead of the row
	RowHash map[string]string `json:"row_hash,omitempty"`
}

// tableRowRefsFromValue normalizes the accepted shapes of source_table_rows into
// merged, sorted refs (one per line):
//   - LLM output: []any{"116#r1", "116#r2"}
//   - stored JSON: []any{map{"line":116,"rows":[...],"row_hash":{...}}}
//   - in-process: []TableRowRef
//
// Malformed entries are dropped.
func tableRowRefsFromValue(value any) []TableRowRef {
	var refs []TableRowRef
	switch v := value.(type) {
	case []TableRowRef:
		refs = append(refs, v...)
	case []string:
		for _, s := range v {
			if r, ok := parseTableRowCitation(s); ok {
				refs = append(refs, r)
			}
		}
	case []any:
		for _, item := range v {
			switch it := item.(type) {
			case string:
				if r, ok := parseTableRowCitation(it); ok {
					refs = append(refs, r)
				}
			case map[string]any:
				line := int(toFloat(it["line"]))
				if line <= 0 {
					continue
				}
				r := TableRowRef{Line: line}
				for _, id := range toStringSlice(it["rows"]) {
					if isTableRowID(id) {
						r.Rows = append(r.Rows, id)
					}
				}
				for _, id := range toStringSlice(it["cells"]) {
					if isTableCellID(id) {
						r.Cells = append(r.Cells, id)
					}
				}
				if hm, ok := it["row_hash"].(map[string]any); ok {
					r.RowHash = map[string]string{}
					for k, hv := range hm {
						r.RowHash[k] = asString(hv)
					}
				}
				if len(r.Rows) > 0 {
					refs = append(refs, r)
				}
			}
		}
	}
	return mergeTableRowRefs(refs)
}

// parseTableRowCitation parses "116#r1" into a single-row ref.
func parseTableRowCitation(s string) (TableRowRef, bool) {
	line, id, ok := strings.Cut(strings.TrimSpace(s), "#")
	if !ok {
		return TableRowRef{}, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(line))
	id = strings.TrimSpace(id)
	if err != nil || n <= 0 || !isTableRowID(id) {
		return TableRowRef{}, false
	}
	return TableRowRef{Line: n, Rows: []string{id}}, true
}

func isTableRowID(id string) bool {
	if len(id) < 2 || (id[0] != 'r' && id[0] != 'h') {
		return false
	}
	n, err := strconv.Atoi(id[1:])
	return err == nil && n >= 0 && (id[0] == 'h' || n >= 1)
}

// isTableCellID accepts "r1:c5" with an optional note suffix such as ":nb".
func isTableCellID(id string) bool {
	if cell, label, ok := strings.Cut(id, ":n"); ok {
		return len(label) == 1 && label[0] >= 'a' && label[0] <= 'z' && isTableCellID(cell) && !strings.Contains(cell, ":n")
	}
	row, col, ok := strings.Cut(id, ":c")
	n, err := strconv.Atoi(col)
	return ok && strings.HasPrefix(row, "r") && isTableRowID(row) && err == nil && n >= 1
}

// mergeTableRowRefs unions refs per line; row IDs are de-duplicated and sorted in
// grid order (h* before r*, numerically). Hashes are kept when present.
func mergeTableRowRefs(refs []TableRowRef) []TableRowRef {
	if len(refs) == 0 {
		return nil
	}
	byLine := map[int]*TableRowRef{}
	var lines []int
	for _, r := range refs {
		cur, ok := byLine[r.Line]
		if !ok {
			cur = &TableRowRef{Line: r.Line}
			byLine[r.Line] = cur
			lines = append(lines, r.Line)
		}
		for _, id := range r.Rows {
			if !containsString(cur.Rows, id) {
				cur.Rows = append(cur.Rows, id)
			}
		}
		for _, id := range r.Cells {
			if !containsString(cur.Cells, id) {
				cur.Cells = append(cur.Cells, id)
			}
		}
		for _, id := range r.Rows {
			if h := r.RowHash[id]; h != "" {
				if cur.RowHash == nil {
					cur.RowHash = map[string]string{}
				}
				cur.RowHash[id] = h
			}
		}
	}
	sort.Ints(lines)
	out := make([]TableRowRef, 0, len(lines))
	for _, l := range lines {
		r := byLine[l]
		sort.Slice(r.Rows, func(i, j int) bool { return tableRowOrder(r.Rows[i]) < tableRowOrder(r.Rows[j]) })
		sort.Strings(r.Cells)
		out = append(out, *r)
	}
	return out
}

func tableRowOrder(id string) int {
	n, _ := strconv.Atoi(id[1:])
	if id[0] == 'h' {
		return n
	}
	return 1000 + n
}

// parseTableRowRefs decodes the stored JSONB value; empty/invalid → nil.
func parseTableRowRefs(raw string) []TableRowRef {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil
	}
	return tableRowRefsFromValue(v)
}

// sourceTableRowsSQLValue is the bind value for artifact source_table_rows:
// NULL when the artifact has no row references.
func sourceTableRowsSQLValue(value any) any {
	refs := tableRowRefsFromValue(value)
	if len(refs) == 0 {
		return nil
	}
	bs, err := json.Marshal(refs)
	if err != nil {
		return nil
	}
	return string(bs)
}

// Stored-context caps (design D5). Neighbor rows are never stored; see tableContextWindow.
const (
	tableContextMaxCellRunes  = 400
	tableContextMaxTotalRunes = 2000
	// tableContextSmallTable: when no row can be matched, a table with at most this
	// many data rows is included whole.
	tableContextSmallTable = 5
	// tableCaptionLookback is how many lines before a table line its captions may sit
	// (MinerU writes table-caption line(s), table-image, table).
	tableCaptionLookback = 5
)

// Row-selection outcomes, logged and counted by the backfill.
const (
	tableRowsFromStoredRefs = "stored_refs"
	tableRowsFromEvidence   = "evidence"
	tableRowsFromLLM        = "llm_rows"
	tableRowsWholeTable     = "whole_table"
	tableRowsUnmatched      = "unmatched"
)

// tableLineIndex gives the context builder access to a record's lines by number and
// caches parsed grids, so a record's tables are parsed once however many metrics
// point at them.
type tableLineIndex struct {
	byNo  map[int]Line
	grids map[int]*TableGrid
}

func newTableLineIndex(lines []Line) *tableLineIndex {
	idx := &tableLineIndex{byNo: make(map[int]Line, len(lines)), grids: map[int]*TableGrid{}}
	for _, l := range lines {
		idx.byNo[l.LineNo] = l
	}
	return idx
}

func (x *tableLineIndex) grid(lineNo int) (*TableGrid, bool) {
	if g, ok := x.grids[lineNo]; ok {
		return g, g != nil
	}
	l, ok := x.byNo[lineNo]
	if !ok || l.LineType != "table" {
		x.grids[lineNo] = nil
		return nil, false
	}
	g, err := ParseTableGrid(l.Content)
	if err != nil {
		g = nil
	}
	x.grids[lineNo] = g
	return g, g != nil
}

// caption returns the table-caption lines just before a table line, joined in
// document order. MinerU can emit several (e.g. "表 1 …" then "单位为毫米").
func (x *tableLineIndex) caption(tableLineNo int) string {
	var parts []string
	for n := tableLineNo - 1; n >= tableLineNo-tableCaptionLookback && n > 0; n-- {
		l, ok := x.byNo[n]
		if !ok {
			continue
		}
		if l.LineType == "table-caption" {
			if c := strings.TrimSpace(l.Content); c != "" {
				parts = append([]string{c}, parts...)
			}
			continue
		}
		if l.LineType != "table-image" {
			break
		}
	}
	return strings.Join(parts, " ")
}

// tableMetricContextResult is what buildTableMetricContext decided for one metric.
type tableMetricContextResult struct {
	Context  string        // "" when the metric has no parseable table line
	Refs     []TableRowRef // rows used, with system-computed hashes
	Outcome  string        // per the tableRowsFrom*/tableRows* constants, worst across tables
	HasTable bool
}

// buildTableMetricContext builds the stored metric_context for a metric whose
// source_line_spans cover a table line: the caption plus each matched row rendered as
// "[r1] column: value | …". A unique value in the metric's named column takes
// precedence, including over previously saved incorrect refs. Otherwise (design D5): stored refs
// whose hashes still match → a single best evidence-matching row → LLM-cited rows that
// exist → a cited full-width header note naming the metric → a unique row containing
// the value with its unit → the whole table when it has
// ≤5 data rows → no match (the LLM context is kept). An exact row label plus column
// heading in a metric name can narrow an otherwise uncited or whole-table metric.
// When the spans also cover prose lines, the LLM context is kept and the table block
// is appended after it.
func buildTableMetricContext(idx *tableLineIndex, metric map[string]any) tableMetricContextResult {
	var res tableMetricContextResult
	var tableLines []int
	hasProse := false
	for _, span := range normalizeSourceLineSpans(metric["source_line_spans"]) {
		start, end, ok := parseMetricLineSpan(span)
		if !ok {
			continue
		}
		for n := start; n <= end; n++ {
			l, ok := idx.byNo[n]
			if !ok {
				continue
			}
			switch l.LineType {
			case "table":
				if _, ok := idx.grid(n); ok {
					tableLines = append(tableLines, n)
				}
			case "table-caption", "table-image", "image":
			default:
				hasProse = true
			}
		}
	}
	if len(tableLines) == 0 {
		return res
	}
	res.HasTable = true

	cited := map[int]TableRowRef{}
	for _, r := range tableRowRefsFromValue(metric["source_table_rows"]) {
		cited[r.Line] = r
		if slices.Contains(tableLines, r.Line) {
			continue
		}
		// A page break can separate a header-only fragment from its values.
		// Honor an explicit continuation row only when the next table is
		// adjacent and that row contains the complete saved value (ChenWeb#69).
		g, ok := idx.grid(r.Line)
		if !ok || len(r.Rows) != 1 {
			continue
		}
		row, ok := g.Row(r.Rows[0])
		if !ok || (r.RowHash[row.ID] != "" && r.RowHash[row.ID] != row.Hash) {
			continue
		}
		if cells, _ := tableMetricHeaderQuantity(row, metric); len(cells) == 0 {
			continue
		}
		for i, n := range tableLines {
			header, _ := idx.grid(n)
			if len(header.Rows) != 0 || r.Line <= n || r.Line-n > 8 {
				continue
			}
			adjacent := true
			for between := n + 1; between < r.Line; between++ {
				line, exists := idx.byNo[between]
				if !exists || (line.LineType != "table-image" && line.LineType != "image" && line.LineType != "table-caption") {
					adjacent = false
					break
				}
			}
			if adjacent {
				tableLines[i] = r.Line
				spans := normalizeSourceLineSpans(metric["source_line_spans"])
				metric["source_line_spans"] = append(spans, strconv.Itoa(r.Line))
				break
			}
		}
	}
	evidence := tableMetricEvidence(metric)
	metricName := normalizeTableMatchText(asString(metric["metric_name"]))
	outcomeRank := map[string]int{tableRowsFromStoredRefs: 0, tableRowsFromEvidence: 1, tableRowsFromLLM: 2, tableRowsWholeTable: 3, tableRowsUnmatched: 4}
	res.Outcome = tableRowsFromStoredRefs

	var blocks []string
	for _, n := range tableLines {
		g, _ := idx.grid(n)
		// Some tables carry quantitative prose in an inferred header row.
		// Keep an explicit citation to that paragraph instead of choosing a
		// nearby data row that happens to repeat the same number (ChenWeb#60).
		if ids := cited[n].Rows; len(ids) == 1 && len(cited[n].Cells) == 0 {
			if row, ok := g.Row(ids[0]); ok && (cited[n].RowHash[row.ID] == "" || cited[n].RowHash[row.ID] == row.Hash) {
				if paragraph := metricTableParagraphText(row); strings.HasPrefix(row.ID, "h") && paragraph != "" {
					res.Refs = append(res.Refs, TableRowRef{Line: n, Rows: ids, RowHash: map[string]string{row.ID: row.Hash}})
					block := "[" + row.ID + "] " + truncateRunesEllipsis(paragraph, tableContextMaxCellRunes)
					if caption := idx.caption(n); caption != "" {
						block = caption + "\n" + block
					}
					blocks = append(blocks, block)
					if outcomeRank[tableRowsFromLLM] > outcomeRank[res.Outcome] {
						res.Outcome = tableRowsFromLLM
					}
					continue
				}
			}
		}
		// Values can be printed in a form heading or a header-only table.
		// An explicit header citation must retain the cell containing the value (ChenWeb#63).
		if ids := cited[n].Rows; len(ids) == 1 && strings.HasPrefix(ids[0], "h") {
			if row, ok := g.Row(ids[0]); ok && (cited[n].RowHash[row.ID] == "" || cited[n].RowHash[row.ID] == row.Hash) {
				cells, text := tableMetricHeaderQuantity(idx.inheritedMetricHeader(n, row, metric), metric)
				if len(cells) == 0 {
					cells, text = idx.metricLimitCells(n, g, row, metric) // ChenWeb#127, ChenWeb#128
				}
				if len(cells) > 0 {
					res.Refs = append(res.Refs, TableRowRef{Line: n, Rows: ids, Cells: cells, RowHash: map[string]string{row.ID: row.Hash}})
					if caption := idx.caption(n); caption != "" {
						text = caption + "\n" + text
					}
					blocks = append(blocks, text)
					if outcomeRank[tableRowsFromLLM] > outcomeRank[res.Outcome] {
						res.Outcome = tableRowsFromLLM
					}
					continue
				}
				// A period table can express one inspection per month as 月
				// in a cell, with the inspected item in the same row (ChenWeb#108).
				name := normalizeTableMatchText(asString(metric["metric_name"]))
				caption := idx.caption(n)
				if strings.HasSuffix(name, "检查周期") && strings.Contains(caption, "周期") && asString(metric["metric_value"]) == "1" && normalizeTableMatchText(asString(metric["metric_unit"])) == "次/月" {
					item := strings.TrimSuffix(name, "检查周期")
					foundItem := false
					var months []int
					for i, cell := range row.Cells {
						if i < len(row.Spans) && row.Spans[i] == 0 {
							continue
						}
						text := normalizeTableMatchText(cell)
						foundItem = foundItem || (item != "" && text == item)
						if text == "月" {
							months = append(months, i)
						}
					}
					if foundItem && len(months) == 1 {
						id := fmt.Sprintf("%s:c%d", row.ID, months[0]+1)
						res.Refs = append(res.Refs, TableRowRef{Line: n, Rows: ids, Cells: []string{id}, RowHash: map[string]string{row.ID: row.Hash}})
						blocks = append(blocks, caption+"\n["+row.ID+"] "+strings.Join(row.Cells, " | "))
						if outcomeRank[tableRowsFromLLM] > outcomeRank[res.Outcome] {
							res.Outcome = tableRowsFromLLM
						}
						continue
					}
				}
				// A one-row continuation can repeat a value in multiple columns.
				// Preserve its row, without guessing a column (ChenWeb#104).
				value := normalizeTableMatchText(asString(metric["metric_value"]))
				if len(g.Headers) == 1 && len(g.Rows) == 0 && regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?$`).MatchString(value) {
					found := false
					for _, cell := range row.Cells {
						found = found || strings.TrimLeft(normalizeTableMatchText(cell), "≤≥<>") == value
					}
					if found {
						res.Refs = append(res.Refs, TableRowRef{Line: n, Rows: ids, RowHash: map[string]string{row.ID: row.Hash}})
						block := "[" + row.ID + "] " + truncateRunesEllipsis(strings.Join(row.Cells, " | "), tableContextMaxCellRunes)
						if caption := idx.caption(n); caption != "" {
							block = caption + "\n" + block
						}
						blocks = append(blocks, block)
						if outcomeRank[tableRowsFromLLM] > outcomeRank[res.Outcome] {
							res.Outcome = tableRowsFromLLM
						}
						continue
					}
				}
			}
		}
		rows, outcome := selectTableRows(g, cited[n], evidence)
		needsRow := outcome == tableRowsWholeTable || outcome == tableRowsUnmatched
		var combinedNameCell string
		if row, ok := matchTableMetricCellValue(g, metric, needsRow); ok {
			rows, outcome = []TableRow{row}, tableRowsFromEvidence
		} else if note, ok := matchTableMetricNoteRow(g, metric); ok {
			rows, outcome = []TableRow{note}, tableRowsFromEvidence
		} else if row, cell := matchTableMetricCombinedName(g, metric); cell != "" {
			cells := cited[n].Cells
			broad := len(cells) == 0 && (needsRow || len(rows) == len(g.Rows))
			sameRow := len(rows) == 1 && rows[0].ID == row.ID &&
				(len(cells) == 0 || (len(cells) == 1 && cells[0] == cell))
			if broad || sameRow {
				rows, outcome, combinedNameCell = []TableRow{row}, tableRowsFromEvidence, cell
			}
		}
		if outcome == tableRowsWholeTable || outcome == tableRowsUnmatched {
			// The table parser can label a full-width opening note as a header.
			// Keep the exact cited row when the note itself names the metric (ChenWeb#54).
			if ids := cited[n].Rows; len(ids) == 1 && strings.HasPrefix(ids[0], "h") {
				if row, ok := g.Row(ids[0]); ok {
					if note, fullWidth := row.FullWidthText(); fullWidth && utf8.RuneCountInString(metricName) >= 2 &&
						strings.Contains(normalizeTableMatchText(note), metricName) {
						rows, outcome = []TableRow{row}, tableRowsFromLLM
					}
				}
			}
		}
		if outcome == tableRowsWholeTable || outcome == tableRowsUnmatched {
			if row, ok := matchTableMetricQuantityRow(g, metric); ok {
				rows, outcome = []TableRow{row}, tableRowsFromEvidence
			}
		}
		if outcome == tableRowsUnmatched {
			if note, ok := matchTableMetricFootnote(g, metric); ok {
				rows, outcome = []TableRow{note}, tableRowsFromEvidence
			}
		}
		if outcomeRank[outcome] > outcomeRank[res.Outcome] {
			res.Outcome = outcome
		}
		if len(rows) == 0 {
			continue
		}
		ref := TableRowRef{Line: n, RowHash: map[string]string{}}
		if combinedNameCell != "" {
			ref.Cells = []string{combinedNameCell}
		} else {
			ref.Cells = tableMetricCellIDs(g, rows, outcome, metric)
		}
		var b strings.Builder
		if c := idx.caption(n); c != "" {
			b.WriteString(c)
		}
		for _, r := range rows {
			ref.Rows = append(ref.Rows, r.ID)
			ref.RowHash[r.ID] = r.Hash
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			if notes := tableMetricNotes(r, metric); len(notes) > 0 && outcome != tableRowsWholeTable {
				kept := ref.Cells[:0]
				for _, id := range ref.Cells {
					if !strings.HasPrefix(id, r.ID+":") {
						kept = append(kept, id)
					}
				}
				ref.Cells = kept
				for _, note := range notes {
					ref.Cells = append(ref.Cells, r.ID+":c1:n"+note.Label)
					b.WriteString("[" + r.ID + ":n" + note.Label + "] " + note.Text)
				}
			} else {
				b.WriteString(renderTableRowPairs(g, r))
			}
		}
		res.Refs = append(res.Refs, ref)
		blocks = append(blocks, b.String())
	}
	if len(blocks) == 0 {
		return res
	}
	ctx := truncateRunesEllipsis(strings.Join(blocks, "\n"), tableContextMaxTotalRunes)
	if hasProse {
		// Idempotent: a context that already carries this table block (a re-run, or an
		// existing row coming back through merge) is kept as is.
		if llmCtx := strings.TrimSpace(asString(metric["context"])); llmCtx != "" {
			if strings.Contains(llmCtx, ctx) {
				ctx = llmCtx
			} else {
				ctx = llmCtx + "\n" + ctx
			}
		}
	}
	res.Context = ctx
	return res
}

// tableMetricCellIDs narrows the selected data rows to the metric's own column: the
// header path containing the metric name, preferring exact header components.
// Repeated metric headers require a unique exact value within the selected row.
// It returns nothing (the viewer then highlights the row) when no column matches, or
// when the rows are only the whole-table fallback and so do not show where the value is.
func tableMetricCellIDs(g *TableGrid, rows []TableRow, outcome string, metric map[string]any) []string {
	if outcome == tableRowsWholeTable {
		return nil
	}
	want := normalizeTableMatchText(asString(metric["metric_name"]))
	if utf8.RuneCountInString(want) < 2 {
		return nil
	}
	var exact, partial []int
	for c, label := range g.Columns {
		isExact, isPartial := false, false
		for _, part := range strings.Split(label, "/") {
			text := normalizeTableMatchText(part)
			isExact = isExact || text == want
			isPartial = isPartial || strings.Contains(text, want)
		}
		if isExact {
			exact = append(exact, c)
		} else if isPartial {
			partial = append(partial, c)
		}
	}
	cols := exact
	if len(cols) == 0 {
		// Several partial labels may name different properties (e.g. minimum
		// and recommended values); a matching number cannot identify the property.
		if len(partial) != 1 {
			return nil
		}
		cols = partial
	}
	if len(cols) == 0 {
		return nil
	}
	value := normalizeTableMatchText(asString(metric["metric_value"]))
	var ids []string
	for _, r := range rows {
		col := cols[0]
		if len(cols) > 1 {
			col = -1
			for _, c := range cols {
				if value != "" && c < len(r.Cells) && normalizeTableMatchText(r.Cells[c]) == value {
					if col >= 0 { // Equal values in multiple columns remain ambiguous.
						col = -1
						break
					}
					col = c
				}
			}
		}
		if strings.HasPrefix(r.ID, "r") && col >= 0 && col < len(r.Cells) {
			ids = append(ids, fmt.Sprintf("%s:c%d", r.ID, col+1))
		}
	}
	return ids
}

// matchTableMetricCellValue uses the header to distinguish a value cell from notes.
// A unique exact value can replace saved refs. When no row was selected, labeled
// conditions can disambiguate repeated values.
func matchTableMetricCellValue(g *TableGrid, metric map[string]any, needsRow bool) (TableRow, bool) {
	want := normalizeTableMatchText(asString(metric["metric_value"]))
	if want == "" {
		return TableRow{}, false
	}
	var candidates []TableRow
	for _, id := range tableMetricCellIDs(g, g.Rows, tableRowsFromEvidence, metric) {
		rowID, colID, _ := strings.Cut(id, ":c")
		row, _ := g.Row(rowID)
		col, _ := strconv.Atoi(colID)
		if _, fullWidth := row.FullWidthText(); fullWidth || normalizeTableMatchText(row.Cells[col-1]) != want {
			continue
		}
		candidates = append(candidates, row)
	}
	if len(candidates) == 1 {
		return candidates[0], true
	}
	if len(candidates) < 2 || !needsRow {
		return TableRow{}, false
	}
	condition := norm.NFKC.String(asString(metric["condition"]))
	clauses := strings.FieldsFunc(condition, func(r rune) bool { return r == ';' || r == '\n' })
	for _, clause := range clauses {
		label, value, _ := strings.Cut(clause, ":")
		label, value = normalizeTableMatchText(label), normalizeTableMatchText(value)
		if label == "" || value == "" {
			return TableRow{}, false
		}
		candidates = slices.DeleteFunc(candidates, func(row TableRow) bool {
			return !matchesTableMetricCondition(g, row, label, value)
		})
	}
	if len(candidates) == 1 {
		return candidates[0], true
	}
	return TableRow{}, false
}

func matchesTableMetricCondition(g *TableGrid, row TableRow, label, value string) bool {
	for _, header := range g.Headers {
		for col, span := range header.Spans {
			if span == 0 || normalizeTableMatchText(header.Cells[col]) != label {
				continue
			}
			end := min(col+span, len(row.Cells))
			for c := col; c < end; c++ {
				cell := normalizeTableMatchText(row.Cells[c])
				if cell == value {
					return true
				}
				// A grouped header can label a type and subtype in adjacent cells.
				if cell != "" && c+1 < end {
					subtype := normalizeTableMatchText(row.Cells[c+1])
					if subtype != "" && cell != subtype && cell+"("+subtype+")" == value {
						return true
					}
				}
			}
		}
	}
	return false
}

// matchTableMetricCombinedName recognizes a metric named for a row label in any
// column followed by a column heading (ChenWeb#66). Require the
// selected cell to carry the extracted value and reject multiple matching cells.
func matchTableMetricCombinedName(g *TableGrid, metric map[string]any) (TableRow, string) {
	name := normalizeTableMatchText(asString(metric["metric_name"]))
	value := normalizeTableMatchText(asString(metric["metric_value"]))
	if name == "" || value == "" {
		return TableRow{}, ""
	}
	unit := normalizeTableMatchText(firstNonEmptyTrimmed(asString(metric["unit"]), asString(metric["metric_unit"])))
	var matchRow TableRow
	var matchCell string
	for _, row := range g.Rows {
		for labelCol, cell := range row.Cells {
			if row.Spans[labelCol] != 1 {
				continue
			}
			label := normalizeTableMatchText(cell)
			heading, ok := strings.CutPrefix(name, label)
			if label == "" || !ok || heading == "" {
				continue
			}
			for col := 0; col < len(row.Cells) && col < len(g.Columns); col++ {
				if col == labelCol || row.Spans[col] != 1 || normalizeTableMatchText(g.Columns[col]) != heading {
					continue
				}
				cellValue := normalizeTableMatchText(row.Cells[col])
				if cellValue != value && cellValue != value+unit {
					continue
				}
				if matchCell != "" {
					return TableRow{}, ""
				}
				matchRow, matchCell = row, fmt.Sprintf("%s:c%d", row.ID, col+1)
			}
		}
	}
	return matchRow, matchCell
}

// rowsWithMostEvidenceCells keeps the rows (indexes into g.Rows) with the most evidence
// strings equal to one of their cells; none when no row has such a cell.
func rowsWithMostEvidenceCells(g *TableGrid, rows []int, evidence []string) []int {
	var best []int
	bestScore := 0
	for _, i := range rows {
		score := 0
		for _, e := range evidence {
			for _, c := range g.Rows[i].Cells {
				if normalizeTableMatchText(c) == e {
					score++
					break
				}
			}
		}
		switch {
		case score > bestScore:
			best, bestScore = []int{i}, score
		case score == bestScore && score > 0:
			best = append(best, i)
		}
	}
	return best
}

func selectTableRows(g *TableGrid, cited TableRowRef, evidence []string) ([]TableRow, string) {
	// 1. Stored refs whose hashes all still match the grid. A hash found under another
	// ID follows the row (row IDs move when the header detection changes).
	if len(cited.Rows) > 0 && len(cited.RowHash) > 0 {
		var rows []TableRow
		for _, id := range cited.Rows {
			r, ok := g.Row(id)
			if !ok || cited.RowHash[id] != r.Hash {
				r, ok = g.dataRowByHash(cited.RowHash[id])
			}
			if !ok {
				rows = nil
				break
			}
			rows = append(rows, r)
		}
		if len(rows) > 0 {
			return rows, tableRowsFromStoredRefs
		}
	}
	// 2. A single data row that matches the most evidence strings. A tie goes to the one
	// tied row with the most evidence strings that equal a whole cell: a key-value table
	// names each parameter in its own cell, while a longer label or a note row only
	// contains it (出水温度 vs 模拟污垢修正后的出水温度, record 372, ChenWeb#30).
	if len(evidence) > 0 {
		var best []int
		bestScore := 0
		for i, r := range g.Rows {
			text := normalizeTableMatchText(strings.Join(r.Cells, ""))
			score := 0
			for _, e := range evidence {
				if strings.Contains(text, e) {
					score++
				}
			}
			switch {
			case score > bestScore:
				best, bestScore = []int{i}, score
			case score == bestScore && score > 0:
				best = append(best, i)
			}
		}
		if len(best) > 1 {
			best = rowsWithMostEvidenceCells(g, best, evidence)
		}
		if len(best) == 1 {
			return []TableRow{g.Rows[best[0]]}, tableRowsFromEvidence
		}
	}
	// 3. LLM-cited data rows that exist in the grid (hash not yet known or stale).
	var llmRows []TableRow
	for _, id := range cited.Rows {
		if r, ok := g.Row(id); ok && strings.HasPrefix(id, "r") {
			llmRows = append(llmRows, r)
		}
	}
	if len(llmRows) > 0 {
		return llmRows, tableRowsFromLLM
	}
	// 4. Small table: all data rows.
	if len(g.Rows) > 0 && len(g.Rows) <= tableContextSmallTable {
		return g.Rows, tableRowsWholeTable
	}
	return nil, tableRowsUnmatched
}

// inheritedMetricHeader fills only missing property/unit labels across an adjacent
// page break. Values always come from the explicitly cited current row (ChenWeb#119).
func (idx *tableLineIndex) inheritedMetricHeader(lineNo int, row TableRow, metric map[string]any) TableRow {
	if row.ID != "h0" {
		return row
	}
	name := normalizeTableMatchText(asString(metric["metric_name"]))
	unit := normalizeTableMatchText(firstNonEmptyTrimmed(asString(metric["unit"]), asString(metric["metric_unit"])))
	if name == "" || unit == "" {
		return row
	}
	for n := lineNo - 1; n >= lineNo-8 && n > 0; n-- {
		line, exists := idx.byNo[n]
		if !exists {
			continue
		}
		if line.LineType == "table-image" || line.LineType == "image" || line.LineType == "table-caption" {
			continue
		}
		previous, ok := idx.grid(n)
		if !ok || len(previous.Rows) == 0 {
			return row
		}
		last := previous.Rows[len(previous.Rows)-1]
		// A continuation can add one empty column inside a merged leading label.
		// Align the trailing unit/value columns; never transfer a previous value.
		delta := len(row.Cells) - len(last.Cells)
		if delta < 0 || delta > 1 {
			return row
		}
		nameColumn, unitColumn := -1, -1
		for i, cell := range last.Cells {
			if i < len(last.Spans) && last.Spans[i] == 0 {
				continue
			}
			text := normalizeTableMatchText(cell)
			column := i + delta
			if text == name {
				for column > 0 && column < len(row.Spans) && row.Spans[column] == 0 {
					column--
				}
				if row.Cells[column] == "" {
					nameColumn = column
				}
			}
			if text == unit && row.Cells[column] == "" {
				unitColumn = column
			}
		}
		if nameColumn >= 0 && unitColumn >= 0 && nameColumn != unitColumn {
			row.Cells = append([]string(nil), row.Cells...)
			row.Cells[nameColumn], row.Cells[unitColumn] = asString(metric["metric_name"]), firstNonEmptyTrimmed(asString(metric["unit"]), asString(metric["metric_unit"]))
		}
		return row
	}
	return row
}

// tableMetricHeaderQuantity uses only an explicitly cited header. A matching
// whole cell or complete value with its unit supports the citation (ChenWeb#63).
// Grouping parentheses may enclose the value before its unit, e.g. (240±8%)V.
func tableMetricHeaderQuantity(row TableRow, metric map[string]any) ([]string, string) {
	// An alternatives/required-points collection can occupy several cells.
	// Every member must match a complete quantity before any are cited (ChenWeb#70).
	structure := normalizeMetricValueStructureForValue(metric["value_structure"], asString(metric["metric_value"]))
	if structure != nil && (structure["kind"] == "alternatives" || structure["kind"] == "required_points") {
		var cells []string
		for _, value := range structure["values"].([]string) {
			matched, _ := tableMetricHeaderQuantity(row, map[string]any{"metric_value": value, "unit": firstNonEmptyTrimmed(asString(metric["unit"]), asString(metric["metric_unit"]))})
			if len(matched) == 0 {
				return nil, ""
			}
			for _, cell := range matched {
				if !containsString(cells, cell) {
					cells = append(cells, cell)
				}
			}
		}
		return cells, "[" + row.ID + "] " + strings.Join(row.Cells, " | ")
	}
	value := normalizeTableMatchText(asString(metric["metric_value"]))
	unit := normalizeTableMatchText(firstNonEmptyTrimmed(asString(metric["unit"]), asString(metric["metric_unit"])))
	if value == "" {
		return nil, ""
	}
	var quantity *regexp.Regexp
	if unit != "" {
		quantity = regexp.MustCompile(`(?:^|[^\pN.])(?:` + regexp.QuoteMeta(value+unit) + `|\(` + regexp.QuoteMeta(value) + `\)` + regexp.QuoteMeta(unit) + `)(?:$|[^\pN\p{Latin}/])`)
	}
	var cells, parts []string
	for i, cell := range row.Cells {
		if i < len(row.Spans) && row.Spans[i] == 0 {
			continue
		}
		normalized := normalizeTableMatchText(strings.ReplaceAll(strings.ReplaceAll(cell, `\pm`, "±"), "$", ""))
		if normalized != value && (quantity == nil || !quantity.MatchString(normalized)) {
			continue
		}
		id := fmt.Sprintf("%s:c%d", row.ID, i+1)
		cells = append(cells, id)
		parts = append(parts, "["+id+"] "+cell)
	}
	// Use the same complete-quantity matcher as data rows for localized units,
	// written counts, annual periods and dimensionless fractions (ChenWeb#119).
	if len(cells) == 0 {
		for i, cell := range row.Cells {
			if i < len(row.Spans) && row.Spans[i] == 0 {
				continue
			}
			one := TableRow{ID: row.ID, Cells: []string{cell}, Spans: []int{1}}
			if _, ok := matchTableMetricQuantityRow(&TableGrid{Rows: []TableRow{one}}, metric); ok {
				id := fmt.Sprintf("%s:c%d", row.ID, i+1)
				cells = append(cells, id)
				parts = append(parts, "["+id+"] "+cell)
			}
		}
	}
	// Data encodings can state a named offset without repeating the unit.
	if len(cells) == 0 && strings.HasSuffix(asString(metric["metric_name"]), "偏移量") {
		subject := strings.TrimSuffix(normalizeTableMatchText(firstNonEmptyTrimmed(asString(metric["metric_subject"]), asString(metric["subject"]))), "数据")
		if text := normalizeTableMatchText(strings.Join(row.Cells, "")); subject != "" && unit != "" && strings.Contains(text, subject) && strings.Contains(text, unit) {
			pattern := regexp.MustCompile(`偏移量[:：=]?` + regexp.QuoteMeta(value) + `(?:$|[^\pN.])`)
			for i, cell := range row.Cells {
				if i < len(row.Spans) && row.Spans[i] == 0 {
					continue
				}
				if pattern.MatchString(normalizeTableMatchText(cell)) {
					id := fmt.Sprintf("%s:c%d", row.ID, i+1)
					cells = append(cells, id)
					parts = append(parts, "["+id+"] "+cell)
				}
			}
		}
	}
	// Some continuation tables put the metric, unit and thresholds in
	// separate cells of an inferred header row (ChenWeb#102).
	if len(cells) == 0 && unit != "" {
		name := normalizeTableMatchText(asString(metric["metric_name"]))
		nameFound, unitFound := false, false
		var labels strings.Builder
		var candidates []int
		for i, cell := range row.Cells {
			if i < len(row.Spans) && row.Spans[i] == 0 {
				continue
			}
			text := normalizeTableMatchText(cell)
			// A label can carry its unit in brackets, "name(unit)". The bracketed
			// unit counts, and a one-character name must be the whole label (ChenWeb#124).
			bracketed := strings.HasSuffix(text, "("+unit+")")
			if bracketed {
				text = strings.TrimSuffix(text, "("+unit+")")
				unitFound = true
				nameFound = nameFound || text == name
			}
			nameFound = nameFound || (utf8.RuneCountInString(name) >= 2 && strings.Contains(text, name))
			unitFound = unitFound || text == unit
			if strings.HasSuffix(text, "/"+unit) {
				unitFound = true
				text = strings.TrimSuffix(text, "/"+unit)
			}
			labels.WriteString(text)
			matchesCondition := false
			for _, clause := range strings.FieldsFunc(asString(metric["condition"]), func(r rune) bool { return r == ';' || r == '；' }) {
				_, qualifier, ok := strings.Cut(norm.NFKC.String(clause), ":")
				qualifier = normalizeTableMatchText(qualifier)
				if ok && qualifier != "" && strings.Contains(text, qualifier) {
					matchesCondition = true
				}
			}
			qualifiedValue := regexp.MustCompile(`(?:^|[^\pN.])[≤≥<>]?` + regexp.QuoteMeta(value) + `(?:$|[^\pN\p{Latin}/])`)
			if strings.TrimLeft(text, "≤≥<>") == value || (matchesCondition && qualifiedValue.MatchString(text)) {
				candidates = append(candidates, i)
			}
		}
		nameFound = nameFound || (utf8.RuneCountInString(name) >= 2 && strings.Contains(labels.String(), name)) // ChenWeb#107
		if nameFound && unitFound && len(candidates) == 1 {
			i := candidates[0]
			id := fmt.Sprintf("%s:c%d", row.ID, i+1)
			cells = append(cells, id)
			parts = append(parts, "["+id+"] "+row.Cells[i])
		}
	}
	// A header cell can contain several adjacent name/value pairs. Match the
	// name immediately followed by the complete number, in one cell only
	// (ChenWeb#103). A trailing count suffix may be implicit in the source.
	if len(cells) == 0 && regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?(?:~[0-9]+(?:\.[0-9]+)?)?$`).MatchString(value) {
		name := normalizeTableMatchText(asString(metric["metric_name"]))
		if utf8.RuneCountInString(name) >= 2 {
			namePattern := regexp.QuoteMeta(name)
			if strings.HasSuffix(name, "数") && utf8.RuneCountInString(name) >= 3 {
				namePattern = regexp.QuoteMeta(strings.TrimSuffix(name, "数")) + "数?"
			}
			pattern := regexp.MustCompile(namePattern + `[:：=≤≥<>]?` + regexp.QuoteMeta(value) + `(?:$|[^\pN.])`) // ChenWeb#106
			var candidates []int
			for i, cell := range row.Cells {
				if i < len(row.Spans) && row.Spans[i] == 0 {
					continue
				}
				if pattern.MatchString(normalizeTableMatchText(cell)) {
					candidates = append(candidates, i)
				}
			}
			if len(candidates) == 1 {
				i := candidates[0]
				id := fmt.Sprintf("%s:c%d", row.ID, i+1)
				cells = append(cells, id)
				parts = append(parts, "["+id+"] "+row.Cells[i])
			}
		}
	}
	// A paired value can carry a superscript footnote letter (ChenWeb#105).
	if len(cells) == 0 && regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?/[0-9]+(?:\.[0-9]+)?$`).MatchString(value) {
		pattern := regexp.MustCompile(`^\$?` + regexp.QuoteMeta(value) + `\^(?:[a-z]|\{[a-z]\})\$?$`)
		var candidates []int
		for i, cell := range row.Cells {
			if i < len(row.Spans) && row.Spans[i] == 0 {
				continue
			}
			if pattern.MatchString(strings.Join(strings.Fields(strings.ToLower(norm.NFKC.String(cell))), "")) {
				candidates = append(candidates, i)
			}
		}
		if len(candidates) == 1 {
			i := candidates[0]
			id := fmt.Sprintf("%s:c%d", row.ID, i+1)
			cells = append(cells, id)
			parts = append(parts, "["+id+"] "+row.Cells[i])
		}
	}
	if len(cells) > 0 && len(row.Cells) > 0 && strings.TrimSpace(row.Cells[0]) != "" && !slices.Contains(cells, row.ID+":c1") {
		parts = append([]string{"[" + row.ID + "] " + truncateRunesEllipsis(row.Cells[0], tableContextMaxCellRunes)}, parts...)
	}
	return cells, strings.Join(parts, "\n")
}

// matchTableMetricFootnote recovers an uncited note only when both a scalar
// value with its unit and a condition clause identify exactly one full-width row.
// Single-digit values alone and condition-only temperature rows are not evidence.
func matchTableMetricFootnote(g *TableGrid, metric map[string]any) (TableRow, bool) {
	matches := tableMetricFootnoteMatcher(metric)
	var found TableRow
	matched := false
	for _, row := range g.Rows {
		text, fullWidth := row.FullWidthText()
		if !fullWidth || !matches(text) {
			continue
		}
		if matched {
			return TableRow{}, false
		}
		found, matched = row, true
	}
	return found, matched
}

var tableMetricScalarPattern = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?$`)

// matchTableMetricQuantityRow recovers a citation when the value is embedded
// in a data cell, e.g. "不多于7处", "100mm~200mm", or "多于两处".
// A single row must match the complete quantity, including its unit.
func matchTableMetricQuantityRow(g *TableGrid, metric map[string]any) (TableRow, bool) {
	value := normalizeTableMatchText(asString(metric["metric_value"]))
	unit := normalizeTableMatchText(firstNonEmptyTrimmed(asString(metric["unit"]), asString(metric["metric_unit"])))
	if unit == "" {
		return TableRow{}, false
	}
	unitName := unit
	switch unit {
	case "min":
		unit = `(?:min|分钟)`
	case "h":
		unit = `(?:h|小时)` // ChenWeb#149
	case "ratio":
		if !regexp.MustCompile(`^[0-9]+[/:][0-9]+$`).MatchString(value) { // colon ratios: ChenWeb#126
			return TableRow{}, false
		}
		unit = ""
	default:
		unit = regexp.QuoteMeta(unit)
	}
	const afterQuantity = `(?:$|[^\pN\p{Latin}^/])`
	var pattern string
	switch {
	case tableMetricScalarPattern.MatchString(value):
		pattern = `(?:^|[^\pN.,])` + regexp.QuoteMeta(value) + unit
		if len(value) == 1 && value[0] >= '1' && value[0] <= '9' {
			numerals := [...]string{"一", "[二两]", "三", "四", "五", "六", "七", "八", "九"}
			written := `(?:多于|少于|超过|至少|最多|低于|高于|小于|大于|不少于|应装|应配置|安装)` + numerals[value[0]-'1'] + unit
			pattern = `(?:` + pattern + `|` + written + `)`
		}
	case unitName == "ratio":
		pattern = `(?:^|[^\pN./])` + regexp.QuoteMeta(value)
	default:
		endpoints := metricIntervalRe.FindStringSubmatch(value)
		if endpoints == nil {
			endpoints = metricHyphenRe.FindStringSubmatch(value)
		}
		if endpoints == nil {
			return TableRow{}, false
		}
		pattern = `(?:^|[^\pN.,+\-])` + regexp.QuoteMeta(endpoints[1]) + `(?:` + unit + `)?[~〜–—-]` + regexp.QuoteMeta(endpoints[2]) + unit
	}
	// A score header can state the full score before its number: 满分100 (ChenWeb#149).
	if unitName == "分" && tableMetricScalarPattern.MatchString(value) {
		pattern = `(?:` + pattern + `|满分` + regexp.QuoteMeta(value) + `)`
	}
	if unitName == "次/年" && value == "1" {
		pattern = `(?:` + pattern + `|每年(?:$|[^\pN一二两三四五六七八九十百千万]))`
	}
	quantity := regexp.MustCompile(pattern + afterQuantity)
	var found TableRow
	for _, row := range g.Rows {
		if _, fullWidth := row.FullWidthText(); fullWidth {
			continue
		}
		for _, cell := range row.Cells {
			if !quantity.MatchString(normalizeTableMatchText(cell)) {
				continue
			}
			if found.ID != "" {
				return TableRow{}, false
			}
			found = row
			break
		}
	}
	return found, found.ID != ""
}

func tableMetricFootnoteMatcher(metric map[string]any) func(string) bool {
	value := normalizeTableMatchText(asString(metric["metric_value"]))
	unit := normalizeTableMatchText(firstNonEmptyTrimmed(asString(metric["unit"]), asString(metric["metric_unit"])))
	if unit == "" || !tableMetricScalarPattern.MatchString(value) {
		return func(string) bool { return false }
	}
	quantity := regexp.MustCompile(`(?:^|[^\pN.])` + regexp.QuoteMeta(value+unit))
	var clauses []string
	for _, clause := range strings.FieldsFunc(asString(metric["condition"]), func(r rune) bool {
		return strings.ContainsRune(";；,，。\n", r)
	}) {
		if _, after, ok := strings.Cut(clause, "："); ok {
			clause = after
		}
		if _, after, ok := strings.Cut(clause, ":"); ok {
			clause = after
		}
		clause = normalizeTableMatchText(clause)
		if utf8.RuneCountInString(clause) >= 2 {
			clauses = append(clauses, clause)
		}
	}
	return func(text string) bool {
		text = normalizeTableMatchText(text)
		if !quantity.MatchString(text) {
			return false
		}
		for _, clause := range clauses {
			if strings.Contains(text, clause) {
				return true
			}
		}
		return false
	}
}

// tableMetricEvidence returns the normalized strings used to find a metric's row.
func tableMetricEvidence(metric map[string]any) []string {
	var out []string
	for _, key := range []string{"metric_name", "metric_value", "threshold_or_target", "condition"} {
		e := normalizeTableMatchText(asString(metric[key]))
		if utf8.RuneCountInString(e) >= 2 && !containsString(out, e) {
			out = append(out, e)
		}
	}
	return out
}

var latexTableMatchReplacer = strings.NewReplacer(
	`\leqslant`, "≤",
	`\geqslant`, "≥",
	`\leq`, "≤",
	`\geq`, "≥",
	`\le`, "≤",
	`\ge`, "≥",
	`\times`, "×",
	`\pm`, "±",
	`\%`, "%", // Escaped percent is the same unit (ChenWeb#101).
	`\sigma`, "σ",
	`\delta`, "δ",
	`\alpha`, "α",
	`\beta`, "β",
	`\gamma`, "γ",
	`\lambda`, "λ",
	`\eta`, "η",
	`\mu`, "μ",
	`\pi`, "π",
	`\phi`, "φ",
	`\psi`, "ψ",
	`\omega`, "ω",
	`\Delta`, "δ",
	`\Psi`, "ψ",
	`\mathrm`, "",
	`\mathbf`, "",
	`\text`, "",
	"$", "",
	"_", "",
	"^", "",
	"{", "",
	"}", "",
)

func normalizeTableMatchText(s string) string {
	if strings.ContainsAny(s, `$\\`) {
		s = latexTableMatchReplacer.Replace(s)
	}
	s = strings.ToLower(norm.NFKC.String(s))
	return strings.Join(strings.Fields(s), "")
}

// renderTableRowPairs renders "[r1] column: value | column: value", skipping empty cells.
func renderTableRowPairs(g *TableGrid, r TableRow) string {
	if text, ok := r.FullWidthText(); ok {
		return "[" + r.ID + "] " + truncateRunesEllipsis(text, tableContextMaxCellRunes)
	}
	parts := make([]string, 0, len(r.Cells))
	for i, c := range r.Cells {
		if strings.TrimSpace(c) == "" || (i < len(r.Spans) && r.Spans[i] == 0) {
			continue // empty, or a colspan copy of the cell already rendered
		}
		label := ""
		if i < len(g.Columns) {
			label = g.Columns[i]
		}
		parts = append(parts, label+": "+truncateRunesEllipsis(c, tableContextMaxCellRunes))
	}
	return "[" + r.ID + "] " + strings.Join(parts, " | ")
}

func truncateRunesEllipsis(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max-1]) + "…"
}

// applyTableMetricContexts rebuilds context / source_table_rows for every metric that
// comes from a table line. Metrics without a table line, or whose rows cannot be
// matched, keep the LLM's context. Returns outcome counts.
func applyTableMetricContexts(lines []Line, metrics []map[string]any, logger ApiTypes.JimoLogger, recordID int64) map[string]int {
	counts := map[string]int{}
	if len(lines) == 0 || len(metrics) == 0 {
		return counts
	}
	idx := newTableLineIndex(lines)
	for _, m := range metrics {
		res := buildTableMetricContext(idx, m)
		if !res.HasTable {
			continue
		}
		counts[res.Outcome]++
		if res.Context == "" {
			if logger != nil {
				logger.Warn("table metric context: no row match (ChenWeb#19) (ChenWeb#52) (ChenWeb#66) (ChenWeb#63) (ChenWeb#69) (ChenWeb#70) (ChenWeb#91) (ChenWeb#101) (ChenWeb#102) (ChenWeb#103) (ChenWeb#104) (ChenWeb#105) (ChenWeb#106) (ChenWeb#107) (ChenWeb#108) (ChenWeb#119) (ChenWeb#124) (ChenWeb#126) (ChenWeb#127) (ChenWeb#128) (MID-20261209-62)",
					"loc", "MID-20261209-62",
					"record_id", recordID,
					"metric_id", asString(m["metric_id"]),
					"metric_name", asString(m["metric_name"]),
					"source_line_spans", normalizeSourceLineSpans(m["source_line_spans"]))
			}
			continue
		}
		m["context"] = res.Context
		m["metric_context"] = res.Context
		m["source_table_rows"] = res.Refs
	}
	return counts
}

// loadRecordLinesForTables reads a record's line file for the table context builder.
func loadRecordLinesForTables(rec DocMetadataInputRecord, recordID int64) ([]Line, error) {
	path, err := ResolveInputFilePath(LineFileGeneratedEvent{RecordID: recordID}, rec.ResultFilename, rec.ParserName, rec.StagingFilename)
	if err != nil {
		return nil, fmt.Errorf("resolve line file: %w", err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read line file: %w", err)
	}
	return ParseInputLines(body)
}

// applyTableMetricContextsForRecord is the processor hook run just before metrics are
// written. A failure to load lines is logged and leaves the LLM context in place.
func (p *MetricsProcessor) applyTableMetricContextsForRecord(rec DocMetadataInputRecord, recordID int64, metrics []map[string]any) {
	lines, err := loadRecordLinesForTables(rec, recordID)
	if err != nil {
		p.Logger.Warn("table metric context: lines unavailable; keeping LLM context",
			"record_id", recordID, "error", err)
		return
	}
	counts := applyTableMetricContexts(lines, metrics, p.Logger, recordID)
	if len(counts) > 0 {
		p.Logger.Info("table metric context applied", "record_id", recordID, "outcomes", counts)
	}
}

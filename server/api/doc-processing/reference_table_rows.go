package docprocessing

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"golang.org/x/text/unicode/norm"
)

// refTableRowLocation identifies occurrences within a table independently of row hashes.
func refTableRowLocation(refs []TableRowRef) string {
	var parts []string
	for _, ref := range mergeTableRowRefs(refs) {
		for _, row := range ref.Rows {
			parts = append(parts, fmt.Sprintf("%d#%s", ref.Line, row))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "|" + strings.Join(parts, ",")
}

// applyReferenceTableRows shares metrics' grid, hashes and context renderer. Explicit row
// citations are validated and hashed before context selection, so a citation spanning several
// rows retains every cited row. Model-provided hashes are never trusted.
func applyReferenceTableRows(lines []Line, mentions []RefMention, logger ApiTypes.JimoLogger, recordID int64) {
	idx := newTableLineIndex(lines)
	counts := map[string]int{}
	for i := range mentions {
		m := &mentions[i]
		if referenceTablePointerInProse(*m, idx) {
			counts["prose_table_pointer"]++
			continue
		}
		var refs []TableRowRef
		for _, ref := range m.SourceTableRows {
			g, ok := idx.grid(ref.Line)
			if !ok {
				continue
			}
			valid := TableRowRef{Line: ref.Line, RowHash: map[string]string{}}
			for _, id := range ref.Rows {
				if row, ok := g.Row(id); ok {
					valid.Rows = append(valid.Rows, id)
					valid.RowHash[id] = row.Hash
				}
			}
			if len(valid.Rows) > 0 {
				refs = append(refs, valid)
			}
		}
		// Without header markup the grid labels the first reference as h0.
		// A unique exact identifier can recover that row without renumbering
		// the table or changing an ambiguous citation (ChenWeb#59).
		// When multiple rows repeat the same identifier (e.g. a continuation
		// comparison table), pipe-separated evidence can still identify a
		// single row including h0 (ChenWeb#88).
		if len(m.SourceLineSpans) == 1 {
			line, end, ok := parseMetricLineSpan(m.SourceLineSpans[0])
			if ok && line == end {
				if grid, ok := idx.grid(line); ok {
					if row, ok := listedReferenceHeaderRow(grid, m.CitedRaw); ok {
						refs = []TableRowRef{{Line: line, Rows: []string{row.ID}, RowHash: map[string]string{row.ID: row.Hash}}}
					} else if len(refs) == 0 && len(grid.Headers) == 1 && len(grid.Rows) == 0 {
						// A one-row note can contain references within prose (ChenWeb#98).
						parts := strings.Fields(strings.ToLower(norm.NFKC.String(m.CitedRaw)))
						if len(parts) > 0 {
							for i := range parts {
								parts[i] = regexp.QuoteMeta(parts[i])
							}
							pattern := `(?:^|[^a-z0-9])` + strings.Join(parts, `[[:space:]]*`) + `(?:$|[^a-z0-9/\-])`
							if regexp.MustCompile(pattern).MatchString(strings.ToLower(norm.NFKC.String(strings.Join(grid.Headers[0].Cells, " ")))) {
								row := grid.Headers[0]
								refs = []TableRowRef{{Line: line, Rows: []string{row.ID}, RowHash: map[string]string{row.ID: row.Hash}}}
							}
						}
					}
					if len(refs) == 0 {
						if row, ok := matchReferenceRowByEvidence(grid, m.CitedRaw, m.Evidence); ok {
							refs = []TableRowRef{{Line: line, Rows: []string{row.ID}, RowHash: map[string]string{row.ID: row.Hash}}}
						}
					}
				}
			}
		}
		res := buildTableMetricContext(idx, map[string]any{
			"source_line_spans": m.SourceLineSpans,
			"source_table_rows": refs,
			"context":           m.Evidence,
			"metric_name":       m.CitedRaw,
			"metric_value":      m.Evidence,
			"condition":         m.MetricName,
		})
		// The builder accepts only rows belonging to table lines in the source spans.
		m.SourceTableRows = res.Refs
		if !res.HasTable {
			continue
		}
		counts[res.Outcome]++
		if res.Context != "" {
			m.Evidence = res.Context
		} else if logger != nil {
			logger.Warn("reference table rows: no row match (ChenWeb#59) (ChenWeb#88) (ChenWeb#98) (ChenWeb#120) (MID-20261209-07)", "loc", "MID-20261209-07", "record_id", recordID,
				"cited_raw", m.CitedRaw, "source_line_spans", m.SourceLineSpans)
		}
	}
	if len(counts) > 0 && logger != nil {
		logger.Info("reference table rows applied", "record_id", recordID, "outcomes", counts)
	}
}

// A reference to a whole table can include that target table in its spans.
// Its occurrence remains in the cited prose, rather than inside a table row.
func referenceTablePointerInProse(m RefMention, idx *tableLineIndex) bool {
	if !m.Internal || m.Mechanism != "structural_reference" || m.TargetSubtypeLabel != "table" || len(m.SourceTableRows) != 0 {
		return false
	}
	parts := strings.Fields(strings.ToLower(norm.NFKC.String(m.CitedRaw)))
	if len(parts) == 0 {
		return false
	}
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	pattern := regexp.MustCompile(`(?:^|[^a-z0-9])` + strings.Join(parts, `[[:space:]]*`) + `(?:$|[^a-z0-9])`)
	for _, span := range m.SourceLineSpans {
		start, end, ok := parseMetricLineSpan(span)
		if !ok {
			continue
		}
		for n := start; n <= end; n++ {
			line, exists := idx.byNo[n]
			if !exists || line.LineType == "table" || line.LineType == "table-caption" || line.LineType == "table-image" || line.LineType == "image" {
				continue
			}
			if pattern.MatchString(strings.ToLower(norm.NFKC.String(line.Content))) {
				return true
			}
		}
	}
	return false
}

func listedReferenceHeaderRow(grid *TableGrid, cited string) (TableRow, bool) {
	id := normalizeTableMatchText(cited)
	if id == "" || len(grid.Headers) != 1 {
		return TableRow{}, false
	}
	matches := func(row TableRow) bool {
		return slices.ContainsFunc(row.Cells, func(cell string) bool {
			return normalizeTableMatchText(strings.TrimLeft(cell, " \t—–-•·")) == id
		})
	}
	header := grid.Headers[0]
	return header, matches(header) && !slices.ContainsFunc(grid.Rows, matches)
}

func matchReferenceRowByEvidence(grid *TableGrid, cited, evidence string) (TableRow, bool) {
	id := normalizeTableMatchText(cited)
	if id == "" || strings.TrimSpace(evidence) == "" {
		return TableRow{}, false
	}
	var segments []string
	for _, raw := range strings.Split(evidence, "|") {
		seg := normalizeTableMatchText(raw)
		if len([]rune(seg)) >= 2 && !slices.Contains(segments, seg) {
			segments = append(segments, seg)
		}
	}
	if len(segments) < 2 {
		return TableRow{}, false
	}
	candidates := make([]TableRow, 0, len(grid.Headers)+len(grid.Rows))
	if len(grid.Headers) == 1 {
		candidates = append(candidates, grid.Headers[0])
	}
	candidates = append(candidates, grid.Rows...)

	var best []TableRow
	bestScore := 0
	for _, row := range candidates {
		rowText := normalizeTableMatchText(strings.Join(row.Cells, ""))
		if !strings.Contains(rowText, id) {
			continue
		}
		score := 0
		for _, seg := range segments {
			if strings.Contains(rowText, seg) {
				score++
			}
		}
		if score < 2 {
			continue
		}
		switch {
		case score > bestScore:
			best, bestScore = []TableRow{row}, score
		case score == bestScore:
			best = append(best, row)
		}
	}
	if len(best) != 1 {
		return TableRow{}, false
	}
	return best[0], true
}

package docprocessing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	llmclients "github.com/chendingplano/shared/go/api/llm"
)

const (
	metricSimpleUnknownOutputLimit = 4096 // planning only; never overrides the provider request
	metricSimpleMaxSplitDepth      = 3
)

var metricSimpleNumbers = regexp.MustCompile(`[+-]?\d+(?:[.,]\d+)?`)
var metricSimpleNoteMarker = regexp.MustCompile(`注\s*[0-9]+\s*[:：]`)
var errMetricSimpleRowCitation = errors.New("split table output requires valid value-row citations in t (source table rows) (ChenWeb#68) (MID-20261214-26)")

type metricSimpleOverlapCitation struct{ line int }

func (e *metricSimpleOverlapCitation) Error() string {
	return fmt.Sprintf("%v: table %d is overlap context; extract the value from a normal table row and cite that row in t (source table rows) (MID-20261214-31)",
		errMetricSimpleRowCitation, e.line)
}

func (e *metricSimpleOverlapCitation) Unwrap() error { return errMetricSimpleRowCitation }

// A unit is indivisible: one prose line or one original, expanded table row.
// position indexes the original source, not a synthetic line number.
type metricSimpleUnit struct {
	position int
	rowID    string
	tokens   int
}

type metricSimpleWork struct {
	source []MarkedLine
	tables map[int]*TableGrid
	units  []metricSimpleUnit
	// Recovery can limit which rows of one overlap table are visible for citation.
	overlapTableOverride map[int]*TableGrid
}

type metricSimpleSelection struct {
	work  *metricSimpleWork
	units []metricSimpleUnit
}

// This is a conservative output heuristic, not a tokenizer. Each numeric occurrence
// may become an assertion; count repeated values and range endpoints separately.
// Allow 128 tokens per assertion for JSON/metadata, two per source rune, and repeat
// the row's labels/column names in every assertion's name, subject and condition.
func estimateMetricSimpleOutput(text, labels string) int {
	assertions := max(1, len(metricSimpleNumbers.FindAllStringIndex(text, -1)))
	return assertions*(128+2*utf8.RuneCountInString(labels)) + 2*utf8.RuneCountInString(text)
}

func newMetricSimpleWork(lines []MarkedLine) *metricSimpleWork {
	w := &metricSimpleWork{source: lines, tables: map[int]*TableGrid{}}
	for i, line := range lines {
		if normalizeChunkFlag(line.Mark) != "n" {
			continue
		}
		if line.Line.LineType == "table" {
			if grid, err := ParseTableGrid(line.Line.Content); err == nil && len(grid.Rows) > 0 {
				addMetricTableParagraphs(grid)
				w.tables[i] = grid
				for _, row := range grid.Rows {
					text := strings.Join(row.Cells, " | ")
					if full, ok := row.FullWidthText(); ok {
						text = full
					}
					labels := strings.Join(grid.Columns, " | ")
					for _, cell := range row.Cells {
						if !metricSimpleNumbers.MatchString(cell) {
							labels += " | " + cell
						}
					}
					w.units = append(w.units, metricSimpleUnit{i, row.ID, estimateMetricSimpleOutput(text, labels)})
				}
				continue
			}
		}
		w.units = append(w.units, metricSimpleUnit{i, "", estimateMetricSimpleOutput(line.Line.Content, "")})
	}
	return w
}

// Numeric data and quoted requirements can be labelled as headers when blank
// cells span several rows. Give quantitative rows an owner without changing
// the stable row IDs used by the full table (ChenWeb#60, ChenWeb#68).
func addMetricTableParagraphs(grid *TableGrid) {
	var paragraphs []TableRow
	grid.Headers = slices.DeleteFunc(grid.Headers, func(row TableRow) bool {
		if !metricSimpleNumbers.MatchString(strings.Join(row.Cells, " ")) {
			return false
		}
		paragraphs = append(paragraphs, row)
		return true
	})
	if len(paragraphs) > 0 {
		grid.Rows = append(paragraphs, grid.Rows...)
	}
}

func metricTableParagraphText(row TableRow) string {
	merged := ""
	for i, cell := range row.Cells {
		if row.Spans[i] == 0 || strings.TrimSpace(cell) == "" {
			continue
		}
		if row.Spans[i] == 1 || merged != "" {
			return ""
		}
		merged = cell
	}
	if !strings.ContainsAny(merged, ";；。") || len(metricSimpleNumbers.FindAllStringIndex(merged, 2)) < 2 {
		return ""
	}
	return merged
}

func (w *metricSimpleWork) plan(limit int) ([]metricSimpleSelection, int) {
	if limit <= 0 {
		limit = metricSimpleUnknownOutputLimit
	}
	budget := max(1, limit/2)
	var parts []metricSimpleSelection
	start, tokens := 0, 0
	for i, unit := range w.units {
		if i > start && tokens+unit.tokens > budget {
			parts = append(parts, metricSimpleSelection{w, w.units[start:i]})
			start, tokens = i, 0
		}
		tokens += unit.tokens
	}
	// Keep the old one-call behavior even for an empty/overlap-only chunk.
	parts = append(parts, metricSimpleSelection{w, w.units[start:]})
	return parts, budget
}

func (s metricSimpleSelection) estimate() int {
	n := 0
	for _, unit := range s.units {
		n += unit.tokens
	}
	return n
}

func (s metricSimpleSelection) lines() []MarkedLine {
	if len(s.units) == len(s.work.units) {
		return s.work.source
	}
	selected := map[int]map[string]bool{}
	for _, unit := range s.units {
		if selected[unit.position] == nil {
			selected[unit.position] = map[string]bool{}
		}
		selected[unit.position][unit.rowID] = true
	}
	var lines []MarkedLine
	for i, original := range s.work.source {
		line := original
		line.Mark = "o"
		owned := selected[i]
		if len(owned) > 0 {
			line.Mark = "n"
		}
		if grid := s.work.tables[i]; grid != nil && len(owned) > 0 && len(owned) < len(grid.Rows) {
			part := *grid // retain original Columns, IDs, Cells and Spans; never reparse subset HTML
			part.Rows = nil
			mark := ""
			flush := func() {
				if len(part.Rows) == 0 {
					return
				}
				fragment := original
				fragment.Mark = mark
				fragment.Line.Content = part.RenderNumbered(original.Line.LineNo)
				lines = append(lines, fragment)
				part.Rows = nil
			}
			for _, row := range grid.Rows {
				rowMark := "o"
				if owned[row.ID] {
					rowMark = "n"
				} else if _, full := row.FullWidthText(); !full && !strings.HasPrefix(row.ID, "h") {
					continue
				}
				// Keep notes and section labels interleaved in source order. Moving
				// a later section before a value changes which section governs it.
				if rowMark != mark {
					flush()
					mark = rowMark
				}
				part.Rows = append(part.Rows, row)
			}
			flush()
			continue
		}
		lines = append(lines, line)
	}
	return lines
}

// Table fragments are rendered text on the wire; source expansion must still use
// the original HTML, otherwise table matching and saved context lose their grid.
func (s metricSimpleSelection) sourceLines(request []MarkedLine) []MarkedLine {
	normal := map[int]bool{}
	for _, line := range request {
		if normalizeChunkFlag(line.Mark) == "n" {
			normal[line.Line.LineNo] = true
		}
	}
	lines := append([]MarkedLine(nil), s.work.source...)
	for i := range lines {
		lines[i].Mark = "o"
		if normal[lines[i].Line.LineNo] {
			lines[i].Mark = "n"
		}
	}
	return lines
}

// checkCitations runs accepts on every metric (m) and set-aside item (x) the response
// assigns to normal lines, as callSimpleChunkSelection does, and names each item it
// rejects. It is the contract's CheckParsed, so a citation slip is retried on the
// primary with this text instead of failing the segment (ChenWeb#29).
func (s metricSimpleSelection) checkCitations(payload map[string]any, idx simpleChunkLines) error {
	payload = repairMetricSimpleFirstRowCitations(payload, idx)
	payload = repairMetricSimpleDefinitionTableNumbers(payload, idx)
	payload = s.dropMisownedOverlapForAccountedNotes(payload, idx)
	payload = dropCopiedOverlapMetrics(payload, idx)
	var errs []error
	var source []Line
	for _, line := range idx.ordered {
		source = append(source, line.Line)
	}
	tables := newTableLineIndex(source)
	var labels []string
	for _, line := range s.lines() {
		if line.Line.LineType != "table" {
			continue
		}
		for _, row := range strings.Split(llmLineContent("table", line.Line.LineNo, line.Line.Content), "\n") {
			if label, _, ok := strings.Cut(row, ":"); ok && strings.Contains(label, "#") && !containsString(labels, label) {
				labels = append(labels, label)
			}
		}
	}
	for _, key := range []string{"m", "x"} {
		items, _ := payload[key].([]any)
		for i, item := range items {
			raw, ok := item.(map[string]any)
			if !ok {
				continue
			}
			invalid := false
			for _, label := range toStringSlice(raw["t"]) {
				// A repeated prose line is redundant, not a fabricated table row
				// (ChenWeb#138). Expansion keeps l and ignores a non-row t value.
				if n, err := strconv.Atoi(label); err == nil {
					if line, ok := idx.byNo[n]; ok && line.Line.LineType != "table" && slices.Contains(normalizeSourceLineSpans(raw["l"]), label) {
						continue
					}
				}
				ref, valid := parseTableRowCitation(label)
				grid, exists := tables.grid(ref.Line)
				if valid && exists {
					_, valid = grid.Row(ref.Rows[0])
				} else {
					valid = false
					// Tests and recovery calls may already carry rendered table rows.
					if line, ok := idx.byNo[ref.Line]; ok && line.Line.LineType == "table" {
						for _, text := range strings.Split(line.Line.Content, "\n") {
							valid = valid || strings.HasPrefix(text, label+":")
						}
					}
				}
				if !valid {
					itemName := "m (metrics)"
					if key == "x" {
						itemName = "x (set-aside statements)"
					}
					errs = append(errs, fmt.Errorf("%s[%d] %q cites source table row %q in t (source table rows), but that row is absent. Return an exact supplied label from %s and include its table line in l (source lines) (ChenWeb#118) (MID-20261214-94)", itemName, i, asString(raw["n"]), label, strings.Join(labels, ", ")))
					invalid = true
				}
			}
			if invalid {
				continue
			}
			spans := simpleMetricLineSpans(raw)
			if !idx.hasNormalLine(spans) {
				continue
			}
			accept := s.accepts
			if key == "x" {
				accept = s.acceptsSetAside
			}
			if _, err := accept(maps.Clone(raw), spans); err != nil {
				t, _ := json.Marshal(raw["t"])
				errs = append(errs, fmt.Errorf("%s[%d] %q cites t (source table rows)=%s: %w (MID-20261214-11)", key, i, strings.TrimSpace(asString(raw["n"])), t, err))
			}
		}
	}
	return errors.Join(errs...)
}

// dropMisownedOverlapForAccountedNotes discards overlap-only metrics only when
// the selected work consists entirely of non-quantitative table notes and the
// response explicitly accounts for each note as a definition (ChenWeb#92).
// It returns a copy: CheckParsed must not mutate the provider response.
func (s metricSimpleSelection) dropMisownedOverlapForAccountedNotes(payload map[string]any, idx simpleChunkLines) map[string]any {
	if s.work == nil || len(s.units) == 0 {
		return payload
	}
	setAside, _ := payload["x"].([]any)
	notes := 0
	for _, unit := range s.units {
		line := s.work.source[unit.position].Line
		if unit.rowID == "" {
			if line.LineType != "table-caption" && line.LineType != "table-image" {
				return payload
			}
			continue
		}
		grid := s.work.tables[unit.position]
		if grid == nil {
			return payload
		}
		row, ok := grid.Row(unit.rowID)
		if !ok {
			return payload
		}
		text, full := row.FullWidthText()
		if !full || !strings.HasPrefix(strings.TrimSpace(text), "注") || !metricSimpleNoteMarker.MatchString(text) {
			return payload
		}
		withoutMarkers := metricSimpleNoteMarker.ReplaceAllString(text, "")
		if strings.ContainsAny(withoutMarkers, "0123456789零〇一二三四五六七八九十百千万两abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ=<>≤≥%±×÷/") {
			return payload
		}
		covered := false
		for _, item := range setAside {
			raw, ok := item.(map[string]any)
			if !ok || asString(raw["r"]) != "term_definition" {
				continue
			}
			spans := normalizeSourceLineSpans(raw["l"])
			if !slices.Contains(idx.lineNumbers(spans), line.LineNo) {
				continue
			}
			refs := simpleMetricRowRefs(raw)
			for _, ref := range refs {
				if ref.Line == line.LineNo && slices.Contains(ref.Rows, unit.rowID) {
					covered = true
				}
			}
		}
		if !covered {
			return payload
		}
		notes++
	}
	if notes == 0 {
		return payload
	}
	items, ok := payload["m"].([]any)
	if !ok {
		return payload
	}
	kept := make([]any, 0, len(items))
	for _, item := range items {
		raw, ok := item.(map[string]any)
		if ok {
			spans := normalizeSourceLineSpans(raw["l"])
			_, err := s.accepts(maps.Clone(raw), spans)
			var overlap *metricSimpleOverlapCitation
			if idx.hasNormalLine(spans) && errors.As(err, &overlap) {
				continue
			}
		}
		kept = append(kept, item)
	}
	if len(kept) == len(items) {
		return payload
	}
	result := maps.Clone(payload)
	result["m"] = kept
	return result
}

// For a split table, require explicit row citations before full-source inference.
// A multi-row assertion belongs to the first cited data unit in source order;
// full-width qualifying notes do not take ownership from a data row. A standalone
// note belongs to its own unit. Invalid/missing citations fail the
// group rather than silently discarding a potentially valid metric.
func (s metricSimpleSelection) accepts(raw map[string]any, spans []string) (bool, error) {
	selected := map[metricSimpleUnit]bool{}
	for _, unit := range s.units {
		selected[unit] = true
	}
	idx := newSimpleChunkLines(s.work.source)
	citedLines := idx.lineNumbers(spans)
	needsRows := false
	for position, grid := range s.work.tables {
		lineNo := s.work.source[position].Line.LineNo
		if !slices.Contains(citedLines, lineNo) {
			continue
		}
		count := 0
		for _, unit := range s.units {
			if unit.position == position {
				count++
			}
		}
		if count < len(grid.Rows) {
			needsRows = true
		}
	}
	if !needsRows {
		return true, nil
	}
	refs := simpleMetricRowRefs(raw)
	if len(refs) == 0 {
		// An uncited value can belong to a quoted paragraph embedded in the
		// table. Recover only a unique paragraph containing the complete
		// quantity, never a bare number repeated in ordinary cells (ChenWeb#68).
		var recovered []TableRowRef
		for position, grid := range s.work.tables {
			line := s.work.source[position].Line.LineNo
			if !slices.Contains(citedLines, line) {
				continue
			}
			for _, row := range grid.Rows {
				if metricTableParagraphText(row) == "" {
					continue
				}
				value, unit := asString(raw["v"]), asString(raw["u"])
				if unit != "" {
					value = strings.TrimSuffix(value, unit)
				}
				cells, _ := tableMetricHeaderQuantity(row, map[string]any{"metric_value": value, "unit": unit})
				if len(cells) > 0 {
					recovered = append(recovered, TableRowRef{Line: line, Rows: []string{row.ID}})
				}
			}
		}
		if len(recovered) == 1 {
			refs = recovered
			raw["t"] = []any{fmt.Sprintf("%d#%s", refs[0].Line, refs[0].Rows[0])}
		}
	}
	if len(refs) == 0 {
		return false, errMetricSimpleRowCitation
	}
	var overlapDataLine int
	for _, ref := range refs {
		var grid *TableGrid
		for position, g := range s.work.tables {
			if s.work.source[position].Line.LineNo == ref.Line {
				grid = g
				break
			}
		}
		overlap := grid == nil
		if overlap {
			// Originally-overlap tables supply legitimate qualifying citations,
			// but cannot own any assertion in this source chunk.
			grid = s.work.overlapTableOverride[ref.Line]
			if grid == nil {
				for _, line := range s.work.source {
					if line.Line.LineNo == ref.Line && line.Line.LineType == "table" {
						grid, _ = ParseTableGrid(line.Line.Content)
						break
					}
				}
			}
			if grid == nil {
				return false, errMetricSimpleRowCitation
			}
		}
		for _, id := range ref.Rows {
			row, ok := grid.Row(id)
			if !ok {
				if s.work.overlapTableOverride[ref.Line] != nil {
					return false, fmt.Errorf("table %d row %s is outside the recovery request", ref.Line, id)
				}
				return false, errMetricSimpleRowCitation
			}
			if overlap && strings.HasPrefix(row.ID, "r") {
				if _, fullWidth := row.FullWidthText(); !fullWidth {
					overlapDataLine = ref.Line
				}
			}
		}
	}
	var noteOwner *metricSimpleUnit
	for _, unit := range s.work.units {
		for _, ref := range refs {
			if ref.Line == s.work.source[unit.position].Line.LineNo && containsString(ref.Rows, unit.rowID) {
				row, _ := s.work.tables[unit.position].Row(unit.rowID)
				if _, full := row.FullWidthText(); full || strings.HasPrefix(row.ID, "h") {
					if noteOwner == nil {
						owner := unit
						noteOwner = &owner
					}
					continue
				}
				return selected[unit], nil
			}
		}
	}
	if noteOwner != nil {
		return selected[*noteOwner], nil
	}
	if overlapDataLine != 0 {
		return false, &metricSimpleOverlapCitation{line: overlapDataLine}
	}
	return false, errMetricSimpleRowCitation
}

// A set-aside item may be about the table itself (its title, header or a column's range),
// so it can cite a header row or no row, and no data row owns it. The segment holding the
// first unit of the cited table keeps it and the others drop it, so it is recorded once.
// A metric needs a value, hence a data row, and never takes this path.
func (s metricSimpleSelection) acceptsSetAside(raw map[string]any, spans []string) (bool, error) {
	accept, err := s.accepts(raw, spans)
	if !errors.Is(err, errMetricSimpleRowCitation) {
		return accept, err
	}
	citedLines := newSimpleChunkLines(s.work.source).lineNumbers(spans)
	for _, unit := range s.work.units {
		if _, ok := s.work.tables[unit.position]; ok && slices.Contains(citedLines, s.work.source[unit.position].Line.LineNo) {
			return slices.Contains(s.units, unit), nil
		}
	}
	return false, err
}

func (p *MetricsProcessor) extractSimpleSelection(ctx context.Context, recordID int64, chunk Chunk, s metricSimpleSelection, docCtx string, total, depth int, suffix string) (metricSimpleResult, error) {
	if err := context.Cause(ctx); err != nil {
		return metricSimpleResult{}, err
	}
	lines := s.lines()
	res, err := p.callSimpleChunkSelection(ctx, recordID, chunk, lines, docCtx, total, suffix, &s)
	if err := context.Cause(ctx); err != nil {
		return metricSimpleResult{}, err
	}
	if err == nil {
		return res, nil
	}
	var overlap *metricSimpleOverlapCitation
	if errors.Is(err, llmclients.ErrStructuredOutputRetriesExhausted) && errors.As(err, &overlap) {
		// Keep the original context for the normal attempts. After those fail,
		// remove the confusing data rows while keeping headers, notes and IDs.
		for i, line := range lines {
			if line.Line.LineNo != overlap.line || line.Line.LineType != "table" || normalizeChunkFlag(line.Mark) != "o" {
				continue
			}
			grid, parseErr := ParseTableGrid(line.Line.Content)
			if parseErr != nil {
				break
			}
			grid.Rows = slices.DeleteFunc(grid.Rows, func(row TableRow) bool {
				_, fullWidth := row.FullWidthText()
				return !fullWidth
			})
			recoveryLines := slices.Clone(lines)
			recoveryLines[i].Line.Content = grid.RenderNumbered(overlap.line)
			work := *s.work
			work.overlapTableOverride = map[int]*TableGrid{overlap.line: grid}
			recovery := metricSimpleSelection{&work, s.units}
			p.Logger.Info("extract metrics simple: retrying without overlap table data rows (ChenWeb#46)",
				"record_id", recordID, "chunk", chunk.SeqNo, "segment", suffix, "overlap_table", overlap.line)
			res, err = p.callSimpleChunkSelection(ctx, recordID, chunk, recoveryLines, docCtx, total, suffix+"_context_retry", &recovery)
			if cause := context.Cause(ctx); cause != nil {
				return metricSimpleResult{}, cause
			}
			if err != nil {
				return metricSimpleResult{}, err
			}
			res.calls++ // the initial structured call exhausted its retries
			return res, nil
		}
	}
	truncated := errors.Is(err, llmclients.ErrStructuredOutputTruncated) || errors.Is(err, llmclients.ErrLLMResponseTruncated)
	if len(s.units) < 2 || depth >= metricSimpleMaxSplitDepth || (!truncated && depth > 0) ||
		errors.Is(err, errMetricSimpleRowCitation) || isProviderAccountError(err) ||
		(isTransientProviderError(err) && !isLLMTimeout(err)) {
		// An overloaded or failing provider fails smaller requests just the same; the call
		// was already retried. A timeout may come from a long answer, so it may still split.
		return metricSimpleResult{}, err
	}
	p.Logger.Warn("extract metrics simple: splitting failed segment", "record_id", recordID,
		"chunk", chunk.SeqNo, "segment", suffix, "depth", depth, "truncated", truncated, "error", err)
	mid := len(s.units) / 2
	a, errA := p.extractSimpleSelection(ctx, recordID, chunk, metricSimpleSelection{s.work, s.units[:mid]}, docCtx, total, depth+1, suffix+"_h1")
	if errA != nil {
		return metricSimpleResult{}, fmt.Errorf("(MID-20261116-701) segment split: %w", errA)
	}
	b, errB := p.extractSimpleSelection(ctx, recordID, chunk, metricSimpleSelection{s.work, s.units[mid:]}, docCtx, total, depth+1, suffix+"_h2")
	if errB != nil {
		return metricSimpleResult{}, fmt.Errorf("(MID-20261116-702) segment split: %w", errB)
	}
	a.add(b)
	a.calls++ // failed parent call
	return a, nil
}

// Return a copy so raw provider diagnostics retain the original citations.
func repairMetricSimpleFirstRowCitations(payload map[string]any, idx simpleChunkLines) map[string]any {
	result := maps.Clone(payload)
	for _, key := range []string{"m", "x"} {
		items, ok := payload[key].([]any)
		if !ok {
			continue
		}
		fixed := make([]any, len(items))
		for i, item := range items {
			raw, ok := item.(map[string]any)
			if !ok {
				fixed[i] = item
				continue
			}
			row := maps.Clone(raw)
			for _, field := range []string{"l", "t"} {
				values, ok := raw[field].([]any)
				if !ok {
					continue
				}
				values = append([]any(nil), values...)
				for j, value := range values {
					label, ok := value.(string)
					if !ok || !strings.HasSuffix(label, "#r0") {
						continue
					}
					number, _, _ := strings.Cut(label, "#")
					n, err := strconv.Atoi(number)
					if err != nil {
						continue
					}
					source, exists := idx.byNo[n]
					if !exists || source.Line.LineType != "table" {
						continue
					}
					rows := productV2LineRows(n, llmLineContent("table", n, source.Line.Content))
					if canonical, ok := repairProductV2RowID("r0", rows); ok {
						values[j] = number + "#" + canonical
					}
				}
				row[field] = values
			}
			fixed[i] = row
		}
		result[key] = fixed
	}
	return result
}

// Keep assigned work while removing a second extraction of a neighbouring
// table. An answer with no assigned metrics still needs correction (ChenWeb#92).
func dropCopiedOverlapMetrics(payload map[string]any, idx simpleChunkLines) map[string]any {
	items, ok := payload["m"].([]any)
	if !ok {
		return payload
	}
	var kept []any
	assigned := false
	dropped := 0
	for _, item := range items {
		raw, ok := item.(map[string]any)
		if !ok {
			kept = append(kept, item)
			continue
		}
		refs := simpleMetricRowRefs(raw)
		overlapOnly := len(refs) > 0
		for _, ref := range refs {
			line, exists := idx.byNo[ref.Line]
			if !exists || line.Line.LineType != "table" {
				overlapOnly = false
				continue
			}
			text := llmLineContent("table", ref.Line, line.Line.Content)
			for _, id := range ref.Rows {
				label := fmt.Sprintf("%d#%s:", ref.Line, id)
				found := false
				for _, row := range strings.Split(text, "\n") {
					found = found || strings.HasPrefix(row, label)
				}
				if !found {
					overlapOnly = false
				}
			}
			if normalizeChunkFlag(line.Mark) == "n" {
				assigned = true
				overlapOnly = false
			}
		}
		for _, n := range idx.lineNumbers(normalizeSourceLineSpans(raw["l"])) {
			if line, ok := idx.byNo[n]; ok && normalizeChunkFlag(line.Mark) == "n" && line.Line.LineType != "table" {
				overlapOnly = false
			}
		}
		if overlapOnly {
			dropped++
			continue
		}
		kept = append(kept, item)
	}
	if !assigned || dropped == 0 {
		return payload
	}
	result := maps.Clone(payload)
	result["m"] = kept
	return result
}

// Repair only an independently cited definition row whose name and numeric
// boundary are present verbatim. Unknown or ambiguous evidence still retries.
func repairMetricSimpleDefinitionTableNumbers(payload map[string]any, idx simpleChunkLines) map[string]any {
	items, ok := payload["x"].([]any)
	if !ok {
		return payload
	}
	fixed := append([]any(nil), items...)
	cited := map[string]bool{}
	for _, item := range items {
		if row, ok := item.(map[string]any); ok && asString(row["r"]) == "term_definition" {
			for _, label := range toStringSlice(row["t"]) {
				cited[label] = true
			}
		}
	}
	for i, item := range items {
		raw, ok := item.(map[string]any)
		if !ok || asString(raw["r"]) != "term_definition" {
			continue
		}
		labels := toStringSlice(raw["t"])
		if len(labels) != 1 {
			continue
		}
		ref, ok := parseTableRowCitation(labels[0])
		if !ok {
			continue
		}
		original, ok := idx.byNo[ref.Line]
		if !ok || original.Line.LineType != "table" {
			continue
		}
		originalExists := false
		for _, row := range productV2LineRows(ref.Line, llmLineContent("table", ref.Line, original.Line.Content)) {
			originalExists = originalExists || row.id == ref.Rows[0]
		}
		if originalExists {
			continue
		}
		spans := normalizeSourceLineSpans(raw["l"])
		if len(spans) != 1 || spans[0] != strconv.Itoa(ref.Line) {
			continue
		}
		name := strings.TrimSpace(asString(raw["n"]))
		prefix := []rune(name)
		if len(prefix) < 4 {
			continue
		}
		prefix = prefix[:4]
		letters := true
		for _, r := range prefix {
			letters = letters && unicode.IsLetter(r)
		}
		if !letters {
			continue
		}
		numbers := metricSimpleNumbers.FindAllString(name, -1)
		if len(numbers) == 0 {
			continue
		}
		matched := ""
		ambiguous := false
		for n, line := range idx.byNo {
			if n == ref.Line || line.Line.LineType != "table" || normalizeChunkFlag(line.Mark) != "n" {
				continue
			}
			label := fmt.Sprintf("%d#%s", n, ref.Rows[0])
			if !cited[label] {
				continue
			}
			for _, row := range productV2LineRows(n, llmLineContent("table", n, line.Line.Content)) {
				if row.id != ref.Rows[0] || !strings.Contains(row.text, string(prefix)) {
					continue
				}
				tokens := metricSimpleNumbers.FindAllString(row.text, -1)
				matches := true
				for _, number := range numbers {
					matches = matches && slices.Contains(tokens, number)
				}
				if !matches {
					continue
				}
				if matched != "" && matched != label {
					ambiguous = true
				}
				matched = label
			}
		}
		if matched == "" || ambiguous {
			continue
		}
		row := maps.Clone(raw)
		number, _, _ := strings.Cut(matched, "#")
		row["t"] = []any{matched}
		row["l"] = []any{number}
		fixed[i] = row
	}
	result := maps.Clone(payload)
	result["x"] = fixed
	return result
}

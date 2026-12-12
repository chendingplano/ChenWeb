package docreviews

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

var (
	complianceLatexCmdRe    = regexp.MustCompile(`\\(?:mathrm|text|textbf|mathbf|mathit|operatorname|tag)\b`)
	complianceChunkPrefixRe = regexp.MustCompile(`(?m)^\[\d+(?:\s+[A-Za-z0-9_]+)?\]\s*`)
	complianceTableRowRe    = regexp.MustCompile(`^(?:(\d+)#)?\[?(r\d+)\]?:\s*`)
	complianceTableHeaderRe = regexp.MustCompile(`^(?:\d+#)?h\d+:\s*`)
)

// complianceLooseText keeps only letters and digits, so a model's copy that changes spacing,
// punctuation, full-width forms, LaTeX font commands (\mathrm{...}) or markdown escapes still matches.
func complianceLooseText(s string) string {
	s = complianceLatexCmdRe.ReplaceAllString(s, "")
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, norm.NFKC.String(s))
}

// complianceCandidateQuoteMatches checks whether quote occurs in candidateText, allowing
// loose punctuation/LaTeX normalization, stripped chunk line prefixes ([98] ), and
// ordered cell subsets from the same pipe-separated table row.
func complianceCandidateQuoteMatches(candidateText, quote string) bool {
	if strings.Contains(candidateText, quote) {
		return true
	}
	lq := complianceLooseText(quote)
	if lq == "" {
		return false
	}
	if strings.Contains(complianceLooseText(candidateText), lq) {
		return true
	}
	stripped := complianceChunkPrefixRe.ReplaceAllString(candidateText, "")
	if strings.Contains(complianceLooseText(stripped), lq) {
		return true
	}
	return complianceTableRowMatch(candidateText, quote)
}

// complianceTableRowMatch checks whether a pipe-separated quote matches an ordered subset
// of cells from a single pipe-separated table row in sourceText, optionally with a
// column header prefix ("header: value") taken from an earlier #hN: header row.
func complianceTableRowMatch(sourceText, quote string) bool {
	if !strings.Contains(quote, "|") {
		return false
	}
	qParts := strings.Split(quote, "|")
	qRowLabel := ""
	if m := complianceTableRowRe.FindStringSubmatch(strings.TrimSpace(qParts[0])); m != nil {
		qRowLabel = m[2]
		qParts[0] = complianceTableRowRe.ReplaceAllString(strings.TrimSpace(qParts[0]), "")
	}
	var qCells []string
	for _, p := range qParts {
		if t := strings.TrimSpace(p); t != "" {
			qCells = append(qCells, t)
		}
	}
	if len(qCells) == 0 {
		return false
	}

	var headerLoose strings.Builder
	for _, line := range strings.Split(sourceText, "\n") {
		trimmed := strings.TrimSpace(line)
		if complianceTableHeaderRe.MatchString(trimmed) {
			headerLoose.WriteString(complianceLooseText(trimmed))
			continue
		}
		if !strings.Contains(trimmed, "|") {
			continue
		}
		rParts := strings.Split(trimmed, "|")
		rRowLabel := ""
		if m := complianceTableRowRe.FindStringSubmatch(strings.TrimSpace(rParts[0])); m != nil {
			rRowLabel = m[2]
			rParts[0] = complianceTableRowRe.ReplaceAllString(strings.TrimSpace(rParts[0]), "")
		}
		if qRowLabel != "" && rRowLabel != "" && qRowLabel != rRowLabel {
			continue
		}
		if complianceCellsMatchInOrder(qCells, rParts, headerLoose.String()) {
			return true
		}
	}
	return false
}

func complianceCellsMatchInOrder(qCells, rowCells []string, headerLoose string) bool {
	j := 0
	for _, qc := range qCells {
		lqc := complianceLooseText(qc)
		if lqc == "" {
			continue
		}
		matched := false
		for j < len(rowCells) {
			lrc := complianceLooseText(rowCells[j])
			j++
			if lrc == "" {
				continue
			}
			if lqc == lrc || strings.Contains(lrc, lqc) {
				matched = true
				break
			}
			if hdr, val, ok := strings.Cut(qc, ":"); ok && headerLoose != "" {
				lhdr, lval := complianceLooseText(hdr), complianceLooseText(val)
				if lval != "" && (lval == lrc || strings.Contains(lrc, lval)) && (lhdr == "" || strings.Contains(headerLoose, lhdr)) {
					matched = true
					break
				}
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

// complianceQuoteInLines checks that quote is text of lines start..end, which must be lines of the
// chunk. With loose, spacing and punctuation differences are accepted (letters and digits must
// match); without it the quote must be exact.
func complianceQuoteInLines(lines []complianceInputLine, start, end int, quote string, loose bool) error {
	quote = strings.TrimSpace(quote)
	if start <= 0 || end < start {
		return fmt.Errorf("has invalid lines %d-%d", start, end)
	}
	if quote == "" {
		return fmt.Errorf("is empty")
	}
	var parts []string
	hasStart, hasEnd := false, false
	for _, l := range lines {
		if l.LineNumber == start {
			hasStart = true
		}
		if l.LineNumber == end {
			hasEnd = true
		}
		if l.LineNumber >= start && l.LineNumber <= end {
			parts = append(parts, l.Content)
		}
	}
	if !hasStart || !hasEnd {
		return fmt.Errorf("cites lines %d-%d, which are not lines of this chunk", start, end)
	}
	text := strings.Join(parts, "\n")
	if strings.Contains(text, quote) {
		return nil
	}
	if loose {
		if q := complianceLooseText(quote); q != "" && strings.Contains(complianceLooseText(text), q) {
			return nil
		}
		if complianceTableRowMatch(text, quote) {
			return nil
		}
	}
	return fmt.Errorf("does not match lines %d-%d", start, end)
}

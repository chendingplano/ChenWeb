package docreviews

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

var (
	// Font commands, and symbol commands whose symbol is not a letter or digit (\circ for the degree
	// sign in $18^{\circ}$ C, \times, \le ...): their names would otherwise survive as letters
	// (ChenWeb#134).
	complianceLatexCmdRe = regexp.MustCompile(`\\(?:mathrm|text|textbf|mathbf|mathit|operatorname|tag|circ|degree|times|cdot|pm|mp|leq|le|geq|ge|neq|ne|sim|approx|ldots|cdots|dots|left|right|qquad|quad)\b`)
	// An elision in a quote: … or three or more dots.
	complianceEllipsisRe    = regexp.MustCompile(`…+|\.{3,}`)
	complianceChunkPrefixRe = regexp.MustCompile(`(?m)^\[\d+(?:\s+[A-Za-z0-9_]+)?\]\s*`)
	// A row label: "122#r2:", "r2:", "[r2]:" or "[r2]". The bracketed form needs no colon, because
	// activity and metric texts write rows that way and models copy it (ChenWeb#133).
	complianceTableRowRe    = regexp.MustCompile(`^(?:(\d+)#)?(?:\[(r\d+)\]:?|(r\d+):)\s*`)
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
	if complianceElidedMatch(stripped, quote) {
		return true
	}
	return complianceTableRowMatch(candidateText, quote)
}

// complianceElidedMatch accepts a quote that leaves text out with … or ...: every part must be text
// of source, in order, and at least four letters or digits long (ChenWeb#134).
func complianceElidedMatch(source, quote string) bool {
	parts := complianceEllipsisRe.Split(quote, -1)
	if len(parts) < 2 {
		return false
	}
	ls, found := complianceLooseText(source), 0
	for _, p := range parts {
		lp := complianceLooseText(p)
		if lp == "" {
			continue
		}
		if len([]rune(lp)) < 4 {
			return false
		}
		i := strings.Index(ls, lp)
		if i < 0 {
			return false
		}
		ls, found = ls[i+len(lp):], found+1
	}
	return found >= 2
}

// complianceTableRowMatch checks whether a pipe-separated quote matches an ordered subset
// of cells from a single pipe-separated table row in sourceText, optionally with a
// column header prefix ("header: value") taken from an earlier #hN: header row.
func complianceTableRowMatch(sourceText, quote string) bool {
	if !strings.Contains(quote, "|") {
		return false
	}
	// Lines before the row, such as the table's title, are plain text of the source (ChenWeb#134).
	if i := strings.LastIndex(quote, "\n"); i >= 0 {
		head, row := quote[:i], quote[i+1:]
		lh := complianceLooseText(head)
		if !strings.Contains(row, "|") || (lh != "" && !strings.Contains(complianceLooseText(sourceText), lh)) {
			return false
		}
		quote = row
	}
	qParts := strings.Split(quote, "|")
	qRowLabel := ""
	if m := complianceTableRowRe.FindStringSubmatch(strings.TrimSpace(qParts[0])); m != nil {
		qRowLabel = m[2] + m[3]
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
			rRowLabel = m[2] + m[3]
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
		if complianceElidedMatch(text, quote) || complianceTableRowMatch(text, quote) {
			return nil
		}
	}
	return fmt.Errorf("does not match lines %d-%d", start, end)
}

// complianceQuoteOwner returns the key of another candidate in pool whose text contains quote, or
// "" when none does. A model that judges many candidates at once sometimes quotes one candidate's
// sentence under another's key (ChenWeb#131); naming the owner tells the next try what it mixed up.
func complianceQuoteOwner(quote string, self *complianceCandidate, pool map[string]*complianceCandidate) string {
	keys := make([]string, 0, len(pool))
	for k := range pool {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		c := pool[k]
		if c == nil || c == self || (self != nil && k == self.Key) {
			continue
		}
		if complianceCandidateQuoteMatches(c.Text, quote) {
			return k
		}
	}
	return ""
}

// complianceClosestLine returns the line of text closest to quote when it differs from the quote by
// at most a few letters or digits (a tenth of the quote, at least two), or "" when no line is that
// close. Lines are compared without chunk line prefixes, and the quote may be part of a longer line.
// It lets a retry show a model that swapped or changed a few characters exactly what to copy
// (ChenWeb#131).
func complianceClosestLine(text, quote string) string {
	q := []rune(complianceLooseText(quote))
	if len(q) < 6 {
		return ""
	}
	limit := len(q) / 10
	if limit < 2 {
		limit = 2
	}
	best, bestDist := "", limit+1
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(complianceChunkPrefixRe.ReplaceAllString(line, ""))
		l := []rune(complianceLooseText(line))
		if len(l) == 0 {
			continue
		}
		if d := complianceSubstringDistance(q, l); d < bestDist {
			best, bestDist = line, d
		}
	}
	return best
}

// complianceSubstringDistance is the smallest edit distance between q and any substring of s, with
// an adjacent swap counting as one edit.
func complianceSubstringDistance(q, s []rune) int {
	// rows[i][j]: distance of q[:i] to the best substring of s ending at j.
	prev2 := make([]int, len(s)+1)
	prev := make([]int, len(s)+1) // row 0: the substring may start anywhere, so all zero
	for i := 1; i <= len(q); i++ {
		cur := make([]int, len(s)+1)
		cur[0] = i
		for j := 1; j <= len(s); j++ {
			cost := 1
			if q[i-1] == s[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && q[i-1] == s[j-2] && q[i-2] == s[j-1] {
				cur[j] = min(cur[j], prev2[j-2]+1)
			}
		}
		prev2, prev = prev, cur
	}
	best := prev[0]
	for _, d := range prev {
		best = min(best, d)
	}
	return best
}

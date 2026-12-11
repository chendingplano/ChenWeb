package topics

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// NormalizeOptions configures deterministic label normalization for matching
// and deduplication (requirement 20261211-01-rqmt §3.3).
type NormalizeOptions struct {
	FoldPunctuation bool
	FoldHyphens     bool
	FoldDiacritics  bool
}

// DefaultNormalizeOptions returns the standard normalization rules:
// Unicode NFKC, full-width/half-width folding, whitespace collapse,
// case folding, and hyphen/punctuation/diacritic folding.
func DefaultNormalizeOptions() NormalizeOptions {
	return NormalizeOptions{
		FoldPunctuation: true,
		FoldHyphens:     true,
		FoldDiacritics:  true,
	}
}

// NormalizeLabel computes a deterministic normalized key while callers retain
// the original display label intact.
func NormalizeLabel(raw string, opts ...NormalizeOptions) string {
	opt := DefaultNormalizeOptions()
	if len(opts) > 0 {
		opt = opts[0]
	}

	// 1. Unicode NFKC handles full-width/half-width folding and compatibility
	// decomposition/recomposition (critical for CJK + Latin mixed strings).
	s := norm.NFKC.String(raw)

	// 2. Optional diacritic folding: decompose to NFD, drop combining marks (Mn),
	// then re-normalize to NFKC.
	if opt.FoldDiacritics {
		decomposed := norm.NFD.String(s)
		var b strings.Builder
		b.Grow(len(decomposed))
		for _, r := range decomposed {
			if unicode.Is(unicode.Mn, r) {
				continue
			}
			b.WriteRune(r)
		}
		s = norm.NFKC.String(b.String())
	}

	// 3. Lowercase folding + configurable punctuation/hyphen normalization +
	// whitespace collapse.
	var out strings.Builder
	out.Grow(len(s))
	prevSpace := true
	for _, r := range s {
		r = unicode.ToLower(r)
		if unicode.IsSpace(r) {
			if !prevSpace {
				out.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		if opt.FoldHyphens && isHyphenLike(r) {
			if !prevSpace {
				out.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		if opt.FoldPunctuation && (unicode.IsPunct(r) || unicode.IsSymbol(r)) {
			if !prevSpace {
				out.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		out.WriteRune(r)
		prevSpace = false
	}

	return strings.TrimSpace(out.String())
}

func isHyphenLike(r rune) bool {
	switch r {
	case '-', '_', '\u2010', '\u2011', '\u2012', '\u2013', '\u2014', '\u2015', '\u2212', '\u30FC':
		return true
	default:
		return false
	}
}

// NormalizeLang normalizes BCP-47 language tags (e.g. "zh-CN" -> "zh-cn",
// "zh-Hans" -> "zh-hans", "" -> "en").
func NormalizeLang(lang string) string {
	l := strings.TrimSpace(strings.ReplaceAll(lang, "_", "-"))
	if l == "" {
		return DefaultLang
	}
	parts := strings.Split(l, "-")
	for i := range parts {
		p := strings.TrimSpace(parts[i])
		if i == 0 {
			parts[i] = strings.ToLower(p)
		} else if len(p) == 4 {
			// Script subtag e.g. Hans, Hant
			parts[i] = strings.ToUpper(p[:1]) + strings.ToLower(p[1:])
		} else if len(p) == 2 {
			// Region subtag e.g. CN, US
			parts[i] = strings.ToUpper(p)
		} else {
			parts[i] = strings.ToLower(p)
		}
	}
	return strings.Join(parts, "-")
}

// BaseLang extracts the primary language subtag (e.g. "zh-Hans" -> "zh").
func BaseLang(lang string) string {
	l := NormalizeLang(lang)
	if idx := strings.IndexByte(l, '-'); idx > 0 {
		return l[:idx]
	}
	return l
}

// SelectDisplayLabel applies the deterministic Display Fallback Rule (§3.2):
// 1. Exact preferredLang prefLabel
// 2. Primary language match (e.g., zh-Hans <-> zh) prefLabel
// 3. Tenant default language (e.g., en) prefLabel
// 4. Any available prefLabel (sorted deterministically by lang then label)
// 5. Any available altLabel / label as last resort.
func SelectDisplayLabel(labels []TopicLabel, preferredLang, tenantDefaultLang string) (TopicLabel, bool) {
	if len(labels) == 0 {
		return TopicLabel{}, false
	}
	prefNorm := NormalizeLang(preferredLang)
	prefBase := BaseLang(prefNorm)
	defNorm := NormalizeLang(tenantDefaultLang)
	defBase := BaseLang(defNorm)

	var prefLabels []TopicLabel
	for _, l := range labels {
		if l.LabelRole == LabelRolePref {
			prefLabels = append(prefLabels, l)
		}
	}

	if match, ok := findByLang(prefLabels, prefNorm); ok {
		return match, true
	}
	if match, ok := findByBaseLang(prefLabels, prefBase); ok {
		return match, true
	}
	if match, ok := findByLang(prefLabels, defNorm); ok {
		return match, true
	}
	if match, ok := findByBaseLang(prefLabels, defBase); ok {
		return match, true
	}
	if len(prefLabels) > 0 {
		best := prefLabels[0]
		for _, cand := range prefLabels[1:] {
			if cand.Lang < best.Lang || (cand.Lang == best.Lang && cand.Label < best.Label) {
				best = cand
			}
		}
		return best, true
	}
	return labels[0], true
}

func findByLang(labels []TopicLabel, lang string) (TopicLabel, bool) {
	for _, l := range labels {
		if strings.EqualFold(NormalizeLang(l.Lang), lang) {
			return l, true
		}
	}
	return TopicLabel{}, false
}

func findByBaseLang(labels []TopicLabel, base string) (TopicLabel, bool) {
	for _, l := range labels {
		if strings.EqualFold(BaseLang(l.Lang), base) {
			return l, true
		}
	}
	return TopicLabel{}, false
}

package docprocessing

// metricLineSpansOverlap reports whether two metrics share at least one source line.
func metricLineSpansOverlap(a, b map[string]any) bool {
	spansA := parseMetricSpanRanges(a["source_line_spans"])
	spansB := parseMetricSpanRanges(b["source_line_spans"])
	for _, ra := range spansA {
		for _, rb := range spansB {
			if ra.start <= rb.end && rb.start <= ra.end {
				return true
			}
		}
	}
	return false
}

type metricSpanRange struct{ start, end int }

// parseMetricSpanRanges reuses normalizeSourceLineSpans's canonical string
// output ("N" or "N:M") and reparses it into comparable [start,end] ranges.
func parseMetricSpanRanges(value any) []metricSpanRange {
	canonical := normalizeSourceLineSpans(value)
	out := make([]metricSpanRange, 0, len(canonical))
	for _, s := range canonical {
		start, end, ok := parseMetricLineSpan(s)
		if ok {
			out = append(out, metricSpanRange{start, end})
		}
	}
	return out
}

func cloneMetricMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

package docprocessing

import "testing"

func TestMetricLineSpansOverlap_True(t *testing.T) {
	a := map[string]any{"source_line_spans": []any{float64(2), float64(3)}}
	b := map[string]any{"source_line_spans": []any{"3:4"}}
	if !metricLineSpansOverlap(a, b) {
		t.Fatalf("expected overlap (both cover line 3)")
	}
}

func TestMetricLineSpansOverlap_False(t *testing.T) {
	a := map[string]any{"source_line_spans": []any{float64(2)}}
	b := map[string]any{"source_line_spans": []any{float64(9)}}
	if metricLineSpansOverlap(a, b) {
		t.Fatalf("expected no overlap")
	}
}

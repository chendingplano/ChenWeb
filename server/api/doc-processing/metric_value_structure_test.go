package docprocessing

import (
	"testing"
)

func structuredPoints(kind string) map[string]any {
	return map[string]any{"kind": kind, "values": []any{"10", "20", "30"}}
}

func timingPointRow(id, value, unit string) map[string]any {
	return map[string]any{
		"candidate_id": id, "metric_name": "计时测试量程取值点",
		"metric_value": value, "unit": unit, "value_range_type": "exact",
		"subject": "计时类测试仪", "source_line_spans": []any{"2"},
		"context": "量程的20%、80%及其中间区段的任意2个～3个数值",
	}
}

func TestNormalizeMetricListPreservesStructure(t *testing.T) {
	m := timingPointRow("7_12", "10、20、30", "mm")
	m["value_structure"] = structuredPoints("alternatives")
	got := normalizeMetricList([]any{m})
	if len(got) != 1 || got[0]["value_structure"] == nil {
		t.Fatalf("lost value relationship: %v", got)
	}
}

func TestStructuredCollectionCannotAcquireIntervalEndpoints(t *testing.T) {
	m := timingPointRow("7_12", "10、20、30", "mm")
	m["value_structure"], m["value_range_type"], m["value_min"], m["value_max"] = structuredPoints("alternatives"), "range", float64(10), float64(30)
	normalizeMetricValueNotation([]map[string]any{m})
	if m["value_min"] != nil || m["value_max"] != nil {
		t.Fatalf("set turned into interval: %v", m)
	}
}

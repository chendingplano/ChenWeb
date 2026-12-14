package docprocessing

import "testing"

// Header cells hold a full score written before its number, and a duration in
// hours written as 小时 (ChenWeb#149). Made-up cells with the production shapes.
func TestTableMetricHeaderQuantityFullScoreAndHours(t *testing.T) {
	for _, tc := range []struct {
		name   string
		row    TableRow
		metric map[string]any
		want   string
	}{
		{"full score with decimals", TableRow{ID: "h0", Cells: []string{"序号", "项目", "分值(满分100.00)", "备注"}, Spans: []int{1, 1, 1, 1}},
			map[string]any{"metric_value": "100.00", "metric_unit": "分"}, "h0:c3"},
		{"full score", TableRow{ID: "h0", Cells: []string{"序号", "分值(满分50)"}, Spans: []int{1, 1}},
			map[string]any{"metric_value": "50", "metric_unit": "分"}, "h0:c2"},
		{"hours as 小时", TableRow{ID: "h0", Cells: []string{"2", "面层", "1)养护时间不应少于8小时,再进行下道工序。"}, Spans: []int{1, 1, 1}},
			map[string]any{"metric_value": "8", "metric_unit": "h"}, "h0:c3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cells, _ := tableMetricHeaderQuantity(tc.row, tc.metric)
			if len(cells) != 1 || cells[0] != tc.want {
				t.Fatalf("cells = %v, want [%s]", cells, tc.want)
			}
		})
	}
	// A different number after 满分 is not the metric's value.
	row := TableRow{ID: "h0", Cells: []string{"分值(满分100)"}, Spans: []int{1}}
	if cells, _ := tableMetricHeaderQuantity(row, map[string]any{"metric_value": "10", "metric_unit": "分"}); len(cells) != 0 {
		t.Fatalf("cells = %v, want none for 10 in 满分100", cells)
	}
}

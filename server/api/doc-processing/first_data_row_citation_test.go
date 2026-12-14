package docprocessing

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFirstDataRowCitationRepair(t *testing.T) {
	for _, text := range []string{"pH | 3.5~4.5", "sample count | ≤ | 100", "1 | sample inspection | 7.2"} {
		rows := productV2LineRows(20, "20#h0: "+text+"\n20#r1: next | value")
		got, ok := repairProductV2RowID("r0", rows)
		if !ok || got != "h0" {
			t.Fatalf("%s: got %s,%v", text, got, ok)
		}
	}
	for _, text := range []string{"20#h0: Name | Value\n20#r1: sample | 100", "20#h0: Limit | 100\n20#h1: Name | Value\n20#r1: sample | 20"} {
		if got, ok := repairProductV2RowID("r0", productV2LineRows(20, text)); ok {
			t.Fatalf("ambiguous header mapped to %s", got)
		}
	}
}

func TestMetricFirstDataRowCitations(t *testing.T) {
	lines := []MarkedLine{simpleLine("n", 20, "table", "20#h0: pH | 3.5~4.5\n20#r1: note | method")}
	payload := wireMap(t, `{"m":[],"x":[{"n":"pH definition","r":"term_definition","l":["20#r0"],"t":["20#r0"]}]}`)
	before, _ := json.Marshal(payload)
	fixed := repairMetricSimpleFirstRowCitations(payload, newSimpleChunkLines(lines))
	b, _ := json.Marshal(fixed)
	if !strings.Contains(string(b), "20#h0") || strings.Contains(string(b), "20#r0") {
		t.Fatalf("not canonical: %s", b)
	}
	after, _ := json.Marshal(payload)
	if string(before) != string(after) {
		t.Fatal("mutated captured answer")
	}
}

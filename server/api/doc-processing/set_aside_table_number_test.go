package docprocessing

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRepairDefinitionTableNumberUsesCorroboratedSource(t *testing.T) {
	lines := []MarkedLine{simpleLine("n", 20, "table", "20#h0: name | value\n20#r1: defect | 1"), simpleLine("n", 21, "table", "21#h0: name | value\n21#r3: seam width is below 0.2 cm; other width is above 0.2 cm")}
	payload := wireMap(t, `{"m":[],"x":[{"n":"seam width threshold 0.2","r":"term_definition","l":["20"],"t":["20#r3"]},{"n":"other width 0.2","r":"term_definition","l":["21"],"t":["21#r3"]}]}`)
	before, _ := json.Marshal(payload)
	fixed := repairMetricSimpleDefinitionTableNumbers(payload, newSimpleChunkLines(lines))
	row := fixed["x"].([]any)[0].(map[string]any)
	if got := toStringSlice(row["t"]); len(got) != 1 || got[0] != "21#r3" {
		t.Fatalf("did not repair %v", got)
	}
	if got := normalizeSourceLineSpans(row["l"]); len(got) != 1 || got[0] != "21" {
		t.Fatalf("line mismatch %v", got)
	}
	after, _ := json.Marshal(payload)
	if string(before) != string(after) {
		t.Fatal("mutated captured response")
	}
	for _, text := range []string{"21#r3: seam width is below 0.25 cm", "21#r3: other width is below 0.2 cm"} {
		bad := append([]MarkedLine(nil), lines...)
		bad[1].Line.Content = text
		b, _ := json.Marshal(repairMetricSimpleDefinitionTableNumbers(payload, newSimpleChunkLines(bad)))
		if !strings.Contains(string(b), "20#r3") {
			t.Fatalf("guessed unsupported source: %s", b)
		}
	}
	uncorroborated := map[string]any{"x": payload["x"].([]any)[:1]}
	b, _ := json.Marshal(repairMetricSimpleDefinitionTableNumbers(uncorroborated, newSimpleChunkLines(lines)))
	if !strings.Contains(string(b), "20#r3") {
		t.Fatal("repaired without independent citation")
	}
	ambiguous := append(append([]MarkedLine(nil), lines...), simpleLine("n", 22, "table", "22#r3: seam width below 0.2 cm"))
	payload["x"] = append(payload["x"].([]any), map[string]any{"n": "another note", "r": "term_definition", "t": []any{"22#r3"}, "l": []any{"22"}})
	b, _ = json.Marshal(repairMetricSimpleDefinitionTableNumbers(payload, newSimpleChunkLines(ambiguous)))
	if !strings.Contains(string(b), "20#r3") {
		t.Fatal("guessed between multiple supported rows")
	}
}

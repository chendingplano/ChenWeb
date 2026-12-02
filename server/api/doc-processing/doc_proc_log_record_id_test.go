package docprocessing

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// recordIDExemptLogFiles names the only doc-processing files allowed to write a log entry without
// a record_id, each with the number of such entries and the reason. A log entry whose work has no
// record in scope (for example, a category created for a whole ontology) is the only exemption.
var recordIDExemptLogFiles = map[string]struct {
	count  int
	reason string
}{
	"artifact_category_wiring.go": {1, "create_artifact_category: the category LLM call creates a reusable ontology category, not a record-level result"},
}

var docProcLogLiteral = regexp.MustCompile(`DocProcLogRecord\s*\{`)
var blockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)

// TestDocProcLogEntriesCarryRecordID keeps every doc-processing log entry tied to its record.
// Each DocProcLogRecord literal must set RecordID, except the exempt files above. Commented-out
// code is ignored.
func TestDocProcLogEntriesCarryRecordID(t *testing.T) {
	entries, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	missing := map[string]int{}
	var offenders []string
	for _, name := range entries {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		src := blockComment.ReplaceAllString(string(raw), "")
		for _, loc := range docProcLogLiteral.FindAllStringIndex(src, -1) {
			body := literalBody(src, loc[1])
			if strings.Contains(body, "RecordID:") {
				continue
			}
			if _, ok := recordIDExemptLogFiles[name]; ok {
				missing[name]++
				continue
			}
			offenders = append(offenders, name+": "+strings.TrimSpace(strings.SplitN(src[loc[0]:], "\n", 2)[0]))
		}
	}
	for name, exempt := range recordIDExemptLogFiles {
		if missing[name] != exempt.count {
			t.Errorf("%s: %d log entries without record_id, want %d (%s)", name, missing[name], exempt.count, exempt.reason)
		}
	}
	if len(offenders) > 0 {
		t.Fatalf("log entries without record_id; set RecordID (use contextRecordIDPtr(ctx) when the record is on the context), "+
			"or exempt the file in recordIDExemptLogFiles with a reason:\n%s", strings.Join(offenders, "\n"))
	}
}

// literalBody returns the text inside the braces that start just before position start.
func literalBody(src string, start int) string {
	depth := 1
	for i := start; i < len(src); i++ {
		switch src[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return src[start:i]
			}
		}
	}
	return src[start:]
}

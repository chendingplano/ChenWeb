package harnesssessions

import (
	"encoding/json"
	"strings"
	"testing"
)

func raws(t *testing.T, items ...string) []json.RawMessage {
	t.Helper()
	out := make([]json.RawMessage, len(items))
	for i, s := range items {
		if !json.Valid([]byte(s)) {
			t.Fatalf("fixture %d is not JSON", i)
		}
		out[i] = json.RawMessage(s)
	}
	return out
}

func TestConvertMessages(t *testing.T) {
	rows := convertMessages(raws(t,
		`{"uuid":"1","role":"user","parentToolUseId":null,"blocks":[{"type":"text","text":"请检查合同 and run tests"}]}`,
		`{"uuid":"2","role":"assistant","parentToolUseId":null,"blocks":[{"type":"text","text":"Running."},{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"go test ./...","timeout":5}}]}`,
		`{"uuid":"3","role":"user","parentToolUseId":null,"blocks":[{"type":"tool_result","toolUseId":"t1","isError":false,"text":"ok SECRET-RESULT"}]}`,
	))
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	if !rows[0].HasUserPrompt || rows[0].Text != "请检查合同 and run tests" {
		t.Fatalf("user row = %+v", rows[0])
	}
	if rows[1].ToolCommand != "Bash go test ./..." || !strings.Contains(rows[1].Text, "Running.") || !strings.Contains(rows[1].Text, "go test") {
		t.Fatalf("tool row = %+v", rows[1])
	}
	if string(rows[1].ToolParams) != `{"command":"go test ./...","timeout":5}` {
		t.Fatalf("tool params = %s", rows[1].ToolParams)
	}
	// A tool result is stored but is neither a turn nor searchable.
	if rows[2].HasUserPrompt || strings.Contains(rows[2].Text, "SECRET-RESULT") || !strings.Contains(string(rows[2].JSON), "SECRET-RESULT") {
		t.Fatalf("tool result row = %+v", rows[2])
	}
	for i, r := range rows {
		if r.Index != i {
			t.Fatalf("row %d has index %d", i, r.Index)
		}
	}
}

func TestConvertMessagesStripsNUL(t *testing.T) {
	rows := convertMessages(raws(t, `{"uuid":"1","role":"user","blocks":[{"type":"text","text":"a\u0000b"}]}`))
	if len(rows) != 1 || strings.ContainsRune(rows[0].Text, 0) || strings.Contains(string(rows[0].JSON), `\u0000`) {
		t.Fatalf("NUL not removed: %+v", rows)
	}
}

func TestConvertMessagesSkipsMalformed(t *testing.T) {
	rows := convertMessages([]json.RawMessage{json.RawMessage(`"not an object"`), json.RawMessage(`{"uuid":"1","role":"user","blocks":[{"type":"text","text":"hi"}]}`)})
	if len(rows) != 1 || rows[0].Index != 0 {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestFirstUserText(t *testing.T) {
	got := firstUserText(raws(t,
		`{"uuid":"0","role":"assistant","blocks":[{"type":"text","text":"hello"}]}`,
		`{"uuid":"1","role":"user","blocks":[{"type":"text","text":"  first question  "}]}`))
	if got != "first question" {
		t.Fatalf("got %q", got)
	}
}

func TestConvertMessagesMakesJSONBSafeJSON(t *testing.T) {
	// A lone surrogate escape and an escaped NUL, both rejected by PostgreSQL JSONB.
	rows := convertMessages(raws(t,
		`{"uuid":"1","role":"assistant","blocks":[{"type":"text","text":"emoji \ud83d broken"},{"type":"tool_use","id":"t","name":"Bash","input":{"command":"echo \ud83d \u0000"}}]}`))
	if len(rows) != 1 {
		t.Fatalf("rows = %d", len(rows))
	}
	for _, field := range []string{string(rows[0].JSON), string(rows[0].ToolParams)} {
		if strings.Contains(strings.ToLower(field), `\ud83d`) || strings.Contains(field, `\u0000`) {
			t.Fatalf("unsafe escape left in %s", field)
		}
		if !json.Valid([]byte(field)) {
			t.Fatalf("not valid JSON: %s", field)
		}
	}
	if strings.ContainsRune(rows[0].Text, 0) || !strings.Contains(rows[0].Text, "emoji") {
		t.Fatalf("text = %q", rows[0].Text)
	}
}

func TestSanitizeJSONRejectsNonJSON(t *testing.T) {
	if sanitizeJSON([]byte("{not json")) != nil {
		t.Fatal("non-JSON accepted")
	}
}

func TestListedSessionAcceptsFractionalMilliseconds(t *testing.T) {
	var got listedSession
	if err := json.Unmarshal([]byte(`{"sessionId":"s","lastModified":1792544034846.8462}`), &got); err != nil {
		t.Fatal(err)
	}
	if int64(got.LastModified) != 1792544034846 {
		t.Fatalf("got %d", got.LastModified)
	}
}

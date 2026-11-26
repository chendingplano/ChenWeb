package harnesssessions

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// historyMessage is one message as every gateway returns it
// (GET /v1/sessions/:id/messages, protocol v1).
type historyMessage struct {
	UUID   string  `json:"uuid"`
	Role   string  `json:"role"`
	Blocks []block `json:"blocks"`
}

type block struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// messageRow is one row of kb.harness_messages.
type messageRow struct {
	Index         int
	Role          string
	JSON          []byte
	Text          string
	ToolCommand   string
	ToolParams    []byte // nil when the message has no tool call
	HasUserPrompt bool   // a user message with text, that is one turn
}

// searchedInputKeys are the tool-call input fields worth searching: what was
// run, read or looked for. Tool results are stored but not searched.
var searchedInputKeys = []string{"command", "cmd", "file_path", "path", "pattern", "query", "url", "description"}

// convertMessages turns the raw history of a session into index rows.
func convertMessages(raw []json.RawMessage) []messageRow {
	rows := make([]messageRow, 0, len(raw))
	for _, item := range raw {
		var message historyMessage
		if err := json.Unmarshal(item, &message); err != nil {
			continue
		}
		clean := sanitizeJSON(item)
		if clean == nil {
			continue
		}
		row := messageRow{Index: len(rows), Role: message.Role, JSON: clean}
		var text []string
		for _, b := range message.Blocks {
			switch b.Type {
			case "text":
				if t := strings.TrimSpace(b.Text); t != "" {
					text = append(text, sanitizeText(t))
				}
				if message.Role == "user" {
					row.HasUserPrompt = true
				}
			case "tool_use":
				command := toolSummary(b)
				text = append(text, command)
				if row.ToolParams == nil {
					row.ToolCommand = command
					row.ToolParams = sanitizeJSON(b.Input) // nil when the input is not JSON
				}
			}
		}
		row.Text = strings.Join(text, "\n")
		rows = append(rows, row)
	}
	return rows
}

// toolSummary is the tool name followed by the searchable fields of its input.
func toolSummary(b block) string {
	parts := []string{b.Name}
	var input map[string]json.RawMessage
	if json.Unmarshal(b.Input, &input) == nil {
		for _, key := range searchedInputKeys {
			var value string
			if raw, ok := input[key]; ok && json.Unmarshal(raw, &value) == nil && strings.TrimSpace(value) != "" {
				parts = append(parts, sanitizeText(value))
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

// sanitizeText drops what PostgreSQL text cannot hold.
func sanitizeText(s string) string {
	s = strings.ReplaceAll(s, "\x00", "")
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	return s
}

// sanitizeJSON makes JSON that PostgreSQL JSONB accepts. JSONB rejects an
// escaped NUL and a lone surrogate escape, both of which appear in real
// transcripts, so the value is decoded and encoded again (Go turns a lone
// surrogate into U+FFFD) and any escaped NUL is replaced. It returns nil for
// something that is not JSON.
func sanitizeJSON(b []byte) []byte {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil
	}
	out, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return bytes.ReplaceAll(out, []byte(`\u0000`), []byte(`\ufffd`))
}

// firstUserText is the first user prompt, for sessions whose gateway gave no title.
func firstUserText(raw []json.RawMessage) string {
	for _, item := range raw {
		var message historyMessage
		if json.Unmarshal(item, &message) != nil || message.Role != "user" {
			continue
		}
		for _, b := range message.Blocks {
			if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
				return sanitizeText(strings.TrimSpace(b.Text))
			}
		}
	}
	return ""
}

package harnesssessions

import (
	"fmt"
	"html"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxSearchTerms = 8
	maxTermRunes   = 100
	defaultLimit   = 50
	maxLimit       = 200
)

// ListParams is what the page can ask the index for.
type ListParams struct {
	Harness   string
	Provider  string
	Model     string
	Directory string
	From, To  time.Time
	Query     string
	Limit     int
	Offset    int
}

// searchTerms splits a query into words. Jieba indexes whitespace as a token,
// so a multi-word query passed as one string would match every English row;
// each word is matched on its own and all must match.
func searchTerms(q string) []string {
	var terms []string
	for _, f := range strings.Fields(q) {
		if utf8.RuneCountInString(f) > maxTermRunes {
			f = string([]rune(f)[:maxTermRunes])
		}
		terms = append(terms, f)
		if len(terms) == maxSearchTerms {
			break
		}
	}
	return terms
}

// sessionColumns are selected for every list row; the last three come from the
// search hit, or are empty and NULL when there is no query.
const sessionColumns = `s.harness_name, s.session_id, s.title, s.first_prompt, s.provider, s.model_name, s.directory,
	s.turns, s.message_count,
	(EXTRACT(EPOCH FROM COALESCE(s.source_updated, s.updated)) * 1000)::bigint,
	COALESCE((EXTRACT(EPOCH FROM s.synced_at) * 1000)::bigint, 0),
	s.truncated,
	COUNT(*) OVER()`

// buildList returns the list or search statement and its arguments.
func buildList(p ListParams) (string, []any) {
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	var where []string
	if p.Harness != "" {
		where = append(where, "s.harness_name = "+arg(p.Harness))
	}
	if p.Provider != "" {
		where = append(where, "s.provider = "+arg(p.Provider))
	}
	if p.Model != "" {
		where = append(where, "s.model_name = "+arg(p.Model))
	}
	if p.Directory != "" {
		where = append(where, "s.directory = "+arg(p.Directory))
	}
	if !p.From.IsZero() {
		where = append(where, "COALESCE(s.source_updated, s.updated) >= "+arg(p.From))
	}
	if !p.To.IsZero() {
		where = append(where, "COALESCE(s.source_updated, s.updated) < "+arg(p.To))
	}
	filter := ""
	if len(where) > 0 {
		filter = " WHERE " + strings.Join(where, " AND ")
	}

	limit := p.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	offset := max(p.Offset, 0)

	terms := searchTerms(p.Query)
	if len(terms) == 0 {
		sql := "SELECT " + sessionColumns + ", '' AS snippet, -1 AS message_index FROM kb.harness_sessions s" + filter +
			" ORDER BY COALESCE(s.source_updated, s.updated) DESC, s.id DESC LIMIT " + arg(limit) + " OFFSET " + arg(offset)
		return sql, args
	}

	// One placeholder per term, shared by the message and session branches.
	placeholders := make([]string, len(terms))
	for i, term := range terms {
		placeholders[i] = arg(term)
	}
	var msgConds, sessConds []string
	for _, ph := range placeholders {
		msgConds = append(msgConds, "m.content_text @@@ pdb.match("+ph+"::text, conjunction_mode => true)")
		sessConds = append(sessConds, "(s2.title @@@ pdb.match("+ph+"::text, conjunction_mode => true) OR s2.first_prompt @@@ pdb.match("+ph+"::text, conjunction_mode => true))")
	}
	sql := `WITH hits AS (
	SELECT m.harness_name, m.session_id, m.message_index, pdb.score(m.id) AS score, pdb.snippet(m.content_text) AS snippet
	FROM kb.harness_messages m WHERE ` + strings.Join(msgConds, " AND ") + `
	UNION ALL
	SELECT s2.harness_name, s2.session_id, -1, pdb.score(s2.id), pdb.snippet(s2.title)
	FROM kb.harness_sessions s2 WHERE ` + strings.Join(sessConds, " AND ") + `
), best AS (
	SELECT DISTINCT ON (harness_name, session_id) harness_name, session_id, message_index, score, snippet
	FROM hits ORDER BY harness_name, session_id, score DESC
)
SELECT ` + sessionColumns + `, b.snippet, b.message_index
FROM best b JOIN kb.harness_sessions s ON s.harness_name = b.harness_name AND s.session_id = b.session_id` + filter +
		` ORDER BY b.score DESC, s.id DESC LIMIT ` + arg(limit) + ` OFFSET ` + arg(offset)
	return sql, args
}

// SnippetPart is a piece of a search snippet; Hit marks the matched words.
type SnippetPart struct {
	Text string `json:"text"`
	Hit  bool   `json:"hit,omitempty"`
}

// snippetParts turns the snippet pg_search returns (matches in <b>…</b>, other
// text HTML-escaped) into plain parts, so the page never renders database
// text as HTML. Whitespace-only highlights are dropped: Jieba indexes spaces.
func snippetParts(s string) []SnippetPart {
	var parts []SnippetPart
	add := func(text string, hit bool) {
		text = html.UnescapeString(text)
		if text == "" {
			return
		}
		if hit && strings.TrimSpace(text) == "" {
			hit = false
		}
		if n := len(parts); n > 0 && parts[n-1].Hit == hit {
			parts[n-1].Text += text
			return
		}
		parts = append(parts, SnippetPart{Text: text, Hit: hit})
	}
	for s != "" {
		open := strings.Index(s, "<b>")
		if open < 0 {
			add(s, false)
			break
		}
		add(s[:open], false)
		s = s[open+len("<b>"):]
		end := strings.Index(s, "</b>")
		if end < 0 {
			add(s, true)
			break
		}
		add(s[:end], true)
		s = s[end+len("</b>"):]
	}
	return parts
}

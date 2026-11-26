package harnesssessions

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSearchTerms(t *testing.T) {
	if got := searchTerms("  违约  责任 termination "); !reflect.DeepEqual(got, []string{"违约", "责任", "termination"}) {
		t.Fatalf("terms = %v", got)
	}
	if got := searchTerms("a b c d e f g h i j"); len(got) != maxSearchTerms {
		t.Fatalf("terms = %d, want %d", len(got), maxSearchTerms)
	}
	if got := searchTerms("   "); len(got) != 0 {
		t.Fatalf("terms = %v", got)
	}
	if got := searchTerms(strings.Repeat("字", 300)); len([]rune(got[0])) != maxTermRunes {
		t.Fatalf("term length = %d", len([]rune(got[0])))
	}
}

func TestBuildListWithoutQueryFiltersAndPages(t *testing.T) {
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	sql, args := buildList(ListParams{Harness: "pi", Provider: "deepseek", From: from, Limit: 10, Offset: 20})
	for _, want := range []string{"s.harness_name = $1", "s.provider = $2", "COALESCE(s.source_updated, s.updated) >= $3", "LIMIT $4 OFFSET $5", "FROM kb.harness_sessions s"} {
		if !strings.Contains(sql, want) {
			t.Fatalf("missing %q in\n%s", want, sql)
		}
	}
	if strings.Contains(sql, "pdb.") {
		t.Fatal("search syntax used without a query")
	}
	if !reflect.DeepEqual(args, []any{"pi", "deepseek", from, 10, 20}) {
		t.Fatalf("args = %v", args)
	}
}

func TestBuildListClampsLimit(t *testing.T) {
	_, args := buildList(ListParams{Limit: 100000, Offset: -5})
	if args[0] != maxLimit || args[1] != 0 {
		t.Fatalf("args = %v", args)
	}
	_, args = buildList(ListParams{})
	if args[0] != defaultLimit {
		t.Fatalf("args = %v", args)
	}
}

func TestBuildListWithQueryMatchesEachWordAndFilters(t *testing.T) {
	sql, args := buildList(ListParams{Query: "违约 责任", Harness: "codex"})
	// Filter first, then one placeholder per word reused by both branches.
	if !reflect.DeepEqual(args[:3], []any{"codex", "违约", "责任"}) {
		t.Fatalf("args = %v", args)
	}
	if got := strings.Count(sql, "m.content_text @@@ pdb.match("); got != 2 {
		t.Fatalf("message conditions = %d, want 2\n%s", got, sql)
	}
	for _, want := range []string{"pdb.match($2::text, conjunction_mode => true)", "pdb.match($3::text, conjunction_mode => true)", "s.harness_name = $1", "ORDER BY b.score DESC"} {
		if !strings.Contains(sql, want) {
			t.Fatalf("missing %q in\n%s", want, sql)
		}
	}
	// User text only ever travels as an argument.
	if strings.Contains(sql, "违约") {
		t.Fatal("query text interpolated into SQL")
	}
}

func TestSnippetParts(t *testing.T) {
	got := snippetParts(`检查<b>违约</b><b>责任</b>是否 &quot;合理&quot; <b> </b>x &lt;script&gt;`)
	want := []SnippetPart{{Text: "检查"}, {Text: "违约责任", Hit: true}, {Text: `是否 "合理"  x <script>`}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	if got := snippetParts("plain"); !reflect.DeepEqual(got, []SnippetPart{{Text: "plain"}}) {
		t.Fatalf("got %+v", got)
	}
	if got := snippetParts("open <b>never closed"); len(got) != 2 || !got[1].Hit {
		t.Fatalf("got %+v", got)
	}
	if got := snippetParts(""); got != nil {
		t.Fatalf("got %+v", got)
	}
}

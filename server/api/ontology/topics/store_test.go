package topics

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	loadDotEnvIfUnset()
	host := envOr("PG_HOST", "localhost")
	port := envOr("PG_PORT", "5432")
	user := os.Getenv("PG_USER_NAME")
	pass := os.Getenv("PG_PASSWORD")
	dbname := os.Getenv("PG_DB_NAME")
	if user == "" || dbname == "" {
		t.Skip("PG_USER_NAME / PG_DB_NAME not configured for integration test")
	}
	dsn := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=disable", host, port, user, pass, dbname)
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Skipf("open db: %v", err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		t.Skipf("ping db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func loadDotEnvIfUnset() {
	if os.Getenv("PG_DB_NAME") != "" {
		return
	}
	// Walk up to find ChenWeb/.env
	dir, _ := os.Getwd()
	for i := 0; i < 6; i++ {
		p := filepath.Join(dir, ".env")
		data, err := os.ReadFile(p)
		if err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				line = strings.TrimSpace(line)
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}
				k, v, ok := strings.Cut(line, "=")
				if !ok {
					continue
				}
				k = strings.TrimSpace(k)
				v = strings.Trim(strings.TrimSpace(v), `"'`)
				if os.Getenv(k) == "" {
					_ = os.Setenv(k, v)
				}
			}
			return
		}
		dir = filepath.Dir(dir)
	}
}

func envOr(k, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return fallback
}

func unitVec1024(slot int, weight float64) []float64 {
	v := make([]float64, 1024)
	v[slot] = weight
	return v
}

func TestCanonicalTopicsEndToEndLifecycle(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	tenantA := fmt.Sprintf("test_topics_a_%d", time.Now().UnixNano())
	tenantB := fmt.Sprintf("test_topics_b_%d", time.Now().UnixNano())

	t.Cleanup(func() {
		for _, tenant := range []string{tenantA, tenantB} {
			_, _ = db.Exec(`DELETE FROM kb.ontology_topic_revisions WHERE tenant_id = $1`, tenant)
			_, _ = db.Exec(`DELETE FROM kb.ontology_topic_relations WHERE tenant_id = $1`, tenant)
			_, _ = db.Exec(`DELETE FROM kb.ontology_term_redirects WHERE tenant_id = $1`, tenant)
			_, _ = db.Exec(`DELETE FROM kb.ontology_term_labels WHERE tenant_id = $1`, tenant)
			_, _ = db.Exec(`DELETE FROM kb.ontology_term_revisions WHERE tenant_id = $1`, tenant)
			_, _ = db.Exec(`DELETE FROM kb.ontology_terms WHERE tenant_id = $1`, tenant)
			_, _ = db.Exec(`DELETE FROM kb.ontology_term_headers WHERE tenant_id = $1`, tenant)
		}
	})

	var idSeq atomic.Int64
	embedMap := map[string][]float64{
		"Personal Income Tax": unitVec1024(0, 1.0),
		"个税":                  unitVec1024(0, 0.99), // high cosine similarity (1.0) to Personal Income Tax
		"LLM Observability":   unitVec1024(1, 1.0),
	}

	store := NewStore(db, func(_ context.Context, text string) ([]float64, bool) {
		if v, ok := embedMap[strings.TrimSpace(text)]; ok {
			return v, true
		}
		return nil, false
	})
	store.IDGen = func(_ context.Context, tenantID string) (string, error) {
		return fmt.Sprintf("topic:%s:%d", tenantID, idSeq.Add(1)), nil
	}

	// 1. Create proposed topic in Tenant A + verify concurrency deduplication
	var wg sync.WaitGroup
	results := make([]CreateTopicResult, 4)
	errs := make([]error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = store.CreateTopic(ctx, CreateTopicRequest{
				TenantID:   tenantA,
				Label:      "Personal Income Tax",
				Lang:       "en",
				Definition: "Tax on individual earnings",
				Source:     SourceManual,
				Actor:      "alice",
			})
		}(i)
	}
	wg.Wait()

	createdCount := 0
	var taxTermID string
	for i := 0; i < 4; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent create %d failed: %v", i, errs[i])
		}
		if results[i].Created {
			createdCount++
		}
		if taxTermID == "" {
			taxTermID = results[i].Topic.TermID
		} else if results[i].Topic.TermID != taxTermID {
			t.Fatalf("concurrent create produced different term_ids: %s vs %s", results[i].Topic.TermID, taxTermID)
		}
	}
	if createdCount != 1 {
		t.Fatalf("expected exactly 1 Created=true among concurrent creates, got %d", createdCount)
	}

	// 2. Per-tenant isolation: Tenant B should NOT see Tenant A's topic
	resB, err := store.ResolveInteractive(ctx, ResolveRequest{
		TenantID: tenantB,
		Query:    "Personal Income Tax",
		Lang:     "en",
	})
	if err != nil {
		t.Fatalf("resolve tenant B: %v", err)
	}
	if resB.Resolution != "no_match" {
		t.Fatalf("expected tenant isolation no_match, got %s", resB.Resolution)
	}

	// 3. Approve with normalization (add zh prefLabel)
	approved, err := store.ApproveTopic(ctx, ApproveTopicRequest{
		TenantID: tenantA,
		TermID:   taxTermID,
		Labels: []LabelInput{
			{Label: "Personal Income Tax", Lang: "en", LabelRole: LabelRolePref},
			{Label: "个人所得税", Lang: "zh", LabelRole: LabelRolePref},
		},
		Actor:  "curator1",
		Reason: "verified canonical labels",
	})
	if err != nil {
		t.Fatalf("approve topic: %v", err)
	}
	if approved.Status != StatusApproved {
		t.Fatalf("expected approved status, got %s", approved.Status)
	}

	// 4. Batch semantic auto-link: "个税" has cosine 1.0 to "Personal Income Tax"
	batchRes, err := store.ResolveBatch(ctx, BatchResolveRequest{
		TenantID:    tenantA,
		SurfaceText: "个税",
		Lang:        "zh",
		Actor:       "llm-pipeline",
	})
	if err != nil {
		t.Fatalf("batch resolve: %v", err)
	}
	if !batchRes.IsSemanticAutoLink || batchRes.MatchMethod != MatchMethodSemanticAutoLinked || batchRes.CanonicalTopicID != taxTermID {
		t.Fatalf("expected semantic auto-link to %s, got %+v", taxTermID, batchRes)
	}

	// 5. Interactive PickCandidate with opt-in AddAlias = true
	picked, err := store.PickCandidate(ctx, PickCandidateRequest{
		TenantID:    tenantA,
		TermID:      taxTermID,
		EnteredText: "IIT",
		Lang:        "en",
		AddAlias:    true,
		Actor:       "bob",
	})
	if err != nil {
		t.Fatalf("pick candidate: %v", err)
	}
	if !picked.AliasAdded {
		t.Fatalf("expected AliasAdded=true")
	}

	// Now exact match on "iit" should hit taxTermID
	exactRes, err := store.ResolveInteractive(ctx, ResolveRequest{
		TenantID: tenantA,
		Query:    "  iit ",
		Lang:     "en",
	})
	if err != nil || exactRes.Resolution != "exact_unique" || exactRes.ExactMatches[0].TermID != taxTermID {
		t.Fatalf("expected exact_unique for alias IIT, got %+v (err=%v)", exactRes, err)
	}

	// 6. Merge duplicate proposed topic into approved topic + verify redirect resolution
	dup, err := store.CreateTopic(ctx, CreateTopicRequest{
		TenantID: tenantA,
		Label:    "Individual Tax Filing",
		Lang:     "en",
		Source:   SourceLLM,
		Actor:    "llm",
	})
	if err != nil {
		t.Fatalf("create dup: %v", err)
	}
	mergedTarget, err := store.MergeTopic(ctx, MergeTopicRequest{
		TenantID:     tenantA,
		SourceTermID: dup.Topic.TermID,
		TargetTermID: taxTermID,
		Actor:        "curator1",
		Reason:       "duplicate concept",
	})
	if err != nil {
		t.Fatalf("merge topic: %v", err)
	}
	if mergedTarget.TermID != taxTermID {
		t.Fatalf("expected target %s, got %s", taxTermID, mergedTarget.TermID)
	}

	// Lookup old duplicate's label should transparently resolve to taxTermID
	redirectRes, err := store.ResolveInteractive(ctx, ResolveRequest{
		TenantID: tenantA,
		Query:    "Individual Tax Filing",
		Lang:     "en",
	})
	if err != nil || redirectRes.Resolution != "exact_unique" || redirectRes.ExactMatches[0].TermID != taxTermID {
		t.Fatalf("expected merged label to resolve to %s, got %+v (err=%v)", taxTermID, redirectRes, err)
	}

	// Multiple live meanings must reach a reviewer, even when one was approved first.
	for _, name := range []string{"Machine seal", "Official stamp"} {
		_, err = store.CreateTopic(ctx, CreateTopicRequest{TenantID: tenantA, Label: name, Lang: "en", Definition: name, Actor: "tester",
			AdditionalLabels: []LabelInput{{Label: "Seal", Lang: "en", LabelRole: LabelRoleAlt}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	choice, err := store.ResolveBatch(ctx, BatchResolveRequest{TenantID: tenantA, SurfaceText: "Seal", Lang: "en"})
	if err != nil || choice.MatchMethod != "ambiguous" || len(choice.Candidates) != 2 || choice.CanonicalTopicID != "" || choice.IsSemanticAutoLink {
		t.Fatalf("ambiguous match %+v: %v", choice, err)
	}
	translated, err := store.ResolveBatch(ctx, BatchResolveRequest{TenantID: tenantA, SurfaceText: "Impuesto sobre la renta personal", Lang: "es", AltText: "Personal Income Tax", AltLang: "en"})
	if err != nil || translated.CanonicalTopicID != taxTermID || translated.MatchMethod != "exact" || translated.ExtractedSurfaceText != "Impuesto sobre la renta personal" {
		t.Fatalf("translation match %+v: %v", translated, err)
	}
	strict := *store
	strict.RequireEmbedding = true
	if _, err := strict.ResolveBatch(ctx, BatchResolveRequest{TenantID: tenantA, SurfaceText: "Unavailable vector", Lang: "en"}); err == nil {
		t.Fatal("embedding outage must fail before creating a proposal")
	}
	if hits, err := store.ExactMatch(ctx, tenantA, "Unavailable vector", "en"); err != nil || len(hits) != 0 {
		t.Fatalf("unexpected proposal: %v %v", hits, err)
	}

	// 7. Reject a noisy topic
	noisy, err := store.CreateTopic(ctx, CreateTopicRequest{
		TenantID: tenantA,
		Label:    "Misc Stuff",
		Lang:     "en",
		Source:   SourceLLM,
		Actor:    "llm",
	})
	if err != nil {
		t.Fatalf("create noisy: %v", err)
	}
	rejected, err := store.RejectTopic(ctx, RejectTopicRequest{
		TenantID:          tenantA,
		TermID:            noisy.Topic.TermID,
		UnlinkAssignments: true,
		Actor:             "curator1",
		Reason:            "too generic",
	})
	if err != nil {
		t.Fatalf("reject topic: %v", err)
	}
	if rejected.Status != StatusRejected {
		t.Fatalf("expected rejected status, got %s", rejected.Status)
	}
	if len(rejected.Revisions) < 2 {
		t.Fatalf("expected revision history recorded, got %d", len(rejected.Revisions))
	}
}

package topics

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRoleFromOverlapRatio(t *testing.T) {
	cases := []struct {
		ratio      float64
		singleLine bool
		wantRole   string
		wantOK     bool
	}{
		{0.10, false, "", false},
		{0.249, false, "", false},
		{0.25, false, BindingRoleSecondary, true},
		{0.59, false, BindingRoleSecondary, true},
		{0.60, false, BindingRolePrimary, true},
		{1.00, false, BindingRolePrimary, true},
		{0.05, true, BindingRolePrimary, true},
		{0.0, true, "", false},
	}
	for _, tc := range cases {
		gotRole, gotOK := RoleFromOverlapRatio(tc.ratio, tc.singleLine)
		if gotOK != tc.wantOK || gotRole != tc.wantRole {
			t.Fatalf("RoleFromOverlapRatio(%.3f, %v) = (%q, %v), want (%q, %v)",
				tc.ratio, tc.singleLine, gotRole, gotOK, tc.wantRole, tc.wantOK)
		}
	}
}

func TestTopicArtifactLinksCoTopicAndLifecycle(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	tenant := fmt.Sprintf("test_tal_%d", time.Now().UnixNano())

	var seq atomic.Int64
	store := NewStore(db, nil)
	store.IDGen = func(_ context.Context, tenantID string) (string, error) {
		return fmt.Sprintf("topic:%s:%d", tenantID, seq.Add(1)), nil
	}

	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM kb.topic_artifact_counts WHERE tenant_id = $1`, tenant)
		_, _ = db.Exec(`DELETE FROM kb.topic_artifact_links WHERE tenant_id = $1`, tenant)
		_, _ = db.Exec(`DELETE FROM kb.ontology_topic_relations WHERE tenant_id = $1`, tenant)
		_, _ = db.Exec(`DELETE FROM kb.ontology_topic_revisions WHERE tenant_id = $1`, tenant)
		_, _ = db.Exec(`DELETE FROM kb.ontology_term_redirects WHERE tenant_id = $1`, tenant)
		_, _ = db.Exec(`DELETE FROM kb.ontology_term_labels WHERE tenant_id = $1`, tenant)
		_, _ = db.Exec(`DELETE FROM kb.ontology_terms WHERE tenant_id = $1`, tenant)
		_, _ = db.Exec(`DELETE FROM kb.ontology_term_headers WHERE tenant_id = $1`, tenant)
	})

	create := func(label string) Topic {
		res, err := store.CreateTopic(ctx, CreateTopicRequest{
			TenantID:      tenant,
			Label:         label,
			Lang:          "en",
			DirectApprove: true,
			Actor:         "tester",
		})
		if err != nil {
			t.Fatalf("create topic %q: %v", label, err)
		}
		return res.Topic
	}

	tSafety := create("Battery Safety")
	tThermal := create("Thermal Runaway")
	tThermalDup := create("Thermal Runaway Dup")

	// Hierarchy: Battery Safety -> narrower -> Thermal Runaway
	if _, err := store.CreateTopicRelation(ctx, CreateTopicRelationRequest{
		TenantID:      tenant,
		SubjectTermID: tSafety.TermID,
		ObjectTermID:  tThermal.TermID,
		RelationKind:  RelKindNarrower,
		Actor:         "tester",
	}); err != nil {
		t.Fatalf("create narrower relation: %v", err)
	}

	// Bind multiple artifact types to tThermal and tSafety.
	if _, err := store.AttachArtifactTopics(ctx, AttachArtifactTopicsRequest{
		TenantID:     tenant,
		ArtifactType: "metric",
		ArtifactID:   "m_101",
		Actor:        "tester",
		Topics: []AttachArtifactTopicItem{
			{CanonicalTopicID: tThermal.TermID, Role: BindingRolePrimary},
		},
	}); err != nil {
		t.Fatalf("attach metric m_101: %v", err)
	}
	if _, err := store.AttachArtifactTopics(ctx, AttachArtifactTopicsRequest{
		TenantID:     tenant,
		ArtifactType: "provision",
		ArtifactID:   "p_201",
		Actor:        "tester",
		Topics: []AttachArtifactTopicItem{
			{CanonicalTopicID: tThermal.TermID, Role: BindingRolePrimary},
			{CanonicalTopicID: tSafety.TermID, Role: BindingRoleSecondary},
		},
	}); err != nil {
		t.Fatalf("attach provision p_201: %v", err)
	}
	if _, err := store.AttachArtifactTopics(ctx, AttachArtifactTopicsRequest{
		TenantID:     tenant,
		ArtifactType: "product",
		ArtifactID:   "prod_301",
		Actor:        "tester",
		Topics: []AttachArtifactTopicItem{
			{CanonicalTopicID: tThermalDup.TermID, Role: BindingRolePrimary},
		},
	}); err != nil {
		t.Fatalf("attach product prod_301: %v", err)
	}

	// 1. Topic Collection with include_narrower on parent tSafety should roll up tThermal's artifacts.
	coll, err := store.ListTopicArtifacts(ctx, TopicCollectionFilter{
		TenantID:         tenant,
		CanonicalTopicID: tSafety.TermID,
		IncludeNarrower:  true,
	})
	if err != nil {
		t.Fatalf("list topic artifacts with narrower rollup: %v", err)
	}
	if coll.Total < 2 {
		t.Fatalf("expected >= 2 rolled-up artifacts under Battery Safety, got %d", coll.Total)
	}
	if len(coll.Facets) < 2 {
		t.Fatalf("expected >= 2 artifact_type facets, got %v", coll.Facets)
	}

	// 2. 2-hop IDF-weighted co-topic traversal (Option A): metric m_101 should find provision p_201.
	related, err := store.FindRelatedArtifactsByTopic(ctx, tenant, "metric", "m_101", []string{"provision"}, "en", 10)
	if err != nil {
		t.Fatalf("FindRelatedArtifactsByTopic: %v", err)
	}
	if len(related) != 1 || related[0].ArtifactID != "p_201" {
		t.Fatalf("expected related provision p_201, got %+v", related)
	}

	// 3. Merge tThermalDup -> tThermal should propagate prod_301 binding to tThermal.
	if _, err := store.MergeTopic(ctx, MergeTopicRequest{
		TenantID:     tenant,
		SourceTermID: tThermalDup.TermID,
		TargetTermID: tThermal.TermID,
		Reason:       "duplicate",
		Actor:        "tester",
	}); err != nil {
		t.Fatalf("MergeTopic: %v", err)
	}
	prodTopics, err := store.ListArtifactTopics(ctx, tenant, "product", "prod_301", "en")
	if err != nil {
		t.Fatalf("ListArtifactTopics after merge: %v", err)
	}
	if len(prodTopics) != 1 || prodTopics[0].CanonicalTopicID != tThermal.TermID {
		t.Fatalf("expected prod_301 repointed to %s after merge, got %+v", tThermal.TermID, prodTopics)
	}

	// 4. Suppression tombstone prevents automated re-creation.
	linkID := prodTopics[0].ID
	if _, err := store.UpdateArtifactLink(ctx, UpdateTopicArtifactLinkRequest{
		TenantID: tenant,
		LinkID:   linkID,
		Status:   LinkStatusSuppressed,
		Actor:    "curator",
	}); err != nil {
		t.Fatalf("suppress link: %v", err)
	}
	if _, err := store.AttachArtifactTopics(ctx, AttachArtifactTopicsRequest{
		TenantID:     tenant,
		ArtifactType: "product",
		ArtifactID:   "prod_301",
		Topics: []AttachArtifactTopicItem{
			{CanonicalTopicID: tThermal.TermID, AssignmentMethod: AssignMethodLineSpanInheritance},
		},
	}); err != nil {
		t.Fatalf("automated attach over suppressed link: %v", err)
	}
	afterAuto, err := store.ListArtifactTopics(ctx, tenant, "product", "prod_301", "en")
	if err != nil {
		t.Fatalf("ListArtifactTopics after suppressed auto attach: %v", err)
	}
	if len(afterAuto) != 0 {
		t.Fatalf("suppressed tombstone must block automated re-link, got %+v", afterAuto)
	}
}

func TestTopicRelationsDAGWorkflowAndCoOccurrence(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	tenant := fmt.Sprintf("test_rel_%d", time.Now().UnixNano())

	var seq atomic.Int64
	store := NewStore(db, nil)
	store.IDGen = func(_ context.Context, tenantID string) (string, error) {
		return fmt.Sprintf("topic:%s:%d", tenantID, seq.Add(1)), nil
	}

	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM kb.topic_artifact_counts WHERE tenant_id = $1`, tenant)
		_, _ = db.Exec(`DELETE FROM kb.topic_artifact_links WHERE tenant_id = $1`, tenant)
		_, _ = db.Exec(`DELETE FROM kb.ontology_topic_relations WHERE tenant_id = $1`, tenant)
		_, _ = db.Exec(`DELETE FROM kb.ontology_topic_revisions WHERE tenant_id = $1`, tenant)
		_, _ = db.Exec(`DELETE FROM kb.ontology_term_redirects WHERE tenant_id = $1`, tenant)
		_, _ = db.Exec(`DELETE FROM kb.ontology_term_labels WHERE tenant_id = $1`, tenant)
		_, _ = db.Exec(`DELETE FROM kb.ontology_terms WHERE tenant_id = $1`, tenant)
		_, _ = db.Exec(`DELETE FROM kb.ontology_term_headers WHERE tenant_id = $1`, tenant)
	})

	create := func(label string) Topic {
		res, err := store.CreateTopic(ctx, CreateTopicRequest{
			TenantID:      tenant,
			Label:         label,
			Lang:          "en",
			DirectApprove: true,
			Actor:         "tester",
		})
		if err != nil {
			t.Fatalf("create topic %q: %v", label, err)
		}
		return res.Topic
	}

	tA := create("Step A")
	tB := create("Step B")
	tC := create("Step C")

	// DAG cycle detection: A broader B, B broader C, then C broader A must fail.
	if _, err := store.CreateTopicRelation(ctx, CreateTopicRelationRequest{
		TenantID: tenant, SubjectTermID: tA.TermID, ObjectTermID: tB.TermID, RelationKind: RelKindBroader, Actor: "tester",
	}); err != nil {
		t.Fatalf("A broader B: %v", err)
	}
	if _, err := store.CreateTopicRelation(ctx, CreateTopicRelationRequest{
		TenantID: tenant, SubjectTermID: tB.TermID, ObjectTermID: tC.TermID, RelationKind: RelKindBroader, Actor: "tester",
	}); err != nil {
		t.Fatalf("B broader C: %v", err)
	}
	if _, err := store.CreateTopicRelation(ctx, CreateTopicRelationRequest{
		TenantID: tenant, SubjectTermID: tC.TermID, ObjectTermID: tA.TermID, RelationKind: RelKindBroader, Actor: "tester",
	}); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cycle error on C broader A, got: %v", err)
	}

	// Multiple workflows using context_key on next_step must coexist.
	if _, err := store.CreateTopicRelation(ctx, CreateTopicRelationRequest{
		TenantID: tenant, SubjectTermID: tA.TermID, ObjectTermID: tB.TermID, RelationKind: RelKindNextStep, ContextKey: "wf-1", Actor: "tester",
	}); err != nil {
		t.Fatalf("next_step wf-1: %v", err)
	}
	if _, err := store.CreateTopicRelation(ctx, CreateTopicRelationRequest{
		TenantID: tenant, SubjectTermID: tA.TermID, ObjectTermID: tB.TermID, RelationKind: RelKindNextStep, ContextKey: "wf-2", Actor: "tester",
	}); err != nil {
		t.Fatalf("next_step wf-2: %v", err)
	}

	// Create co-occurring artifacts on tA and tB + a distinct artifact on tC so NPMI > 0.
	for i := 1; i <= 3; i++ {
		if _, err := store.AttachArtifactTopics(ctx, AttachArtifactTopicsRequest{
			TenantID: tenant, ArtifactType: "chunk", ArtifactID: fmt.Sprintf("c_%d", i), Actor: "tester",
			Topics: []AttachArtifactTopicItem{
				{CanonicalTopicID: tA.TermID},
				{CanonicalTopicID: tB.TermID},
			},
		}); err != nil {
			t.Fatalf("attach co-occurring chunk %d: %v", i, err)
		}
	}
	if _, err := store.AttachArtifactTopics(ctx, AttachArtifactTopicsRequest{
		TenantID: tenant, ArtifactType: "chunk", ArtifactID: "c_other", Actor: "tester",
		Topics: []AttachArtifactTopicItem{{CanonicalTopicID: tC.TermID}},
	}); err != nil {
		t.Fatalf("attach c_other: %v", err)
	}

	rep, err := store.RecomputeTopicRelations(ctx, ComputeRelationsOptions{
		TenantID:        tenant,
		MinCoOccurrence: 2,
	}, nil)
	if err != nil {
		t.Fatalf("RecomputeTopicRelations: %v", err)
	}
	if rep.CoOccurrenceEdges < 1 {
		t.Fatalf("expected >= 1 co_occurs_with edge, got %+v", rep)
	}

	// Blended recommendations for tA should include workflow next_step and co_occurs_with with explainability tags.
	rels, err := store.ListTopicRelations(ctx, ListTopicRelationsFilter{
		TenantID: tenant, TermID: tA.TermID, Blended: true, PreferredLang: "en",
	})
	if err != nil {
		t.Fatalf("ListTopicRelations blended: %v", err)
	}
	if len(rels) < 3 {
		t.Fatalf("expected >= 3 relations for tA, got %d", len(rels))
	}
	if rels[0].ExplainabilityTag == "" {
		t.Fatalf("expected non-empty explainability_tag on relation %+v", rels[0])
	}
}

func TestClickHouseInteractionEventHTTP(t *testing.T) {
	var gotBody string
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query().Get("query")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ch := &ClickHouseClient{
		BaseURL:    srv.URL,
		Database:   "default",
		Table:      "topic_interaction_events",
		HTTPClient: srv.Client(),
	}
	err := ch.RecordInteractionEvent(context.Background(), TopicInteractionEvent{
		TenantID:         "demo",
		SessionHash:      HashIdentifier("sess-1"),
		ActorHash:        HashIdentifier("user-1"),
		CanonicalTopicID: "topic:demo:1",
		ArtifactType:     "metric",
		ArtifactID:       "m_1",
		EventType:        "view",
		DwellMs:          2500,
	})
	if err != nil {
		t.Fatalf("RecordInteractionEvent: %v", err)
	}
	if !strings.Contains(gotQuery, "INSERT INTO topic_interaction_events FORMAT JSONEachRow") {
		t.Fatalf("unexpected ClickHouse query: %s", gotQuery)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(gotBody)), &parsed); err != nil {
		t.Fatalf("invalid JSONEachRow body %q: %v", gotBody, err)
	}
	if parsed["canonical_topic_id"] != "topic:demo:1" {
		t.Fatalf("unexpected payload: %+v", parsed)
	}
}

package productreviews

import (
	"context"
	"database/sql"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func groundOneNode(mock sqlmock.Sqlmock, n nodeRow) {
	mock.ExpectQuery(rx("FROM kb.product_profile_nodes WHERE profile_id = $1")).
		WithArgs(int64(1)).
		WillReturnRows(nodeRowsFrom(1, n))
}

// Scenario: Node grounds to a reconciled object (spec: Grounding pass).
func TestGroundToObjectNode(t *testing.T) {
	store, mock, done := newMockStore(t)
	defer done()
	g := Grounder{Store: store, DB: store.DB}

	groundOneNode(mock, nodeRow{ID: 2, Kind: KindPart, Label: "Display", Grounding: GroundingUngrounded})
	mock.ExpectQuery(rx("FROM kb.object_nodes")).
		WillReturnRows(sqlmock.NewRows([]string{"object_id", "reconcile_status"}).AddRow("obj:display", "active"))
	mock.ExpectExec(rx("SET grounding = $2, object_id = $3, reconcile_status = $4")).
		WithArgs(int64(2), GroundingObjectNode, "obj:display", "active").
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := g.Ground(context.Background(), 1); err != nil {
		t.Fatalf("Ground: %v", err)
	}
}

// Scenario: Node grounds to a metric-subject concept (spec: Grounding pass).
func TestGroundToKeywordConcept(t *testing.T) {
	store, mock, done := newMockStore(t)
	defer done()
	g := Grounder{Store: store, DB: store.DB}

	groundOneNode(mock, nodeRow{ID: 2, Kind: KindPart, Label: "Airway Pressure", Grounding: GroundingUngrounded})
	mock.ExpectQuery(rx("FROM kb.object_nodes")).WillReturnError(sql.ErrNoRows)
	// The keyword resolver's first tier (exact surface) finds the concept; it is
	// then confirmed active in the metric_subject scope.
	mock.ExpectQuery(rx("FROM kb.keyword_surfaces s")).
		WillReturnRows(sqlmock.NewRows([]string{"concept_id"}).AddRow("kc:airway_pressure"))
	mock.ExpectQuery(rx("FROM kb.keyword_concepts")).
		WithArgs("kc:airway_pressure", conceptScope).
		WillReturnRows(sqlmock.NewRows([]string{"pref_label", "gloss"}).AddRow("Airway Pressure", ""))
	mock.ExpectExec(rx("SET grounding = $2, concept_id = $3, reconcile_status = $4")).
		WithArgs(int64(2), GroundingKeywordConcept, "kc:airway_pressure", "").
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := g.Ground(context.Background(), 1); err != nil {
		t.Fatalf("Ground: %v", err)
	}
}

// Scenario: Node cannot be grounded (spec) — stays `ungrounded`, no write.
func TestGroundUngrounded(t *testing.T) {
	store, mock, done := newMockStore(t)
	defer done()
	g := Grounder{Store: store, DB: store.DB}

	groundOneNode(mock, nodeRow{ID: 2, Kind: KindPart, Label: "Nonexistent Widget", Grounding: GroundingUngrounded})
	mock.ExpectQuery(rx("FROM kb.object_nodes")).WillReturnError(sql.ErrNoRows)
	// No keyword surface matches (the resolver's other tier queries are not
	// expected here and are treated as misses), and no term label matches.
	mock.MatchExpectationsInOrder(false)
	mock.ExpectQuery(rx("FROM kb.ontology_term_labels")).
		WillReturnRows(sqlmock.NewRows([]string{"term_id", "label", "lang", "label_role", "exact"}))

	if err := g.Ground(context.Background(), 1); err != nil {
		t.Fatalf("Ground: %v", err)
	}
}

// Scenario: Grounded object is ambiguous (spec) — the reconcile state is
// recorded on the node.
func TestGroundAmbiguousObject(t *testing.T) {
	store, mock, done := newMockStore(t)
	defer done()
	g := Grounder{Store: store, DB: store.DB}

	groundOneNode(mock, nodeRow{ID: 2, Kind: KindPart, Label: "Valve", Grounding: GroundingUngrounded})
	mock.ExpectQuery(rx("FROM kb.object_nodes")).
		WillReturnRows(sqlmock.NewRows([]string{"object_id", "reconcile_status"}).AddRow("obj:valve", "ambiguous"))
	mock.ExpectExec(rx("SET grounding = $2, object_id = $3, reconcile_status = $4")).
		WithArgs(int64(2), GroundingObjectNode, "obj:valve", "ambiguous").
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := g.Ground(context.Background(), 1); err != nil {
		t.Fatalf("Ground: %v", err)
	}
}

// Scenario: Semantic search is disabled (spec) — lexical only, no embed call,
// no vector query, completes without error.
func TestGroundSemanticDisabled(t *testing.T) {
	store, mock, done := newMockStore(t)
	defer done()

	embedCalls := 0
	g := Grounder{
		Store: store, DB: store.DB, SemanticEnabled: false,
		Embed: func(context.Context, string) ([]float64, bool) { embedCalls++; return nil, false },
	}

	groundOneNode(mock, nodeRow{ID: 2, Kind: KindPart, Label: "Display", Grounding: GroundingUngrounded})
	mock.ExpectQuery(rx("FROM kb.object_nodes")).WillReturnError(sql.ErrNoRows)
	// No keyword surface matches (the resolver's other tier queries are not
	// expected here and are treated as misses), and no term label matches.
	mock.MatchExpectationsInOrder(false)
	mock.ExpectQuery(rx("FROM kb.ontology_term_labels")).
		WillReturnRows(sqlmock.NewRows([]string{"term_id", "label", "lang", "label_role", "exact"}))

	if err := g.Ground(context.Background(), 1); err != nil {
		t.Fatalf("Ground: %v", err)
	}
	if embedCalls != 0 {
		t.Fatalf("embedder was called %d times with semantic search disabled", embedCalls)
	}
}

// Scenario: a node with no concept match grounds to an ontology term through
// one of its labels (any language / role).
func TestGroundToOntologyTerm(t *testing.T) {
	store, mock, done := newMockStore(t)
	defer done()
	g := Grounder{Store: store, DB: store.DB}

	groundOneNode(mock, nodeRow{ID: 2, Kind: KindPart, Label: "按钮", Grounding: GroundingUngrounded})
	mock.MatchExpectationsInOrder(false)
	mock.ExpectQuery(rx("FROM kb.object_nodes")).WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery(rx("FROM kb.ontology_term_labels")).
		WillReturnRows(sqlmock.NewRows([]string{"term_id", "label", "lang", "label_role", "exact"}).AddRow("term:button", "按钮", "zh", "prefLabel", true))
	mock.ExpectExec(rx("SET grounding = $2, term_id = $3, reconcile_status = $4")).
		WithArgs(int64(2), GroundingOntologyTerm, "term:button", "").
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := g.Ground(context.Background(), 1); err != nil {
		t.Fatalf("Ground: %v", err)
	}
}

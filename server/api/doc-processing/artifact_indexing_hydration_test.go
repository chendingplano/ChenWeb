package docprocessing

import (
	"context"
	"database/sql"
	"errors"

	"github.com/DATA-DOG/go-sqlmock"
	"testing"

	"github.com/chendingplano/shared/go/api/ApiTypes"
)

func TestIndexMetricsForRecordHydratesStoredEmbeddingsBeforeSemanticLinking(t *testing.T) {
	oldHydrate := hydrateArtifactEmbeddingsFunc
	defer func() { hydrateArtifactEmbeddingsFunc = oldHydrate }()

	called := false
	hydrateArtifactEmbeddingsFunc = func(_ context.Context, _ *sql.DB, recordID int64, artifactType string, artifacts []indexedArtifact, _ ApiTypes.JimoLogger, _ string) {
		called = true
		if recordID != 100 {
			t.Fatalf("recordID=%d, want 100", recordID)
		}
		if artifactType != searchArtifactMetric {
			t.Fatalf("artifactType=%q, want %q", artifactType, searchArtifactMetric)
		}
		if len(artifacts) != 1 {
			t.Fatalf("artifacts=%d, want 1", len(artifacts))
		}
	}

	runArtifactHydrationForSemanticLinking(context.Background(), nil, 100, []indexedArtifact{{ID: "100_met_1"}}, metricIndexConfig, nil)

	if !called {
		t.Fatal("expected hydrateArtifactEmbeddingsFunc to be called")
	}
}

func TestIndexInventoryItemsForRecordHydratesStoredEmbeddingsBeforeSemanticLinking(t *testing.T) {
	oldHydrate := hydrateArtifactEmbeddingsFunc
	defer func() { hydrateArtifactEmbeddingsFunc = oldHydrate }()

	called := false
	hydrateArtifactEmbeddingsFunc = func(_ context.Context, _ *sql.DB, recordID int64, artifactType string, artifacts []indexedArtifact, _ ApiTypes.JimoLogger, _ string) {
		called = true
		if recordID != 200 {
			t.Fatalf("recordID=%d, want 200", recordID)
		}
		if artifactType != searchArtifactInventoryItem {
			t.Fatalf("artifactType=%q, want %q", artifactType, searchArtifactInventoryItem)
		}
		if len(artifacts) != 1 {
			t.Fatalf("artifacts=%d, want 1", len(artifacts))
		}
	}

	runArtifactHydrationForSemanticLinking(context.Background(), nil, 200, []indexedArtifact{{ID: "200_inv_1"}}, inventoryItemIndexConfig, nil)

	if !called {
		t.Fatal("expected hydrateArtifactEmbeddingsFunc to be called")
	}
}

func TestHydrationFailureRecordsStep(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery("SELECT artifact_id").WillReturnError(errors.New("synthetic query error"))
	t.Setenv("SEARCH_SEMANTIC_ENABLED", "true")
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"extract_metrics","proc_status":"active"}]`}}}
	service := &ControlService{InputStore: store}
	hydrateArtifactEmbeddings(service.withProcessorSteps(context.Background(), 42, "extract_metrics"), db, 42, "metric", []indexedArtifact{{ID: "m1"}}, &fakeLogger{}, "test")
	rec, _ := store.GetInputRecord(context.Background(), 42)
	step, ok := decodeDocMetaStatus(rec.StatusRaw)[0]["8_load_embeddings"].(map[string]any)
	if !ok || step["step_status"] != "failed" {
		t.Fatalf("status=%s", rec.StatusRaw)
	}
}

func TestCategoryLoadFailureRecordsStep(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery("SELECT category_id").WillReturnError(errors.New("synthetic query error"))
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"extract_metrics","proc_status":"active"}]`}}}
	service := &ControlService{InputStore: store}
	loadResolvedCategoriesForKeys(service.withProcessorSteps(context.Background(), 42, "extract_metrics"), db, "metric", map[string]int64{"test": 1}, &fakeLogger{}, "test")
	rec, _ := store.GetInputRecord(context.Background(), 42)
	step, ok := decodeDocMetaStatus(rec.StatusRaw)[0]["8_load_categories"].(map[string]any)
	if !ok || step["step_status"] != "failed" {
		t.Fatalf("status=%s", rec.StatusRaw)
	}
}

func TestCategoryPathIndexFailureRecordsStep(t *testing.T) {
	t.Setenv("ARTIFACT_WEB_DIR", "")
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"extract_metrics","proc_status":"active"}]`}}}
	service := &ControlService{InputStore: store}
	indexArtifactsByCategoryPaths(service.withProcessorSteps(context.Background(), 42, "extract_metrics"), nil, 42, []indexedArtifact{{ID: "m1"}}, artifactIndexConfig{LogPrefix: "test"}, &fakeLogger{})
	rec, _ := store.GetInputRecord(context.Background(), 42)
	step, ok := decodeDocMetaStatus(rec.StatusRaw)[0]["8_index_category_paths"].(map[string]any)
	if !ok || step["step_status"] != "failed" {
		t.Fatalf("status=%s", rec.StatusRaw)
	}
}

func TestCategoryConnectionFailureRecordsStep(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin().WillReturnError(errors.New("synthetic begin error"))
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"extract_metrics","proc_status":"active"}]`}}}
	service := &ControlService{InputStore: store}
	upsertArtifactCategoryConnections(service.withProcessorSteps(context.Background(), 42, "extract_metrics"), db, 42, "", "", []indexedArtifact{{ID: "m1"}}, artifactIndexConfig{SelfType: "metric", LogPrefix: "test"}, nil, &fakeLogger{})
	rec, _ := store.GetInputRecord(context.Background(), 42)
	step, ok := decodeDocMetaStatus(rec.StatusRaw)[0]["8_category_connections"].(map[string]any)
	if !ok || step["step_status"] != "failed" {
		t.Fatalf("status=%s", rec.StatusRaw)
	}
}

func TestLineOverlapFailureRecordsStep(t *testing.T) {
	old := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = nil
	defer func() { ApiTypes.ProjectDBHandle = old }()
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"extract_metrics","proc_status":"active"}]`}}}
	service := &ControlService{InputStore: store}
	err := WriteLineOverlapConnectionsFromRegistry(service.withProcessorSteps(context.Background(), 42, "extract_metrics"), 42, "metric", "has_metric", []Block{{}})
	if err == nil {
		t.Fatal("expected failure")
	}
	rec, _ := store.GetInputRecord(context.Background(), 42)
	step, ok := decodeDocMetaStatus(rec.StatusRaw)[0]["8_line_overlap_connections"].(map[string]any)
	if !ok || step["step_status"] != "failed" {
		t.Fatalf("status=%s", rec.StatusRaw)
	}
}

func TestSharedEdgesFailureRecordsStep(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery("SELECT t.artifact_type").WillReturnError(errors.New("synthetic query failure"))
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"extract_metrics","proc_status":"active"}]`}}}
	service := &ControlService{InputStore: store}
	writeSharedArtifactEdges(service.withProcessorSteps(context.Background(), 42, "extract_metrics"), db, 42, "metric", []string{"entity"}, "", &fakeLogger{})
	rec, _ := store.GetInputRecord(context.Background(), 42)
	step, ok := decodeDocMetaStatus(rec.StatusRaw)[0]["8_shared_artifact_edges"].(map[string]any)
	if !ok || step["step_status"] != "failed" {
		t.Fatalf("status=%s", rec.StatusRaw)
	}
}

func TestObjectEdgesFailureRecordsStep(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin().WillReturnError(errors.New("synthetic begin failure"))
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"extract_metrics","proc_status":"active"}]`}}}
	service := &ControlService{InputStore: store}
	cfg := artifactObjectConnectionConfig{ArtifactType: "metric", SourceType: "metric", ArtifactTable: "kb.metrics", ArtifactIDColumn: "metric_id", LogPrefix: "test"}
	indexArtifactObjectConnections(service.withProcessorSteps(context.Background(), 42, "extract_metrics"), db, 42, cfg, &fakeLogger{})
	rec, _ := store.GetInputRecord(context.Background(), 42)
	step, ok := decodeDocMetaStatus(rec.StatusRaw)[0]["8_object_connections"].(map[string]any)
	if !ok || step["step_status"] != "failed" {
		t.Fatalf("status=%s", rec.StatusRaw)
	}
}

func TestArtifactRefreshFailureRecordsStep(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery("SELECT").WillReturnError(errors.New("synthetic refresh failure"))
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"extract_metrics","proc_status":"active"}]`}}}
	svc := &ControlService{InputStore: store}
	err = refreshMetricArtifactFile(svc.withProcessorSteps(context.Background(), 42, "extract_metrics"), db, t.TempDir(), 42, DocMetadataInputRecord{ID: 42})
	if err == nil {
		t.Fatal("expected failure")
	}
	rec, _ := store.GetInputRecord(context.Background(), 42)
	step, ok := decodeDocMetaStatus(rec.StatusRaw)[0]["8_refresh_artifact_file"].(map[string]any)
	if !ok || step["step_status"] != "failed" {
		t.Fatalf("status=%s", rec.StatusRaw)
	}
}

func TestGraphIndexFailureRecordsStep(t *testing.T) {
	old := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = nil
	defer func() { ApiTypes.ProjectDBHandle = old }()
	for _, tc := range []struct {
		name, key string
		run       func(context.Context, int64, ApiTypes.JimoLogger)
	}{{"extract_entity", "8_entity_name_graph", IndexEntityNamesForRecord}, {"extract_relation", "8_relation_graph", IndexRelationGraphForRecord}} {
		store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[]`}}}
		svc := &ControlService{InputStore: store}
		tc.run(svc.withProcessorSteps(context.Background(), 42, tc.name), 42, &fakeLogger{})
		rec, _ := store.GetInputRecord(context.Background(), 42)
		entries := decodeDocMetaStatus(rec.StatusRaw)
		if len(entries) == 0 {
			t.Fatalf("%s status=%s", tc.name, rec.StatusRaw)
		}
		step, ok := entries[0][tc.key].(map[string]any)
		if !ok || step["step_status"] != "failed" {
			t.Fatalf("%s status=%s", tc.name, rec.StatusRaw)
		}
	}
}

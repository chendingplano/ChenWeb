package docprocessing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chendingplano/deepdoc/server/api/kbsearch"
	llmclients "github.com/chendingplano/shared/go/api/llm"
)

func TestEmbedRegistryRows_LogsEffectiveTimeoutOnEmbeddingFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(1500 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":[{"embedding":[0.1,0.2]}]}`))
	}))
	defer server.Close()

	tmp := t.TempDir()
	modelsPath := filepath.Join(tmp, ".models.toml")
	modelsBody := `
[embedding-test]
host = "cloud"
model_name = "text-embedding-3-small"
api_key = "sk-test"
base_url = "` + server.URL + `"
timeout_sec = 1
`
	if err := os.WriteFile(modelsPath, []byte(modelsBody), 0o644); err != nil {
		t.Fatalf("write models file: %v", err)
	}

	t.Setenv("EMBEDDING_MODEL_NAME", "embedding-test")
	t.Setenv("MODELS_FILE", modelsPath)

	rows := []kbsearch.RegistryRow{{
		ArtifactType:   "relation",
		ArtifactID:     "177_art_41",
		EmbeddingText:  "relation text",
		SearchDocument: "relation text",
	}}
	logger := &fakeLogger{}

	embedRegistryRows(context.Background(), rows, logger, "test_reason", "test_location")

	if len(logger.warns) != 1 {
		t.Fatalf("warns len=%d, want 1", len(logger.warns))
	}
	if logger.warns[0].message != "embedding failed; row indexed lexical-only" {
		t.Fatalf("warn message=%q", logger.warns[0].message)
	}
	got, ok := logValue(logger.warns[0].args, "embedding_timeout_sec")
	if !ok {
		t.Fatalf("warning args missing embedding_timeout_sec: %#v", logger.warns[0].args)
	}
	if got != 1 {
		t.Fatalf("embedding_timeout_sec=%v, want 1", got)
	}
}

func TestEmbedRegistryRows_UsesBoundedConcurrency(t *testing.T) {
	var current int32
	var maxSeen int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inFlight := atomic.AddInt32(&current, 1)
		defer atomic.AddInt32(&current, -1)

		for {
			prev := atomic.LoadInt32(&maxSeen)
			if inFlight <= prev || atomic.CompareAndSwapInt32(&maxSeen, prev, inFlight) {
				break
			}
		}

		time.Sleep(75 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{
				"embedding": make([]float64, kbsearch.EmbeddingDim),
			}},
		})
	}))
	defer server.Close()

	tmp := t.TempDir()
	modelsPath := filepath.Join(tmp, ".models.toml")
	modelsBody := `
[embedding-test]
host = "cloud"
model_name = "text-embedding-3-small"
api_key = "sk-test"
base_url = "` + server.URL + `"
timeout_sec = 5
`
	if err := os.WriteFile(modelsPath, []byte(modelsBody), 0o644); err != nil {
		t.Fatalf("write models file: %v", err)
	}

	t.Setenv("EMBEDDING_MODEL_NAME", "embedding-test")
	t.Setenv("MODELS_FILE", modelsPath)
	t.Setenv("EMBEDDING_MAX_GOROUTINES", "2")
	t.Setenv("EMBEDDING_BATCH_SIZE", "1")

	rows := make([]kbsearch.RegistryRow, 6)
	for i := range rows {
		rows[i] = kbsearch.RegistryRow{
			ArtifactType:   "relation",
			ArtifactID:     strconv.Itoa(i + 1),
			EmbeddingText:  "relation text",
			SearchDocument: "relation text",
		}
	}

	embedRegistryRows(context.Background(), rows, &fakeLogger{}, "test_reason", "test_location")

	if got := atomic.LoadInt32(&maxSeen); got != 2 {
		t.Fatalf("max concurrent requests=%d, want 2", got)
	}
	for i, row := range rows {
		if len(row.Embedding) != kbsearch.EmbeddingDim {
			t.Fatalf("row %d embedding len=%d, want %d", i, len(row.Embedding), kbsearch.EmbeddingDim)
		}
	}
}

func TestEmbedRegistryRows_BatchesMultipleRowsPerRequest(t *testing.T) {
	var requests int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)

		var body struct {
			Input any `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		inputs, ok := body.Input.([]any)
		if !ok {
			t.Fatalf("input type=%T, want []any", body.Input)
		}
		embs := make([]map[string]any, 0, len(inputs))
		for range inputs {
			embs = append(embs, map[string]any{
				"embedding": make([]float64, kbsearch.EmbeddingDim),
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": embs})
	}))
	defer server.Close()

	tmp := t.TempDir()
	modelsPath := filepath.Join(tmp, ".models.toml")
	modelsBody := `
[embedding-test]
host = "cloud"
model_name = "text-embedding-3-small"
api_key = "sk-test"
base_url = "` + server.URL + `"
timeout_sec = 5
`
	if err := os.WriteFile(modelsPath, []byte(modelsBody), 0o644); err != nil {
		t.Fatalf("write models file: %v", err)
	}

	t.Setenv("EMBEDDING_MODEL_NAME", "embedding-test")
	t.Setenv("MODELS_FILE", modelsPath)
	t.Setenv("EMBEDDING_MAX_GOROUTINES", "1")
	t.Setenv("EMBEDDING_BATCH_SIZE", "3")

	rows := make([]kbsearch.RegistryRow, 6)
	for i := range rows {
		rows[i] = kbsearch.RegistryRow{
			ArtifactType:   "relation",
			ArtifactID:     strconv.Itoa(i + 1),
			EmbeddingText:  "relation text",
			SearchDocument: "relation text",
		}
	}

	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"extract_metrics","proc_status":"active"}]`}}}
	service := &ControlService{InputStore: store}
	ctx := service.withProcessorSteps(context.Background(), 42, "extract_metrics")
	embedRegistryRows(ctx, rows, &fakeLogger{}, "test_reason", "MID-20260708-05")
	rec, _ := store.GetInputRecord(context.Background(), 42)
	step, ok := decodeDocMetaStatus(rec.StatusRaw)[0]["8_embedding"].(map[string]any)
	if !ok || step["step_status"] != "success" || step["num_requests"] != float64(2) || step["num_rows"] != float64(6) {
		t.Fatalf("embedding status = %s", rec.StatusRaw)
	}

	if got := atomic.LoadInt32(&requests); got != 2 {
		t.Fatalf("requests=%d, want 2", got)
	}
	for i, row := range rows {
		if len(row.Embedding) != kbsearch.EmbeddingDim {
			t.Fatalf("row %d embedding len=%d, want %d", i, len(row.Embedding), kbsearch.EmbeddingDim)
		}
	}
}

func TestEmbedRegistryRows_RetriesTransientEmbeddingFailures(t *testing.T) {
	var attempts int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempt := atomic.AddInt32(&attempts, 1)
		if attempt < 3 {
			time.Sleep(1100 * time.Millisecond)
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{
				"embedding": make([]float64, kbsearch.EmbeddingDim),
			}},
		})
	}))
	defer server.Close()

	tmp := t.TempDir()
	modelsPath := filepath.Join(tmp, ".models.toml")
	modelsBody := `
[embedding-test]
host = "cloud"
model_name = "text-embedding-3-small"
api_key = "sk-test"
base_url = "` + server.URL + `"
timeout_sec = 1
`
	if err := os.WriteFile(modelsPath, []byte(modelsBody), 0o644); err != nil {
		t.Fatalf("write models file: %v", err)
	}

	t.Setenv("EMBEDDING_MODEL_NAME", "embedding-test")
	t.Setenv("MODELS_FILE", modelsPath)
	t.Setenv("EMBEDDING_MAX_GOROUTINES", "1")
	t.Setenv("EMBEDDING_BATCH_SIZE", "1")

	rows := []kbsearch.RegistryRow{{
		ArtifactType:   "entity",
		ArtifactID:     "177_art_166",
		EmbeddingText:  "entity text",
		SearchDocument: "entity text",
	}}

	embedRegistryRows(context.Background(), rows, &fakeLogger{}, "test_reason", "MID-20260708-06")

	if got := atomic.LoadInt32(&attempts); got != 3 {
		t.Fatalf("attempts=%d, want 3", got)
	}
	if len(rows[0].Embedding) != kbsearch.EmbeddingDim {
		t.Fatalf("embedding len=%d, want %d", len(rows[0].Embedding), kbsearch.EmbeddingDim)
	}
}

func TestEmbedRegistryRows_DoesNotRetryPermanentEmbeddingFailures(t *testing.T) {
	var attempts int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&attempts, 1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"bad request"}`))
	}))
	defer server.Close()

	tmp := t.TempDir()
	modelsPath := filepath.Join(tmp, ".models.toml")
	modelsBody := `
[embedding-test]
host = "cloud"
model_name = "text-embedding-3-small"
api_key = "sk-test"
base_url = "` + server.URL + `"
timeout_sec = 5
`
	if err := os.WriteFile(modelsPath, []byte(modelsBody), 0o644); err != nil {
		t.Fatalf("write models file: %v", err)
	}

	t.Setenv("EMBEDDING_MODEL_NAME", "embedding-test")
	t.Setenv("MODELS_FILE", modelsPath)
	t.Setenv("EMBEDDING_MAX_GOROUTINES", "1")

	rows := []kbsearch.RegistryRow{{
		ArtifactType:   "entity",
		ArtifactID:     "177_art_166",
		EmbeddingText:  "entity text",
		SearchDocument: "entity text",
	}}

	embedRegistryRows(context.Background(), rows, &fakeLogger{}, "test_reason", "MID-20260708-07")

	if got := atomic.LoadInt32(&attempts); got != 1 {
		t.Fatalf("attempts=%d, want 1", got)
	}
	if len(rows[0].Embedding) != 0 {
		t.Fatalf("embedding len=%d, want 0", len(rows[0].Embedding))
	}
}

func TestEmbedRegistryRows_RetriesStatus520EmbeddingFailures(t *testing.T) {
	var attempts int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempt := atomic.AddInt32(&attempts, 1)
		if attempt < 3 {
			w.WriteHeader(520)
			_, _ = w.Write([]byte(`error code: 520`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{
				"embedding": make([]float64, kbsearch.EmbeddingDim),
			}},
		})
	}))
	defer server.Close()

	tmp := t.TempDir()
	modelsPath := filepath.Join(tmp, ".models.toml")
	modelsBody := `
[embedding-test]
host = "cloud"
model_name = "text-embedding-3-small"
api_key = "sk-test"
base_url = "` + server.URL + `"
timeout_sec = 5
`
	if err := os.WriteFile(modelsPath, []byte(modelsBody), 0o644); err != nil {
		t.Fatalf("write models file: %v", err)
	}

	t.Setenv("EMBEDDING_MODEL_NAME", "embedding-test")
	t.Setenv("MODELS_FILE", modelsPath)
	t.Setenv("EMBEDDING_MAX_GOROUTINES", "1")
	t.Setenv("EMBEDDING_BATCH_SIZE", "1")

	rows := []kbsearch.RegistryRow{{
		ArtifactType:   "entity",
		ArtifactID:     "177_art_166",
		EmbeddingText:  "entity text",
		SearchDocument: "entity text",
	}}

	embedRegistryRows(context.Background(), rows, &fakeLogger{}, "test_reason", "MID-20260708-08")

	if got := atomic.LoadInt32(&attempts); got != 3 {
		t.Fatalf("attempts=%d, want 3", got)
	}
	if len(rows[0].Embedding) != kbsearch.EmbeddingDim {
		t.Fatalf("embedding len=%d, want %d", len(rows[0].Embedding), kbsearch.EmbeddingDim)
	}
}

func TestEmbedRegistryRows_QwenCloudEmbeddingsUseConfiguredDimensionsAndMax10Inputs(t *testing.T) {
	var requests int32
	const configuredDimensions = 1024

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)

		var body struct {
			Model      string `json:"model"`
			Input      []any  `json:"input"`
			Dimensions int    `json:"dimensions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		if body.Model != "text-embedding-v4" {
			t.Fatalf("model=%q, want text-embedding-v4", body.Model)
		}
		if body.Dimensions != configuredDimensions {
			t.Fatalf("dimensions=%d, want %d", body.Dimensions, configuredDimensions)
		}
		if len(body.Input) > 10 {
			t.Fatalf("input len=%d, want <= 10", len(body.Input))
		}

		embs := make([]map[string]any, 0, len(body.Input))
		for range body.Input {
			embs = append(embs, map[string]any{
				"embedding": make([]float64, configuredDimensions),
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": embs})
	}))
	defer server.Close()

	tmp := t.TempDir()
	modelsPath := filepath.Join(tmp, ".models.toml")
	modelsBody := `
[embedding-test]
host = "cloud"
model_name = "text-embedding-v4"
api_key = "sk-test"
base_url = "` + server.URL + `"
timeout_sec = 5
`
	if err := os.WriteFile(modelsPath, []byte(modelsBody), 0o644); err != nil {
		t.Fatalf("write models file: %v", err)
	}

	t.Setenv("EMBEDDING_MODEL_NAME", "embedding-test")
	t.Setenv("EMBEDDING_DIMENSIONS", strconv.Itoa(configuredDimensions))
	t.Setenv("MODELS_FILE", modelsPath)
	t.Setenv("EMBEDDING_MAX_GOROUTINES", "1")
	t.Setenv("EMBEDDING_BATCH_SIZE", "20")

	rows := make([]kbsearch.RegistryRow, 12)
	for i := range rows {
		rows[i] = kbsearch.RegistryRow{
			ArtifactType:   "entity",
			ArtifactID:     strconv.Itoa(i + 1),
			EmbeddingText:  "qwen embedding batch",
			SearchDocument: "qwen embedding batch",
		}
	}

	embedRegistryRows(context.Background(), rows, &fakeLogger{}, "test_reason", "MID-20260708-09")

	if got := atomic.LoadInt32(&requests); got != 2 {
		t.Fatalf("requests=%d, want 2", got)
	}
	for i, row := range rows {
		if len(row.Embedding) != configuredDimensions {
			t.Fatalf("row %d embedding len=%d, want %d", i, len(row.Embedding), configuredDimensions)
		}
	}
}

func TestEmbedRegistryRows_QwenCloudEmbeddingsSplitBatchesByEstimatedTokenBudget(t *testing.T) {
	var requests int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)

		var body struct {
			Input any `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request body: %v", err)
		}

		totalRunes := 0
		inputCount := 0
		switch input := body.Input.(type) {
		case string:
			inputCount = 1
			totalRunes += len([]rune(input))
		case []any:
			inputCount = len(input)
			for _, item := range input {
				text, ok := item.(string)
				if !ok {
					t.Fatalf("input item type=%T, want string", item)
				}
				totalRunes += len([]rune(text))
			}
		default:
			t.Fatalf("input type=%T, want string or []any", body.Input)
		}
		if totalRunes > 30000 {
			t.Fatalf("total runes=%d, want <= 30000", totalRunes)
		}

		embs := make([]map[string]any, 0, inputCount)
		for range inputCount {
			embs = append(embs, map[string]any{
				"embedding": make([]float64, kbsearch.EmbeddingDim),
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": embs})
	}))
	defer server.Close()

	tmp := t.TempDir()
	modelsPath := filepath.Join(tmp, ".models.toml")
	modelsBody := `
[embedding-test]
host = "cloud"
model_name = "text-embedding-v4"
api_key = "sk-test"
base_url = "` + server.URL + `"
timeout_sec = 5
`
	if err := os.WriteFile(modelsPath, []byte(modelsBody), 0o644); err != nil {
		t.Fatalf("write models file: %v", err)
	}

	t.Setenv("EMBEDDING_MODEL_NAME", "embedding-test")
	t.Setenv("MODELS_FILE", modelsPath)
	t.Setenv("EMBEDDING_MAX_GOROUTINES", "1")
	t.Setenv("EMBEDDING_BATCH_SIZE", "8")

	longText := strings.Repeat("x", 6000)
	if len(longText) != 6000 {
		t.Fatalf("longText len=%d, want 6000", len(longText))
	}

	rows := make([]kbsearch.RegistryRow, 6)
	for i := range rows {
		rows[i] = kbsearch.RegistryRow{
			ArtifactType:   "entity",
			ArtifactID:     strconv.Itoa(i + 1),
			EmbeddingText:  longText,
			SearchDocument: longText,
		}
	}

	embedRegistryRows(context.Background(), rows, &fakeLogger{}, "test_reason", "MID-20260708-10")

	if got := atomic.LoadInt32(&requests); got != 2 {
		t.Fatalf("requests=%d, want 2", got)
	}
}

type cancelledEmbedder struct{}

func (cancelledEmbedder) Embed(context.Context, llmclients.EmbedInput) ([]float64, error) {
	// The message the production alert carried: the rate-limit wait gave up because the
	// service was stopping.
	return nil, fmt.Errorf("(MID_26060801) embedding rate limit wait failed: %w", context.Canceled)
}

// A service restart cancels indexing in flight. That is not an embedding failure, so it must
// not raise a WARN alert; a genuine failure on a live context still must (ChenWeb#13).
func TestEmbedRegistryRows_ShutdownCancellationIsInfoNotWarn(t *testing.T) {
	rows := []kbsearch.RegistryRow{
		{ArtifactType: "chunk", ArtifactID: "980_chk_15", EmbeddingText: "a", SearchDocument: "a"},
		{ArtifactType: "chunk", ArtifactID: "980_chk_16", EmbeddingText: "b", SearchDocument: "b"},
	}
	prepared := []preparedEmbedding{{rowIndex: 0, text: "a", runes: 1}, {rowIndex: 1, text: "b", runes: 1}}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	logger := &fakeLogger{}
	embedPreparedRegistryRows(ctx, cancelledEmbedder{}, "m", 60, rows, prepared, logger, "r", "l")

	if len(logger.warns) != 0 || len(logger.errors) != 0 {
		t.Fatalf("shutdown cancellation raised warns=%v errors=%v, want none", logger.warns, logger.errors)
	}
	if len(logger.infos) != 1 || !strings.Contains(logger.infos[0].message, "interrupted by shutdown; rows not embedded (ChenWeb#13)") {
		t.Fatalf("infos=%v, want one 'interrupted by shutdown; rows not embedded (ChenWeb#13)' entry", logger.infos)
	}
	if rows[0].Embedding != nil || rows[1].Embedding != nil {
		t.Fatalf("interrupted rows must stay without embeddings")
	}
}

type failingEmbedder struct{}

func (failingEmbedder) Embed(context.Context, llmclients.EmbedInput) ([]float64, error) {
	return nil, errors.New("embedding request failed: status 400")
}

func TestEmbedRegistryRows_RealFailureOnLiveContextStillWarns(t *testing.T) {
	rows := []kbsearch.RegistryRow{{ArtifactType: "chunk", ArtifactID: "980_chk_15", EmbeddingText: "a", SearchDocument: "a"}}
	prepared := []preparedEmbedding{{rowIndex: 0, text: "a", runes: 1}}
	logger := &fakeLogger{}
	embedPreparedRegistryRows(context.Background(), failingEmbedder{}, "m", 60, rows, prepared, logger, "r", "l")
	if len(logger.warns) != 1 || logger.warns[0].message != "embedding failed; row indexed lexical-only" {
		t.Fatalf("warns=%v, want one 'embedding failed; row indexed lexical-only'", logger.warns)
	}
}

func TestEmbeddingFailureIsRecordedAsStepFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "bad request", http.StatusBadRequest) }))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "models.toml")
	body := "[embedding-test]\nhost = \"cloud\"\nmodel_name = \"synthetic\"\napi_key = \"test\"\nbase_url = \"" + server.URL + "\"\ntimeout_sec = 5\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EMBEDDING_MODEL_NAME", "embedding-test")
	t.Setenv("MODELS_FILE", path)
	t.Setenv("EMBEDDING_BATCH_SIZE", "1")
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"extract_metrics","proc_status":"active"}]`}}}
	service := &ControlService{InputStore: store}
	ctx := service.withProcessorSteps(context.Background(), 42, "extract_metrics")
	rows := []kbsearch.RegistryRow{{ArtifactType: "metric", ArtifactID: "m1", EmbeddingText: "test"}}
	embedRegistryRows(ctx, rows, &fakeLogger{}, "test", "test")
	rec, _ := store.GetInputRecord(context.Background(), 42)
	entries := decodeDocMetaStatus(rec.StatusRaw)
	step, ok := entries[0]["8_embedding"].(map[string]any)
	if !ok || step["step_status"] != "failed" || step["num_requests"] != float64(1) {
		t.Fatalf("status = %s", rec.StatusRaw)
	}
}

func TestAuxiliaryEmbeddingFailureIsRecorded(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "bad request", http.StatusBadRequest) }))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "models.toml")
	body := "[embedding-test]\nhost = \"cloud\"\nmodel_name = \"synthetic\"\napi_key = \"test\"\nbase_url = \"" + server.URL + "\"\ntimeout_sec = 5\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EMBEDDING_MODEL_NAME", "embedding-test")
	t.Setenv("MODELS_FILE", path)
	t.Setenv("SEARCH_SEMANTIC_ENABLED", "true")
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"extract_metrics","proc_status":"active"}]`}}}
	service := &ControlService{InputStore: store}
	ctx, flush := withAuxiliaryEmbeddingStats(service.withProcessorSteps(context.Background(), 42, "extract_metrics"))
	_, _ = embedQueryText(ctx, "test")
	_, _ = embedQueryText(ctx, "test again")
	flush()
	rec, _ := store.GetInputRecord(context.Background(), 42)
	entries := decodeDocMetaStatus(rec.StatusRaw)
	step, ok := entries[0]["7_auxiliary_embedding"].(map[string]any)
	if !ok || step["step_status"] != "failed" || step["num_requests"] != float64(2) || step["num_failed"] != float64(2) {
		t.Fatalf("status = %s", rec.StatusRaw)
	}
}

func TestTopicFileEmbeddingFailureIsRecorded(t *testing.T) {
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"generate_topics","proc_status":"active"}]`}}}
	controller := &ControlService{InputStore: store}
	ctx, cancel := context.WithCancel(controller.withProcessorSteps(context.Background(), 42, "generate_topics"))
	cancel()
	svc := &FixedSizeChunkingService{ChunkDir: t.TempDir(), Embedder: cancelledEmbedder{}, TopicEmbeddingModelName: "test"}
	err := svc.embedAndWriteTopics(ctx, 42, "", []TopicItem{{Topic: "sample"}})
	if err == nil {
		t.Fatal("expected embedding failure")
	}
	rec, _ := store.GetInputRecord(context.Background(), 42)
	step, ok := decodeDocMetaStatus(rec.StatusRaw)[0]["7_artifact_file_embedding"].(map[string]any)
	if !ok || step["step_status"] != "failed" || step["num_requests"] != float64(1) {
		t.Fatalf("status=%s", rec.StatusRaw)
	}
}

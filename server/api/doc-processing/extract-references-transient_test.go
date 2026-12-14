package docprocessing

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	llmclients "github.com/chendingplano/shared/go/api/llm"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

func noChunkProviderRetryWait(t *testing.T) {
	saved := chunkProviderRetryDelays
	chunkProviderRetryDelays = []time.Duration{0, 0}
	t.Cleanup(func() { chunkProviderRetryDelays = saved })
}

// gatewayTimeoutThen serves the first n requests as production saw on 2026-12-14: HTTP 522 from the
// gateway in front of the provider, with an empty body. Later requests get content (ChenWeb#145).
func gatewayTimeoutThen(t *testing.T, n int32, content string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) <= n {
			w.WriteHeader(522)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{
			map[string]any{"message": map[string]any{"content": content}},
		}})
	}))
	t.Cleanup(srv.Close)
	return srv, &requests
}

func TestReferencesChunkRetriesGatewayTimeout(t *testing.T) {
	noChunkProviderRetryWait(t)
	for _, tc := range []struct {
		name         string
		failures     int32
		wantRequests int32
		wantErr      bool
	}{
		{"522 then success", 1, 2, false},
		{"522 twice then success", 2, 3, false},
		{"522 on every attempt", 3, 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, requests := gatewayTimeoutThen(t, tc.failures, `{"references":[]}`)
			p := &ReferencesProcessor{
				Extractor: &llmclients.OpenAIJSONClient{BaseURL: srv.URL, APIKey: "k", HTTPClient: srv.Client()},
				Logger:    loggerutil.CreateDefaultLogger("MID_TEST_REFERENCE_522"),
				ModelName: "deepseek-v4-flash", PromptText: "List the cited documents.", batchRecordID: 1997, batchChunks: make([]Chunk, 10),
			}
			err := p.ProcessChunk(context.Background(), 0)
			if (err != nil) != tc.wantErr || requests.Load() != tc.wantRequests {
				t.Fatalf("err=%v requests=%d; want error=%v requests=%d", err, requests.Load(), tc.wantErr, tc.wantRequests)
			}
		})
	}
}

func TestProductsRetryGatewayTimeoutBeforeFallback(t *testing.T) {
	noChunkProviderRetryWait(t)
	primary, primaryRequests := gatewayTimeoutThen(t, 1, `{"products":[]}`)
	fallback, fallbackRequests := gatewayTimeoutThen(t, 0, `{"products":[]}`)
	p := &ProductsProcessor{
		Extractor:         &llmclients.OpenAIJSONClient{HTTPClient: primary.Client()},
		Logger:            loggerutil.CreateDefaultLogger("MID_TEST_PRODUCT_522"),
		FallbackModelName: "fallback-model",
		FallbackModelCfg:  structureModelConfig{ModelName: "fallback-model", BaseURL: fallback.URL, APIKey: "k"},
	}
	primaryCfg := structureModelConfig{ModelName: "primary-model", BaseURL: primary.URL, APIKey: "k"}
	_, model, _, err := p.extractProductPayloadWithFallback(context.Background(), "extract products", "chunk", "prompt", "prompt", primaryCfg.ModelName, primaryCfg, nil, nil)
	if err != nil || model != "primary-model" {
		t.Fatalf("result = %q, %v; want the primary model's answer", model, err)
	}
	if primaryRequests.Load() != 2 || fallbackRequests.Load() != 0 {
		t.Fatalf("primary requests = %d, fallback requests = %d; want 2 and 0", primaryRequests.Load(), fallbackRequests.Load())
	}
}

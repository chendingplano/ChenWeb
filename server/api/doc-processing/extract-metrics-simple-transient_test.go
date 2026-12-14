package docprocessing

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	llmclients "github.com/chendingplano/shared/go/api/llm"
)

// providerFailure builds the error the shared structured client returns for a provider failure.
func providerFailure(cause error) error {
	return &llmclients.StructuredOutputError{Kind: llmclients.ErrStructuredOutputProvider, Err: cause}
}

// The provider replies seen in production on 2026-12-11 (ChenWeb#143).
func providerBusy() error {
	return providerFailure(errors.New(`(MID_26050141) openai request failed with status 503, model=deepseek-v4-flash: {"error":{"message":"Service is too busy. We advise users to temporarily switch to alternative LLM API service providers.","type":"service_unavailable_error"}}`))
}

func providerNoChoices() error {
	return providerFailure(fmt.Errorf("(MID_26050177) failed resolveScopedString, error:%w", errors.New("(MID_26050157) llm response has no choices")))
}

// providerBodyTimeout produces a real net/http response-body timeout, wrapped as the shared client wraps it.
func providerBodyTimeout(t *testing.T) error {
	t.Helper()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-release
	}))
	defer srv.Close()
	defer close(release)
	client := &http.Client{Timeout: 50 * time.Millisecond}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	_, readErr := io.ReadAll(resp.Body)
	if readErr == nil {
		t.Fatal("expected a body timeout")
	}
	return providerFailure(fmt.Errorf("(MID_26053002) http_client_timeout (%v): %w", client.Timeout, readErr))
}

func noProviderRetryWait(t *testing.T) {
	saved := metricSimpleProviderRetryDelays
	metricSimpleProviderRetryDelays = []time.Duration{0, 0}
	t.Cleanup(func() { metricSimpleProviderRetryDelays = saved })
}

func TestIsTransientProviderError(t *testing.T) {
	status := func(code string) error {
		return providerFailure(errors.New("(MID_26050141) openai request failed with status " + code + ", model=m: {}"))
	}
	timeout := providerBodyTimeout(t)
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"busy 503", providerBusy(), true},
		{"internal 500", status("500"), true},
		{"proxy 522", status("522"), true},
		{"rate limit 429", status("429"), true},
		{"no choices", providerNoChoices(), true},
		{"body timeout", timeout, true},
		{"quota 403 is an account problem", quotaRejection(), false},
		{"bad request 400 depends on the input", status("400"), false},
		{"invalid answer", &llmclients.StructuredOutputError{Kind: llmclients.ErrStructuredOutputCheckFailed, Err: errors.New("bad citation")}, false},
		{"status text outside a provider failure", errors.New("request failed with status 503"), false},
		{"nil", nil, false},
	} {
		if got := isTransientProviderError(tc.err); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
	if !isLLMTimeout(timeout) || isLLMTimeout(providerBusy()) {
		t.Error("timeout classification")
	}
}

func TestRetryLLMTransient(t *testing.T) {
	timeout := providerBodyTimeout(t)
	invalid := &llmclients.StructuredOutputError{Kind: llmclients.ErrStructuredOutputCheckFailed, Err: errors.New("bad citation")}
	zero := []time.Duration{0, 0}
	for _, tc := range []struct {
		name       string
		results    []error
		wantCalls  int
		wantAlerts []int // the attempts whose alerts reach the caller
		wantErr    bool
	}{
		{"first attempt succeeds", []error{nil}, 1, []int{1}, false},
		{"busy then success drops the failed alert", []error{providerBusy(), nil}, 2, []int{2}, false},
		{"empty reply then success", []error{providerNoChoices(), nil}, 2, []int{2}, false},
		{"busy every time emits every alert", []error{providerBusy(), providerBusy(), providerBusy()}, 3, []int{1, 2, 3}, true},
		{"timeout is retried once", []error{timeout, timeout}, 2, []int{1, 2}, true},
		{"busy, timeout, then success", []error{providerBusy(), timeout, nil}, 3, []int{3}, false},
		{"invalid answer is not retried here", []error{invalid}, 1, []int{1}, true},
		{"account rejection is not retried", []error{quotaRejection()}, 1, []int{1}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var alerts []int
			calls := 0
			_, attempts, err := retryLLMTransient(context.Background(), zero, func(ctx context.Context) (int, error) {
				calls++
				n := calls
				llmclients.ReportCallAlert(ctx, func() { alerts = append(alerts, n) })
				return 0, tc.results[calls-1]
			})
			if (err != nil) != tc.wantErr || calls != tc.wantCalls || attempts != calls || fmt.Sprint(alerts) != fmt.Sprint(tc.wantAlerts) {
				t.Fatalf("err=%v calls=%d attempts=%d alerts=%v; want calls=%d alerts=%v", err, calls, attempts, alerts, tc.wantCalls, tc.wantAlerts)
			}
		})
	}
}

func TestRetryLLMTransientStopsWhenCallerCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls, alerts := 0, 0
	done := make(chan error)
	go func() {
		_, _, err := retryLLMTransient(ctx, []time.Duration{time.Hour}, func(attemptCtx context.Context) (int, error) {
			calls++
			llmclients.ReportCallAlert(attemptCtx, func() { alerts++ })
			cancel()
			return 0, providerBusy()
		})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || calls != 1 || alerts != 1 {
			t.Fatalf("err=%v calls=%d alerts=%d", err, calls, alerts)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("retry kept waiting after cancellation")
	}
}

// Replays chunk 4 of alert 85142: the whole chunk got "Service is too busy". The chunk is now
// retried whole instead of being split into halves that go back to the busy provider.
func TestSimpleChunkRetriesBusyProviderWithoutSplitting(t *testing.T) {
	noProviderRetryWait(t)
	chunk := Chunk{SeqNo: 4, Lines: []MarkedLine{simpleLine("n", 20, "table", preflightTable(4))}}
	ext := &simpleMetricsExtractor{respond: func(n int, in llmclients.JSONExtractionInput) (map[string]any, error) {
		if n == 1 {
			return nil, providerBusy()
		}
		return map[string]any{"lang": "zh", "m": []any{map[string]any{"n": "长度", "s": "材料1", "v": "1", "l": []any{"20"}, "t": []any{"20#r1"}}}}, nil
	}}
	p := makeTestSimpleMetricsProcessor(ext, &fakeMetricsStore{}, nil)
	p.ModelCfg.MaxOutputTokens = 100000
	res, err := p.extractSimpleChunk(context.Background(), 1821, chunk, "", 12)
	if err != nil {
		t.Fatal(err)
	}
	if len(ext.inputs) != 2 || ext.inputs[0].InputText != ext.inputs[1].InputText {
		t.Fatalf("calls=%d; want the same whole-chunk request twice", len(ext.inputs))
	}
	if len(res.rows) != 1 || res.calls != 2 {
		t.Fatalf("rows=%d calls=%d", len(res.rows), res.calls)
	}
}

func TestSimpleChunkProviderOutageFailsWithoutSplitting(t *testing.T) {
	noProviderRetryWait(t)
	chunk := Chunk{SeqNo: 4, Lines: []MarkedLine{simpleLine("n", 20, "table", preflightTable(4))}}
	ext := &simpleMetricsExtractor{respond: func(int, llmclients.JSONExtractionInput) (map[string]any, error) {
		return nil, providerBusy()
	}}
	p := makeTestSimpleMetricsProcessor(ext, &fakeMetricsStore{}, nil)
	p.ModelCfg.MaxOutputTokens = 100000
	_, err := p.extractSimpleChunk(context.Background(), 1821, chunk, "", 12)
	if err == nil || !strings.Contains(err.Error(), "still unavailable after 3 attempts (ChenWeb#143)") || !errors.Is(err, llmclients.ErrStructuredOutputProvider) {
		t.Fatalf("err=%v", err)
	}
	if len(ext.inputs) != 3 {
		t.Fatalf("calls=%d; want three attempts on the whole chunk and no split", len(ext.inputs))
	}
}

// A timeout may come from a long answer: after one retry it may still split the segment once.
func TestSimpleChunkTimeoutRetriesThenSplits(t *testing.T) {
	noProviderRetryWait(t)
	timeout := providerBodyTimeout(t)
	chunk := Chunk{SeqNo: 4, Lines: []MarkedLine{simpleLine("n", 20, "table", preflightTable(4))}}
	ext := &simpleMetricsExtractor{respond: func(n int, _ llmclients.JSONExtractionInput) (map[string]any, error) {
		if n <= 2 {
			return nil, timeout
		}
		return map[string]any{"m": []any{}}, nil
	}}
	p := makeTestSimpleMetricsProcessor(ext, &fakeMetricsStore{}, nil)
	p.ModelCfg.MaxOutputTokens = 100000
	if _, err := p.extractSimpleChunk(context.Background(), 1821, chunk, "", 12); err != nil {
		t.Fatal(err)
	}
	if len(ext.inputs) != 4 {
		t.Fatalf("calls=%d; want two whole-chunk attempts and two halves", len(ext.inputs))
	}
}

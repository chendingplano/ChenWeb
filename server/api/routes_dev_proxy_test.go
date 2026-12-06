package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"syscall"
	"testing"
	"time"
)

type levelRecordingLogger struct{ levels []string }

func (l *levelRecordingLogger) Debug(string, ...any) { l.levels = append(l.levels, "debug") }
func (l *levelRecordingLogger) Line(string, ...any)  { l.levels = append(l.levels, "line") }
func (l *levelRecordingLogger) Info(string, ...any)  { l.levels = append(l.levels, "info") }
func (l *levelRecordingLogger) Warn(string, ...any)  { l.levels = append(l.levels, "warn") }
func (l *levelRecordingLogger) Error(string, ...any) { l.levels = append(l.levels, "error") }
func (l *levelRecordingLogger) Trace(string)         { l.levels = append(l.levels, "trace") }
func (l *levelRecordingLogger) Close()               {}

func TestDevFrontendProxyErrorHandler(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		wantLevel string
	}{
		{"client canceled", context.Canceled, "debug"},
		{"client canceled, wrapped", fmt.Errorf("read upstream: %w", context.Canceled), "debug"},
		{"upstream unreachable", errors.New("dial tcp 127.0.0.1:5173: connect: connection refused"), "error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logger := &levelRecordingLogger{}
			rec := httptest.NewRecorder()

			devFrontendProxyErrorHandler(logger)(rec, httptest.NewRequest(http.MethodGet, "/src/app.ts", nil), tc.err)

			if rec.Code != http.StatusBadGateway {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusBadGateway)
			}
			if len(logger.levels) != 1 || logger.levels[0] != tc.wantLevel {
				t.Errorf("log levels = %v, want [%s]", logger.levels, tc.wantLevel)
			}
		})
	}
}

func TestRetryingDialContext(t *testing.T) {
	t.Run("retries ECONNREFUSED until upstream is ready", func(t *testing.T) {
		attempts := 0
		dial := newRetryingDialContext(func(ctx context.Context, network, addr string) (net.Conn, error) {
			attempts++
			if attempts < 3 {
				return nil, fmt.Errorf("dial: %w", syscall.ECONNREFUSED)
			}
			c1, c2 := net.Pipe()
			_ = c2.Close()
			return c1, nil
		}, 500*time.Millisecond, 5*time.Millisecond)

		conn, err := dial(context.Background(), "tcp", "127.0.0.1:5173")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		_ = conn.Close()
		if attempts != 3 {
			t.Errorf("attempts = %d, want 3", attempts)
		}
	})

	t.Run("does not retry non-refused errors", func(t *testing.T) {
		attempts := 0
		wantErr := errors.New("dns lookup failed")
		dial := newRetryingDialContext(func(ctx context.Context, network, addr string) (net.Conn, error) {
			attempts++
			return nil, wantErr
		}, 500*time.Millisecond, 5*time.Millisecond)

		_, err := dial(context.Background(), "tcp", "127.0.0.1:5173")
		if !errors.Is(err, wantErr) {
			t.Fatalf("err = %v, want %v", err, wantErr)
		}
		if attempts != 1 {
			t.Errorf("attempts = %d, want 1", attempts)
		}
	})

	t.Run("stops immediately on context cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		attempts := 0
		dial := newRetryingDialContext(func(ctx context.Context, network, addr string) (net.Conn, error) {
			attempts++
			cancel()
			return nil, syscall.ECONNREFUSED
		}, time.Second, 200*time.Millisecond)

		_, err := dial(ctx, "tcp", "127.0.0.1:5173")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if attempts != 1 {
			t.Errorf("attempts = %d, want 1", attempts)
		}
	})

	t.Run("returns ECONNREFUSED after maxWait", func(t *testing.T) {
		dial := newRetryingDialContext(func(ctx context.Context, network, addr string) (net.Conn, error) {
			return nil, syscall.ECONNREFUSED
		}, 15*time.Millisecond, 5*time.Millisecond)

		_, err := dial(context.Background(), "tcp", "127.0.0.1:5173")
		if !errors.Is(err, syscall.ECONNREFUSED) {
			t.Fatalf("err = %v, want ECONNREFUSED", err)
		}
	})
}

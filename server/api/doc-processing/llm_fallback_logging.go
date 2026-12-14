package docprocessing

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/chendingplano/deepdoc/server/api/llmusage"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	llmclients "github.com/chendingplano/shared/go/api/llm"
)

// A fallback owns its diagnostics until the caller accepts its result. Each
// invocation has its own scope, even when chunks share the same model client.
type llmFallbackLog struct {
	ctx       context.Context
	finish    func(bool)
	recovered bool
}

func startLLMFallback(ctx context.Context) (context.Context, *llmFallbackLog) {
	ctx, finish := llmclients.DeferCallAlerts(ctx)
	return ctx, &llmFallbackLog{ctx: ctx, finish: finish}
}

func (l *llmFallbackLog) flush() {
	l.finish(l.recovered)
}

func (l *llmFallbackLog) warn(logger ApiTypes.JimoLogger, message string, attrs ...any) {
	llmclients.ReportCallAlert(l.ctx, func() { logger.Warn(message, attrs...) })
}

func (l *llmFallbackLog) record(logger ApiTypes.JimoLogger, operation, prompt, primary, fallback string, primaryErr error) {
	l.recordChunk(ApiTypes.ProjectDBHandle, logger, operation, prompt, primary, fallback, primaryErr, nil)
}

func (l *llmFallbackLog) recordChunk(db *sql.DB, logger ApiTypes.JimoLogger, operation, prompt, primary, fallback string, primaryErr error, chunk *int) {
	l.recovered = true
	llmusage.RecordRecoveredCall(l.ctx, db, logger, llmusage.RecoveredCall{
		RecordID: llmRecordIDFromContext(l.ctx), RunID: llmRunIDFromContext(l.ctx),
		Operation: operation, Prompt: prompt, PrimaryModel: primary, FallbackModel: fallback,
		PrimaryError: primaryErr, ChunkIndex: chunk,
	})
}

func retryLLMTimeout[T any](ctx context.Context, call func(context.Context) (T, error)) (T, error) {
	retryCtx, finish := llmclients.DeferCallAlerts(ctx)
	result, err := call(retryCtx)
	if ctx.Err() != nil {
		finish(false)
		return result, err
	}
	var timeout net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()) {
		// A successful timeout retry completes this primary call (ChenWeb#117).
		result, err = call(retryCtx)
		finish(err == nil)
		return result, err
	}
	finish(false)
	return result, err
}

// providerTransientStatus matches the status of a provider that is overloaded, rate-limited or
// failing internally (MID_26050141): 429 and 5xx, including the 52x statuses of a proxy in front.
var providerTransientStatus = regexp.MustCompile(`request failed with status (429|5\d\d)\b`)

func isLLMTimeout(err error) bool {
	var timeout net.Error
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout())
}

// isTransientProviderError reports a failure caused by the provider's state rather than by the
// request: overload, rate limit, a server error, a reply without an answer, or a timeout.
// The same request can succeed a little later; a smaller request is no more likely to (ChenWeb#143).
func isTransientProviderError(err error) bool {
	if err == nil {
		return false
	}
	if isLLMTimeout(err) {
		return true
	}
	if !errors.Is(err, llmclients.ErrStructuredOutputProvider) {
		return false
	}
	msg := err.Error()
	return providerTransientStatus.MatchString(msg) || strings.Contains(msg, "llm response has no choices")
}

// retryLLMTransient repeats a call whose provider was temporarily unavailable, waiting delays[i]
// before retry i+1. A timeout is retried at most once, because each timed-out attempt already
// waited the full client deadline. Each attempt has its own alert scope: the alerts of failed
// attempts are dropped when a later attempt succeeds, and are emitted in order when none does.
// The successful attempt keeps its own alerts, such as a corrected answer. It returns the
// number of attempts made (ChenWeb#143).
func retryLLMTransient[T any](ctx context.Context, delays []time.Duration, call func(context.Context) (T, error)) (T, int, error) {
	var failed []func(bool)
	timedOut := false
	for attempt := 0; ; attempt++ {
		attemptCtx, finish := llmclients.DeferCallAlerts(ctx)
		result, err := call(attemptCtx)
		retry := err != nil && ctx.Err() == nil && attempt < len(delays) && isTransientProviderError(err)
		if retry && isLLMTimeout(err) {
			retry = !timedOut
			timedOut = true
		}
		if retry {
			failed = append(failed, finish)
			select {
			case <-ctx.Done():
				retry = false
				finish = func(bool) {}
			case <-time.After(delays[attempt]):
			}
		}
		if !retry {
			for _, f := range failed {
				f(err == nil)
			}
			finish(false)
			return result, attempt + 1, err
		}
	}
}

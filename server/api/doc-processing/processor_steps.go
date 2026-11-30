package docprocessing

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"
)

type processorStepContextKey struct{}

type processorStepContext struct {
	service  *ControlService
	recordID int64
	name     string
}

func (s *ControlService) withProcessorSteps(ctx context.Context, recordID int64, name string) context.Context {
	return context.WithValue(ctx, processorStepContextKey{}, processorStepContext{service: s, recordID: recordID, name: name})
}

func recordProcessorStep(ctx context.Context, key string, started time.Time, err error, counts map[string]int) {
	recordProcessorStepBetween(ctx, key, started, time.Now(), err, counts)
}

func recordProcessorStepBetween(ctx context.Context, key string, started, ended time.Time, err error, counts map[string]int) {
	sc, ok := ctx.Value(processorStepContextKey{}).(processorStepContext)
	if !ok || sc.service == nil || sc.service.InputStore == nil {
		return
	}
	status := "success"
	if err != nil {
		status = "failed"
	}
	step := map[string]any{"step_status": status, "start_time": started.Format(defaultDocMetaStatusTime), "time_ms": ended.Sub(started).Milliseconds()}
	for k, v := range counts {
		step[k] = v
	}
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	updateErr := updateInputStatusAtomic(persistCtx, sc.service.InputStore, sc.recordID, func(raw string) (DocMetadataUpdate, error) {
		entries := decodeDocMetaStatus(raw)
		aliases := processorStatusAliases(sc.name)
		for _, entry := range entries {
			for _, alias := range aliases {
				if canonicalOperationName(asString(entry["operation"])) == canonicalOperationName(alias) {
					if previous, ok := entry[key].(map[string]any); ok {
						if oldStart, ok := previous["start_time"].(string); ok && oldStart < step["start_time"].(string) {
							step["start_time"] = oldStart
						}
						if previous["step_status"] == "failed" {
							step["step_status"] = "failed"
						}
						if n, ok := previous["time_ms"].(float64); ok {
							step["time_ms"] = step["time_ms"].(int64) + int64(n)
						}
						for field, current := range counts {
							if n, ok := previous[field].(float64); ok {
								step[field] = current + int(n)
							}
						}
					}
					entry[key] = step
					b, e := json.Marshal(entries)
					return DocMetadataUpdate{StatusRaw: string(b)}, e
				}
			}
		}
		entries = append(entries, map[string]any{"operation": primaryProcessorStatusOperation(sc.name), "proc_status": "active", "start_time": started.Format(defaultDocMetaStatusTime), key: step})
		b, e := json.Marshal(entries)
		return DocMetadataUpdate{StatusRaw: string(b)}, e
	})
	if updateErr != nil && sc.service.Logger != nil {
		sc.service.Logger.Error("failed to record processor step status (MID-20261130-75)", "record_id", sc.recordID, "processor", sc.name, "step", key, "error", updateErr, "loc", "MID-20261130-75")
	}
}

// Retain step entries when processor-specific status writers replace their entry.
func preserveProcessorSteps(current, updated string) string {
	old := decodeDocMetaStatus(current)
	next := decodeDocMetaStatus(updated)
	changed := false
	for _, entry := range next {
		operation := canonicalOperationName(asString(entry["operation"]))
		for _, previous := range old {
			if canonicalOperationName(asString(previous["operation"])) != operation {
				continue
			}
			for k, v := range previous {
				if len(k) > 2 && k[0] >= '0' && k[0] <= '9' && strings.Contains(k, "_") {
					if _, exists := entry[k]; !exists {
						entry[k] = v
						changed = true
					}
				}
			}
		}
	}
	if !changed {
		return updated
	}
	b, err := json.Marshal(next)
	if err != nil {
		return updated
	}
	return string(b)
}

type auxiliaryEmbeddingKey struct{}

type auxiliaryEmbeddingStats struct {
	mu               sync.Mutex
	started, ended   time.Time
	requests, failed int
}

func withAuxiliaryEmbeddingStats(ctx context.Context) (context.Context, func()) {
	stats := &auxiliaryEmbeddingStats{}
	return context.WithValue(ctx, auxiliaryEmbeddingKey{}, stats), func() {
		stats.mu.Lock()
		defer stats.mu.Unlock()
		if stats.started.IsZero() {
			return
		}
		var err error
		if stats.failed > 0 {
			err = context.Canceled
		}
		recordProcessorStepBetween(ctx, "7_auxiliary_embedding", stats.started, stats.ended, err, map[string]int{"num_requests": stats.requests, "num_failed": stats.failed})
	}
}

type processorObservationKey struct{}

type processorObservation struct {
	mu    sync.Mutex
	steps map[string]*processorObservationStep
}

type processorObservationStep struct {
	start, end time.Time
	failed     bool
	counts     map[string]int
}

func observeProcessorStep(ctx context.Context, key string, start time.Time, err error, counts map[string]int) {
	tracker, ok := ctx.Value(processorObservationKey{}).(*processorObservation)
	if !ok {
		return
	}
	end := time.Now()
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	if tracker.steps == nil {
		tracker.steps = make(map[string]*processorObservationStep)
	}
	step := tracker.steps[key]
	if step == nil {
		step = &processorObservationStep{start: start, end: end, counts: make(map[string]int)}
		tracker.steps[key] = step
	}
	if start.Before(step.start) {
		step.start = start
	}
	if end.After(step.end) {
		step.end = end
	}
	if err != nil {
		step.failed = true
	}
	for key, n := range counts {
		step.counts[key] += n
	}
}

func (tracker *processorObservation) flush(ctx context.Context) {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	for name, step := range tracker.steps {
		var err error
		if step.failed {
			err = context.Canceled
		}
		recordProcessorStepBetween(ctx, name, step.start, step.end, err, step.counts)
	}
}

// beginInlineProcessor gives resolver-invoked processors their own status entry.
func beginInlineProcessor(parent context.Context, name string) (context.Context, func(error)) {
	sc, ok := parent.Value(processorStepContextKey{}).(processorStepContext)
	if !ok || sc.service == nil || sc.service.InputStore == nil {
		return parent, func(error) {}
	}
	ctx := sc.service.withProcessorSteps(parent, sc.recordID, name)
	resetCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	err := updateInputStatusAtomic(resetCtx, sc.service.InputStore, sc.recordID, func(raw string) (DocMetadataUpdate, error) {
		updated, err := resetRequestedProcessorStatuses(raw, []string{name})
		return DocMetadataUpdate{StatusRaw: updated}, err
	})
	if err != nil && sc.service.Logger != nil {
		sc.service.Logger.Error("failed resetting inline processor status (MID-20261130-03)", "record_id", sc.recordID, "processor", name, "error", err, "loc", "MID-20261130-03")
	}
	sc.service.persistProcessorRuntimeStatus(resetCtx, sc.recordID, name, "active", "")
	return ctx, func(err error) {
		finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer finishCancel()
		status := "success"
		if err != nil {
			status = "failed"
		}
		sc.service.persistProcessorRuntimeStatus(finishCtx, sc.recordID, name, status, "")
	}
}

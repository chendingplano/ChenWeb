package docprocessing

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// flakyAmbiguousResolver fails its first `failures` calls with the provider
// reply seen in production on 2026-12-11, then returns decision (ChenWeb#148).
type flakyAmbiguousResolver struct {
	failures int32
	calls    *atomic.Int32
	decision AmbiguousObjectLLMDecision
}

func (r flakyAmbiguousResolver) ResolveAmbiguousObject(_ context.Context, _ ArtifactObject, _ []ObjectNodeCandidate) (AmbiguousObjectLLMDecision, error) {
	if r.calls.Add(1) <= r.failures {
		return AmbiguousObjectLLMDecision{}, providerBusy()
	}
	return r.decision, nil
}

func TestReconcileArtifactObjectsRetriesBusyProvider(t *testing.T) {
	saved := objectReconcileProviderRetryDelays
	objectReconcileProviderRetryDelays = []time.Duration{0, 0}
	t.Cleanup(func() { objectReconcileProviderRetryDelays = saved })

	for _, tc := range []struct {
		name       string
		failures   int32
		wantCalls  int32
		wantStatus string
	}{
		{"busy once, then a decision", 1, 2, ObjectReconcileAmbiguousResolved},
		{"busy on every attempt", 3, 3, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objects := []ArtifactObject{{ArtifactID: "9_prv_1", ObjectName: "SBP", NormalizedNames: []string{"sbp"}}}
			nodes := &stubObjectNodeStore{candidates: []ObjectNodeCandidate{
				{Node: ObjectNode{ObjectID: "obj_a", CanonicalName: "A"}, Score: 0.85, Method: "lexical_name"},
				{Node: ObjectNode{ObjectID: "obj_b", CanonicalName: "B"}, Score: 0.85, Method: "lexical_name"},
			}}
			var calls atomic.Int32
			resolver := flakyAmbiguousResolver{failures: tc.failures, calls: &calls, decision: AmbiguousObjectLLMDecision{
				ModelName: "test-model", ResolutionObjectID: "obj_a", ResolutionConfidence: 0.92,
			}}
			rec := &fakeAttentionRecorder{}
			got, err := reconcileArtifactObjectsWithLLM(context.Background(), objects, ObjectReconciler{Store: nodes, Attention: rec}, &batchMergeLogger{}, resolver, 0.85, objectReconcileLogSink{})
			if err != nil {
				t.Fatal(err)
			}
			if calls.Load() != tc.wantCalls {
				t.Fatalf("calls = %d, want %d", calls.Load(), tc.wantCalls)
			}
			if tc.wantStatus != "" && (got[0].ObjectID != "obj_a" || got[0].ReconcileStatus != tc.wantStatus || got[0].ExtInfo["reconcile_method"] != ObjectReconcileMethodLLMAmbiguous) {
				t.Fatalf("object = %+v, want %s obj_a", got[0], tc.wantStatus)
			}
			if tc.wantStatus == "" && got[0].ExtInfo["reconcile_method"] == ObjectReconcileMethodLLMAmbiguous {
				t.Fatalf("object = %+v, want the tie-break fallback after every attempt failed", got[0])
			}
		})
	}
}

package topics

import "testing"

func TestSemanticMinCosine(t *testing.T) {
	t.Setenv("TOPIC_SEMANTIC_MIN_COSINE", "")
	if got := semanticMinCosine(); got != defaultSemanticMinCosine {
		t.Fatalf("default = %v, want %v", got, defaultSemanticMinCosine)
	}
	if defaultSemanticMinCosine <= 0.5 {
		t.Fatalf("default %v admits unrelated bge-m3 pairs (~0.4-0.5)", defaultSemanticMinCosine)
	}
	t.Setenv("TOPIC_SEMANTIC_MIN_COSINE", "0.7")
	if got := semanticMinCosine(); got != 0.7 {
		t.Fatalf("override = %v, want 0.7", got)
	}
	t.Setenv("TOPIC_SEMANTIC_MIN_COSINE", "bad")
	if got := semanticMinCosine(); got != defaultSemanticMinCosine {
		t.Fatalf("invalid value should fall back, got %v", got)
	}
}

package llmadminhandler

import (
	"math"
	"testing"
)

func TestParagraphDistances(t *testing.T) {
	pairs, err := paragraphDistances([][]float64{{1, 0}, {0, 1}, {1, 1}})
	if err != nil || len(pairs) != 3 {
		t.Fatalf("got %v, %v", pairs, err)
	}
	if pairs[0].First != 1 || pairs[0].Second != 2 || math.Abs(pairs[0].Distance-1) > 1e-9 || math.Abs(pairs[1].Distance-(1-1/math.Sqrt2)) > 1e-9 {
		t.Fatalf("unexpected distances: %+v", pairs)
	}
}

func TestParagraphDistancesRejectsInvalidVectors(t *testing.T) {
	for _, vectors := range [][][]float64{{{1, 0}, {1}}, {{0, 0}, {1, 0}}, {{1, 0}}} {
		if _, err := paragraphDistances(vectors); err == nil {
			t.Fatalf("accepted invalid vectors %v", vectors)
		}
	}
}

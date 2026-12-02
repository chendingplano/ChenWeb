package kbhandler

import "testing"

func TestParseOSDRotation(t *testing.T) {
	out := "Page number: 0\nOrientation in degrees: 270\nRotate: 90\nOrientation confidence: 12.50\n"
	if deg, ok := parseOSDRotation(out); !ok || deg != 90 {
		t.Fatalf("got %d, %v; want 90, true", deg, ok)
	}
	if _, ok := parseOSDRotation("Too few characters. Skipping this page\nError during processing.\n"); ok {
		t.Fatal("expected no rotation for undecidable page")
	}
	if _, ok := parseOSDRotation("Rotate: 45\n"); ok {
		t.Fatal("expected rejection of non-right-angle rotation")
	}
}

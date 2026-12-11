package researchdiary

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImagesDirFallback(t *testing.T) {
	t.Setenv("AGENT_DOC_IMAGES_DIR", "")
	t.Setenv("AGENT_DOC_IMAGE_DIR", "/tmp/fallback-img")
	if got := ImagesDir(); got != "/tmp/fallback-img" {
		t.Fatalf("ImagesDir fallback = %q, want /tmp/fallback-img", got)
	}
	t.Setenv("AGENT_DOC_IMAGES_DIR", "/tmp/primary-img")
	if got := ImagesDir(); got != "/tmp/primary-img" {
		t.Fatalf("ImagesDir primary = %q, want /tmp/primary-img", got)
	}
}

func TestExtractAndStoreImages(t *testing.T) {
	dir := t.TempDir()
	// Minimal valid 1x1 PNG header bytes
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
	b64 := base64.StdEncoding.EncodeToString(pngBytes)
	html := `<p>Before</p><img src="data:image/png;base64,` + b64 + `" alt="pic"><p>After</p>`

	rewritten, err := ExtractAndStoreImages(html, dir)
	if err != nil {
		t.Fatalf("ExtractAndStoreImages: %v", err)
	}
	if strings.Contains(rewritten, "data:image/") {
		t.Fatalf("expected data URI to be replaced, got %s", rewritten)
	}
	if !strings.Contains(rewritten, "/api/v1/research/diaries/images/") {
		t.Fatalf("expected image API reference, got %s", rewritten)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 || filepath.Ext(entries[0].Name()) != ".png" {
		t.Fatalf("expected 1 .png file in %s, got %v", dir, entries)
	}
}

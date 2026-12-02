package kbhandler

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chendingplano/shared/go/api/imagedescription"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

// TestLiveImageDiagramMarkdown exercises the configured provider and prompt with
// a caller-supplied diagram image. It is opt-in because it incurs provider usage.
func TestLiveImageDiagramMarkdown(t *testing.T) {
	source := os.Getenv("IMAGE_DESCRIPTION_LIVE_IMAGE")
	if source == "" {
		t.Skip("set IMAGE_DESCRIPTION_LIVE_IMAGE to run the live diagram check")
	}
	userID := os.Getenv("IMAGE_DESCRIPTION_LIVE_USER_ID")
	if userID == "" {
		t.Fatal("set IMAGE_DESCRIPTION_LIVE_USER_ID for provider usage attribution")
	}
	output := os.Getenv("IMAGE_DESCRIPTION_LIVE_OUTPUT")
	if output == "" {
		output = t.TempDir()
	}
	logger := loggerutil.CreateDefaultLogger("20261202-953")
	defer logger.Close()
	english, chinese, err := describeUploadedImage(context.Background(), source, userID, 0, 0, logger)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(output, 0755); err != nil {
		t.Fatal(err)
	}
	for name, response := range map[string]string{"english.response.md": english, "chinese.response.md": chinese} {
		if err := os.WriteFile(filepath.Join(output, name), []byte(response), 0600); err != nil {
			t.Fatal(err)
		}
	}
	files, err := imagedescription.WriteLocalizedArtifacts(filepath.Join(output, "artifacts"), source, english, chinese)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{files.Markdown, files.ChineseMarkdown} {
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), "](charts/chart-") {
			t.Errorf("diagram image produced no drawing in %s: %v", path, err)
		}
	}
	t.Logf("Generated diagram artifacts: %s", filepath.Dir(files.Markdown))
}

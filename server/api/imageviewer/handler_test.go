package imageviewer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/chendingplano/shared/go/api/loggerutil"
)

func TestLoadVisionModelsOverlay(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "config.toml")
	local := filepath.Join(dir, "config.local.toml")

	if err := os.WriteFile(base, []byte("[image-processing]\nvision-models = [\"base-model\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(local, []byte("[image-processing]\nvision-models = [\"mirage\", \"deepseek-flash-processor\", \"mirage\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	models, err := LoadVisionModels(base)
	if err != nil {
		t.Fatalf("LoadVisionModels failed: %v", err)
	}
	if len(models) != 2 || models[0] != "mirage" || models[1] != "deepseek-flash-processor" {
		t.Fatalf("unexpected models: %v", models)
	}
}

func TestCollectionCRUDAndItemStorage(t *testing.T) {
	home := t.TempDir()
	userID := "user-123"

	if _, err := CreateCollection(home, userID, "../escape"); err == nil {
		t.Fatalf("expected path traversal rejection")
	}

	col, err := CreateCollection(home, userID, "receipts")
	if err != nil {
		t.Fatalf("CreateCollection failed: %v", err)
	}
	if col.Name != "receipts" {
		t.Fatalf("unexpected name: %q", col.Name)
	}

	cols, err := ListCollections(home, userID)
	if err != nil || len(cols) != 1 || cols[0].Name != "receipts" {
		t.Fatalf("ListCollections mismatch: cols=%v err=%v", cols, err)
	}

	rec, err := SaveItem(home, userID, "receipts", ".png", "mirage", "en", "upload", "", []byte("fake-png"), map[string]any{"scene": "desk"})
	if err != nil {
		t.Fatalf("SaveItem failed: %v", err)
	}
	if rec.Collection != "receipts" || rec.Model != "mirage" {
		t.Fatalf("unexpected record: %+v", rec)
	}

	imgPath, err := GetItemImagePath(home, userID, "receipts", rec.ID)
	if err != nil {
		t.Fatalf("GetItemImagePath failed: %v", err)
	}
	if _, err := os.Stat(imgPath); err != nil {
		t.Fatalf("saved image missing at %s: %v", imgPath, err)
	}

	renamed, err := RenameCollection(home, userID, "receipts", "invoices")
	if err != nil || renamed.Name != "invoices" || renamed.ItemCount != 1 {
		t.Fatalf("RenameCollection failed: renamed=%+v err=%v", renamed, err)
	}

	items, err := ListItems(home, userID, "invoices")
	if err != nil || len(items) != 1 || items[0].ID != rec.ID {
		t.Fatalf("ListItems mismatch: items=%v err=%v", items, err)
	}

	if err := DeleteItem(home, userID, "invoices", rec.ID); err != nil {
		t.Fatalf("DeleteItem failed: %v", err)
	}
	if err := DeleteCollection(home, userID, "invoices"); err != nil {
		t.Fatalf("DeleteCollection failed: %v", err)
	}
}

func TestAnalyzeWithMirageMockServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/describe" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"scene":   "a wooden desk with a mug",
			"objects": []map[string]any{{"name": "mug", "score": 0.91}},
		})
	}))
	defer srv.Close()

	t.Setenv("MIRAGE_API_URL", srv.URL)
	logger := loggerutil.CreateDefaultLogger("20261207-999")
	res, err := AnalyzeImage(context.Background(), "mirage", "en", "u1", []byte("imgdata"), logger)
	if err != nil {
		t.Fatalf("AnalyzeImage failed: %v", err)
	}
	m, ok := res.(map[string]any)
	if !ok || m["scene"] != "a wooden desk with a mug" {
		t.Fatalf("unexpected mirage response: %#v", res)
	}
}

func TestFetchImageURLRejectsHTMLAndResolvesImgURL(t *testing.T) {
	pngHeader := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/html":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html><body>not an image</body></html>"))
		case "/share":
			http.Redirect(w, r, srv.URL+"/imgres?imgurl="+srv.URL+"/pic.png", http.StatusFound)
		case "/imgres":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html>google imgres</html>"))
		case "/pic.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngHeader)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	if _, _, err := FetchImageURL(context.Background(), srv.URL+"/html"); err == nil {
		t.Fatalf("expected error for HTML response")
	}

	data, ext, err := FetchImageURL(context.Background(), srv.URL+"/share")
	if err != nil {
		t.Fatalf("expected /share -> imgurl to succeed, got: %v", err)
	}
	if ext != ".png" || len(data) != len(pngHeader) {
		t.Fatalf("unexpected result: ext=%q len=%d", ext, len(data))
	}
}

package cloudfiles

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func publishDriver(t *testing.T, dir string, files map[string]string, sig string) {
	t.Helper()
	sums := ""
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		h := sha256.Sum256([]byte(content))
		sums += hex.EncodeToString(h[:]) + "  " + name + "\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(sums), 0o644); err != nil {
		t.Fatal(err)
	}
	if sig != "" {
		if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS.sig"), []byte(sig+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDriverReleases(t *testing.T) {
	ss := newSyncServer(t)
	anon := &syncClient{t: t, base: ss.srv.URL + "/api/v1/sync"}

	// Not published: no driver_dir.
	r := anon.do("GET", "/driver/releases", nil, nil)
	var rel DriverReleases
	if err := json.Unmarshal(r.body, &rel); err != nil || r.status != http.StatusOK || rel.Published || rel.Files == nil || len(rel.Files) != 0 {
		t.Fatalf("unpublished: %d %s", r.status, r.body)
	}
	if r := anon.do("GET", "/driver/files/SHA256SUMS", nil, nil); r.status != http.StatusNotFound {
		t.Fatalf("file while unpublished: %d", r.status)
	}

	dir := t.TempDir()
	base := ss.s.Settings
	ss.s.Settings = func() Settings { s := base(); s.Files.DriverDir = dir; return s }
	publishDriver(t, dir, map[string]string{
		"semos-sync-0.1.0-linux-amd64":       "old linux",
		"semos-sync-0.2.0-linux-amd64":       "new linux",
		"semos-sync-0.2.0-darwin-arm64":      "new mac",
		"semos-sync-0.2.0-windows-amd64.exe": "new windows",
		"notes.txt":                          "not a release",
	}, "c2lnbmF0dXJl")
	if err := os.WriteFile(filepath.Join(dir, "secret.toml"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	r = anon.do("GET", "/driver/releases", nil, nil)
	rel = DriverReleases{}
	if err := json.Unmarshal(r.body, &rel); err != nil || !rel.Published || len(rel.Files) != 4 {
		t.Fatalf("published: %d %s", r.status, r.body)
	}
	if rel.Files[0].Version != "0.2.0" || rel.Files[3].Version != "0.1.0" || rel.Signature != "c2lnbmF0dXJl" || rel.Sums == "" {
		t.Fatalf("order or signature: %+v", rel)
	}
	for _, f := range rel.Files {
		if f.Size == 0 || len(f.SHA256) != 64 || f.URL != "/api/v1/sync/driver/files/"+f.Name {
			t.Fatalf("file entry: %+v", f)
		}
	}

	r = anon.do("GET", "/driver/files/semos-sync-0.2.0-darwin-arm64", nil, nil)
	if r.status != http.StatusOK || string(r.body) != "new mac" {
		t.Fatalf("download: %d %q", r.status, r.body)
	}
	for _, name := range []string{"SHA256SUMS", "SHA256SUMS.sig"} {
		if r := anon.do("GET", "/driver/files/"+name, nil, nil); r.status != http.StatusOK {
			t.Fatalf("%s: %d", name, r.status)
		}
	}
	r = anon.do("GET", "/driver/latest/linux-amd64", nil, nil)
	if r.status != http.StatusOK || string(r.body) != "new linux" || r.header.Get("X-Semos-Sync-File") != "semos-sync-0.2.0-linux-amd64" {
		t.Fatalf("latest linux: %d %q %q", r.status, r.body, r.header.Get("X-Semos-Sync-File"))
	}
	if r := anon.do("GET", "/driver/latest/windows-amd64", nil, nil); r.status != http.StatusOK || string(r.body) != "new windows" {
		t.Fatalf("latest windows: %d %q", r.status, r.body)
	}
	for _, p := range []string{"linux-arm64", "plan9-amd64", "..%2Fsecret.toml"} {
		if r := anon.do("GET", "/driver/latest/"+p, nil, nil); r.status != http.StatusNotFound {
			t.Fatalf("latest %s: %d", p, r.status)
		}
	}
	for _, name := range []string{"notes.txt", "secret.toml", "..%2Fsecret.toml", "semos-sync-9.9.9-linux-amd64"} {
		if r := anon.do("GET", "/driver/files/"+name, nil, nil); r.status != http.StatusNotFound {
			t.Fatalf("%s must not be served: %d", name, r.status)
		}
	}
}

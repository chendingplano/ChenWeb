package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chendingplano/deepdoc/server/api/cloudfiles/syncrules"
	"github.com/chendingplano/deepdoc/server/syncdriver/client"
)

type nopLog struct{}

func (nopLog) Info(string, ...any) {}
func (nopLog) Warn(string, ...any) {}

// releaseServer serves a signed release folder the way /api/v1/sync/driver does.
func releaseServer(t *testing.T, dir string, tamper func(*client.Releases)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/sync/driver/releases":
			sums, _ := os.ReadFile(filepath.Join(dir, syncrules.SumsFile))
			sig, _ := os.ReadFile(filepath.Join(dir, syncrules.SigFile))
			rel := client.Releases{Published: true, Sums: string(sums), Signature: strings.TrimSpace(string(sig))}
			for name := range syncrules.ParseSums(string(sums)) {
				p, _ := syncrules.ParseReleaseName(name)
				rel.Files = append(rel.Files, client.ReleaseFile{Name: name, Version: p.Version, OS: p.OS, Arch: p.Arch})
			}
			if tamper != nil {
				tamper(&rel)
			}
			_ = json.NewEncoder(w).Encode(rel)
		case strings.HasPrefix(r.URL.Path, "/api/v1/sync/driver/files/"):
			http.ServeFile(w, r, filepath.Join(dir, strings.TrimPrefix(r.URL.Path, "/api/v1/sync/driver/files/")))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

type setup struct {
	pub     ed25519.PublicKey
	release string // the release folder
	exe     string // the "running" binary
}

func newSetup(t *testing.T, newBody string) setup {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	rel, bin := t.TempDir(), t.TempDir()
	name := syncrules.ReleaseName("1.2.0", "linux", "amd64")
	if err := os.WriteFile(filepath.Join(rel, name), []byte(newBody), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Sign(rel, priv); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(bin, "semos-sync")
	if err := os.WriteFile(exe, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	return setup{pub: pub, release: rel, exe: exe}
}

func (s setup) updater(srvURL string, allowHTTP bool) *Updater {
	return &Updater{Source: &client.Client{BaseURL: srvURL}, PublicKey: s.pub, Current: "1.1.0", GOOS: "linux", GOARCH: "amd64",
		Exe: s.exe, Server: srvURL, BuiltIn: srvURL, AllowHTTP: allowHTTP, Log: nopLog{}}
}

func TestValidUpdateIsInstalledAndOldKept(t *testing.T) {
	s := newSetup(t, "new binary")
	u := s.updater(releaseServer(t, s.release, nil).URL, true)
	f, err := u.Check(context.Background())
	if err != nil || f == nil || f.File.Version != "1.2.0" {
		t.Fatalf("check = %+v, %v", f, err)
	}
	busy := 0
	u.Busy = func() bool { busy++; return false }
	if err := u.Install(context.Background(), f); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(s.exe); string(b) != "new binary" {
		t.Fatalf("binary = %q", b)
	}
	if b, _ := os.ReadFile(Previous(s.exe)); string(b) != "old binary" {
		t.Fatalf("previous = %q", b)
	}
	if busy == 0 {
		t.Fatal("did not wait for the transfers to finish")
	}
}

func TestBadSignatureIsRefused(t *testing.T) {
	s := newSetup(t, "new binary")
	srv := releaseServer(t, s.release, func(r *client.Releases) { r.Sums = strings.Replace(r.Sums, "a", "b", 1) })
	_, err := s.updater(srv.URL, true).Check(context.Background())
	var ref Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("want a refusal, got %v", err)
	}
}

func TestBadChecksumIsDiscarded(t *testing.T) {
	s := newSetup(t, "new binary")
	u := s.updater(releaseServer(t, s.release, nil).URL, true)
	f, err := u.Check(context.Background())
	if err != nil || f == nil {
		t.Fatal(err)
	}
	// The file on the server changed after signing.
	if err := os.WriteFile(filepath.Join(s.release, f.File.Name), []byte("evil binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	var ref Refusal
	if err := u.Install(context.Background(), f); !errors.As(err, &ref) {
		t.Fatalf("want a refusal, got %v", err)
	}
	if b, _ := os.ReadFile(s.exe); string(b) != "old binary" {
		t.Fatal("binary was replaced")
	}
}

func TestPlainHTTPIsRefusedUnlessTestBuild(t *testing.T) {
	s := newSetup(t, "new binary")
	srv := releaseServer(t, s.release, nil)
	var ref Refusal
	if _, err := s.updater(srv.URL, false).Check(context.Background()); !errors.As(err, &ref) {
		t.Fatalf("plain http accepted: %v", err)
	}
	u := s.updater(srv.URL, true)
	u.BuiltIn = "http://other.example"
	if _, err := u.Check(context.Background()); !errors.As(err, &ref) {
		t.Fatalf("plain http accepted from an address that is not built in: %v", err)
	}
}

func TestNoUpdateWhenCurrentOrSkipped(t *testing.T) {
	s := newSetup(t, "new binary")
	u := s.updater(releaseServer(t, s.release, nil).URL, true)
	u.Current = "1.2.0"
	if f, err := u.Check(context.Background()); err != nil || f != nil {
		t.Fatalf("same version offered: %+v %v", f, err)
	}
	u.Current, u.Skip = "1.1.0", "1.2.0"
	if f, err := u.Check(context.Background()); err != nil || f != nil {
		t.Fatalf("skipped version offered: %+v %v", f, err)
	}
}

func TestRollbackAfterThreeQuickExits(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "semos-sync")
	_ = os.WriteFile(exe, []byte("bad new"), 0o755)
	_ = os.WriteFile(Previous(exe), []byte("good old"), 0o755)
	g := StartGuard{Dir: dir, Exe: exe, Version: "1.2.0"}
	for i := 0; i < 3; i++ {
		if err := g.Begin(); err != nil {
			t.Fatalf("start %d: %v", i+1, err)
		}
	}
	if err := g.Begin(); !errors.Is(err, ErrRolledBack) {
		t.Fatalf("want a rollback, got %v", err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "good old" {
		t.Fatalf("binary = %q", b)
	}
	// A version that runs long enough is never rolled back.
	g2 := StartGuard{Dir: dir, Exe: exe, Version: "1.1.0"}
	for i := 0; i < 5; i++ {
		if err := g2.Begin(); err != nil {
			t.Fatal(err)
		}
		g2.Confirm()
	}
}

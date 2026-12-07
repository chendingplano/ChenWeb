// Package update keeps the Cloud File driver up to date (openspec cloud-file-driver, design 20):
// it asks the server for releases, checks the Ed25519 signature of SHA256SUMS against the public
// key built into the driver and the file's sha256 against SHA256SUMS, waits until nothing is being
// transferred, keeps the old binary as semos-sync.previous and swaps the new one in. StartGuard
// puts the previous binary back after three starts that end within two minutes.
package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chendingplano/deepdoc/server/api/cloudfiles/syncrules"
	"github.com/chendingplano/deepdoc/server/syncdriver/client"
)

// releaseKeyHex is the public half of the release key (task 7.2). The private half stays on the
// build machine in ~/.config/semos-sync-release/ and is never committed or put on a server.
//
//go:embed release_key.pub
var releaseKeyHex string

// Source is where releases come from: the server's /api/v1/sync/driver routes.
type Source interface {
	Releases(ctx context.Context) (*client.Releases, error)
	ReleaseFile(ctx context.Context, name string) (io.ReadCloser, error)
}

// Logger is the part of the shared logger the updater uses.
type Logger interface {
	Info(message string, args ...any)
	Warn(message string, args ...any)
}

// Updater checks for and installs newer releases of the running binary.
type Updater struct {
	Source    Source
	PublicKey ed25519.PublicKey // nil: the built-in key
	Current   string            // the running version
	GOOS      string
	GOARCH    string
	Exe       string // the running binary
	Server    string // the address in use
	BuiltIn   string // the address built into this binary
	AllowHTTP bool   // a build for the LAN test server
	Skip      string // a version that failed before
	Busy      func() bool
	Log       Logger
}

// Refusal is an update that must not be installed; the driver records a notice.
type Refusal struct{ Msg string }

func (r Refusal) Error() string { return r.Msg }

func (u *Updater) publicKey() (ed25519.PublicKey, error) {
	if u.PublicKey != nil {
		return u.PublicKey, nil
	}
	b, err := hex.DecodeString(strings.TrimSpace(releaseKeyHex))
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, Refusal{"this build has no release key, so it cannot check updates (MID-20261207-74)"}
	}
	return ed25519.PublicKey(b), nil
}

// transportOK refuses updates over plain http, except from the built-in address of a build made
// for the LAN test server.
func (u *Updater) transportOK() error {
	s, err := url.Parse(u.Server)
	if err != nil {
		return Refusal{"the server address is not valid (MID-20261207-84)"}
	}
	if s.Scheme == "https" || (s.Scheme == "http" && u.AllowHTTP && strings.TrimRight(u.Server, "/") == strings.TrimRight(u.BuiltIn, "/")) {
		return nil
	}
	return Refusal{"updates come only over https (MID-20261207-89)"}
}

// Found is a newer release and the signed checksums it was checked against.
type Found struct {
	File client.ReleaseFile
	Sum  string
}

// Check returns a newer release for this system, or nil when this is the newest.
func (u *Updater) Check(ctx context.Context) (*Found, error) {
	if err := u.transportOK(); err != nil {
		return nil, err
	}
	pub, err := u.publicKey()
	if err != nil {
		return nil, err
	}
	rel, err := u.Source.Releases(ctx)
	if err != nil {
		return nil, err
	}
	if !rel.Published || len(rel.Files) == 0 {
		return nil, nil
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rel.Signature))
	if err != nil || !ed25519.Verify(pub, []byte(rel.Sums), sig) {
		return nil, Refusal{"the release list's signature is not valid; nothing was installed (MID-20261207-16)"}
	}
	sums := syncrules.ParseSums(rel.Sums)
	var best *client.ReleaseFile
	for i := range rel.Files {
		f := &rel.Files[i]
		if f.OS != u.GOOS || f.Arch != u.GOARCH || f.Version == u.Skip || syncrules.CompareVersions(f.Version, u.Current) <= 0 {
			continue
		}
		if best == nil || syncrules.CompareVersions(f.Version, best.Version) > 0 {
			best = f
		}
	}
	if best == nil {
		return nil, nil
	}
	sum, ok := sums[best.Name]
	if !ok {
		return nil, Refusal{fmt.Sprintf("%s is not in the signed SHA256SUMS; nothing was installed (MID-20261207-34)", best.Name)}
	}
	return &Found{File: *best, Sum: sum}, nil
}

// Previous is where the old binary is kept: semos-sync.previous (semos-sync.previous.exe).
func Previous(exe string) string {
	ext := filepath.Ext(exe)
	if ext != ".exe" {
		ext = ""
	}
	return strings.TrimSuffix(exe, ext) + ".previous" + ext
}

// Install downloads a release next to the binary, checks its sha256, waits until nothing is being
// transferred and swaps it in. The caller restarts the driver afterwards.
func (u *Updater) Install(ctx context.Context, f *Found) error {
	dir := filepath.Dir(u.Exe)
	tmp := filepath.Join(dir, ".semos-sync.download")
	body, err := u.Source.ReleaseFile(ctx, f.File.Name)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		body.Close()
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, h), body)
	body.Close()
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != f.Sum {
		_ = os.Remove(tmp)
		return Refusal{fmt.Sprintf("the download of %s does not match SHA256SUMS; it was discarded (MID-20261207-74)", f.File.Name)}
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	for u.Busy != nil && u.Busy() {
		select {
		case <-ctx.Done():
			_ = os.Remove(tmp)
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	prev := Previous(u.Exe)
	_ = os.Remove(prev)
	if err := os.Rename(u.Exe, prev); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, u.Exe); err != nil {
		_ = os.Rename(prev, u.Exe)
		return err
	}
	u.Log.Info("update installed", "from", u.Current, "to", f.File.Version, "loc", "MID-20261207-97")
	return nil
}

// StartGuard counts starts that end within two minutes and rolls back a version that keeps
// failing.
type StartGuard struct {
	Dir     string // the config folder
	Exe     string
	Version string
}

type startRecord struct {
	Version string `json:"version"`
	Quick   int    `json:"quick"` // starts not yet confirmed by two minutes of running
}

func (g StartGuard) file() string { return filepath.Join(g.Dir, "starts.json") }

func (g StartGuard) load() startRecord {
	var r startRecord
	if b, err := os.ReadFile(g.file()); err == nil {
		_ = json.Unmarshal(b, &r)
	}
	return r
}

func (g StartGuard) save(r startRecord) {
	b, _ := json.Marshal(r)
	_ = os.WriteFile(g.file(), b, 0o600)
}

// ErrRolledBack means the previous binary was put back; the caller records the failed version as
// skipped and starts the restored binary.
var ErrRolledBack = errors.New("the update failed three times and was rolled back (MID-20261207-31)")

// Begin records a start. After three quick exits of this version it puts the previous binary back
// and returns ErrRolledBack.
func (g StartGuard) Begin() error {
	r := g.load()
	if r.Version == g.Version && r.Quick >= 3 {
		prev := Previous(g.Exe)
		if _, err := os.Stat(prev); err == nil {
			failed := g.Exe + ".failed"
			_ = os.Remove(failed)
			if err := os.Rename(g.Exe, failed); err != nil {
				return err
			}
			if err := os.Rename(prev, g.Exe); err != nil {
				_ = os.Rename(failed, g.Exe)
				return err
			}
			g.save(startRecord{})
			return ErrRolledBack
		}
	}
	if r.Version != g.Version {
		r = startRecord{Version: g.Version}
	}
	r.Quick++
	g.save(r)
	return nil
}

// Confirm records that this version ran long enough.
func (g StartGuard) Confirm() { g.save(startRecord{Version: g.Version}) }

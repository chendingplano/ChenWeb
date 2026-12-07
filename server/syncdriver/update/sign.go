package update

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/chendingplano/deepdoc/server/api/cloudfiles/syncrules"
)

// KeyDir is where the build machine keeps the release key: outside every repository.
func KeyDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "semos-sync-release"), nil
}

// Keygen makes the release key pair in dir unless it exists, and returns the public key in hex.
// The private key file (release.key, mode 0600) must never be committed or copied to a server.
func Keygen(dir string) (string, error) {
	p := filepath.Join(dir, "release.key")
	if priv, err := LoadPrivate(dir); err == nil {
		return hex.EncodeToString(priv.Public().(ed25519.PublicKey)), nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(p, []byte(hex.EncodeToString(priv.Seed())+"\n"), 0o600); err != nil {
		return "", err
	}
	return hex.EncodeToString(pub), nil
}

// LoadPrivate reads the release key from dir.
func LoadPrivate(dir string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(filepath.Join(dir, "release.key"))
	if err != nil {
		return nil, err
	}
	seed, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("release.key is not a valid key (MID-20261207-60)")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// Sign writes SHA256SUMS for the release files in dir and SHA256SUMS.sig (base64 Ed25519).
func Sign(dir string, priv ed25519.PrivateKey) ([]string, error) {
	list, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, d := range list {
		if _, ok := syncrules.ParseReleaseName(d.Name()); ok && d.Type().IsRegular() {
			names = append(names, d.Name())
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("no release files in %s (MID-20261207-78)", dir)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		f, err := os.Open(filepath.Join(dir, n))
		if err != nil {
			return nil, err
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&b, "%s  %s\n", hex.EncodeToString(h.Sum(nil)), n)
	}
	sums := b.String()
	if err := os.WriteFile(filepath.Join(dir, syncrules.SumsFile), []byte(sums), 0o644); err != nil {
		return nil, err
	}
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(sums)))
	return names, os.WriteFile(filepath.Join(dir, syncrules.SigFile), []byte(sig+"\n"), 0o644)
}

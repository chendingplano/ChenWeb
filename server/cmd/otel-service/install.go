package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

const collectorVersion = "0.153.0"

// Pinned official release archive SHA-256 digests for supported platforms.
var checksums = map[string]string{
	"darwin_arm64": "3371b4100c56f853e236b8efa4a134516c5ac09183a07e397a2265f4ab61d63f",
	"darwin_amd64": "b7f5a5c1082b5cc70d9f205d77d36e35b60c45ae06f4f1be39de660f066bd118",
	"linux_amd64":  "f7be4acf2c04058875073afc2e74ef885a66ef4fac8a4bfc93faa7235cb1c174",
	"linux_arm64":  "df0f98422428ad90021faef09a07bd685102f112483278ad8555383307117020",
}

func binaryPath(home string) string {
	return filepath.Join(home, ".local", "opt", "otelcol-contrib", collectorVersion, "otelcol-contrib")
}

func install(home string) error {
	target := binaryPath(home)
	if st, err := os.Stat(target); err == nil && st.Mode()&0111 != 0 {
		return nil
	}
	platform := runtime.GOOS + "_" + runtime.GOARCH
	expected, ok := checksums[platform]
	if !ok {
		return fmt.Errorf("unsupported collector platform (MID-20261211-40)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	url := "https://github.com/open-telemetry/opentelemetry-collector-releases/releases/download/v" + collectorVersion + "/otelcol-contrib_" + collectorVersion + "_" + platform + ".tar.gz"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("collector download failed: %w (MID-20261211-51)", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("collector download returned HTTP %d (MID-20261211-55)", resp.StatusCode)
	}
	archive, err := os.CreateTemp("", "otelcol-*.tar.gz")
	if err != nil {
		return err
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	hash := sha256.New()
	if _, err = io.Copy(io.MultiWriter(archive, hash), resp.Body); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != expected {
		return fmt.Errorf("collector archive checksum mismatch (MID-20261211-68)")
	}
	if _, err = archive.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return extractBinary(archive, target)
}

// Extract only the expected regular executable; archive paths and links are never followed.
func extractBinary(archive io.Reader, target string) error {
	gz, err := gzip.NewReader(archive)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if h.Name != "otelcol-contrib" && h.Name != "./otelcol-contrib" {
			continue
		}
		if h.Typeflag != tar.TypeReg {
			return fmt.Errorf("collector executable is not a regular archive member (MID-20261211-96)")
		}
		if err = os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		out, err := os.CreateTemp(filepath.Dir(target), ".otelcol-*")
		if err != nil {
			return err
		}
		defer os.Remove(out.Name())
		_, copyErr := io.Copy(out, tr)
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if err = os.Chmod(out.Name(), 0755); err != nil {
			return err
		}
		return os.Rename(out.Name(), target)
	}
	return fmt.Errorf("collector executable missing from archive (MID-20261211-19)")
}

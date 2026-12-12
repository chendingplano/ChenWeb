package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServiceDefinitionsUseNativeMiseAndContainNoCredentials(t *testing.T) {
	for _, platform := range []string{"darwin", "linux"} {
		path, body, err := serviceFile(platform, "/home/test", "/work/app & space", "/bin/mise", "/state/logs")
		if err != nil || path == "" || !strings.Contains(body, "obs-run") {
			t.Fatalf("%s: %v", platform, err)
		}
		if strings.Contains(body, "docker") || strings.Contains(body, "CLICKHOUSE_PASSWORD") {
			t.Fatal("service definition contains container or secret configuration")
		}
		if platform == "darwin" && !strings.Contains(body, "/work/app &amp; space") {
			t.Fatal("XML path not escaped")
		}
		if platform == "linux" && (!strings.Contains(body, `WorkingDirectory="/work/app & space"`) || !strings.Contains(body, "WantedBy=default.target")) {
			t.Fatal("invalid systemd service")
		}
	}
	if _, _, err := serviceFile("windows", "", "", "", ""); err == nil {
		t.Fatal("unsupported platform accepted")
	}
	if _, _, err := serviceFile("linux", "", "/bad\npath", "", ""); err == nil {
		t.Fatal("multiline unit path accepted")
	}
}

func archiveFor(t *testing.T, name string, kind byte, body string) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	h := &tar.Header{Name: name, Typeflag: kind, Mode: 0755}
	if kind == tar.TypeReg {
		h.Size = int64(len(body))
	} else {
		h.Linkname = "/outside"
	}
	if err := tw.WriteHeader(h); err != nil {
		t.Fatal(err)
	}
	if kind == tar.TypeReg {
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return &b
}

func TestExtractOnlyExpectedRegularBinary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bin", "otelcol-contrib")
	if err := extractBinary(archiveFor(t, "otelcol-contrib", tar.TypeReg, "binary"), path); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	info, _ := os.Stat(path)
	if string(data) != "binary" || info.Mode().Perm() != 0755 {
		t.Fatal("binary not installed executable")
	}
	for _, a := range []*bytes.Buffer{archiveFor(t, "../../outside", tar.TypeReg, "bad"), archiveFor(t, "otelcol-contrib", tar.TypeSymlink, "")} {
		if err := extractBinary(a, path); err == nil {
			t.Fatal("unsafe archive accepted")
		}
		data, _ = os.ReadFile(path)
		if string(data) != "binary" {
			t.Fatal("existing executable corrupted")
		}
	}
}

func TestPrepareRunUsesConfiguredLogPathAndKeepsCheckpointDirectory(t *testing.T) {
	home := t.TempDir()
	for k, v := range map[string]string{"CLICKHOUSE_HOST": "database.test", "CLICKHOUSE_USERNAME": "test", "CLICKHOUSE_PASSWORD": "test", "CLICKHOUSE_NATIVE_PORT": "", "OTEL_COLLECTOR_STATE_DIR": "", "OTEL_LOG_FILE": "", "GO_BACKEND_LOG_DIR": filepath.Join(home, "backend")} {
		t.Setenv(k, v)
	}
	if err := prepareRun(home); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("OTEL_LOG_FILE") != filepath.Join(home, "backend", "app.log") || os.Getenv("CLICKHOUSE_NATIVE_PORT") != "9000" {
		t.Fatal("wrong defaults")
	}
	checkpoint := filepath.Join(stateDir(home), "checkpoints", "cursor")
	if err := os.WriteFile(checkpoint, []byte("saved"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepareRun(home); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(checkpoint); err != nil || string(data) != "saved" {
		t.Fatal("checkpoint lost on restart")
	}
	t.Setenv("CLICKHOUSE_PASSWORD", "")
	if err := prepareRun(home); err == nil {
		t.Fatal("missing credentials accepted")
	}
}

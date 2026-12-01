package processhealth

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRestartLogReadableByApplicationUser(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restarts.jsonl")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := AppendRestarts(path, []RestartRecord{{At: time.Now(), Service: "example"}}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0004 == 0 {
		t.Fatalf("restart log permissions %04o do not permit the application user to read it", info.Mode().Perm())
	}
}

package localfs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Trash moves a file or folder to the computer's trash. When the system's trash cannot take it
// (no trash, another disk), it goes to fallbackDir instead. Nothing is ever erased.
func Trash(path, fallbackDir string) (string, error) {
	if dest, err := systemTrash(path); err == nil {
		return dest, nil
	}
	return moveToFolder(path, fallbackDir)
}

// moveToFolder moves path into dir under a name that is not taken yet.
func moveToFolder(path, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	dest := uniqueName(dir, filepath.Base(path))
	if err := os.Rename(path, dest); err != nil {
		return "", fmt.Errorf("move to %s: %w", dir, err)
	}
	return dest, nil
}

// uniqueName returns dir/name, or dir/<stem> <timestamp>[-n]<ext> when that is taken.
func uniqueName(dir, name string) string {
	dest := filepath.Join(dir, name)
	if _, err := os.Lstat(dest); os.IsNotExist(err) {
		return dest
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	stamp := time.Now().Format("20060102-150405")
	for i := 0; ; i++ {
		n := stem + " " + stamp + ext
		if i > 0 {
			n = fmt.Sprintf("%s %s-%d%s", stem, stamp, i, ext)
		}
		dest = filepath.Join(dir, n)
		if _, err := os.Lstat(dest); os.IsNotExist(err) {
			return dest
		}
	}
}

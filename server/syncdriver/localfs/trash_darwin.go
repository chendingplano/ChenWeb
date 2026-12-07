package localfs

import (
	"os"
	"path/filepath"
)

// systemTrash moves path to ~/.Trash, as Finder does for files on the start-up disk.
func systemTrash(path string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".Trash")
	if _, err := os.Stat(dir); err != nil {
		return "", err
	}
	dest := uniqueName(dir, filepath.Base(path))
	return dest, os.Rename(path, dest)
}

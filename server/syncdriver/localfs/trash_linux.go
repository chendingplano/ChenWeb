package localfs

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// systemTrash moves path to the freedesktop.org trash in the user's data folder
// ($XDG_DATA_HOME/Trash, usually ~/.local/share/Trash), with the .trashinfo file that file
// managers read to restore it. A path on another disk fails here and goes to the fallback.
func systemTrash(path string) (string, error) {
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		data = filepath.Join(home, ".local", "share")
	}
	files, info := filepath.Join(data, "Trash", "files"), filepath.Join(data, "Trash", "info")
	if err := os.MkdirAll(files, 0o700); err != nil {
		return "", err
	}
	if err := os.MkdirAll(info, 0o700); err != nil {
		return "", err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	dest := uniqueName(files, filepath.Base(path))
	name := filepath.Base(dest)
	escaped := (&url.URL{Path: abs}).EscapedPath()
	entry := "[Trash Info]\nPath=" + strings.ReplaceAll(escaped, "%2F", "/") + "\nDeletionDate=" + time.Now().Format("2006-01-02T15:04:05") + "\n"
	infoPath := filepath.Join(info, name+".trashinfo")
	if err := os.WriteFile(infoPath, []byte(entry), 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(path, dest); err != nil {
		os.Remove(infoPath)
		return "", err
	}
	return dest, nil
}

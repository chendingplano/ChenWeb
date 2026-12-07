// Package localfs holds what the Cloud File driver does with the computer's own files: the
// fingerprint of a file, read-only marks, moving files to the trash, and watching the SemOS
// folder for changes (openspec cloud-file-driver).
package localfs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"runtime"
)

// Fingerprint returns a file's fingerprint (lowercase hex sha256), size and modified time in
// nanoseconds.
func Fingerprint(path string) (fp string, size, mtimeNS int64, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", 0, 0, err
	}
	if !info.Mode().IsRegular() {
		return "", 0, 0, errors.New("not a regular file")
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", 0, 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), info.Size(), info.ModTime().UnixNano(), nil
}

// SetReadOnly removes or gives back the owner's write permission on a file. On Windows it sets
// or clears the read-only attribute, which os.Chmod maps to.
func SetReadOnly(path string, readOnly bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	mode := info.Mode().Perm()
	if readOnly {
		mode &^= 0o222
	} else {
		mode |= 0o200
	}
	if mode == info.Mode().Perm() {
		return nil
	}
	return os.Chmod(path, mode)
}

// IsReadOnly reports whether the owner may not write a file.
func IsReadOnly(info fs.FileInfo) bool { return info.Mode().Perm()&0o200 == 0 }

// MakeWritable gives back write permission before the driver replaces a file; on Windows a
// read-only file cannot be replaced at all.
func MakeWritable(path string) {
	if runtime.GOOS == "windows" {
		_ = SetReadOnly(path, false)
	}
}

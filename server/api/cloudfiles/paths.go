package cloudfiles

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// CleanRelPath checks a path sent by the browser and returns it cleaned: relative,
// '/'-separated, without a trailing '/', and "" for the top. It refuses '..', absolute paths,
// empty components and components that start with a dot.
func CleanRelPath(p string) (string, *apiError) {
	p = strings.TrimSuffix(strings.ReplaceAll(p, "\\", "/"), "/")
	if p == "" {
		return "", nil
	}
	if strings.HasPrefix(p, "/") {
		return "", badRequest("path_invalid", "The path must be relative", "MID-20261130-21")
	}
	for _, part := range strings.Split(p, "/") {
		switch {
		case part == "":
			return "", badRequest("path_invalid", "The path has an empty part", "MID-20261130-26")
		case part == "." || part == "..":
			return "", badRequest("path_invalid", "The path must not contain . or ..", "MID-20261130-28")
		case strings.HasPrefix(part, "."):
			return "", badRequest("path_hidden", "Hidden items cannot be used", "MID-20261130-30")
		case strings.ContainsRune(part, 0):
			return "", badRequest("path_invalid", "The path has a character that is not allowed", "MID-20261130-32")
		}
	}
	return p, nil
}

// joinRel joins a folder path and a name in the '/'-separated relative form.
func joinRel(dir, name string) string {
	if dir == "" {
		return name
	}
	if name == "" {
		return dir
	}
	return dir + "/" + name
}

// parentRel returns the folder part of a relative path ("" at the top).
func parentRel(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[:i]
	}
	return ""
}

// baseRel returns the last part of a relative path.
func baseRel(p string) string { return path.Base("/" + p) }

// isWithin reports whether rel equals dir or lies below it ("" is the top and holds all).
func isWithin(rel, dir string) bool {
	return dir == "" || rel == dir || strings.HasPrefix(rel, dir+"/")
}

// hiddenName reports whether a name is never listed or served: dot names and hide patterns.
func hiddenName(name string, hide []string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	for _, pattern := range hide {
		if ok, _ := path.Match(pattern, name); ok {
			return true
		}
	}
	return false
}

// hiddenPath reports whether any part of a relative path is hidden.
func hiddenPath(rel string, hide []string) bool {
	if rel == "" {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if hiddenName(part, hide) {
			return true
		}
	}
	return false
}

// diskPath joins a base folder and a cleaned relative path.
func diskPath(base, rel string) string {
	if rel == "" {
		return base
	}
	return filepath.Join(base, filepath.FromSlash(rel))
}

// contained checks that disk, after following links, stays inside base. A path that does not
// exist yet is checked through its nearest existing parent.
func contained(base, disk string) *apiError {
	realBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		return fail(500, "root_missing", "The folder of this file root cannot be read", "MID-20261130-04")
	}
	probe := disk
	for {
		real, err := filepath.EvalSymlinks(probe)
		if err == nil {
			rel, relErr := filepath.Rel(realBase, real)
			if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
				return fail(403, "path_outside", "The path leads outside its folder", "MID-20261130-12")
			}
			return nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fail(500, "path_unreadable", "The path cannot be read", "MID-20261130-17")
		}
		parent := filepath.Dir(probe)
		if parent == probe || len(parent) < len(base) {
			return fail(403, "path_outside", "The path leads outside its folder", "MID-20261130-21")
		}
		probe = parent
	}
}

// statItem returns whether a path exists and is a folder.
func statItem(disk string) (exists, isDir bool, info os.FileInfo) {
	info, err := os.Stat(disk)
	if err != nil {
		return false, false, nil
	}
	return true, info.IsDir(), info
}

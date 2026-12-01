package cloudfiles

import (
	"sort"
	"strings"
	"time"

	"github.com/chendingplano/deepdoc/server/api/pageconfighandler"
)

// Level is an access level. Higher values allow more.
type Level int

const (
	LevelNone Level = iota
	LevelView
	LevelEdit
	LevelOwn
)

func (l Level) String() string {
	switch l {
	case LevelView:
		return "view"
	case LevelEdit:
		return "edit"
	case LevelOwn:
		return "own"
	}
	return "none"
}

// ParseLevel turns a stored level name into a Level.
func ParseLevel(s string) Level {
	switch s {
	case "view":
		return LevelView
	case "edit":
		return LevelEdit
	case "own":
		return LevelOwn
	}
	return LevelNone
}

// Grant is one row of kb.file_access_controls. Path is relative to the root's folder.
type Grant struct {
	ID                int64     `json:"id"`
	RootID            int64     `json:"root_id"`
	Path              string    `json:"path"`
	PrincipalType     string    `json:"principal_type"`
	Principal         string    `json:"principal"`
	AccessLevel       string    `json:"access_level"`
	IncludeSubfolders bool      `json:"include_subfolders"`
	CreatedBy         string    `json:"created_by"`
	CreatedAt         time.Time `json:"created_at"`
}

// Caller is the signed-in user a request acts for.
type Caller struct {
	UserID     string
	Roles      []string
	ValidRoles []string
	// Admin may manage file roots. It gives no access to files.
	Admin bool
}

// holds reports whether a grant's principal is this caller.
func (c Caller) holds(g Grant) bool {
	switch g.PrincipalType {
	case "user":
		return g.Principal != "" && g.Principal == c.UserID
	case "role":
		return pageconfighandler.RoleAllowed([]string{g.Principal}, c.Roles, c.ValidRoles)
	}
	return false
}

// covers reports whether a grant covers a path: the folder or file itself, the files directly
// in a granted folder, and with IncludeSubfolders everything below it.
func covers(g Grant, rel string, isDir bool) bool {
	if rel == g.Path {
		return true
	}
	if !isDir && parentRel(rel) == g.Path {
		return true
	}
	return g.IncludeSubfolders && isWithin(rel, g.Path)
}

// LevelFor returns the caller's level on a path in a shared root, from that root's grants.
func LevelFor(c Caller, grants []Grant, rel string, isDir bool) Level {
	best := LevelNone
	for _, g := range grants {
		if c.holds(g) && covers(g, rel, isDir) {
			if l := ParseLevel(g.AccessLevel); l > best {
				best = l
			}
		}
	}
	return best
}

// recursiveLevel returns the caller's level on a folder and everything below it: only grants
// that include subfolders count. Deleting or renaming a shared folder needs edit at this level,
// so nobody removes content they cannot see.
func recursiveLevel(c Caller, grants []Grant, rel string) Level {
	best := LevelNone
	for _, g := range grants {
		if c.holds(g) && g.IncludeSubfolders && isWithin(rel, g.Path) {
			if l := ParseLevel(g.AccessLevel); l > best {
				best = l
			}
		}
	}
	return best
}

// compileLimit returns the topmost folder whose grant to the caller includes subfolders and
// holds rel, and whether there is one. Typst may read files only inside it.
func compileLimit(c Caller, grants []Grant, rel string) (string, bool) {
	limit, found := "", false
	for _, g := range grants {
		if c.holds(g) && g.IncludeSubfolders && isWithin(rel, g.Path) && g.Path != rel {
			if !found || len(g.Path) < len(limit) {
				limit, found = g.Path, true
			}
		}
	}
	return limit, found
}

// Entry is one item of the Shared Files top level.
type Entry struct {
	RootID   int64  `json:"root_id"`
	RootName string `json:"root_name"`
	Path     string `json:"path"`
	Name     string `json:"name"`
	Level    string `json:"level"`
}

// TopEntries returns the shared folders and files to list at the Shared Files top level: each
// path the caller holds a grant on, unless another of the caller's grants already covers it.
// grants may span several roots; isDir tells whether a granted path is a folder.
func TopEntries(c Caller, grants []Grant, rootNames map[int64]string, isDir func(root int64, rel string) bool) []Entry {
	type key struct {
		root int64
		path string
	}
	held := map[key]Level{}
	mine := []Grant{}
	for _, g := range grants {
		if !c.holds(g) {
			continue
		}
		mine = append(mine, g)
		k := key{g.RootID, g.Path}
		if l := ParseLevel(g.AccessLevel); l > held[k] {
			held[k] = l
		}
	}
	entries := []Entry{}
	for k, level := range held {
		coveredByOther := false
		dir := isDir(k.root, k.path)
		for _, g := range mine {
			if g.RootID == k.root && g.Path != k.path && covers(g, k.path, dir) {
				coveredByOther = true
				break
			}
		}
		if coveredByOther {
			continue
		}
		name := baseRel(k.path)
		if k.path == "" {
			name = rootNames[k.root]
		}
		entries = append(entries, Entry{RootID: k.root, RootName: rootNames[k.root], Path: k.path, Name: name, Level: level.String()})
	}
	sort.Slice(entries, func(i, j int) bool {
		if a, b := strings.ToLower(entries[i].Name), strings.ToLower(entries[j].Name); a != b {
			return a < b
		}
		return entries[i].RootID < entries[j].RootID
	})
	return entries
}

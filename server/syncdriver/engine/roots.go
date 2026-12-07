package engine

import (
	"context"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/chendingplano/deepdoc/server/api/cloudfiles/syncrules"
	"github.com/chendingplano/deepdoc/server/syncdriver/client"
	"github.com/chendingplano/deepdoc/server/syncdriver/state"
)

// Root is one synced place: cloud_files/ for Cloud Files, or shared_files/<name>/ for a synced
// shared folder. Base is the folder's path in its server root ("" for Cloud Files).
type Root struct {
	Local    string // slash-separated, relative to the SemOS folder
	Space    string
	RootID   int64
	Base     string
	ReadOnly bool
	Name     string
}

// rootsFrom builds the synced places from the user's shared folders. Two shared folders with the
// same name are told apart by their root's name.
func rootsFrom(shared []client.SharedFolder) []Root {
	out := []Root{{Local: "cloud_files", Space: client.SpaceCloud, Name: "Cloud Files"}}
	used := map[string]bool{}
	list := append([]client.SharedFolder(nil), shared...)
	sort.Slice(list, func(i, j int) bool {
		if list[i].RootID != list[j].RootID {
			return list[i].RootID < list[j].RootID
		}
		return list[i].Path < list[j].Path
	})
	for _, f := range list {
		if !f.Sync || f.Path == "" {
			continue
		}
		name := f.Name
		if name == "" {
			name = path.Base(f.Path)
		}
		if used[strings.ToLower(name)] {
			name = name + " (" + f.RootName + ")"
		}
		used[strings.ToLower(name)] = true
		out = append(out, Root{Local: "shared_files/" + name, Space: client.SpaceShared, RootID: f.RootID, Base: f.Path,
			ReadOnly: f.ReadOnly, Name: name})
	}
	return out
}

func (r *Root) loc(p string) client.Loc { return client.Loc{Space: r.Space, Root: r.RootID, Path: p} }

func (r *Root) owns(k state.Key) bool {
	if k.Space != r.Space || k.Root != r.RootID {
		return false
	}
	return r.Base == "" || k.Path == r.Base || strings.HasPrefix(k.Path, r.Base+"/")
}

// sub is a key's path below the root's folder ("" for the folder itself).
func (r *Root) sub(k state.Key) string {
	if r.Base == "" {
		return k.Path
	}
	return strings.TrimPrefix(strings.TrimPrefix(k.Path, r.Base), "/")
}

func (r *Root) key(sub string) state.Key {
	p := sub
	if r.Base != "" {
		p = r.Base
		if sub != "" {
			p += "/" + sub
		}
	}
	return state.Key{Space: r.Space, Root: r.RootID, Path: p}
}

// keyFor maps a path in the SemOS folder to its server key. Paths outside the synced places, the
// places' own folders and ignored names are not synced.
func (e *Engine) keyFor(rel string) (state.Key, *Root, bool) {
	rel = strings.Trim(rel, "/")
	for i := range e.roots {
		r := &e.roots[i]
		if !strings.HasPrefix(rel, r.Local+"/") {
			continue
		}
		sub := strings.TrimPrefix(rel, r.Local+"/")
		if sub == "" || syncrules.IgnoredPath(sub, e.settings.Ignore) {
			return state.Key{}, nil, false
		}
		return r.key(sub), r, true
	}
	return state.Key{}, nil, false
}

// relFor maps a server key to its path in the SemOS folder.
func (e *Engine) relFor(k state.Key) (string, *Root, bool) {
	for i := range e.roots {
		r := &e.roots[i]
		if !r.owns(k) {
			continue
		}
		sub := r.sub(k)
		if sub == "" || syncrules.IgnoredPath(sub, e.settings.Ignore) {
			return "", nil, false
		}
		return r.Local + "/" + sub, r, true
	}
	return "", nil, false
}

func (e *Engine) abs(rel string) string { return filepath.Join(e.o.Folder, filepath.FromSlash(rel)) }

// refreshRoots reads the shared folders and rebuilds the synced places.
func (e *Engine) refreshRoots(ctx context.Context) error {
	list, err := e.o.API.SharedFolders(ctx)
	if err != nil {
		return err
	}
	roots := rootsFrom(list)
	e.mu.Lock()
	e.shared, e.roots = list, roots
	e.mu.Unlock()
	return nil
}

// SharedFolders returns the shared folders last read, with their sync choices.
func (e *Engine) SharedFolders() []client.SharedFolder {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]client.SharedFolder(nil), e.shared...)
}

// Roots returns the synced places.
func (e *Engine) Roots() []Root {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Root(nil), e.roots...)
}

// Locate maps a path in the SemOS folder (slash-separated, relative) to its server location.
func (e *Engine) Locate(rel string) (client.Loc, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	k, _, ok := e.keyFor(rel)
	return client.Loc{Space: k.Space, Root: k.Root, Path: k.Path}, ok
}

// LocalPath maps a server location to its path in the SemOS folder.
func (e *Engine) LocalPath(l client.Loc) (string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	rel, _, ok := e.relFor(state.Key{Space: l.Space, Root: l.Root, Path: l.Path})
	return rel, ok
}

// Folder is the SemOS folder.
func (e *Engine) Folder() string { return e.o.Folder }

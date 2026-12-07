package cloudfiles

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// memStore is an in-memory Store for tests.
type memStore struct {
	mu       sync.Mutex
	nextID   int64
	roots    map[int64]Root
	users    map[string]int64
	grants   map[int64]Grant
	drafts   map[string]Draft
	versions map[int64]Version
	trash    map[int64]TrashItem
	spaces   map[int64]Workspace
	now      func() time.Time
}

func newMemStore(now func() time.Time) *memStore {
	return &memStore{roots: map[int64]Root{}, users: map[string]int64{}, grants: map[int64]Grant{}, drafts: map[string]Draft{},
		versions: map[int64]Version{}, trash: map[int64]TrashItem{}, spaces: map[int64]Workspace{}, now: now}
}

func (m *memStore) id() int64 { m.nextID++; return m.nextID }

func draftKey(user string, root int64, path string) string {
	return user + "\x00" + strconv.FormatInt(root, 10) + "\x00" + path
}

func (m *memStore) ListRoots(ctx context.Context) ([]Root, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Root{}
	for _, r := range m.roots {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *memStore) GetRoot(ctx context.Context, id int64) (Root, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.roots[id]
	return r, ok, nil
}

func (m *memStore) CreateRoot(ctx context.Context, r Root, firstOwner string) (Root, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if (r.Kind == "user" || r.Kind == "workspace") && !r.ForNewUsers {
		any := false
		for _, o := range m.roots {
			any = any || o.Kind == r.Kind
		}
		r.ForNewUsers = !any
	}
	if r.ForNewUsers {
		for id, o := range m.roots {
			if o.Kind == r.Kind {
				o.ForNewUsers = false
				m.roots[id] = o
			}
		}
	}
	r.ID = m.id()
	m.roots[r.ID] = r
	if r.Kind == "shared" {
		g := Grant{ID: m.id(), RootID: r.ID, Path: "", PrincipalType: "user", Principal: firstOwner, AccessLevel: "own", IncludeSubfolders: true}
		m.grants[g.ID] = g
	}
	return r, nil
}

func (m *memStore) UpdateRoot(ctx context.Context, r Root) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.roots[r.ID] = r
	return nil
}

func (m *memStore) DeleteRoot(ctx context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.roots, id)
	return nil
}

func (m *memStore) CountRootUsers(ctx context.Context, id int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, r := range m.users {
		if r == id {
			n++
		}
	}
	for _, w := range m.spaces {
		if w.RootID == id {
			n++
		}
	}
	return n, nil
}

func (m *memStore) CloudRoot(ctx context.Context, userID string) (Root, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id, ok := m.users[userID]; ok {
		return m.roots[id], true, nil
	}
	for _, r := range m.roots {
		if r.Kind == "user" && r.ForNewUsers {
			m.users[userID] = r.ID
			return r, true, nil
		}
	}
	return Root{}, false, nil
}

func (m *memStore) GrantsForRoot(ctx context.Context, rootID int64) ([]Grant, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Grant{}
	for _, g := range m.grants {
		if g.RootID == rootID {
			out = append(out, g)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *memStore) GrantsForCaller(ctx context.Context, userID string, roles []string) ([]Grant, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Grant{}
	for _, g := range m.grants {
		match := g.PrincipalType == "user" && g.Principal == userID
		for _, r := range roles {
			match = match || g.PrincipalType == "role" && strings.EqualFold(g.Principal, r)
		}
		if match {
			out = append(out, g)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *memStore) SaveGrant(ctx context.Context, g Grant) (Grant, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, o := range m.grants {
		if o.RootID == g.RootID && o.Path == g.Path && o.PrincipalType == g.PrincipalType && o.Principal == g.Principal {
			o.AccessLevel, o.IncludeSubfolders = g.AccessLevel, g.IncludeSubfolders
			m.grants[id] = o
			return o, nil
		}
	}
	g.ID = m.id()
	m.grants[g.ID] = g
	return g, nil
}

func (m *memStore) GetGrant(ctx context.Context, id int64) (Grant, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.grants[id]
	return g, ok, nil
}

func (m *memStore) DeleteGrant(ctx context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.grants, id)
	return nil
}

func movePath(p, from, to string) (string, bool) {
	if p == from {
		return to, true
	}
	if strings.HasPrefix(p, from+"/") {
		return to + p[len(from):], true
	}
	return p, false
}

func (m *memStore) MovePaths(ctx context.Context, rootID int64, from, to string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, g := range m.grants {
		if p, ok := movePath(g.Path, from, to); ok && g.RootID == rootID {
			g.Path = p
			m.grants[id] = g
		}
	}
	for id, v := range m.versions {
		if p, ok := movePath(v.Path, from, to); ok && v.RootID == rootID {
			v.Path = p
			m.versions[id] = v
		}
	}
	for k, d := range m.drafts {
		if p, ok := movePath(d.Path, from, to); ok && d.RootID == rootID {
			delete(m.drafts, k)
			d.Path = p
			m.drafts[draftKey(d.UserID, d.RootID, d.Path)] = d
		}
	}
	return nil
}

func (m *memStore) GetDraft(ctx context.Context, userID string, rootID int64, path string) (Draft, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.drafts[draftKey(userID, rootID, path)]
	return d, ok, nil
}

func (m *memStore) SaveDraft(ctx context.Context, d Draft) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d.UpdatedAt = m.now()
	m.drafts[draftKey(d.UserID, d.RootID, d.Path)] = d
	return nil
}

func (m *memStore) DeleteDraft(ctx context.Context, userID string, rootID int64, path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.drafts, draftKey(userID, rootID, path))
	return nil
}

func (m *memStore) DraftPaths(ctx context.Context, userID string, rootID int64, dir string) (map[string]bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]bool{}
	for _, d := range m.drafts {
		if d.UserID == userID && d.RootID == rootID && parentRel(d.Path) == dir {
			out[d.Path] = true
		}
	}
	return out, nil
}

func (m *memStore) sortedVersions(rootID int64, path string) []Version {
	out := []Version{}
	for _, v := range m.versions {
		if v.RootID == rootID && v.Path == path {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out
}

func (m *memStore) NewestVersion(ctx context.Context, rootID int64, path string) (Version, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	vs := m.sortedVersions(rootID, path)
	if len(vs) == 0 {
		return Version{}, false, nil
	}
	return vs[0], true, nil
}

func (m *memStore) InsertVersion(ctx context.Context, v Version) (Version, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v.ID, v.CreatedAt, v.UpdatedAt = m.id(), m.now(), m.now()
	m.versions[v.ID] = v
	return v, nil
}

func (m *memStore) ReplaceVersion(ctx context.Context, id int64, fp string, size int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.versions[id]
	v.Fingerprint, v.Size, v.UpdatedAt = fp, size, m.now()
	m.versions[id] = v
	return nil
}

func (m *memStore) ListVersions(ctx context.Context, rootID int64, path string) ([]Version, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sortedVersions(rootID, path), nil
}

func (m *memStore) GetVersion(ctx context.Context, id int64) (Version, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.versions[id]
	return v, ok, nil
}

func (m *memStore) SetVersionKept(ctx context.Context, id int64, kept bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.versions[id]
	v.Kept = kept
	m.versions[id] = v
	return nil
}

func (m *memStore) PruneVersions(ctx context.Context, before time.Time, max int) ([]Version, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	files := map[string][]Version{}
	for _, v := range m.versions {
		k := draftKey("", v.RootID, v.Path)
		files[k] = append(files[k], v)
	}
	out := []Version{}
	for _, vs := range files {
		vs = m.sortedVersions(vs[0].RootID, vs[0].Path)
		for i, v := range vs {
			if i > 0 && !v.Kept && (v.CreatedAt.Before(before) || i+1 > max) {
				delete(m.versions, v.ID)
				out = append(out, Version{RootID: v.RootID, Path: v.Path})
			}
		}
	}
	return out, nil
}

func (m *memStore) Fingerprints(ctx context.Context, rootID int64) (map[string]bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]bool{}
	for _, v := range m.versions {
		if v.RootID == rootID {
			out[v.Fingerprint] = true
		}
	}
	return out, nil
}

func (m *memStore) DeletePathRecords(ctx context.Context, rootID int64, path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, v := range m.versions {
		if _, ok := movePath(v.Path, path, path); ok && v.RootID == rootID {
			delete(m.versions, id)
		}
	}
	for k, d := range m.drafts {
		if _, ok := movePath(d.Path, path, path); ok && d.RootID == rootID {
			delete(m.drafts, k)
		}
	}
	return nil
}

func (m *memStore) InsertTrash(ctx context.Context, t TrashItem) (TrashItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t.ID, t.DeletedAt = m.id(), m.now()
	m.trash[t.ID] = t
	return t, nil
}

func (m *memStore) ListTrash(ctx context.Context, rootIDs []int64, since time.Time) ([]TrashItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []TrashItem{}
	for _, t := range m.trash {
		for _, id := range rootIDs {
			if t.RootID == id && !t.DeletedAt.Before(since) {
				out = append(out, t)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out, nil
}

func (m *memStore) GetTrash(ctx context.Context, id int64) (TrashItem, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.trash[id]
	return t, ok, nil
}

func (m *memStore) DeleteTrash(ctx context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.trash, id)
	return nil
}

func (m *memStore) ExpiredTrash(ctx context.Context, before time.Time) ([]TrashItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []TrashItem{}
	for _, t := range m.trash {
		if t.DeletedAt.Before(before) {
			out = append(out, t)
		}
	}
	return out, nil
}

func (m *memStore) ListWorkspaces(ctx context.Context, userID string, withDeleted bool) ([]Workspace, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Workspace{}
	for _, w := range m.spaces {
		if w.UserID == userID && (withDeleted || w.DeletedAt == nil) {
			out = append(out, w)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *memStore) GetWorkspace(ctx context.Context, id int64) (Workspace, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w, ok := m.spaces[id]
	return w, ok, nil
}

func (m *memStore) CreateWorkspace(ctx context.Context, userID, name string, rootID int64) (Workspace, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.id()
	w := Workspace{ID: id, UserID: userID, Name: name, RootID: rootID, Path: userID + "/ws-" + strconv.FormatInt(id, 10), Kind: "server", CreatedAt: m.now()}
	m.spaces[id] = w
	return w, nil
}

func (m *memStore) RenameWorkspace(ctx context.Context, id int64, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.spaces[id]
	w.Name = name
	m.spaces[id] = w
	return nil
}

func (m *memStore) SetWorkspaceDeleted(ctx context.Context, id int64, deleted bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.spaces[id]
	if deleted {
		at := m.now()
		w.DeletedAt = &at
	} else {
		w.DeletedAt = nil
	}
	m.spaces[id] = w
	return nil
}

func (m *memStore) PurgeWorkspace(ctx context.Context, rootID int64, path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, w := range m.spaces {
		if w.RootID == rootID && w.Path == path && w.DeletedAt != nil {
			delete(m.spaces, id)
		}
	}
	return nil
}

func (m *memStore) ServerWorkspaces(ctx context.Context) ([]Workspace, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Workspace{}
	for _, w := range m.spaces {
		if w.Kind == "server" && w.DeletedAt == nil {
			out = append(out, w)
		}
	}
	return out, nil
}

func (m *memStore) SetWorkspaceSize(ctx context.Context, id, size int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.spaces[id]
	w.SizeBytes = size
	m.spaces[id] = w
	return nil
}

func (m *memStore) TouchWorkspace(ctx context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	w, ok := m.spaces[id]
	if ok {
		at := m.now()
		w.LastUsedAt = &at
		m.spaces[id] = w
	}
	return nil
}

func (m *memStore) ForNewRoot(ctx context.Context, kind string) (Root, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.roots {
		if r.Kind == kind && r.ForNewUsers {
			return r, true, nil
		}
	}
	return Root{}, false, nil
}

func (m *memStore) SyncHostWorkspaces(ctx context.Context, hosts []HostEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	keep := map[string]bool{}
	for _, h := range hosts {
		keep[h.Path] = true
		var root *Root
		for id, r := range m.roots {
			if r.Kind == "host" && r.Folder == h.Path {
				rr := m.roots[id]
				root = &rr
			}
		}
		if root == nil {
			r := Root{ID: m.id(), Name: "host: " + h.Name, Folder: h.Path, Kind: "host"}
			m.roots[r.ID] = r
			root = &r
		}
		found := false
		for id, w := range m.spaces {
			if w.RootID == root.ID {
				w.UserID, w.Name = h.Owner, h.Name
				m.spaces[id] = w
				found = true
			}
		}
		if !found {
			id := m.id()
			m.spaces[id] = Workspace{ID: id, UserID: h.Owner, Name: h.Name, RootID: root.ID, Kind: "host"}
		}
	}
	for id, r := range m.roots {
		if r.Kind == "host" && !keep[r.Folder] {
			delete(m.roots, id)
			for wid, w := range m.spaces {
				if w.RootID == id {
					delete(m.spaces, wid)
				}
			}
		}
	}
	return nil
}

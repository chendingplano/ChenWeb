package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/chendingplano/deepdoc/server/syncdriver/client"
)

// fakeServer is an in-memory sync API with the server's fingerprint, lock and move rules.
type fakeServer struct {
	mu       sync.Mutex
	items    map[client.Loc]*fakeItem
	changes  []client.Change
	uploads  map[string]*fakeUpload
	locks    map[client.Loc]client.Lock
	shared   []client.SharedFolder
	settings client.Settings
	nextID   int
	gone410  bool // answer /changes with 410 once
	calls    map[string]int
	offline  bool
	corrupt  int     // the next downloads send wrong bytes
	offsets  []int64 // the offsets downloads were asked from
}

type fakeItem struct {
	dir  bool
	data []byte
}

type fakeUpload struct {
	loc  client.Loc
	base string
	size int64
	sum  string
	data []byte
}

func newFakeServer() *fakeServer {
	return &fakeServer{items: map[client.Loc]*fakeItem{}, uploads: map[string]*fakeUpload{}, locks: map[client.Loc]client.Lock{},
		calls: map[string]int{}, settings: client.Settings{StableSeconds: 2, FullScanMinutes: 10, NameMaxChars: 80, PathMaxChars: 200}}
}

func sum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func apiErr(status int, code string) error {
	return &client.APIError{Status: status, Code: code, Msg: code}
}

var errNet = fmt.Errorf("dial tcp: %w", errOffline)

func (f *fakeServer) call(name string) error {
	f.calls[name]++
	if f.offline {
		return errNet
	}
	return nil
}

// put writes a file as another device would, logging a change.
func (f *fakeServer) put(space string, root int64, p, content string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mkParents(space, root, p)
	f.items[client.Loc{Space: space, Root: root, Path: p}] = &fakeItem{data: []byte(content)}
	f.log(client.Change{Space: space, Root: root, Path: p, Kind: "put", Fingerprint: sum([]byte(content)), Size: int64(len(content))})
}

func (f *fakeServer) mkdir(space string, root int64, p string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mkParents(space, root, p+"/x")
}

func (f *fakeServer) remove(space string, root int64, p string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removeTree(client.Loc{Space: space, Root: root, Path: p})
	f.log(client.Change{Space: space, Root: root, Path: p, Kind: "delete"})
}

func (f *fakeServer) get(space string, root int64, p string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	it, ok := f.items[client.Loc{Space: space, Root: root, Path: p}]
	if !ok || it.dir {
		return "", false
	}
	return string(it.data), true
}

func (f *fakeServer) count(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[name]
}

func (f *fakeServer) mkParents(space string, root int64, p string) {
	parts := strings.Split(p, "/")
	for i := 1; i < len(parts); i++ {
		l := client.Loc{Space: space, Root: root, Path: strings.Join(parts[:i], "/")}
		if _, ok := f.items[l]; !ok {
			f.items[l] = &fakeItem{dir: true}
			f.log(client.Change{Space: space, Root: root, Path: l.Path, Kind: "put", IsFolder: true})
		}
	}
}

func (f *fakeServer) removeTree(l client.Loc) {
	for k := range f.items {
		if k.Space == l.Space && k.Root == l.Root && (k.Path == l.Path || strings.HasPrefix(k.Path, l.Path+"/")) {
			delete(f.items, k)
		}
	}
}

func (f *fakeServer) log(c client.Change) {
	c.ID = int64(len(f.changes) + 1)
	f.changes = append(f.changes, c)
}

func (f *fakeServer) cursor() int64 { return int64(len(f.changes)) }

func (f *fakeServer) lockedByOther(l client.Loc) bool {
	lk, ok := f.locks[l]
	return ok && !lk.Mine
}

func (f *fakeServer) Changes(ctx context.Context, cursor int64) (*client.Changes, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("changes"); err != nil {
		return nil, err
	}
	if f.gone410 {
		f.gone410 = false
		return nil, apiErr(410, "resync")
	}
	out := &client.Changes{Cursor: f.cursor()}
	if cursor < f.cursor() {
		out.Changes = append(out.Changes, f.changes[cursor:]...)
	}
	return out, nil
}

func (f *fakeServer) Tree(ctx context.Context, loc client.Loc, after string) (*client.Tree, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("tree"); err != nil {
		return nil, err
	}
	out := &client.Tree{Cursor: f.cursor(), Space: loc.Space, Root: loc.Root}
	var keys []client.Loc
	for k := range f.items {
		if k.Space == loc.Space && k.Root == loc.Root && (loc.Path == "" || k.Path == loc.Path || strings.HasPrefix(k.Path, loc.Path+"/")) {
			keys = append(keys, k)
		}
	}
	if loc.Path != "" {
		if _, ok := f.items[loc]; !ok {
			return nil, apiErr(404, "not_found")
		}
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].Path < keys[j].Path })
	for _, k := range keys {
		it := f.items[k]
		e := client.TreeEntry{Path: k.Path, IsFolder: it.dir}
		if !it.dir {
			e.Fingerprint, e.Size = sum(it.data), int64(len(it.data))
		}
		out.Entries = append(out.Entries, e)
	}
	return out, nil
}

func (f *fakeServer) Stat(ctx context.Context, loc client.Loc) (*client.TreeEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("stat"); err != nil {
		return nil, err
	}
	it, ok := f.items[loc]
	if !ok {
		return nil, nil
	}
	e := &client.TreeEntry{Path: loc.Path, IsFolder: it.dir}
	if !it.dir {
		e.Fingerprint, e.Size = sum(it.data), int64(len(it.data))
	}
	return e, nil
}

func (f *fakeServer) Events(ctx context.Context, cursor int64, fn func(client.Event)) error {
	<-ctx.Done()
	return ctx.Err()
}

func (f *fakeServer) BeginUpload(ctx context.Context, loc client.Loc, base string, size int64, s string) (*client.Upload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("begin"); err != nil {
		return nil, err
	}
	f.nextID++
	id := fmt.Sprintf("u%d", f.nextID)
	f.uploads[id] = &fakeUpload{loc: loc, base: base, size: size, sum: s}
	return &client.Upload{ID: id, Size: size}, nil
}

func (f *fakeServer) UploadOffset(ctx context.Context, id string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("offset"); err != nil {
		return 0, err
	}
	u, ok := f.uploads[id]
	if !ok {
		return 0, apiErr(404, "upload_not_found")
	}
	return int64(len(u.data)), nil
}

func (f *fakeServer) AppendUpload(ctx context.Context, id string, offset int64, body io.Reader, n int64) (*client.Upload, error) {
	b, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("append"); err != nil {
		return nil, err
	}
	u, ok := f.uploads[id]
	if !ok {
		return nil, apiErr(404, "upload_not_found")
	}
	if offset != int64(len(u.data)) {
		return nil, apiErr(409, "offset_mismatch")
	}
	u.data = append(u.data, b...)
	return &client.Upload{ID: id, Offset: int64(len(u.data)), Size: u.size}, nil
}

func (f *fakeServer) CommitUpload(ctx context.Context, id string) (*client.PutResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("commit"); err != nil {
		return nil, err
	}
	u, ok := f.uploads[id]
	if !ok {
		return nil, apiErr(404, "upload_not_found")
	}
	delete(f.uploads, id)
	if sum(u.data) != u.sum {
		return nil, apiErr(400, "fingerprint_mismatch")
	}
	if f.lockedByOther(u.loc) {
		return nil, apiErr(423, "locked")
	}
	cur, exists := f.items[u.loc]
	switch {
	case exists && cur.dir:
		return nil, apiErr(409, "conflict")
	case exists && sum(cur.data) != u.base:
		return nil, apiErr(409, "conflict")
	case !exists && u.base != "":
		return nil, apiErr(409, "changed_meanwhile")
	}
	f.mkParents(u.loc.Space, u.loc.Root, u.loc.Path)
	f.items[u.loc] = &fakeItem{data: u.data}
	f.log(client.Change{Space: u.loc.Space, Root: u.loc.Root, Path: u.loc.Path, Kind: "put", Fingerprint: u.sum, Size: u.size, DeviceID: 1})
	return &client.PutResult{Location: u.loc, Fingerprint: u.sum, Size: u.size}, nil
}

func (f *fakeServer) Download(ctx context.Context, loc client.Loc, offset int64) (io.ReadCloser, string, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("download"); err != nil {
		return nil, "", 0, err
	}
	it, ok := f.items[loc]
	if !ok || it.dir {
		return nil, "", 0, apiErr(404, "not_found")
	}
	if offset > int64(len(it.data)) {
		return nil, "", 0, apiErr(416, "range")
	}
	f.offsets = append(f.offsets, offset)
	if f.corrupt > 0 {
		f.corrupt--
		return io.NopCloser(strings.NewReader("garbage")), sum(it.data), 0, nil
	}
	return io.NopCloser(bytes.NewReader(it.data[offset:])), sum(it.data), offset, nil
}

func (f *fakeServer) Folder(ctx context.Context, loc client.Loc) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("folder"); err != nil {
		return err
	}
	if it, ok := f.items[loc]; ok {
		if it.dir {
			return nil
		}
		return apiErr(409, "conflict")
	}
	f.mkParents(loc.Space, loc.Root, loc.Path+"/x")
	return nil
}

func (f *fakeServer) Move(ctx context.Context, space string, root int64, from, to, fp string) (*client.PutResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("move"); err != nil {
		return nil, err
	}
	src := client.Loc{Space: space, Root: root, Path: from}
	it, ok := f.items[src]
	if !ok {
		return nil, apiErr(404, "not_found")
	}
	if !it.dir && sum(it.data) != fp {
		return nil, apiErr(409, "changed_meanwhile")
	}
	if _, taken := f.items[client.Loc{Space: space, Root: root, Path: to}]; taken {
		return nil, apiErr(409, "exists")
	}
	f.mkParents(space, root, to)
	for k, v := range f.items {
		if k.Space == space && k.Root == root && (k.Path == from || strings.HasPrefix(k.Path, from+"/")) {
			delete(f.items, k)
			f.items[client.Loc{Space: space, Root: root, Path: to + strings.TrimPrefix(k.Path, from)}] = v
		}
	}
	f.log(client.Change{Space: space, Root: root, Path: to, OldPath: from, Kind: "move", IsFolder: it.dir, Fingerprint: fp, DeviceID: 1})
	return &client.PutResult{Location: client.Loc{Space: space, Root: root, Path: to}}, nil
}

func (f *fakeServer) Delete(ctx context.Context, loc client.Loc, fp string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("delete"); err != nil {
		return err
	}
	it, ok := f.items[loc]
	if !ok {
		return apiErr(404, "not_found")
	}
	if !it.dir && sum(it.data) != fp {
		return apiErr(409, "changed_meanwhile")
	}
	if f.lockedByOther(loc) {
		return apiErr(423, "locked")
	}
	f.removeTree(loc)
	f.log(client.Change{Space: loc.Space, Root: loc.Root, Path: loc.Path, Kind: "delete", DeviceID: 1})
	return nil
}

func (f *fakeServer) SharedFolders(ctx context.Context) ([]client.SharedFolder, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("shared"); err != nil {
		return nil, err
	}
	return append([]client.SharedFolder(nil), f.shared...), nil
}

func (f *fakeServer) SetSharedFolder(ctx context.Context, root int64, p string, on bool) (*client.SharedFolder, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.shared {
		if f.shared[i].RootID == root && f.shared[i].Path == p {
			f.shared[i].Sync = on
			c := f.shared[i]
			return &c, nil
		}
	}
	return nil, apiErr(404, "not_found")
}

func (f *fakeServer) Settings(ctx context.Context) (*client.Settings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("settings"); err != nil {
		return nil, err
	}
	s := f.settings
	return &s, nil
}

func (f *fakeServer) Locks(ctx context.Context) ([]client.Lock, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("locks"); err != nil {
		return nil, err
	}
	var out []client.Lock
	for _, l := range f.locks {
		out = append(out, l)
	}
	return out, nil
}

func (f *fakeServer) Lock(ctx context.Context, loc client.Loc, minutes int) (*client.Lock, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := client.Lock{Space: loc.Space, Root: loc.Root, Path: loc.Path, Mine: true, ExpiresAt: time.Now().Add(time.Duration(minutes) * time.Minute)}
	f.locks[loc] = l
	return &l, nil
}

func (f *fakeServer) ExtendLock(ctx context.Context, loc client.Loc, minutes int) (*client.Lock, error) {
	return f.Lock(ctx, loc, minutes)
}

func (f *fakeServer) Unlock(ctx context.Context, loc client.Loc) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.locks, loc)
	return nil
}

func (f *fakeServer) MyHistory(ctx context.Context, before int64, limit int) (*client.HistoryPage, error) {
	return &client.HistoryPage{}, nil
}

func (f *fakeServer) RemoveSelf(ctx context.Context) error { return nil }

// otherLock makes someone else's lock on a file.
func (f *fakeServer) otherLock(space string, root int64, p string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := client.Loc{Space: space, Root: root, Path: p}
	f.locks[l] = client.Lock{Space: space, Root: root, Path: p, HolderName: "Ann", ExpiresAt: time.Now().Add(time.Hour)}
}

func (f *fakeServer) dropLocks() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.locks = map[client.Loc]client.Lock{}
}

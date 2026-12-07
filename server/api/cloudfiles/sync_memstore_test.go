package cloudfiles

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// memSyncStore is an in-memory SyncStore for tests.
type memSyncStore struct {
	mu      sync.Mutex
	now     func() time.Time
	nextID  int64
	nextChg int64              // changes have a sequence of their own, as in the database: it is the cursor
	files   map[string]FileRec // root + "\x00" + path
	changes []Change
	devices map[int64]Device
	codes   map[string]*memCode
	events  []SyncEvent
	locks   map[int64]*Lock
	choices map[string]FolderChoice
}

type memCode struct {
	SignInCode
	used bool
}

func newMemSyncStore(now func() time.Time) *memSyncStore {
	return &memSyncStore{now: now, files: map[string]FileRec{}, devices: map[int64]Device{}, codes: map[string]*memCode{},
		locks: map[int64]*Lock{}, choices: map[string]FolderChoice{}}
}

func (m *memSyncStore) id() int64 { m.nextID++; return m.nextID }

func fileKey(root int64, path string) string { return strconv.FormatInt(root, 10) + "\x00" + path }

func under(path, prefix string) bool {
	return prefix == "" || strictUnder(path, prefix)
}

func strictUnder(path, prefix string) bool {
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

func (m *memSyncStore) GetFile(ctx context.Context, root int64, path string) (FileRec, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.files[fileKey(root, path)]
	return f, ok, nil
}

func (m *memSyncStore) UpsertFile(ctx context.Context, f FileRec) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	f.UpdatedAt = m.now()
	m.files[fileKey(f.RootID, f.Path)] = f
	return nil
}

func (m *memSyncStore) DeleteFiles(ctx context.Context, root int64, path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, f := range m.files {
		if f.RootID == root && strictUnder(f.Path, path) {
			delete(m.files, k)
		}
	}
	return nil
}

func (m *memSyncStore) ListFiles(ctx context.Context, root int64, prefix, after string, limit int) ([]FileRec, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []FileRec{}
	for _, f := range m.files {
		if f.RootID == root && f.Path > after && under(f.Path, prefix) {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *memSyncStore) MoveFiles(ctx context.Context, root int64, from, to string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, f := range m.files {
		if f.RootID == root && strictUnder(f.Path, from) {
			delete(m.files, k)
			f.Path = to + f.Path[len(from):]
			f.UpdatedAt = m.now()
			m.files[fileKey(root, f.Path)] = f
		}
	}
	return nil
}

func (m *memSyncStore) AppendChange(ctx context.Context, c Change) (Change, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextChg++
	c.ID, c.CreatedAt = m.nextChg, m.now()
	m.changes = append(m.changes, c)
	return c, nil
}

func (m *memSyncStore) ChangesAfter(ctx context.Context, roots []int64, cursor int64, limit int) ([]Change, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Change{}
	for _, c := range m.changes {
		if c.ID <= cursor || len(out) >= limit {
			continue
		}
		for _, r := range roots {
			if r == c.RootID {
				out = append(out, c)
				break
			}
		}
	}
	return out, nil
}

func (m *memSyncStore) ChangeRange(ctx context.Context) (int64, int64, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.changes) == 0 {
		return 0, 0, false, nil
	}
	return m.changes[0].ID, m.changes[len(m.changes)-1].ID, true, nil
}

func (m *memSyncStore) PruneChanges(ctx context.Context, before time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	keep, n := m.changes[:0:0], int64(0)
	for _, c := range m.changes {
		if c.CreatedAt.Before(before) {
			n++
		} else {
			keep = append(keep, c)
		}
	}
	m.changes = keep
	return n, nil
}

func (m *memSyncStore) CreateDevice(ctx context.Context, d Device) (Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, o := range m.devices {
		if o.KeyHash == d.KeyHash {
			return Device{}, errors.New("duplicate key hash")
		}
	}
	d.ID, d.CreatedAt, d.LastSeenAt = m.id(), m.now(), m.now()
	m.devices[d.ID] = d
	return d, nil
}

func (m *memSyncStore) DeviceByKeyHash(ctx context.Context, hash string) (Device, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.devices {
		if d.KeyHash == hash {
			return d, true, nil
		}
	}
	return Device{}, false, nil
}

func (m *memSyncStore) ListDevices(ctx context.Context, user string) ([]Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Device{}
	for _, d := range m.devices {
		if d.UserID == user {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *memSyncStore) DeleteDevice(ctx context.Context, user string, id int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.devices[id]
	if !ok || d.UserID != user {
		return false, nil
	}
	delete(m.devices, id)
	return true, nil
}

func (m *memSyncStore) TouchDevice(ctx context.Context, id int64, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.devices[id]; ok {
		d.LastSeenAt = at
		m.devices[id] = d
	}
	return nil
}

func (m *memSyncStore) SaveCode(ctx context.Context, c SignInCode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c.ID = m.id()
	m.codes[c.CodeHash] = &memCode{SignInCode: c}
	return nil
}

func (m *memSyncStore) UseCode(ctx context.Context, hash string, now time.Time) (SignInCode, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.codes[hash]
	if !ok || c.used || !c.ExpiresAt.After(now) {
		return SignInCode{}, false, nil
	}
	c.used = true
	return c.SignInCode, true, nil
}

func (m *memSyncStore) PruneCodes(ctx context.Context, before time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := int64(0)
	for h, c := range m.codes {
		if c.ExpiresAt.Before(before) {
			delete(m.codes, h)
			n++
		}
	}
	return n, nil
}

func (m *memSyncStore) InsertEvent(ctx context.Context, e SyncEvent) (SyncEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e.Source == "" {
		e.Source = "device"
	}
	e.ID, e.CreatedAt = m.id(), m.now()
	m.events = append(m.events, e)
	return e, nil
}

func (m *memSyncStore) newestEvents(match func(SyncEvent) bool, before int64, limit int) []SyncEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []SyncEvent{}
	for i := len(m.events) - 1; i >= 0 && len(out) < limit; i-- {
		if match(m.events[i]) && (before <= 0 || m.events[i].ID < before) {
			out = append(out, m.events[i])
		}
	}
	return out
}

func (m *memSyncStore) FileEvents(ctx context.Context, root int64, path string, before int64, limit int) ([]SyncEvent, error) {
	return m.newestEvents(func(e SyncEvent) bool { return e.RootID == root && e.Path == path }, before, limit), nil
}

func (m *memSyncStore) UserEvents(ctx context.Context, user string, before int64, limit int) ([]SyncEvent, error) {
	return m.newestEvents(func(e SyncEvent) bool { return e.UserID == user || e.LockedBy == user }, before, limit), nil
}

func (m *memSyncStore) TrailEvents(ctx context.Context, root int64, path string, before int64, limit int) ([]SyncEvent, error) {
	return m.newestEvents(func(e SyncEvent) bool {
		return e.RootID == root && (e.Path == path || ((e.Kind == EventRename || e.Kind == EventMove) && strings.HasPrefix(path, e.Path+"/")))
	}, before, limit), nil
}

func (m *memSyncStore) PruneEvents(ctx context.Context, before time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	keep, n := m.events[:0:0], int64(0)
	for _, e := range m.events {
		if e.CreatedAt.Before(before) {
			n++
		} else {
			keep = append(keep, e)
		}
	}
	m.events = keep
	return n, nil
}

func (m *memSyncStore) activeLocks(match func(*Lock) bool) []Lock {
	out := []Lock{}
	for _, l := range m.locks {
		if l.ReleasedAt == nil && match(l) {
			out = append(out, *l)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (m *memSyncStore) ActiveLock(ctx context.Context, root int64, path string, now time.Time) (Lock, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ls := m.activeLocks(func(l *Lock) bool { return l.RootID == root && l.Path == path && l.ExpiresAt.After(now) })
	if len(ls) == 0 {
		return Lock{}, false, nil
	}
	return ls[0], true, nil
}

func (m *memSyncStore) InsertLock(ctx context.Context, l Lock) (Lock, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.activeLocks(func(x *Lock) bool { return x.RootID == l.RootID && x.Path == l.Path })) > 0 {
		return Lock{}, ErrLockHeld
	}
	l.ID, l.CreatedAt = m.id(), m.now()
	m.locks[l.ID] = &l
	return l, nil
}

func (m *memSyncStore) ExtendLock(ctx context.Context, id int64, expires time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if l, ok := m.locks[id]; ok && l.ReleasedAt == nil {
		l.ExpiresAt, l.Warned = expires, false
	}
	return nil
}

func (m *memSyncStore) ReleaseLock(ctx context.Context, id int64, by string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if l, ok := m.locks[id]; ok && l.ReleasedAt == nil {
		l.ReleasedAt, l.ReleasedBy = &at, by
	}
	return nil
}

func (m *memSyncStore) ListActiveLocks(ctx context.Context, now time.Time) ([]Lock, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activeLocks(func(l *Lock) bool { return l.ExpiresAt.After(now) }), nil
}

func (m *memSyncStore) LocksInRoots(ctx context.Context, roots []int64, now time.Time) ([]Lock, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activeLocks(func(l *Lock) bool {
		for _, r := range roots {
			if r == l.RootID {
				return l.ExpiresAt.After(now)
			}
		}
		return false
	}), nil
}

func (m *memSyncStore) MoveLock(ctx context.Context, root int64, from, to string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range m.locks {
		if l.ReleasedAt == nil && l.RootID == root && strictUnder(l.Path, from) {
			l.Path = to + l.Path[len(from):]
		}
	}
	return nil
}

func (m *memSyncStore) DueLocks(ctx context.Context, now time.Time, warn time.Duration) ([]Lock, []Lock, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	expired := m.activeLocks(func(l *Lock) bool { return !l.ExpiresAt.After(now) })
	warning := m.activeLocks(func(l *Lock) bool { return l.ExpiresAt.After(now) && !l.ExpiresAt.After(now.Add(warn)) && !l.Warned })
	return expired, warning, nil
}

func (m *memSyncStore) MarkLockWarned(ctx context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if l, ok := m.locks[id]; ok {
		l.Warned = true
	}
	return nil
}

func (m *memSyncStore) ListFolderChoices(ctx context.Context, user string) ([]FolderChoice, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []FolderChoice{}
	for k, c := range m.choices {
		if strings.HasPrefix(k, user+"\x00") {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].RootID != out[j].RootID {
			return out[i].RootID < out[j].RootID
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}

func (m *memSyncStore) SetFolderChoice(ctx context.Context, user string, c FolderChoice, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.choices[user+"\x00"+fileKey(c.RootID, c.Path)] = c
	return nil
}

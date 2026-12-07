// Package state is the Cloud File driver's local record (openspec cloud-file-driver, design 3):
// what was last synced, the paths waiting to be looked at, resumable uploads, notices and this
// device's activity. It is a SQLite file outside the SemOS folder. The schema only grows, so an
// older driver can still read it after an update is rolled back.
package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite" // the pure-Go SQLite driver, registered as "sqlite"
)

// Key names a file or folder on the server: space, root (0 in Cloud Files) and path in the root.
type Key struct {
	Space string
	Root  int64
	Path  string
}

func (k Key) String() string { return k.Space + ":" + strconv.FormatInt(k.Root, 10) + ":" + k.Path }

// Entry is a file or folder as it was at its last sync.
type Entry struct {
	Key
	IsDir       bool
	Fingerprint string
	Size        int64
	MtimeNS     int64 // the local file's modified time at the last sync
	SyncedAt    time.Time
}

// Dirty is a path waiting to be reconciled.
type Dirty struct {
	Key
	Attempts int
	NextAt   time.Time
	Error    string
}

// Upload is a resumable upload in progress.
type Upload struct {
	Key
	ID     string
	SHA256 string
	Size   int64
}

// Notice is something the user should see: a refused name, a conflict, a recovered file.
type Notice struct {
	ID    int64
	At    time.Time
	Level string // info, warn, error
	Text  string
	Path  string
}

// Activity is one operation this device carried out.
type Activity struct {
	ID     int64
	At     time.Time
	Kind   string // sent, fetched, moved, deleted, trashed, conflict, refused, folder, recovered
	Path   string
	Detail string
}

// DB is the open record.
type DB struct {
	db *sql.DB
}

// migrations are applied in order; each one only adds.
var migrations = []string{
	`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
	 CREATE TABLE entries (space TEXT NOT NULL, root INTEGER NOT NULL, path TEXT NOT NULL, is_dir INTEGER NOT NULL,
		fingerprint TEXT NOT NULL DEFAULT '', size INTEGER NOT NULL DEFAULT 0, mtime_ns INTEGER NOT NULL DEFAULT 0,
		synced_at INTEGER NOT NULL, PRIMARY KEY (space, root, path));
	 CREATE TABLE dirty (space TEXT NOT NULL, root INTEGER NOT NULL, path TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0,
		next_at INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '', PRIMARY KEY (space, root, path));
	 CREATE TABLE uploads (space TEXT NOT NULL, root INTEGER NOT NULL, path TEXT NOT NULL, upload_id TEXT NOT NULL,
		sha256 TEXT NOT NULL, size INTEGER NOT NULL, PRIMARY KEY (space, root, path));
	 CREATE TABLE notices (id INTEGER PRIMARY KEY AUTOINCREMENT, at INTEGER NOT NULL, level TEXT NOT NULL, text TEXT NOT NULL,
		path TEXT NOT NULL DEFAULT '');
	 CREATE TABLE activity (id INTEGER PRIMARY KEY AUTOINCREMENT, at INTEGER NOT NULL, kind TEXT NOT NULL, path TEXT NOT NULL,
		detail TEXT NOT NULL DEFAULT '');
	 CREATE INDEX activity_at ON activity (at);`,
}

// Open opens or creates the record at path and brings its schema up to date.
func Open(path string) (*DB, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // one writer; SQLite serialises anyway, and this avoids "database is locked"
	s := &DB{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *DB) migrate() error {
	var version int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	for i := version; i < len(migrations); i++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("local record migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(`PRAGMA user_version = ` + strconv.Itoa(i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Close closes the record.
func (s *DB) Close() error { return s.db.Close() }

// Meta returns a stored value, "" when unset.
func (s *DB) Meta(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetMeta stores a value.
func (s *DB) SetMeta(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// Cursor returns the change cursor, 0 when there is none.
func (s *DB) Cursor(ctx context.Context) (int64, error) {
	v, err := s.Meta(ctx, "cursor")
	if err != nil || v == "" {
		return 0, err
	}
	return strconv.ParseInt(v, 10, 64)
}

// SetCursor stores the change cursor.
func (s *DB) SetCursor(ctx context.Context, cursor int64) error {
	return s.SetMeta(ctx, "cursor", strconv.FormatInt(cursor, 10))
}

func scanEntry(row interface{ Scan(...any) error }) (Entry, error) {
	var e Entry
	var isDir int
	var synced int64
	err := row.Scan(&e.Space, &e.Root, &e.Path, &isDir, &e.Fingerprint, &e.Size, &e.MtimeNS, &synced)
	e.IsDir = isDir == 1
	e.SyncedAt = time.Unix(0, synced)
	return e, err
}

const entryCols = `space, root, path, is_dir, fingerprint, size, mtime_ns, synced_at`

// Entry returns the record of one path; ok is false when there is none.
func (s *DB) Entry(ctx context.Context, k Key) (Entry, bool, error) {
	e, err := scanEntry(s.db.QueryRowContext(ctx, `SELECT `+entryCols+` FROM entries WHERE space = ? AND root = ? AND path = ?`, k.Space, k.Root, k.Path))
	if errors.Is(err, sql.ErrNoRows) {
		return Entry{}, false, nil
	}
	return e, err == nil, err
}

// PutEntry records a path as synced.
func (s *DB) PutEntry(ctx context.Context, e Entry) error {
	isDir := 0
	if e.IsDir {
		isDir = 1
	}
	if e.SyncedAt.IsZero() {
		e.SyncedAt = time.Now()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO entries (`+entryCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (space, root, path) DO UPDATE SET is_dir = excluded.is_dir, fingerprint = excluded.fingerprint,
		size = excluded.size, mtime_ns = excluded.mtime_ns, synced_at = excluded.synced_at`,
		e.Space, e.Root, e.Path, isDir, e.Fingerprint, e.Size, e.MtimeNS, e.SyncedAt.UnixNano())
	return err
}

// DeleteEntry forgets one path.
func (s *DB) DeleteEntry(ctx context.Context, k Key) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM entries WHERE space = ? AND root = ? AND path = ?`, k.Space, k.Root, k.Path)
	return err
}

// likeEscape escapes a path for use as a LIKE prefix with ESCAPE '\'.
func likeEscape(p string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(p)
}

// DeleteTree forgets a path and everything below it.
func (s *DB) DeleteTree(ctx context.Context, k Key) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM entries WHERE space = ? AND root = ? AND (path = ? OR path LIKE ? ESCAPE '\')`,
		k.Space, k.Root, k.Path, likeEscape(k.Path)+"/%")
	return err
}

// MoveTree renames a path and everything below it in the record, in one transaction.
func (s *DB) MoveTree(ctx context.Context, from Key, to string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM entries WHERE space = ? AND root = ? AND (path = ? OR path LIKE ? ESCAPE '\')`,
		from.Space, from.Root, to, likeEscape(to)+"/%"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE entries SET path = ? || substr(path, ?) WHERE space = ? AND root = ? AND (path = ? OR path LIKE ? ESCAPE '\')`,
		to, utf8.RuneCountInString(from.Path)+1, from.Space, from.Root, from.Path, likeEscape(from.Path)+"/%"); err != nil {
		return err
	}
	return tx.Commit()
}

// Entries lists the records below a path in one root ("" = the whole root), ordered by path.
func (s *DB) Entries(ctx context.Context, space string, root int64, prefix string) ([]Entry, error) {
	q := `SELECT ` + entryCols + ` FROM entries WHERE space = ? AND root = ?`
	args := []any{space, root}
	if prefix != "" {
		q += ` AND (path = ? OR path LIKE ? ESCAPE '\')`
		args = append(args, prefix, likeEscape(prefix)+"/%")
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY path`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// MarkDirty adds a path to look at (again). An existing mark keeps its attempts.
func (s *DB) MarkDirty(ctx context.Context, k Key) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO dirty (space, root, path) VALUES (?, ?, ?) ON CONFLICT (space, root, path) DO NOTHING`,
		k.Space, k.Root, k.Path)
	return err
}

// DirtyDue lists the marked paths whose next attempt is due, oldest first.
func (s *DB) DirtyDue(ctx context.Context, now time.Time, limit int) ([]Dirty, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT space, root, path, attempts, next_at, error FROM dirty WHERE next_at <= ? ORDER BY next_at, path LIMIT ?`,
		now.UnixNano(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Dirty
	for rows.Next() {
		var d Dirty
		var next int64
		if err := rows.Scan(&d.Space, &d.Root, &d.Path, &d.Attempts, &next, &d.Error); err != nil {
			return nil, err
		}
		d.NextAt = time.Unix(0, next)
		out = append(out, d)
	}
	return out, rows.Err()
}

// DirtyCount returns how many paths wait, and how many of them failed at least once.
func (s *DB) DirtyCount(ctx context.Context) (total, failing int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(attempts > 0), 0) FROM dirty`).Scan(&total, &failing)
	return
}

// DirtyBelow reports whether any path at or below prefix waits.
func (s *DB) DirtyBelow(ctx context.Context, space string, root int64, prefix string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM dirty WHERE space = ? AND root = ? AND (path = ? OR path LIKE ? ESCAPE '\')`,
		space, root, prefix, likeEscape(prefix)+"/%").Scan(&n)
	return n > 0, err
}

// DeferDirty records a failed attempt and when to try again.
func (s *DB) DeferDirty(ctx context.Context, k Key, next time.Time, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE dirty SET attempts = attempts + 1, next_at = ?, error = ? WHERE space = ? AND root = ? AND path = ?`,
		next.UnixNano(), reason, k.Space, k.Root, k.Path)
	return err
}

// PostponeDirty sets when to look at a path again without counting a failure (a file still
// being written, or a deletion waiting for a rename partner).
func (s *DB) PostponeDirty(ctx context.Context, k Key, next time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO dirty (space, root, path, next_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (space, root, path) DO UPDATE SET next_at = excluded.next_at`, k.Space, k.Root, k.Path, next.UnixNano())
	return err
}

// ClearDirty removes a path from the waiting list.
func (s *DB) ClearDirty(ctx context.Context, k Key) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM dirty WHERE space = ? AND root = ? AND path = ?`, k.Space, k.Root, k.Path)
	return err
}

// ClearDirtyTree removes a path and everything below it from the waiting list.
func (s *DB) ClearDirtyTree(ctx context.Context, k Key) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM dirty WHERE space = ? AND root = ? AND (path = ? OR path LIKE ? ESCAPE '\')`,
		k.Space, k.Root, k.Path, likeEscape(k.Path)+"/%")
	return err
}

// Upload returns the resumable upload of a path, if any.
func (s *DB) Upload(ctx context.Context, k Key) (Upload, bool, error) {
	u := Upload{Key: k}
	err := s.db.QueryRowContext(ctx, `SELECT upload_id, sha256, size FROM uploads WHERE space = ? AND root = ? AND path = ?`,
		k.Space, k.Root, k.Path).Scan(&u.ID, &u.SHA256, &u.Size)
	if errors.Is(err, sql.ErrNoRows) {
		return Upload{}, false, nil
	}
	return u, err == nil, err
}

// PutUpload remembers an upload so it can resume.
func (s *DB) PutUpload(ctx context.Context, u Upload) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO uploads (space, root, path, upload_id, sha256, size) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (space, root, path) DO UPDATE SET upload_id = excluded.upload_id, sha256 = excluded.sha256, size = excluded.size`,
		u.Space, u.Root, u.Path, u.ID, u.SHA256, u.Size)
	return err
}

// DeleteUpload forgets an upload.
func (s *DB) DeleteUpload(ctx context.Context, k Key) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM uploads WHERE space = ? AND root = ? AND path = ?`, k.Space, k.Root, k.Path)
	return err
}

// AddNotice records a notice.
func (s *DB) AddNotice(ctx context.Context, level, text, path string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO notices (at, level, text, path) VALUES (?, ?, ?, ?)`, time.Now().UnixNano(), level, text, path)
	return err
}

// Notices lists the newest notices.
func (s *DB) Notices(ctx context.Context, limit int) ([]Notice, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, at, level, text, path FROM notices ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Notice
	for rows.Next() {
		var n Notice
		var at int64
		if err := rows.Scan(&n.ID, &at, &n.Level, &n.Text, &n.Path); err != nil {
			return nil, err
		}
		n.At = time.Unix(0, at)
		out = append(out, n)
	}
	return out, rows.Err()
}

// AddActivity records an operation of this device.
func (s *DB) AddActivity(ctx context.Context, kind, path, detail string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO activity (at, kind, path, detail) VALUES (?, ?, ?, ?)`, time.Now().UnixNano(), kind, path, detail)
	return err
}

// Activity lists operations newer than afterID, newest first, at most limit.
func (s *DB) Activity(ctx context.Context, afterID int64, limit int) ([]Activity, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, at, kind, path, detail FROM activity WHERE id > ? ORDER BY id DESC LIMIT ?`, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Activity
	for rows.Next() {
		var a Activity
		var at int64
		if err := rows.Scan(&a.ID, &at, &a.Kind, &a.Path, &a.Detail); err != nil {
			return nil, err
		}
		a.At = time.Unix(0, at)
		out = append(out, a)
	}
	return out, rows.Err()
}

// Prune removes activity and notices older than keep.
func (s *DB) Prune(ctx context.Context, keep time.Duration) error {
	cut := time.Now().Add(-keep).UnixNano()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM activity WHERE at < ?`, cut); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM notices WHERE at < ?`, cut)
	return err
}

// Reset forgets everything synced (entries, waiting paths, uploads and the cursor), as after
// signing out. Notices, activity and settings stay.
func (s *DB) Reset(ctx context.Context) error {
	for _, q := range []string{`DELETE FROM entries`, `DELETE FROM dirty`, `DELETE FROM uploads`, `DELETE FROM meta WHERE key = 'cursor'`} {
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

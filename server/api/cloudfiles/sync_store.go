package cloudfiles

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"github.com/lib/pq"
)

// The sync service's tables (openspec cloud-file-sync-service). They sit behind SyncStore, apart
// from Store, so the Explorer's store does not grow with them.

// Kinds of a Change.
const (
	ChangePut    = "put"
	ChangeDelete = "delete"
	ChangeMove   = "move"
)

// FileRec is one row of kb.files: what the server last recorded for a file or folder.
type FileRec struct {
	RootID           int64     `json:"-"`
	Path             string    `json:"path"`
	IsFolder         bool      `json:"is_folder"`
	Fingerprint      string    `json:"fingerprint"`
	Size             int64     `json:"size"`
	ModifiedAt       time.Time `json:"modified_at"`
	NotAllowedReason string    `json:"not_allowed_reason,omitempty"`
	UpdatedAt        time.Time `json:"-"`
}

// Change is one row of kb.file_changes. Its ID is the cursor.
type Change struct {
	ID          int64     `json:"id"`
	RootID      int64     `json:"root_id"`
	Path        string    `json:"path"`
	OldPath     string    `json:"old_path,omitempty"`
	Kind        string    `json:"kind"`
	IsFolder    bool      `json:"is_folder"`
	Fingerprint string    `json:"fingerprint,omitempty"`
	Size        int64     `json:"size"`
	DeviceID    int64     `json:"device_id,omitempty"`
	UserID      string    `json:"user_id,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// Device is one row of kb.file_sync_devices. The key itself is never kept, only its hash.
type Device struct {
	ID         int64     `json:"id"`
	UserID     string    `json:"-"`
	Name       string    `json:"name"`
	OS         string    `json:"os"`
	KeyHash    string    `json:"-"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
}

// SignInCode is one row of kb.file_sync_codes.
type SignInCode struct {
	ID        int64
	UserID    string
	CodeHash  string
	Challenge string
	ExpiresAt time.Time
}

// SyncEvent is one row of kb.file_sync_events, the sync history.
type SyncEvent struct {
	ID       int64  `json:"id"`
	UserID   string `json:"user_id,omitempty"`
	DeviceID int64  `json:"device_id,omitempty"`
	RootID   int64  `json:"root_id,omitempty"`
	Path     string `json:"path,omitempty"`
	OldPath  string `json:"old_path,omitempty"` // a rename's or move's old path
	Kind     string `json:"kind"`
	Source   string `json:"source"`
	Reason   string `json:"reason,omitempty"`
	// LockedBy is the lock holder when the server's file watch found the file changed while it was
	// locked by someone else; empty otherwise.
	LockedBy string `json:"locked_by,omitempty"`
	// Assistant and SessionID name the Chat session a change found by the file watch is attributed
	// to; Attribution says how sure that is: exact, likely or unknown (empty when not from the watch).
	Assistant   string    `json:"assistant,omitempty"`
	SessionID   string    `json:"session_id,omitempty"`
	Attribution string    `json:"attribution,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// Lock is one row of kb.file_locks.
type Lock struct {
	ID         int64      `json:"id"`
	RootID     int64      `json:"root_id"`
	Path       string     `json:"path"`
	UserID     string     `json:"user_id"`
	ExpiresAt  time.Time  `json:"expires_at"`
	Warned     bool       `json:"-"`
	CreatedAt  time.Time  `json:"created_at"`
	ReleasedAt *time.Time `json:"released_at,omitempty"`
	ReleasedBy string     `json:"released_by,omitempty"`
}

// FolderChoice is one row of kb.file_sync_folder_choices.
type FolderChoice struct {
	RootID  int64
	Path    string
	Enabled bool
}

// ErrLockHeld is returned by InsertLock when the file already has an active lock.
var ErrLockHeld = errors.New("file is already locked")

// SyncStore reads and writes the sync service's tables. A time argument is the caller's "now", so
// tests control the clock.
type SyncStore interface {
	// Index (kb.files).
	GetFile(ctx context.Context, rootID int64, path string) (FileRec, bool, error)
	UpsertFile(ctx context.Context, f FileRec) error
	// DeleteFiles removes the entry at path and everything below it.
	DeleteFiles(ctx context.Context, rootID int64, path string) error
	// ListFiles lists the entries of a root under prefix ('' for all), after the given path, in
	// path order, at most limit.
	ListFiles(ctx context.Context, rootID int64, prefix, after string, limit int) ([]FileRec, error)
	// MoveFiles renames the entry at from, and everything below it, to to.
	MoveFiles(ctx context.Context, rootID int64, from, to string) error

	// Change log (kb.file_changes).
	AppendChange(ctx context.Context, c Change) (Change, error)
	// ChangesAfter lists changes in the given roots after the cursor, in order, at most limit.
	ChangesAfter(ctx context.Context, rootIDs []int64, cursor int64, limit int) ([]Change, error)
	// ChangeRange returns the oldest and the newest change ID kept; ok is false when there are none.
	ChangeRange(ctx context.Context) (oldest, newest int64, ok bool, err error)
	PruneChanges(ctx context.Context, before time.Time) (int64, error)

	// Devices and sign-in codes.
	CreateDevice(ctx context.Context, d Device) (Device, error)
	DeviceByKeyHash(ctx context.Context, hash string) (Device, bool, error)
	ListDevices(ctx context.Context, userID string) ([]Device, error)
	// DeleteDevice removes a device of the user; false if it is not theirs or does not exist.
	DeleteDevice(ctx context.Context, userID string, id int64) (bool, error)
	TouchDevice(ctx context.Context, id int64, at time.Time) error
	SaveCode(ctx context.Context, c SignInCode) error
	// UseCode marks the code used and returns it, if it exists, is unused and has not expired.
	UseCode(ctx context.Context, hash string, now time.Time) (SignInCode, bool, error)
	PruneCodes(ctx context.Context, before time.Time) (int64, error)

	// History (kb.file_sync_events).
	InsertEvent(ctx context.Context, e SyncEvent) (SyncEvent, error)
	// FileEvents and UserEvents (the user's own, and changes found on files they had locked) list events newest first, those with an ID below before (0 for the
	// newest), at most limit.
	FileEvents(ctx context.Context, rootID int64, path string, before int64, limit int) ([]SyncEvent, error)
	UserEvents(ctx context.Context, userID string, before int64, limit int) ([]SyncEvent, error)
	// TrailEvents lists, newest first, the events at path and the renames and moves of folders
	// above it, with an ID below before (0 for the newest), at most limit; a file's history is
	// walked from them.
	TrailEvents(ctx context.Context, rootID int64, path string, before int64, limit int) ([]SyncEvent, error)
	PruneEvents(ctx context.Context, before time.Time) (int64, error)

	// Locks (kb.file_locks). An active lock is unreleased and not yet expired.
	ActiveLock(ctx context.Context, rootID int64, path string, now time.Time) (Lock, bool, error)
	// InsertLock fails with ErrLockHeld when an unreleased lock exists, expired or not; the
	// caller releases an expired one first.
	InsertLock(ctx context.Context, l Lock) (Lock, error)
	ExtendLock(ctx context.Context, id int64, expires time.Time) error
	ReleaseLock(ctx context.Context, id int64, by string, at time.Time) error
	ListActiveLocks(ctx context.Context, now time.Time) ([]Lock, error)
	// LocksInRoots lists active locks in the given roots.
	LocksInRoots(ctx context.Context, rootIDs []int64, now time.Time) ([]Lock, error)
	// MoveLock moves the unreleased locks at from, and below it, to to.
	MoveLock(ctx context.Context, rootID int64, from, to string) error
	// DueLocks returns unreleased locks that have ended (expired) and those ending within warn
	// that have not been warned about yet (warning).
	DueLocks(ctx context.Context, now time.Time, warn time.Duration) (expired, warning []Lock, err error)
	MarkLockWarned(ctx context.Context, id int64) error

	// Folder choices (kb.file_sync_folder_choices).
	ListFolderChoices(ctx context.Context, userID string) ([]FolderChoice, error)
	SetFolderChoice(ctx context.Context, userID string, c FolderChoice, at time.Time) error
}

// SQLSyncStore is the SyncStore on the project database.
type SQLSyncStore struct{ DB func() *sql.DB }

func (s SQLSyncStore) db() (*sql.DB, error) {
	if s.DB == nil || s.DB() == nil {
		return nil, errNoDB
	}
	return s.DB(), nil
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

const fileCols = `file_root_dir_id, path, is_folder, fingerprint, size, modified_at, not_allowed_reason, updated_at`

func scanFileRec(row interface{ Scan(...any) error }) (FileRec, error) {
	var f FileRec
	err := row.Scan(&f.RootID, &f.Path, &f.IsFolder, &f.Fingerprint, &f.Size, &f.ModifiedAt, &f.NotAllowedReason, &f.UpdatedAt)
	return f, err
}

func (s SQLSyncStore) GetFile(ctx context.Context, rootID int64, path string) (FileRec, bool, error) {
	db, err := s.db()
	if err != nil {
		return FileRec{}, false, err
	}
	f, err := scanFileRec(db.QueryRowContext(ctx, `SELECT `+fileCols+` FROM kb.files WHERE file_root_dir_id=$1 AND path=$2`, rootID, path))
	if errors.Is(err, sql.ErrNoRows) {
		return FileRec{}, false, nil
	}
	return f, err == nil, err
}

func (s SQLSyncStore) UpsertFile(ctx context.Context, f FileRec) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO kb.files (file_root_dir_id, path, is_folder, fingerprint, size, modified_at, not_allowed_reason, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,NOW())
		ON CONFLICT (file_root_dir_id, path) DO UPDATE SET is_folder=EXCLUDED.is_folder, fingerprint=EXCLUDED.fingerprint,
		size=EXCLUDED.size, modified_at=EXCLUDED.modified_at, not_allowed_reason=EXCLUDED.not_allowed_reason, updated_at=NOW()`,
		f.RootID, f.Path, f.IsFolder, f.Fingerprint, f.Size, f.ModifiedAt, f.NotAllowedReason)
	return err
}

func (s SQLSyncStore) DeleteFiles(ctx context.Context, rootID int64, path string) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `DELETE FROM kb.files WHERE file_root_dir_id=$1 AND (path=$2 OR path LIKE $3)`, rootID, path, likePrefix(path))
	return err
}

func (s SQLSyncStore) ListFiles(ctx context.Context, rootID int64, prefix, after string, limit int) ([]FileRec, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	q := `SELECT ` + fileCols + ` FROM kb.files WHERE file_root_dir_id=$1 AND path COLLATE "C" > $2`
	args := []any{rootID, after}
	if prefix != "" {
		q += ` AND (path=$3 OR path LIKE $4)`
		args = append(args, prefix, likePrefix(prefix))
	}
	q += ` ORDER BY path COLLATE "C" LIMIT ` + strconv.Itoa(limit)
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FileRec{}
	for rows.Next() {
		f, err := scanFileRec(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s SQLSyncStore) MoveFiles(ctx context.Context, rootID int64, from, to string) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE kb.files SET path = $3 || substr(path, char_length($2)+1), updated_at=NOW()
		WHERE file_root_dir_id=$1 AND (path=$2 OR path LIKE $4)`, rootID, from, to, likePrefix(from))
	return err
}

func (s SQLSyncStore) AppendChange(ctx context.Context, c Change) (Change, error) {
	db, err := s.db()
	if err != nil {
		return Change{}, err
	}
	err = db.QueryRowContext(ctx, `INSERT INTO kb.file_changes (file_root_dir_id, path, old_path, kind, is_folder, fingerprint, size, device_id, user_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id, created_at`,
		c.RootID, c.Path, c.OldPath, c.Kind, c.IsFolder, c.Fingerprint, c.Size, nullID(c.DeviceID), c.UserID).Scan(&c.ID, &c.CreatedAt)
	return c, err
}

func (s SQLSyncStore) ChangesAfter(ctx context.Context, rootIDs []int64, cursor int64, limit int) ([]Change, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id, file_root_dir_id, path, old_path, kind, is_folder, fingerprint, size, COALESCE(device_id,0), user_id, created_at
		FROM kb.file_changes WHERE id > $1 AND file_root_dir_id = ANY($2) ORDER BY id LIMIT `+strconv.Itoa(limit), cursor, pq.Array(rootIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Change{}
	for rows.Next() {
		var c Change
		if err := rows.Scan(&c.ID, &c.RootID, &c.Path, &c.OldPath, &c.Kind, &c.IsFolder, &c.Fingerprint, &c.Size, &c.DeviceID, &c.UserID, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s SQLSyncStore) ChangeRange(ctx context.Context) (int64, int64, bool, error) {
	db, err := s.db()
	if err != nil {
		return 0, 0, false, err
	}
	var lo, hi sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT MIN(id), MAX(id) FROM kb.file_changes`).Scan(&lo, &hi); err != nil {
		return 0, 0, false, err
	}
	return lo.Int64, hi.Int64, lo.Valid, nil
}

func (s SQLSyncStore) PruneChanges(ctx context.Context, before time.Time) (int64, error) {
	return s.prune(ctx, `DELETE FROM kb.file_changes WHERE created_at < $1`, before)
}

func (s SQLSyncStore) prune(ctx context.Context, q string, before time.Time) (int64, error) {
	db, err := s.db()
	if err != nil {
		return 0, err
	}
	res, err := db.ExecContext(ctx, q, before)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

const deviceCols = `id, user_id, name, os, key_hash, created_at, last_seen_at`

func scanDevice(row interface{ Scan(...any) error }) (Device, error) {
	var d Device
	err := row.Scan(&d.ID, &d.UserID, &d.Name, &d.OS, &d.KeyHash, &d.CreatedAt, &d.LastSeenAt)
	return d, err
}

func (s SQLSyncStore) CreateDevice(ctx context.Context, d Device) (Device, error) {
	db, err := s.db()
	if err != nil {
		return Device{}, err
	}
	err = db.QueryRowContext(ctx, `INSERT INTO kb.file_sync_devices (user_id, name, os, key_hash) VALUES ($1,$2,$3,$4)
		RETURNING id, created_at, last_seen_at`, d.UserID, d.Name, d.OS, d.KeyHash).Scan(&d.ID, &d.CreatedAt, &d.LastSeenAt)
	return d, err
}

func (s SQLSyncStore) DeviceByKeyHash(ctx context.Context, hash string) (Device, bool, error) {
	db, err := s.db()
	if err != nil {
		return Device{}, false, err
	}
	d, err := scanDevice(db.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM kb.file_sync_devices WHERE key_hash=$1`, hash))
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, false, nil
	}
	return d, err == nil, err
}

func (s SQLSyncStore) ListDevices(ctx context.Context, userID string) ([]Device, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT `+deviceCols+` FROM kb.file_sync_devices WHERE user_id=$1 ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Device{}
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s SQLSyncStore) DeleteDevice(ctx context.Context, userID string, id int64) (bool, error) {
	db, err := s.db()
	if err != nil {
		return false, err
	}
	res, err := db.ExecContext(ctx, `DELETE FROM kb.file_sync_devices WHERE id=$1 AND user_id=$2`, id, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s SQLSyncStore) TouchDevice(ctx context.Context, id int64, at time.Time) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE kb.file_sync_devices SET last_seen_at=$2 WHERE id=$1`, id, at)
	return err
}

func (s SQLSyncStore) SaveCode(ctx context.Context, c SignInCode) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO kb.file_sync_codes (user_id, code_hash, challenge, expires_at) VALUES ($1,$2,$3,$4)`,
		c.UserID, c.CodeHash, c.Challenge, c.ExpiresAt)
	return err
}

func (s SQLSyncStore) UseCode(ctx context.Context, hash string, now time.Time) (SignInCode, bool, error) {
	db, err := s.db()
	if err != nil {
		return SignInCode{}, false, err
	}
	var c SignInCode
	err = db.QueryRowContext(ctx, `UPDATE kb.file_sync_codes SET used_at=$2 WHERE code_hash=$1 AND used_at IS NULL AND expires_at > $2
		RETURNING id, user_id, code_hash, challenge, expires_at`, hash, now).Scan(&c.ID, &c.UserID, &c.CodeHash, &c.Challenge, &c.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return SignInCode{}, false, nil
	}
	return c, err == nil, err
}

func (s SQLSyncStore) PruneCodes(ctx context.Context, before time.Time) (int64, error) {
	return s.prune(ctx, `DELETE FROM kb.file_sync_codes WHERE expires_at < $1`, before)
}

const eventCols = `id, user_id, COALESCE(device_id,0), COALESCE(file_root_dir_id,0), path, old_path, kind, source, reason, locked_by, assistant, session_id, attribution, created_at`

func scanEvent(row interface{ Scan(...any) error }) (SyncEvent, error) {
	var e SyncEvent
	err := row.Scan(&e.ID, &e.UserID, &e.DeviceID, &e.RootID, &e.Path, &e.OldPath, &e.Kind, &e.Source, &e.Reason, &e.LockedBy, &e.Assistant, &e.SessionID, &e.Attribution, &e.CreatedAt)
	return e, err
}

func (s SQLSyncStore) InsertEvent(ctx context.Context, e SyncEvent) (SyncEvent, error) {
	db, err := s.db()
	if err != nil {
		return SyncEvent{}, err
	}
	if e.Source == "" {
		e.Source = "device"
	}
	err = db.QueryRowContext(ctx, `INSERT INTO kb.file_sync_events (user_id, device_id, file_root_dir_id, path, old_path, kind, source, reason, locked_by, assistant, session_id, attribution)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING id, created_at`,
		e.UserID, nullID(e.DeviceID), nullID(e.RootID), e.Path, e.OldPath, e.Kind, e.Source, e.Reason, e.LockedBy, e.Assistant, e.SessionID, e.Attribution).Scan(&e.ID, &e.CreatedAt)
	return e, err
}

func (s SQLSyncStore) events(ctx context.Context, where string, before int64, limit int, args ...any) ([]SyncEvent, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	if before > 0 {
		args = append(args, before)
		where += ` AND id < $` + strconv.Itoa(len(args))
	}
	rows, err := db.QueryContext(ctx, `SELECT `+eventCols+` FROM kb.file_sync_events WHERE `+where+` ORDER BY id DESC LIMIT `+strconv.Itoa(limit), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SyncEvent{}
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s SQLSyncStore) FileEvents(ctx context.Context, rootID int64, path string, before int64, limit int) ([]SyncEvent, error) {
	return s.events(ctx, `file_root_dir_id=$1 AND path=$2`, before, limit, rootID, path)
}

func (s SQLSyncStore) UserEvents(ctx context.Context, userID string, before int64, limit int) ([]SyncEvent, error) {
	return s.events(ctx, `(user_id=$1 OR locked_by=$1)`, before, limit, userID)
}

func (s SQLSyncStore) TrailEvents(ctx context.Context, rootID int64, path string, before int64, limit int) ([]SyncEvent, error) {
	return s.events(ctx, `file_root_dir_id=$1 AND (path=$2 OR (kind IN ('rename','move') AND left($2, length(path)+1) = path || '/'))`,
		before, limit, rootID, path)
}

func (s SQLSyncStore) PruneEvents(ctx context.Context, before time.Time) (int64, error) {
	return s.prune(ctx, `DELETE FROM kb.file_sync_events WHERE created_at < $1`, before)
}

const lockCols = `id, file_root_dir_id, path, user_id, expires_at, warned, created_at, released_at, released_by`

func scanLock(row interface{ Scan(...any) error }) (Lock, error) {
	var l Lock
	var rel sql.NullTime
	err := row.Scan(&l.ID, &l.RootID, &l.Path, &l.UserID, &l.ExpiresAt, &l.Warned, &l.CreatedAt, &rel, &l.ReleasedBy)
	if rel.Valid {
		t := rel.Time
		l.ReleasedAt = &t
	}
	return l, err
}

func (s SQLSyncStore) locks(ctx context.Context, where string, args ...any) ([]Lock, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT `+lockCols+` FROM kb.file_locks WHERE released_at IS NULL AND `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Lock{}
	for rows.Next() {
		l, err := scanLock(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s SQLSyncStore) ActiveLock(ctx context.Context, rootID int64, path string, now time.Time) (Lock, bool, error) {
	ls, err := s.locks(ctx, `file_root_dir_id=$1 AND path=$2 AND expires_at > $3`, rootID, path, now)
	if err != nil || len(ls) == 0 {
		return Lock{}, false, err
	}
	return ls[0], true, nil
}

func (s SQLSyncStore) InsertLock(ctx context.Context, l Lock) (Lock, error) {
	db, err := s.db()
	if err != nil {
		return Lock{}, err
	}
	err = db.QueryRowContext(ctx, `INSERT INTO kb.file_locks (file_root_dir_id, path, user_id, expires_at) VALUES ($1,$2,$3,$4)
		RETURNING id, created_at`, l.RootID, l.Path, l.UserID, l.ExpiresAt).Scan(&l.ID, &l.CreatedAt)
	var pe *pq.Error
	if errors.As(err, &pe) && pe.Code == "23505" {
		return Lock{}, ErrLockHeld
	}
	return l, err
}

func (s SQLSyncStore) ExtendLock(ctx context.Context, id int64, expires time.Time) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE kb.file_locks SET expires_at=$2, warned=FALSE WHERE id=$1 AND released_at IS NULL`, id, expires)
	return err
}

func (s SQLSyncStore) ReleaseLock(ctx context.Context, id int64, by string, at time.Time) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE kb.file_locks SET released_at=$3, released_by=$2 WHERE id=$1 AND released_at IS NULL`, id, by, at)
	return err
}

func (s SQLSyncStore) ListActiveLocks(ctx context.Context, now time.Time) ([]Lock, error) {
	return s.locks(ctx, `expires_at > $1`, now)
}

func (s SQLSyncStore) LocksInRoots(ctx context.Context, rootIDs []int64, now time.Time) ([]Lock, error) {
	return s.locks(ctx, `expires_at > $1 AND file_root_dir_id = ANY($2)`, now, pq.Array(rootIDs))
}

func (s SQLSyncStore) MoveLock(ctx context.Context, rootID int64, from, to string) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE kb.file_locks SET path = $3 || substr(path, char_length($2)+1)
		WHERE file_root_dir_id=$1 AND (path=$2 OR path LIKE $4) AND released_at IS NULL`, rootID, from, to, likePrefix(from))
	return err
}

func (s SQLSyncStore) DueLocks(ctx context.Context, now time.Time, warn time.Duration) ([]Lock, []Lock, error) {
	expired, err := s.locks(ctx, `expires_at <= $1`, now)
	if err != nil {
		return nil, nil, err
	}
	warning, err := s.locks(ctx, `expires_at > $1 AND expires_at <= $2 AND NOT warned`, now, now.Add(warn))
	return expired, warning, err
}

func (s SQLSyncStore) MarkLockWarned(ctx context.Context, id int64) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE kb.file_locks SET warned=TRUE WHERE id=$1`, id)
	return err
}

func (s SQLSyncStore) ListFolderChoices(ctx context.Context, userID string) ([]FolderChoice, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT file_root_dir_id, path, enabled FROM kb.file_sync_folder_choices WHERE user_id=$1 ORDER BY file_root_dir_id, path`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FolderChoice{}
	for rows.Next() {
		var c FolderChoice
		if err := rows.Scan(&c.RootID, &c.Path, &c.Enabled); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s SQLSyncStore) SetFolderChoice(ctx context.Context, userID string, c FolderChoice, at time.Time) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO kb.file_sync_folder_choices (user_id, file_root_dir_id, path, enabled, updated_at) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (user_id, file_root_dir_id, path) DO UPDATE SET enabled=EXCLUDED.enabled, updated_at=EXCLUDED.updated_at`,
		userID, c.RootID, c.Path, c.Enabled, at)
	return err
}

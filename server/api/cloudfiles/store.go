package cloudfiles

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/lib/pq"
)

// Root is one row of kb.file_root_dirs.
type Root struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Folder      string    `json:"folder"`
	Kind        string    `json:"kind"`
	ForNewUsers bool      `json:"for_new_users"`
	CreatedBy   string    `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Draft is one row of kb.file_drafts.
type Draft struct {
	UserID          string    `json:"-"`
	RootID          int64     `json:"-"`
	Path            string    `json:"-"`
	Body            string    `json:"body"`
	BaseFingerprint string    `json:"base_fingerprint"`
	EditorID        string    `json:"editor_id"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// Version is one row of kb.file_versions.
type Version struct {
	ID          int64  `json:"id"`
	RootID      int64  `json:"-"`
	Path        string `json:"-"`
	Fingerprint string `json:"fingerprint"`
	Size        int64  `json:"size"`
	Source      string `json:"source"`
	UserID      string `json:"user_id"`
	// DeviceID is the device that wrote a version of source "device"; 0 otherwise.
	DeviceID  int64     `json:"device_id,omitempty"`
	Kept      bool      `json:"kept"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TrashItem is one row of kb.file_trash_items.
type TrashItem struct {
	ID        int64     `json:"id"`
	RootID    int64     `json:"-"`
	Path      string    `json:"-"`
	IsFolder  bool      `json:"is_folder"`
	FileCount int       `json:"file_count"`
	Size      int64     `json:"size"`
	DeletedBy string    `json:"deleted_by"`
	DeletedAt time.Time `json:"deleted_at"`
}

// Store reads and writes the file service's tables.
type Store interface {
	ListRoots(ctx context.Context) ([]Root, error)
	GetRoot(ctx context.Context, id int64) (Root, bool, error)
	CreateRoot(ctx context.Context, r Root, firstOwner string) (Root, error)
	UpdateRoot(ctx context.Context, r Root) error
	DeleteRoot(ctx context.Context, id int64) error
	CountRootUsers(ctx context.Context, id int64) (int, error)
	CloudRoot(ctx context.Context, userID string) (Root, bool, error)

	GrantsForRoot(ctx context.Context, rootID int64) ([]Grant, error)
	GrantsForCaller(ctx context.Context, userID string, roles []string) ([]Grant, error)
	SaveGrant(ctx context.Context, g Grant) (Grant, error)
	GetGrant(ctx context.Context, id int64) (Grant, bool, error)
	DeleteGrant(ctx context.Context, id int64) error
	MovePaths(ctx context.Context, rootID int64, from, to string) error

	GetDraft(ctx context.Context, userID string, rootID int64, path string) (Draft, bool, error)
	SaveDraft(ctx context.Context, d Draft) error
	DeleteDraft(ctx context.Context, userID string, rootID int64, path string) error
	DraftPaths(ctx context.Context, userID string, rootID int64, dir string) (map[string]bool, error)

	NewestVersion(ctx context.Context, rootID int64, path string) (Version, bool, error)
	InsertVersion(ctx context.Context, v Version) (Version, error)
	ReplaceVersion(ctx context.Context, id int64, fingerprint string, size int64) error
	ListVersions(ctx context.Context, rootID int64, path string) ([]Version, error)
	GetVersion(ctx context.Context, id int64) (Version, bool, error)
	SetVersionKept(ctx context.Context, id int64, kept bool) error
	// PruneVersions returns the versions it removed (root and path only).
	PruneVersions(ctx context.Context, before time.Time, max int) ([]Version, error)
	Fingerprints(ctx context.Context, rootID int64) (map[string]bool, error)
	DeletePathRecords(ctx context.Context, rootID int64, path string) error

	WorkspaceStore

	InsertTrash(ctx context.Context, t TrashItem) (TrashItem, error)
	ListTrash(ctx context.Context, rootIDs []int64, since time.Time) ([]TrashItem, error)
	GetTrash(ctx context.Context, id int64) (TrashItem, bool, error)
	DeleteTrash(ctx context.Context, id int64) error
	ExpiredTrash(ctx context.Context, before time.Time) ([]TrashItem, error)
}

// SQLStore is the Store on the project database.
type SQLStore struct{ DB func() *sql.DB }

var errNoDB = errors.New("project database unavailable")

func (s SQLStore) db() (*sql.DB, error) {
	if s.DB == nil || s.DB() == nil {
		return nil, errNoDB
	}
	return s.DB(), nil
}

// likePrefix escapes a path for a LIKE 'path/%' pattern.
func likePrefix(p string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(p) + "/%"
}

const rootCols = `id, name, folder, kind, for_new_users, created_by, created_at, updated_at`

func scanRoot(row interface{ Scan(...any) error }) (Root, error) {
	var r Root
	err := row.Scan(&r.ID, &r.Name, &r.Folder, &r.Kind, &r.ForNewUsers, &r.CreatedBy, &r.CreatedAt, &r.UpdatedAt)
	return r, err
}

func (s SQLStore) ListRoots(ctx context.Context) ([]Root, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT `+rootCols+` FROM kb.file_root_dirs ORDER BY lower(name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Root{}
	for rows.Next() {
		r, err := scanRoot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s SQLStore) GetRoot(ctx context.Context, id int64) (Root, bool, error) {
	db, err := s.db()
	if err != nil {
		return Root{}, false, err
	}
	r, err := scanRoot(db.QueryRowContext(ctx, `SELECT `+rootCols+` FROM kb.file_root_dirs WHERE id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Root{}, false, nil
	}
	return r, err == nil, err
}

// CreateRoot adds a root. A root for new users takes the mark from any other; the first user
// root gets it anyway. A shared root's first owner gets an own grant on the whole root.
func (s SQLStore) CreateRoot(ctx context.Context, r Root, firstOwner string) (Root, error) {
	db, err := s.db()
	if err != nil {
		return Root{}, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Root{}, err
	}
	defer tx.Rollback()
	if (r.Kind == "user" || r.Kind == "workspace") && !r.ForNewUsers {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM kb.file_root_dirs WHERE kind = $1`, r.Kind).Scan(&n); err != nil {
			return Root{}, err
		}
		r.ForNewUsers = n == 0
	}
	if r.ForNewUsers {
		if _, err := tx.ExecContext(ctx, `UPDATE kb.file_root_dirs SET for_new_users = FALSE, updated_at = NOW() WHERE for_new_users AND kind = $1`, r.Kind); err != nil {
			return Root{}, err
		}
	}
	created, err := scanRoot(tx.QueryRowContext(ctx, `INSERT INTO kb.file_root_dirs (name, folder, kind, for_new_users, created_by)
		VALUES ($1, $2, $3, $4, $5) RETURNING `+rootCols, r.Name, r.Folder, r.Kind, r.ForNewUsers, r.CreatedBy))
	if err != nil {
		return Root{}, err
	}
	if r.Kind == "shared" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO kb.file_access_controls
			(file_root_dir_id, path, principal_type, principal, access_level, include_subfolders, created_by)
			VALUES ($1, '', 'user', $2, 'own', TRUE, $3)`, created.ID, firstOwner, r.CreatedBy); err != nil {
			return Root{}, err
		}
	}
	return created, tx.Commit()
}

func (s SQLStore) UpdateRoot(ctx context.Context, r Root) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if r.ForNewUsers {
		if _, err := tx.ExecContext(ctx, `UPDATE kb.file_root_dirs SET for_new_users = FALSE, updated_at = NOW() WHERE for_new_users AND id <> $1 AND kind = $2`, r.ID, r.Kind); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE kb.file_root_dirs SET name = $2, folder = $3, for_new_users = $4, updated_at = NOW() WHERE id = $1`,
		r.ID, r.Name, r.Folder, r.ForNewUsers); err != nil {
		return err
	}
	return tx.Commit()
}

func (s SQLStore) DeleteRoot(ctx context.Context, id int64) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `DELETE FROM kb.file_root_dirs WHERE id = $1`, id)
	return err
}

func (s SQLStore) CountRootUsers(ctx context.Context, id int64) (int, error) {
	db, err := s.db()
	if err != nil {
		return 0, err
	}
	var n int
	err = db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM kb.cloud_file_users WHERE file_root_dir_id = $1)
		+ (SELECT count(*) FROM kb.workspaces WHERE file_root_dir_id = $1)`, id).Scan(&n)
	return n, err
}

// CloudRoot returns the user root that holds the user's Cloud Files, recording the root for new
// users on first use. It reports false when there is no user root at all.
func (s SQLStore) CloudRoot(ctx context.Context, userID string) (Root, bool, error) {
	db, err := s.db()
	if err != nil {
		return Root{}, false, err
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO kb.cloud_file_users (user_id, file_root_dir_id)
		SELECT $1, id FROM kb.file_root_dirs WHERE kind = 'user' AND for_new_users
		ON CONFLICT (user_id) DO NOTHING`, userID); err != nil {
		return Root{}, false, err
	}
	r, err := scanRoot(db.QueryRowContext(ctx, `SELECT `+prefixCols("r", rootCols)+`
		FROM kb.cloud_file_users u JOIN kb.file_root_dirs r ON r.id = u.file_root_dir_id WHERE u.user_id = $1`, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return Root{}, false, nil
	}
	return r, err == nil, err
}

func prefixCols(alias, cols string) string {
	parts := strings.Split(cols, ",")
	for i, p := range parts {
		parts[i] = alias + "." + strings.TrimSpace(p)
	}
	return strings.Join(parts, ", ")
}

const grantCols = `id, file_root_dir_id, path, principal_type, principal, access_level, include_subfolders, created_by, created_at`

func scanGrants(rows *sql.Rows) ([]Grant, error) {
	defer rows.Close()
	out := []Grant{}
	for rows.Next() {
		var g Grant
		if err := rows.Scan(&g.ID, &g.RootID, &g.Path, &g.PrincipalType, &g.Principal, &g.AccessLevel, &g.IncludeSubfolders, &g.CreatedBy, &g.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s SQLStore) GrantsForRoot(ctx context.Context, rootID int64) ([]Grant, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT `+grantCols+` FROM kb.file_access_controls WHERE file_root_dir_id = $1 ORDER BY path, id`, rootID)
	if err != nil {
		return nil, err
	}
	return scanGrants(rows)
}

// GrantsForCaller returns the grants naming the user or any of the roles; the caller still
// checks roles against the configured valid roles.
func (s SQLStore) GrantsForCaller(ctx context.Context, userID string, roles []string) ([]Grant, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	lower := make([]string, 0, len(roles))
	for _, r := range roles {
		lower = append(lower, strings.ToLower(strings.TrimSpace(r)))
	}
	rows, err := db.QueryContext(ctx, `SELECT `+grantCols+` FROM kb.file_access_controls
		WHERE (principal_type = 'user' AND principal = $1) OR (principal_type = 'role' AND lower(btrim(principal)) = ANY($2))
		ORDER BY file_root_dir_id, path, id`, userID, pq.Array(lower))
	if err != nil {
		return nil, err
	}
	return scanGrants(rows)
}

func (s SQLStore) SaveGrant(ctx context.Context, g Grant) (Grant, error) {
	db, err := s.db()
	if err != nil {
		return Grant{}, err
	}
	err = db.QueryRowContext(ctx, `INSERT INTO kb.file_access_controls
		(file_root_dir_id, path, principal_type, principal, access_level, include_subfolders, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (file_root_dir_id, path, principal_type, principal)
		DO UPDATE SET access_level = EXCLUDED.access_level, include_subfolders = EXCLUDED.include_subfolders
		RETURNING id, created_at`, g.RootID, g.Path, g.PrincipalType, g.Principal, g.AccessLevel, g.IncludeSubfolders, g.CreatedBy).
		Scan(&g.ID, &g.CreatedAt)
	return g, err
}

func (s SQLStore) GetGrant(ctx context.Context, id int64) (Grant, bool, error) {
	db, err := s.db()
	if err != nil {
		return Grant{}, false, err
	}
	rows, err := db.QueryContext(ctx, `SELECT `+grantCols+` FROM kb.file_access_controls WHERE id = $1`, id)
	if err != nil {
		return Grant{}, false, err
	}
	grants, err := scanGrants(rows)
	if err != nil || len(grants) == 0 {
		return Grant{}, false, err
	}
	return grants[0], true, nil
}

func (s SQLStore) DeleteGrant(ctx context.Context, id int64) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `DELETE FROM kb.file_access_controls WHERE id = $1`, id)
	return err
}

// MovePaths moves the grants, drafts and versions on a path and below it to a new path.
func (s SQLStore) MovePaths(ctx context.Context, rootID int64, from, to string) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"kb.file_access_controls", "kb.file_drafts", "kb.file_versions"} {
		if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET path = $3 || substr(path, length($2) + 1)
			WHERE file_root_dir_id = $1 AND (path = $2 OR path LIKE $4 ESCAPE '\')`, rootID, from, to, likePrefix(from)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s SQLStore) GetDraft(ctx context.Context, userID string, rootID int64, path string) (Draft, bool, error) {
	db, err := s.db()
	if err != nil {
		return Draft{}, false, err
	}
	d := Draft{UserID: userID, RootID: rootID, Path: path}
	err = db.QueryRowContext(ctx, `SELECT body, base_fingerprint, editor_id, updated_at FROM kb.file_drafts
		WHERE user_id = $1 AND file_root_dir_id = $2 AND path = $3`, userID, rootID, path).
		Scan(&d.Body, &d.BaseFingerprint, &d.EditorID, &d.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Draft{}, false, nil
	}
	return d, err == nil, err
}

func (s SQLStore) SaveDraft(ctx context.Context, d Draft) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO kb.file_drafts (user_id, file_root_dir_id, path, body, base_fingerprint, editor_id)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (user_id, file_root_dir_id, path) DO UPDATE SET body = EXCLUDED.body,
			base_fingerprint = EXCLUDED.base_fingerprint, editor_id = EXCLUDED.editor_id, updated_at = NOW()`,
		d.UserID, d.RootID, d.Path, d.Body, d.BaseFingerprint, d.EditorID)
	return err
}

func (s SQLStore) DeleteDraft(ctx context.Context, userID string, rootID int64, path string) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `DELETE FROM kb.file_drafts WHERE user_id = $1 AND file_root_dir_id = $2 AND path = $3`, userID, rootID, path)
	return err
}

// DraftPaths returns the paths of the user's drafts of files directly in a folder.
func (s SQLStore) DraftPaths(ctx context.Context, userID string, rootID int64, dir string) (map[string]bool, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	pattern := likePrefix(dir)
	if dir == "" {
		pattern = "%"
	}
	rows, err := db.QueryContext(ctx, `SELECT path FROM kb.file_drafts WHERE user_id = $1 AND file_root_dir_id = $2 AND path LIKE $3 ESCAPE '\'`,
		userID, rootID, pattern)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		if parentRel(p) == dir {
			out[p] = true
		}
	}
	return out, rows.Err()
}

const versionCols = `id, file_root_dir_id, path, fingerprint, size, source, user_id, COALESCE(device_id, 0), kept, created_at, updated_at`

func scanVersions(rows *sql.Rows) ([]Version, error) {
	defer rows.Close()
	out := []Version{}
	for rows.Next() {
		var v Version
		if err := rows.Scan(&v.ID, &v.RootID, &v.Path, &v.Fingerprint, &v.Size, &v.Source, &v.UserID, &v.DeviceID, &v.Kept, &v.CreatedAt, &v.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s SQLStore) queryVersions(ctx context.Context, query string, args ...any) ([]Version, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return scanVersions(rows)
}

func (s SQLStore) NewestVersion(ctx context.Context, rootID int64, path string) (Version, bool, error) {
	vs, err := s.queryVersions(ctx, `SELECT `+versionCols+` FROM kb.file_versions WHERE file_root_dir_id = $1 AND path = $2
		ORDER BY created_at DESC, id DESC LIMIT 1`, rootID, path)
	if err != nil || len(vs) == 0 {
		return Version{}, false, err
	}
	return vs[0], true, nil
}

func (s SQLStore) InsertVersion(ctx context.Context, v Version) (Version, error) {
	db, err := s.db()
	if err != nil {
		return Version{}, err
	}
	err = db.QueryRowContext(ctx, `INSERT INTO kb.file_versions (file_root_dir_id, path, fingerprint, size, source, user_id, device_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id, created_at, updated_at`,
		v.RootID, v.Path, v.Fingerprint, v.Size, v.Source, v.UserID, nullID(v.DeviceID)).Scan(&v.ID, &v.CreatedAt, &v.UpdatedAt)
	return v, err
}

func (s SQLStore) ReplaceVersion(ctx context.Context, id int64, fingerprint string, size int64) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE kb.file_versions SET fingerprint = $2, size = $3, updated_at = NOW() WHERE id = $1`, id, fingerprint, size)
	return err
}

func (s SQLStore) ListVersions(ctx context.Context, rootID int64, path string) ([]Version, error) {
	return s.queryVersions(ctx, `SELECT `+versionCols+` FROM kb.file_versions WHERE file_root_dir_id = $1 AND path = $2
		ORDER BY created_at DESC, id DESC`, rootID, path)
}

func (s SQLStore) GetVersion(ctx context.Context, id int64) (Version, bool, error) {
	vs, err := s.queryVersions(ctx, `SELECT `+versionCols+` FROM kb.file_versions WHERE id = $1`, id)
	if err != nil || len(vs) == 0 {
		return Version{}, false, err
	}
	return vs[0], true, nil
}

func (s SQLStore) SetVersionKept(ctx context.Context, id int64, kept bool) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE kb.file_versions SET kept = $2 WHERE id = $1`, id, kept)
	return err
}

// PruneVersions removes versions older than before, and the oldest beyond max per file, except
// kept versions and each file's newest version.
func (s SQLStore) PruneVersions(ctx context.Context, before time.Time, max int) ([]Version, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `DELETE FROM kb.file_versions WHERE id IN (
		SELECT id FROM (
			SELECT id, kept, created_at,
				row_number() OVER (PARTITION BY file_root_dir_id, path ORDER BY created_at DESC, id DESC) AS rn
			FROM kb.file_versions) v
		WHERE NOT kept AND rn > 1 AND (created_at < $1 OR rn > $2))
		RETURNING file_root_dir_id, path`, before, max)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Version{}
	for rows.Next() {
		var v Version
		if err := rows.Scan(&v.RootID, &v.Path); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s SQLStore) Fingerprints(ctx context.Context, rootID int64) (map[string]bool, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT fingerprint FROM kb.file_versions WHERE file_root_dir_id = $1`, rootID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var fp string
		if err := rows.Scan(&fp); err != nil {
			return nil, err
		}
		out[fp] = true
	}
	return out, rows.Err()
}

// DeletePathRecords removes the versions and drafts on a path and below it.
func (s SQLStore) DeletePathRecords(ctx context.Context, rootID int64, path string) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	for _, table := range []string{"kb.file_versions", "kb.file_drafts"} {
		if _, err := db.ExecContext(ctx, `DELETE FROM `+table+` WHERE file_root_dir_id = $1 AND (path = $2 OR path LIKE $3 ESCAPE '\')`,
			rootID, path, likePrefix(path)); err != nil {
			return err
		}
	}
	return nil
}

const trashCols = `id, file_root_dir_id, path, is_folder, file_count, size, deleted_by, deleted_at`

func (s SQLStore) queryTrash(ctx context.Context, query string, args ...any) ([]TrashItem, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TrashItem{}
	for rows.Next() {
		var t TrashItem
		if err := rows.Scan(&t.ID, &t.RootID, &t.Path, &t.IsFolder, &t.FileCount, &t.Size, &t.DeletedBy, &t.DeletedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s SQLStore) InsertTrash(ctx context.Context, t TrashItem) (TrashItem, error) {
	db, err := s.db()
	if err != nil {
		return TrashItem{}, err
	}
	err = db.QueryRowContext(ctx, `INSERT INTO kb.file_trash_items (file_root_dir_id, path, is_folder, file_count, size, deleted_by)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id, deleted_at`, t.RootID, t.Path, t.IsFolder, t.FileCount, t.Size, t.DeletedBy).
		Scan(&t.ID, &t.DeletedAt)
	return t, err
}

func (s SQLStore) ListTrash(ctx context.Context, rootIDs []int64, since time.Time) ([]TrashItem, error) {
	return s.queryTrash(ctx, `SELECT `+trashCols+` FROM kb.file_trash_items WHERE file_root_dir_id = ANY($1) AND deleted_at >= $2
		ORDER BY deleted_at DESC, id DESC`, pq.Array(rootIDs), since)
}

func (s SQLStore) GetTrash(ctx context.Context, id int64) (TrashItem, bool, error) {
	items, err := s.queryTrash(ctx, `SELECT `+trashCols+` FROM kb.file_trash_items WHERE id = $1`, id)
	if err != nil || len(items) == 0 {
		return TrashItem{}, false, err
	}
	return items[0], true, nil
}

func (s SQLStore) DeleteTrash(ctx context.Context, id int64) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `DELETE FROM kb.file_trash_items WHERE id = $1`, id)
	return err
}

func (s SQLStore) ExpiredTrash(ctx context.Context, before time.Time) ([]TrashItem, error) {
	return s.queryTrash(ctx, `SELECT `+trashCols+` FROM kb.file_trash_items WHERE deleted_at < $1 ORDER BY id`, before)
}

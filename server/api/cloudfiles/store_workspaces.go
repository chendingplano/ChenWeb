package cloudfiles

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"github.com/lib/pq"
)

// Workspace is one row of kb.workspaces (openspec chat-workspaces). Path is relative to the
// root's folder: "<user id>/ws-<id>" for a server workspace, "" for a host workspace.
type Workspace struct {
	ID         int64      `json:"id"`
	UserID     string     `json:"-"`
	Name       string     `json:"name"`
	RootID     int64      `json:"-"`
	Path       string     `json:"-"`
	Kind       string     `json:"kind"`
	SizeBytes  int64      `json:"size_bytes"`
	MeasuredAt *time.Time `json:"measured_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	DeletedAt  *time.Time `json:"-"`
	CreatedAt  time.Time  `json:"created_at"`
}

// HostEntry is a host workspace from the configuration, already checked.
type HostEntry struct {
	Name, Path, Owner string
}

// WorkspaceStore reads and writes kb.workspaces.
type WorkspaceStore interface {
	ListWorkspaces(ctx context.Context, userID string, withDeleted bool) ([]Workspace, error)
	GetWorkspace(ctx context.Context, id int64) (Workspace, bool, error)
	CreateWorkspace(ctx context.Context, userID, name string, rootID int64) (Workspace, error)
	RenameWorkspace(ctx context.Context, id int64, name string) error
	SetWorkspaceDeleted(ctx context.Context, id int64, deleted bool) error
	PurgeWorkspace(ctx context.Context, rootID int64, path string) error
	ServerWorkspaces(ctx context.Context) ([]Workspace, error)
	SetWorkspaceSize(ctx context.Context, id, size int64) error
	TouchWorkspace(ctx context.Context, id int64) error
	ForNewRoot(ctx context.Context, kind string) (Root, bool, error)
	SyncHostWorkspaces(ctx context.Context, hosts []HostEntry) error
}

const workspaceCols = `id, user_id, name, file_root_dir_id, path, workspace_kind, size_bytes, measured_at, last_used_at, deleted_at, created_at`

func (s SQLStore) queryWorkspaces(ctx context.Context, query string, args ...any) ([]Workspace, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Workspace{}
	for rows.Next() {
		var w Workspace
		if err := rows.Scan(&w.ID, &w.UserID, &w.Name, &w.RootID, &w.Path, &w.Kind, &w.SizeBytes, &w.MeasuredAt, &w.LastUsedAt, &w.DeletedAt, &w.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s SQLStore) ListWorkspaces(ctx context.Context, userID string, withDeleted bool) ([]Workspace, error) {
	return s.queryWorkspaces(ctx, `SELECT `+workspaceCols+` FROM kb.workspaces WHERE user_id = $1 AND ($2 OR deleted_at IS NULL)
		ORDER BY workspace_kind DESC, created_at, id`, userID, withDeleted)
}

func (s SQLStore) GetWorkspace(ctx context.Context, id int64) (Workspace, bool, error) {
	ws, err := s.queryWorkspaces(ctx, `SELECT `+workspaceCols+` FROM kb.workspaces WHERE id = $1`, id)
	if err != nil || len(ws) == 0 {
		return Workspace{}, false, err
	}
	return ws[0], true, nil
}

// CreateWorkspace adds a server workspace; its folder is <user id>/ws-<id>.
func (s SQLStore) CreateWorkspace(ctx context.Context, userID, name string, rootID int64) (Workspace, error) {
	db, err := s.db()
	if err != nil {
		return Workspace{}, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Workspace{}, err
	}
	defer tx.Rollback()
	var id int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO kb.workspaces (user_id, name, file_root_dir_id, workspace_kind)
		VALUES ($1, $2, $3, 'server') RETURNING id`, userID, name, rootID).Scan(&id); err != nil {
		return Workspace{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE kb.workspaces SET path = $2 WHERE id = $1`, id, userID+"/ws-"+strconv.FormatInt(id, 10)); err != nil {
		return Workspace{}, err
	}
	if err := tx.Commit(); err != nil {
		return Workspace{}, err
	}
	w, _, err := s.GetWorkspace(ctx, id)
	return w, err
}

func (s SQLStore) exec(ctx context.Context, query string, args ...any) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, query, args...)
	return err
}

func (s SQLStore) RenameWorkspace(ctx context.Context, id int64, name string) error {
	return s.exec(ctx, `UPDATE kb.workspaces SET name = $2, updated_at = NOW() WHERE id = $1`, id, name)
}

func (s SQLStore) SetWorkspaceDeleted(ctx context.Context, id int64, deleted bool) error {
	return s.exec(ctx, `UPDATE kb.workspaces SET deleted_at = CASE WHEN $2 THEN NOW() END, updated_at = NOW() WHERE id = $1`, id, deleted)
}

// PurgeWorkspace removes a deleted workspace's row once its folder has left the trash for good.
func (s SQLStore) PurgeWorkspace(ctx context.Context, rootID int64, path string) error {
	return s.exec(ctx, `DELETE FROM kb.workspaces WHERE file_root_dir_id = $1 AND path = $2 AND deleted_at IS NOT NULL`, rootID, path)
}

func (s SQLStore) ServerWorkspaces(ctx context.Context) ([]Workspace, error) {
	return s.queryWorkspaces(ctx, `SELECT `+workspaceCols+` FROM kb.workspaces WHERE workspace_kind = 'server' AND deleted_at IS NULL ORDER BY id`)
}

func (s SQLStore) SetWorkspaceSize(ctx context.Context, id, size int64) error {
	return s.exec(ctx, `UPDATE kb.workspaces SET size_bytes = $2, measured_at = NOW() WHERE id = $1`, id, size)
}

func (s SQLStore) TouchWorkspace(ctx context.Context, id int64) error {
	return s.exec(ctx, `UPDATE kb.workspaces SET last_used_at = NOW() WHERE id = $1`, id)
}

func (s SQLStore) ForNewRoot(ctx context.Context, kind string) (Root, bool, error) {
	db, err := s.db()
	if err != nil {
		return Root{}, false, err
	}
	r, err := scanRoot(db.QueryRowContext(ctx, `SELECT `+rootCols+` FROM kb.file_root_dirs WHERE kind = $1 AND for_new_users`, kind))
	if errors.Is(err, sql.ErrNoRows) {
		return Root{}, false, nil
	}
	return r, err == nil, err
}

// SyncHostWorkspaces makes each host entry a file root of kind host with one workspace of its
// owner, and removes host roots no longer configured.
func (s SQLStore) SyncHostWorkspaces(ctx context.Context, hosts []HostEntry) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	folders := make([]string, 0, len(hosts))
	for _, h := range hosts {
		folders = append(folders, h.Path)
		var rootID int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO kb.file_root_dirs (name, folder, kind, created_by)
			VALUES ($1, $2, 'host', 'config')
			ON CONFLICT (folder) DO UPDATE SET name = EXCLUDED.name, updated_at = NOW()
			WHERE kb.file_root_dirs.kind = 'host'
			RETURNING id`, "host: "+h.Name, h.Path).Scan(&rootID); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE kb.workspaces SET user_id = $2, name = $3, updated_at = NOW()
			WHERE file_root_dir_id = $1`, rootID, h.Owner, h.Name)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			if _, err := tx.ExecContext(ctx, `INSERT INTO kb.workspaces (user_id, name, file_root_dir_id, path, workspace_kind)
				VALUES ($1, $2, $3, '', 'host')`, h.Owner, h.Name, rootID); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM kb.file_root_dirs WHERE kind = 'host' AND NOT (folder = ANY($1))`, pq.Array(folders)); err != nil {
		return err
	}
	return tx.Commit()
}

package kbhandler

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/lib/pq"

	"github.com/chendingplano/deepdoc/server/api/pageconfighandler"
	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
)

// Store access (openspec knowledge-store-membership, capability knowledge-store-access).
// A user may use a store (search it, upload into it, add or remove its documents) when the
// store is active and the user holds one of its access roles that [system].access_roles also
// lists. An empty list allows no one. The role check is the one menus and document groups use.

// storeAccess is what an access decision needs to know about one store.
type storeAccess struct {
	ID         int64
	Name       string
	Status     string
	Subject    string
	AccessRole []string // nil: never set (filled at server start)
}

// storeAccessError carries the HTTP status and message of a refused store list.
type storeAccessError struct {
	Status  int
	Message string
}

func (e *storeAccessError) Error() string { return e.Message }

func refuse(status int, format string, args ...any) *storeAccessError {
	return &storeAccessError{Status: status, Message: fmt.Sprintf(format, args...)}
}

// normalizeSubject is the form subjects are compared in: trimmed, inner spaces collapsed,
// lower case.
func normalizeSubject(subject string) string {
	return strings.ToLower(strings.Join(strings.Fields(subject), " "))
}

// decodeAccessRole reads a stored access-role list; NULL stays nil.
func decodeAccessRole(raw []byte) []string {
	if raw == nil {
		return nil
	}
	roles := []string{}
	if err := json.Unmarshal(raw, &roles); err != nil {
		return []string{}
	}
	return roles
}

func canUseStore(user *ApiTypes.UserInfo, store storeAccess) bool {
	if user == nil || store.Status != "active" || store.AccessRole == nil {
		return false
	}
	return pageconfighandler.RoleAllowed(store.AccessRole, user.Roles, appconfig.GetAccessRoles(nil))
}

// canManageStoreAccess is the interim rule for changing a store's access roles, until store
// management gets its own access control: administrators and owners, or role admin or root.
func canManageStoreAccess(user *ApiTypes.UserInfo) bool {
	if user == nil {
		return false
	}
	if user.Admin || user.IsOwner {
		return true
	}
	for _, role := range user.Roles {
		switch strings.ToLower(strings.TrimSpace(role)) {
		case "admin", "root":
			return true
		}
	}
	return false
}

const storeAccessColumns = `id, name, status, COALESCE(subject, ''), access_role`

func scanStoreAccessRows(rows *sql.Rows) ([]storeAccess, error) {
	defer rows.Close()
	out := []storeAccess{}
	for rows.Next() {
		var (
			s    storeAccess
			role []byte
		)
		if err := rows.Scan(&s.ID, &s.Name, &s.Status, &s.Subject, &role); err != nil {
			return nil, err
		}
		s.AccessRole = decodeAccessRole(role)
		out = append(out, s)
	}
	return out, rows.Err()
}

// loadStoresByID returns the stores with the given IDs, keyed by ID.
func loadStoresByID(ctx context.Context, db *sql.DB, ids []int64) (map[int64]storeAccess, error) {
	out := map[int64]storeAccess{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT `+storeAccessColumns+` FROM `+knowledgeStoresTable+` WHERE id = ANY($1)`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	stores, err := scanStoreAccessRows(rows)
	if err != nil {
		return nil, err
	}
	for _, s := range stores {
		out[s.ID] = s
	}
	return out, nil
}

// loadStoresBySubject returns the stores of each requested subject, keyed by normalized subject.
func loadStoresBySubject(ctx context.Context, db *sql.DB, subjects []string) (map[string][]storeAccess, error) {
	out := map[string][]storeAccess{}
	keys := make([]string, 0, len(subjects))
	for _, s := range subjects {
		if k := normalizeSubject(s); k != "" {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT `+storeAccessColumns+` FROM `+knowledgeStoresTable+`
WHERE subject IS NOT NULL AND lower(btrim(subject)) = ANY($1) ORDER BY id`, pq.Array(keys))
	if err != nil {
		return nil, err
	}
	stores, err := scanStoreAccessRows(rows)
	if err != nil {
		return nil, err
	}
	for _, s := range stores {
		k := normalizeSubject(s.Subject)
		out[k] = append(out[k], s)
	}
	return out, nil
}

// parseStoreIDList reads store IDs from repeated values, each possibly comma-separated, keeping
// the first occurrence order.
func parseStoreIDList(values []string) ([]int64, error) {
	ids := []int64{}
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			id, err := strconv.ParseInt(part, 10, 64)
			if err != nil || id <= 0 {
				return nil, fmt.Errorf("invalid knowledge store id %q", part)
			}
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	return ids, nil
}

// parseSubjectList reads subjects from repeated values, each possibly comma-separated.
func parseSubjectList(values []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			part = strings.Join(strings.Fields(part), " ")
			if part == "" || seen[normalizeSubject(part)] {
				continue
			}
			seen[normalizeSubject(part)] = true
			out = append(out, part)
		}
	}
	return out
}

// requireUsableStores checks that every listed store exists, is active and may be used by the
// user. The order is kept; the first store is the home store of new documents.
func requireUsableStores(ctx context.Context, db *sql.DB, user *ApiTypes.UserInfo, ids []int64) error {
	if len(ids) == 0 {
		return refuse(http.StatusBadRequest, "at least one knowledge store is required")
	}
	stores, err := loadStoresByID(ctx, db, ids)
	if err != nil {
		return err
	}
	for _, id := range ids {
		s, ok := stores[id]
		switch {
		case !ok:
			return refuse(http.StatusBadRequest, "knowledge store %d does not exist", id)
		case s.Status != "active":
			return refuse(http.StatusBadRequest, "knowledge store %d (%s) is not active", id, s.Name)
		case !canUseStore(user, s):
			return refuse(http.StatusForbidden, "you may not use knowledge store %d (%s)", id, s.Name)
		}
	}
	return nil
}

// addStoreMemberships makes the document a member of each store; existing memberships stay.
func addStoreMemberships(ctx context.Context, q interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, inputID int64, storeIDs []int64, addedBy string) error {
	if len(storeIDs) == 0 {
		return nil
	}
	_, err := q.ExecContext(ctx, `
INSERT INTO kb.knowledge_store_inputs (knowledge_store_id, input_id, added_by)
SELECT unnest($1::bigint[]), $2, NULLIF($3, '')
ON CONFLICT DO NOTHING`, pq.Array(storeIDs), inputID, addedBy)
	return err
}

// storeMemberships returns the stores of each document, sorted by store ID.
func storeMemberships(ctx context.Context, db *sql.DB, inputIDs []int64) (map[int64][]int64, error) {
	out := map[int64][]int64{}
	if len(inputIDs) == 0 {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT input_id, knowledge_store_id FROM kb.knowledge_store_inputs
WHERE input_id = ANY($1) ORDER BY input_id, knowledge_store_id`, pq.Array(inputIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var input, store int64
		if err := rows.Scan(&input, &store); err != nil {
			return nil, err
		}
		out[input] = append(out[input], store)
	}
	return out, rows.Err()
}

// BackfillStoreAccessRoles gives every store whose access roles were never set the configured
// roles, so stores that existed before access roles keep working. It runs at server start.
func BackfillStoreAccessRoles(ctx context.Context, db *sql.DB, roles []string) (int64, error) {
	if db == nil {
		return 0, fmt.Errorf("db not initialized")
	}
	if roles == nil {
		roles = []string{}
	}
	raw, err := json.Marshal(roles)
	if err != nil {
		return 0, err
	}
	res, err := db.ExecContext(ctx, `UPDATE `+knowledgeStoresTable+` SET access_role = $1::jsonb, modify_time = NOW() WHERE access_role IS NULL`, string(raw))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// BackfillStorelessInputs assigns the configured default home store to legacy documents.
// The home-membership trigger adds membership atomically with each update.
func BackfillStorelessInputs(ctx context.Context, db *sql.DB, defaultName string) (int64, error) {
	if db == nil {
		return 0, fmt.Errorf("db not initialized")
	}
	store, err := resolveDefaultKnowledgeStore(db, defaultName)
	if err != nil {
		return 0, err
	}
	if derefString(store.Status) != "active" {
		return 0, fmt.Errorf("default knowledge store is not active")
	}
	result, err := db.ExecContext(ctx, `UPDATE kb.inputs SET home_knowledge_store_id = $1 WHERE home_knowledge_store_id IS NULL`, store.ID)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

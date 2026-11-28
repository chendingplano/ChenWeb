package docreviews

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/lib/pq"
)

func configuredReviewStores() ([]string, error) {
	cfg, err := GetDocReviewConfig()
	if err != nil {
		return nil, err
	}
	if cfg == nil {
		return nil, nil
	}
	names := []string{}
	for _, name := range cfg.KnowledgeStores {
		name = strings.TrimSpace(name)
		if name == "" {
			return nil, fmt.Errorf("knowledge_stores contains an empty store name")
		}
		found := false
		for _, n := range names {
			if n == name {
				found = true
			}
		}
		if !found {
			names = append(names, name)
		}
	}
	return names, nil
}

// reviewSearchStoreIDs never returns an empty (unrestricted) engine filter.
func reviewSearchStoreIDs(ctx context.Context, db *sql.DB, recordID int64, names []string) ([]int64, error) {
	query := `SELECT ks.id FROM kb.knowledge_stores ks WHERE ks.status = 'active' AND EXISTS
 (SELECT 1 FROM kb.knowledge_store_inputs m WHERE m.knowledge_store_id = ks.id AND m.input_id = $1) ORDER BY ks.id`
	var arg any = recordID
	if len(names) > 0 {
		query = `SELECT ks.id, ks.name FROM kb.knowledge_stores ks WHERE ks.status = 'active' AND ks.name = ANY($1) ORDER BY ks.id`
		arg = pq.Array(names)
	}
	rows, err := db.QueryContext(ctx, query, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	matchedNames := map[string]int{}
	for rows.Next() {
		var id int64
		if len(names) > 0 {
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				return nil, err
			}
			matchedNames[name]++
		} else if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, name := range names {
		if matchedNames[name] != 1 {
			return nil, fmt.Errorf("review knowledge store %q must identify exactly one active store", name)
		}
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("review search requires active knowledge stores; check knowledge_stores and document membership")
	}
	return ids, nil
}

func resolveReviewSearchStores(ctx context.Context, db *sql.DB, recordID int64) ([]int64, error) {
	names, err := configuredReviewStores()
	if err != nil {
		return nil, err
	}
	return reviewSearchStoreIDs(ctx, db, recordID, names)
}

// reviewPeerScope is shared by the deterministic peer lookups. Apply it before LIMIT.
func reviewPeerScope(ctx context.Context, db *sql.DB, recordID int64, column string, parameter int) (string, []int64, error) {
	ids, err := resolveReviewSearchStores(ctx, db, recordID)
	if err != nil {
		return "", nil, err
	}
	return fmt.Sprintf(` AND EXISTS (SELECT 1 FROM kb.knowledge_store_inputs review_member WHERE review_member.input_id = %s AND review_member.knowledge_store_id = ANY($%d))`, column, parameter), ids, nil
}

// Review tools must not turn an in-scope match into an unrestricted cross-record read.
func checkReviewRecordScope(ctx context.Context, db *sql.DB, recordID, targetID int64) error {
	if recordID == targetID {
		return nil
	}
	stores, err := resolveReviewSearchStores(ctx, db, recordID)
	if err != nil {
		return err
	}
	var allowed bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM kb.knowledge_store_inputs WHERE input_id=$1 AND knowledge_store_id=ANY($2))`, targetID, pq.Array(stores)).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return fmt.Errorf("document %d is outside the reviewer knowledge stores", targetID)
	}
	return nil
}

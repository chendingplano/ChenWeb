package kbhandler

import (
	"context"
	"database/sql"
	"net/http"
	"slices"
	"strings"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/labstack/echo/v4"
	"github.com/lib/pq"

	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
)

// Search store scope (openspec knowledge-store-membership, capability
// knowledge-store-search-scope). A knowledge-base search names the stores it searches through
// knowledge_store_ids and subjects; resolveSearchStores turns them into store IDs.

// searchStoreScope and lookupResultStores are variables so handler tests can replace them.
var (
	searchStoreScope   = searchStoreScopeFromRequest
	lookupResultStores = resultStoreIDs
)

// searchStoreScopeFromRequest reads knowledge_store_ids and subjects from the query string (each a
// comma-separated list or a repeated parameter) and resolves them for the signed-in user.
func searchStoreScopeFromRequest(c echo.Context, user *ApiTypes.UserInfo, logger ApiTypes.JimoLogger) ([]int64, error) {
	values := c.QueryParams()
	ids, err := parseStoreIDList(values["knowledge_store_ids"])
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "%v", err)
	}
	subjects := parseSubjectList(values["subjects"])
	return resolveSearchStores(c.Request().Context(), ApiTypes.ProjectDBHandle, user, ids, subjects,
		func() { // the transition rule, for callers that do not name stores yet
			logger.Warn("knowledge store transition: search without stores uses the default store",
				"route", c.Path(), "referer", c.Request().Referer())
		})
}

// resolveSearchStores applies the scope rules:
//  1. stores whose subject matches a requested subject are added to the requested IDs, once;
//  2. a subject that no store has refuses the request;
//  3. a requested ID that does not exist, is not active or that the user may not use refuses it;
//  4. a store reached only through a subject that is not active or not allowed is skipped;
//  5. if no store remains, the request is refused.
//
// A request with neither IDs nor subjects searches the default store when the user may use it
// (transition rule; onTransition is called), and is refused otherwise.
func resolveSearchStores(ctx context.Context, db *sql.DB, user *ApiTypes.UserInfo, ids []int64, subjects []string, onTransition func()) ([]int64, error) {
	if len(ids) == 0 && len(subjects) == 0 {
		record, err := resolveDefaultKnowledgeStore(db, appconfig.GetDefaultKnowledgeStoreName())
		if err != nil || !canUseStore(user, storeAccess{Status: derefString(record.Status), AccessRole: record.AccessRole}) {
			return nil, refuse(http.StatusBadRequest, "name the knowledge stores to search with knowledge_store_ids or subjects")
		}
		if onTransition != nil {
			onTransition()
		}
		return []int64{record.ID}, nil
	}

	resolved := []int64{}
	if len(ids) > 0 {
		stores, err := loadStoresByID(ctx, db, ids)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			s, ok := stores[id]
			switch {
			case !ok:
				return nil, refuse(http.StatusBadRequest, "knowledge store %d does not exist", id)
			case s.Status != "active":
				return nil, refuse(http.StatusBadRequest, "knowledge store %d (%s) is not active", id, s.Name)
			case !canUseStore(user, s):
				return nil, refuse(http.StatusForbidden, "you may not search knowledge store %d (%s)", id, s.Name)
			}
			resolved = append(resolved, id)
		}
	}

	if len(subjects) > 0 {
		bySubject, err := loadStoresBySubject(ctx, db, subjects)
		if err != nil {
			return nil, err
		}
		for _, subject := range subjects {
			stores := bySubject[normalizeSubject(subject)]
			if len(stores) == 0 {
				return nil, refuse(http.StatusBadRequest, "no knowledge store has the subject %q", subject)
			}
			for _, s := range stores {
				if canUseStore(user, s) && !slices.Contains(resolved, s.ID) {
					resolved = append(resolved, s.ID)
				}
			}
		}
	}

	if len(resolved) == 0 {
		return nil, refuse(http.StatusForbidden, "you may not search any knowledge store with the subjects %s", strings.Join(subjects, ", "))
	}
	return resolved, nil
}

// resultStoreIDs returns, for each document, the searched stores it belongs to.
func resultStoreIDs(ctx context.Context, db *sql.DB, inputIDs, storeIDs []int64) (map[int64][]int64, error) {
	out := map[int64][]int64{}
	if len(inputIDs) == 0 || len(storeIDs) == 0 {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT input_id, knowledge_store_id FROM kb.knowledge_store_inputs
WHERE input_id = ANY($1) AND knowledge_store_id = ANY($2) ORDER BY input_id, knowledge_store_id`,
		pq.Array(inputIDs), pq.Array(storeIDs))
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

// attachArtifactResultStores sets knowledge_store_ids on each artifact search result.
func attachArtifactResultStores(ctx context.Context, db *sql.DB, results []artifactSearchResult, storeIDs []int64) error {
	ids := make([]int64, 0, len(results))
	for _, r := range results {
		ids = append(ids, r.InputRecordID)
	}
	stores, err := lookupResultStores(ctx, db, ids, storeIDs)
	if err != nil {
		return err
	}
	for i := range results {
		results[i].KnowledgeStoreIDs = stores[results[i].InputRecordID]
	}
	return nil
}

// storeScopeErrorResponse writes a refused scope as JSON, or reports an internal error.
func storeScopeErrorResponse(c echo.Context, logger ApiTypes.JimoLogger, err error, code string) error {
	if refused, ok := err.(*storeAccessError); ok {
		return c.JSON(refused.Status, errorResponse{Status: false, ErrorMsg: refused.Message + " (" + code + ")"})
	}
	logger.Error("resolve search knowledge stores failed", "err", err)
	return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to resolve knowledge stores (" + code + ")"})
}

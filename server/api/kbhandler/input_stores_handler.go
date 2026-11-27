package kbhandler

import (
	"database/sql"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
	"github.com/lib/pq"
)

type updateInputStoresRequest struct {
	KnowledgeStoreIDs []int64 `json:"knowledge_store_ids"`
}

type inputStoresResponse struct {
	Status            bool    `json:"status"`
	KnowledgeStoreIDs []int64 `json:"knowledge_store_ids"`
}

// UpdateInputStores replaces the stores a document belongs to (openspec
// knowledge-store-membership). The list must keep the document's home store, and the user must
// be allowed to use every store added and every store removed.
// Endpoint: PUT /api/v1/kb/inputs/:id/stores.
func UpdateInputStores(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "CWB_KB_IS_001")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (CWB_KB_IS_002)"})
	}

	inputID, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || inputID <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid id (CWB_KB_IS_003)"})
	}
	var req updateInputStoresRequest
	if err := decodeStrictJSON(c, &req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid request body (CWB_KB_IS_004)"})
	}
	wanted, err := parseStoreIDList(int64Strings(req.KnowledgeStoreIDs))
	if err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error() + " (CWB_KB_IS_004)"})
	}

	ctx := c.Request().Context()
	db := ApiTypes.ProjectDBHandle
	var home sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT home_knowledge_store_id FROM kb.inputs WHERE id = $1`, inputID).Scan(&home); err != nil {
		if err == sql.ErrNoRows {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "record not found (CWB_KB_IS_005)"})
		}
		logger.Error("load input home store failed", "input_id", inputID, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to load document (CWB_KB_IS_006)"})
	}
	if home.Valid && !slices.Contains(wanted, home.Int64) {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "the list must keep the document's home store " + strconv.FormatInt(home.Int64, 10) + " (CWB_KB_IS_007)"})
	}
	if len(wanted) == 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "a document must belong to at least one knowledge store (CWB_KB_IS_007)"})
	}

	memberships, err := storeMemberships(ctx, db, []int64{inputID})
	if err != nil {
		logger.Error("load input stores failed", "input_id", inputID, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to load document stores (CWB_KB_IS_008)"})
	}
	current := memberships[inputID]
	var added, removed []int64
	for _, id := range wanted {
		if !slices.Contains(current, id) {
			added = append(added, id)
		}
	}
	for _, id := range current {
		if !slices.Contains(wanted, id) {
			removed = append(removed, id)
		}
	}
	if changed := append(append([]int64{}, added...), removed...); len(changed) > 0 {
		if err := requireUsableStores(ctx, db, user, changed); err != nil {
			if refused, ok := err.(*storeAccessError); ok {
				return c.JSON(refused.Status, errorResponse{Status: false, ErrorMsg: refused.Message + " (CWB_KB_IS_009)"})
			}
			logger.Error("check document store access failed", "input_id", inputID, "err", err)
			return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to check knowledge stores (CWB_KB_IS_009)"})
		}
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to begin transaction (CWB_KB_IS_010)"})
	}
	defer tx.Rollback()
	if len(removed) > 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM kb.knowledge_store_inputs WHERE input_id = $1 AND knowledge_store_id = ANY($2)`, inputID, pq.Array(removed)); err != nil {
			logger.Error("remove document stores failed", "input_id", inputID, "stores", removed, "err", err)
			return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to remove stores (CWB_KB_IS_011)"})
		}
	}
	if err := addStoreMemberships(ctx, tx, inputID, added, user.UserId); err != nil {
		logger.Error("add document stores failed", "input_id", inputID, "stores", added, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to add stores (CWB_KB_IS_012)"})
	}
	if err := tx.Commit(); err != nil {
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to save stores (CWB_KB_IS_013)"})
	}
	logger.Info("document stores changed", "input_id", inputID, "added", added, "removed", removed, "user_id", user.UserId)

	sorted := slices.Clone(wanted)
	slices.Sort(sorted)
	return c.JSON(http.StatusOK, inputStoresResponse{Status: true, KnowledgeStoreIDs: sorted})
}

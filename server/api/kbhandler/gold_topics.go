package kbhandler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

func ListGoldTopicOptions(c echo.Context) error {
	return listGoldOptions(c, "20261212-736", goldRunTables["topics"])
}

// ListGoldTopics always selects a single run. Sequence numbers belong to the document.
func ListGoldTopics(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-737")
	defer rc.Close()
	id, err := strconv.ParseInt(strings.TrimSpace(c.QueryParam("input_record_id")), 10, 64)
	run := strings.TrimSpace(c.QueryParam("run_id"))
	if err != nil || id < 1 || run == "" {
		return c.JSON(http.StatusBadRequest, errorResponse{ErrorMsg: "Document and benchmark run are required (MID-20261212-27)"})
	}
	var topics json.RawMessage
	err = ApiTypes.ProjectDBHandle.QueryRowContext(c.Request().Context(), goldTopicsQuery, id, run).Scan(&topics)
	if errors.Is(err, sql.ErrNoRows) {
		return c.JSON(http.StatusNotFound, errorResponse{ErrorMsg: "Topic benchmark run not found (MID-20261212-32)"})
	}
	if err != nil {
		rc.GetLogger().Error("Could not load gold topics (MID-20261212-35)", "loc", "MID-20261212-35", "error", err, "record", id)
		return c.JSON(http.StatusInternalServerError, errorResponse{ErrorMsg: "Could not load gold topics (MID-20261212-36)"})
	}
	return c.JSON(http.StatusOK, echo.Map{"status": true, "record_id": id, "run_id": run, "topics": topics})
}

// Assemble the API response from individual rows in document order.
const goldTopicsQuery = `SELECT jsonb_agg(t ORDER BY t.topic_seq_no)
FROM (
    SELECT topic_id, seq_no AS topic_seq_no, topic_type, lang AS topic_lang,
           label AS topic_label, label_en AS topic_label_en,
           description AS topic_desc, description_en AS topic_desc_en,
           keywords AS topic_keywords, keywords_en AS topic_keywords_en,
           source_line_spans
    FROM testbed.topics
    WHERE input_record_id=$1 AND run_id=$2
) t HAVING count(*) > 0`

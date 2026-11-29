// Package systemeventhandler serves System Admin > Logs > System Logs: it lists
// kb.system_events (process starts and stops, restarts, deployments, database outages).
// The page is read-only; rows are written by the sysevents package.
package systemeventhandler

import (
	"context"
	"database/sql"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

const (
	defaultPageSize = 50
	maxPageSize     = 500
)

type eventRow struct {
	ID          int64  `json:"id"`
	OccurredAt  string `json:"occurred_at"`
	Category    string `json:"category"`
	EventType   string `json:"event_type"`
	Severity    string `json:"severity"`
	Service     string `json:"service"`
	Host        string `json:"host"`
	PID         int    `json:"pid"`
	BuildNumber string `json:"build_number"`
	Message     string `json:"message"`
	Details     string `json:"details"` // JSON text
}

type listResponse struct {
	Status   bool       `json:"status"`
	Results  []eventRow `json:"results"`
	Page     int        `json:"page"`
	PageSize int        `json:"page_size"`
	Total    int64      `json:"total"`
}

type errorResponse struct {
	Status   bool   `json:"status"`
	ErrorMsg string `json:"error_msg"`
}

func fail(c echo.Context, code int, msg string) error {
	return c.JSON(code, errorResponse{Status: false, ErrorMsg: msg})
}

// query is a parsed list request.
type query struct {
	where    string
	args     []any
	page     int
	pageSize int
}

// parseQuery turns the request's query parameters into a WHERE clause with numbered
// placeholders. Values are never concatenated into the SQL. Filters: category, event_type,
// service, severity (exact, repeatable: any of the values), q (substring of the message),
// since and until (RFC 3339).
func parseQuery(params map[string][]string) (query, string) {
	q := query{page: 1, pageSize: defaultPageSize}
	get := func(k string) string {
		if v := params[k]; len(v) > 0 {
			return strings.TrimSpace(v[0])
		}
		return ""
	}
	if raw := get("page"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 {
			return q, "query param 'page' must be a positive integer (MID-20261129-79)"
		}
		q.page = v
	}
	if raw := get("page_size"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 {
			return q, "query param 'page_size' must be a positive integer (MID-20261129-86)"
		}
		q.pageSize = min(v, maxPageSize)
	}
	where := []string{"1=1"}
	add := func(cond string, value any) {
		q.args = append(q.args, value)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(q.args))))
	}
	for _, col := range []string{"category", "event_type", "service", "severity"} {
		var values []string
		for _, v := range params[col] {
			if v = strings.TrimSpace(v); v != "" && !slices.Contains(values, v) {
				values = append(values, v)
			}
		}
		if len(values) == 0 {
			continue
		}
		holders := make([]string, len(values))
		for i, v := range values {
			q.args = append(q.args, v)
			holders[i] = "$" + strconv.Itoa(len(q.args))
		}
		where = append(where, col+" IN ("+strings.Join(holders, ",")+")")
	}
	if text := get("q"); text != "" {
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(text)
		add("message ILIKE ?", "%"+escaped+"%")
	}
	for _, f := range []struct{ param, cond string }{{"since", "occurred_at >= ?"}, {"until", "occurred_at < ?"}} {
		if raw := get(f.param); raw != "" {
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				return q, "query param '" + f.param + "' must be an RFC 3339 time (MID-20261129-20)"
			}
			add(f.cond, t)
		}
	}
	q.where = strings.Join(where, " AND ")
	return q, ""
}

// requireAdmin answers 401 or 403 and returns false when the caller may not read the log.
func requireAdmin(c echo.Context, rc ApiTypes.RequestContext) bool {
	user := rc.IsAuthenticated()
	switch {
	case user == nil:
		_ = fail(c, http.StatusUnauthorized, "authentication required (MID-20261129-34)")
	case !user.Admin && !user.IsOwner && !slices.Contains(user.Roles, "admin"):
		_ = fail(c, http.StatusForbidden, "admin access required (MID-20261129-36)")
	default:
		return true
	}
	return false
}

// List handles GET /api/v1/system-admin/system-events, newest first. A canceled request
// stops without a response or an error alert.
func List(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261129-801")
	defer rc.Close()
	logger := rc.GetLogger()
	if !requireAdmin(c, rc) {
		return nil
	}
	q, msg := parseQuery(c.QueryParams())
	if msg != "" {
		return fail(c, http.StatusBadRequest, msg)
	}
	db := ApiTypes.ProjectDBHandle
	if db == nil {
		return fail(c, http.StatusInternalServerError, "database not initialised (MID-20261129-58)")
	}
	ctx := c.Request().Context()
	canceled := func(stage string) bool {
		if ctx.Err() == context.Canceled {
			logger.Info("system event list request canceled", "stage", stage)
			return true
		}
		return false
	}
	var total int64
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM kb.system_events WHERE "+q.where, q.args...).Scan(&total); err != nil {
		if canceled("count") {
			return nil
		}
		logger.Error("count system events failed", "error", err)
		return fail(c, http.StatusInternalServerError, "failed to list system events (MID-20261129-74)")
	}
	args := append(append([]any(nil), q.args...), q.pageSize, (q.page-1)*q.pageSize)
	rows, err := db.QueryContext(ctx,
		`SELECT id, occurred_at, category, event_type, severity, service, host, pid, build_number, message, details::text
		   FROM kb.system_events WHERE `+q.where+
			` ORDER BY occurred_at DESC, id DESC LIMIT $`+strconv.Itoa(len(args)-1)+` OFFSET $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		if canceled("query") {
			return nil
		}
		logger.Error("list system events failed", "error", err)

		return fail(c, http.StatusInternalServerError, "failed to list system events (MID-20261129-87)")
	}
	defer rows.Close()
	results := make([]eventRow, 0, q.pageSize)
	for rows.Next() {
		var r eventRow
		var at time.Time
		if err := rows.Scan(&r.ID, &at, &r.Category, &r.EventType, &r.Severity, &r.Service, &r.Host, &r.PID, &r.BuildNumber, &r.Message, &r.Details); err != nil {
			if canceled("scan") {
				return nil
			}
			logger.Error("scan system event failed", "error", err)
			return fail(c, http.StatusInternalServerError, "failed to list system events (MID-20261129-99)")
		}
		r.OccurredAt = at.Format(time.RFC3339)
		results = append(results, r)
	}
	if err := rows.Err(); err != nil {
		if canceled("iterate") {
			return nil
		}
		logger.Error("iterate system events failed", "error", err)
		return fail(c, http.StatusInternalServerError, "failed to list system events (MID-20261129-09)")
	}
	return c.JSON(http.StatusOK, listResponse{Status: true, Results: results, Page: q.page, PageSize: q.pageSize, Total: total})
}

// FilterOptions handles GET /api/v1/system-admin/system-events/filter-options: the distinct
// values the log holds, for the page's drop-downs.
func FilterOptions(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261129-802")
	defer rc.Close()
	if !requireAdmin(c, rc) {
		return nil
	}
	db := ApiTypes.ProjectDBHandle
	if db == nil {
		return fail(c, http.StatusInternalServerError, "database not initialised (MID-20261129-24)")
	}
	options, err := distinctValues(c.Request().Context(), db)
	if err != nil {
		rc.GetLogger().Error("list system event filter options failed", "error", err)
		return fail(c, http.StatusInternalServerError, "failed to list filter options (MID-20261129-29)")
	}
	return c.JSON(http.StatusOK, map[string]any{"status": true, "options": options})
}

func distinctValues(ctx context.Context, db *sql.DB) (map[string][]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT 'category', category FROM kb.system_events
		UNION SELECT 'event_type', event_type FROM kb.system_events
		UNION SELECT 'service', service FROM kb.system_events WHERE service <> ''
		UNION SELECT 'severity', severity FROM kb.system_events ORDER BY 1, 2`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	options := map[string][]string{"category": {}, "event_type": {}, "service": {}, "severity": {}}
	for rows.Next() {
		var kind, value string
		if err := rows.Scan(&kind, &value); err != nil {
			return nil, err
		}
		options[kind] = append(options[kind], value)
	}
	return options, rows.Err()
}

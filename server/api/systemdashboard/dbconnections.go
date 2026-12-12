package systemdashboard

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

// serverConnections is the Postgres server's connection budget.
type serverConnections struct {
	Max      int `json:"max"`      // max_connections
	Reserved int `json:"reserved"` // superuser_reserved_connections
	Used     int `json:"used"`     // client backends right now
}

// databaseConnections counts client backends for one database.
type databaseConnections struct {
	Database    string `json:"database"`
	Total       int    `json:"total"`
	Active      int    `json:"active"`
	Idle        int    `json:"idle"`
	IdleInTxn   int    `json:"idle_in_transaction"`
	OtherStates int    `json:"other"`
}

// poolStats is one database/sql pool owned by this API process.
type poolStats struct {
	Name    string `json:"name"`
	MaxOpen int    `json:"max_open"` // 0 means unlimited
	Open    int    `json:"open"`
	InUse   int    `json:"in_use"`
	Idle    int    `json:"idle"`
}

type dbConnectionsResponse struct {
	Status     bool                  `json:"status"`
	SampledAt  string                `json:"sampled_at"`
	Server     serverConnections     `json:"server"`
	ByDatabase []databaseConnections `json:"by_database"`
	Pools      []poolStats           `json:"pools"`
}

const serverSettingsSQL = `SELECT current_setting('max_connections')::int,
	current_setting('superuser_reserved_connections')::int`

const perDatabaseSQL = `SELECT coalesce(datname, ''),
	count(*),
	count(*) FILTER (WHERE state = 'active'),
	count(*) FILTER (WHERE state = 'idle'),
	count(*) FILTER (WHERE state LIKE 'idle in transaction%')
FROM pg_stat_activity
WHERE backend_type = 'client backend'
GROUP BY 1
ORDER BY 2 DESC, 1`

// queryDBConnections reads the server limits and the per-database client
// backend counts. Used is the sum over databases.
func queryDBConnections(ctx context.Context, db *sql.DB) (serverConnections, []databaseConnections, error) {
	var srv serverConnections
	if err := db.QueryRowContext(ctx, serverSettingsSQL).Scan(&srv.Max, &srv.Reserved); err != nil {
		return srv, nil, err
	}
	rows, err := db.QueryContext(ctx, perDatabaseSQL)
	if err != nil {
		return srv, nil, err
	}
	defer rows.Close()

	byDB := []databaseConnections{}
	for rows.Next() {
		var d databaseConnections
		if err := rows.Scan(&d.Database, &d.Total, &d.Active, &d.Idle, &d.IdleInTxn); err != nil {
			return srv, nil, err
		}
		d.OtherStates = d.Total - d.Active - d.Idle - d.IdleInTxn
		srv.Used += d.Total
		byDB = append(byDB, d)
	}
	return srv, byDB, rows.Err()
}

// collectPoolStats reports the pools this process holds. A handle that is
// nil or shared with an earlier entry is skipped.
func collectPoolStats(handles map[string]*sql.DB, order []string) []poolStats {
	seen := map[*sql.DB]bool{}
	out := []poolStats{}
	for _, name := range order {
		db := handles[name]
		if db == nil || seen[db] {
			continue
		}
		seen[db] = true
		s := db.Stats()
		out = append(out, poolStats{
			Name:    name,
			MaxOpen: s.MaxOpenConnections,
			Open:    s.OpenConnections,
			InUse:   s.InUse,
			Idle:    s.Idle,
		})
	}
	return out
}

// DBConnections handles GET /api/v1/system-admin/db-connections.
func DBConnections(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-402")
	defer rc.Close()
	logger := rc.GetLogger()

	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, map[string]any{"status": false, "error_msg": "authentication required (MID-20261212-18)"})
	}
	if !isAdmin(user) {
		return c.JSON(http.StatusForbidden, map[string]any{"status": false, "error_msg": "admin access required (MID-20261212-21)"})
	}
	if ApiTypes.ProjectDBHandle == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]any{"status": false, "error_msg": "project database is not connected (MID-20261212-24)"})
	}

	srv, byDB, err := queryDBConnections(c.Request().Context(), ApiTypes.ProjectDBHandle)
	if err != nil {
		if logger != nil {
			logger.Error("db connections: query failed (MID-20261212-30)", "loc", "MID-20261212-30", "error", err)
		}
		return c.JSON(http.StatusInternalServerError, map[string]any{"status": false, "error_msg": "failed to read connection counts: " + err.Error() + " (MID-20261212-32)"})
	}

	pools := collectPoolStats(map[string]*sql.DB{
		"project":    ApiTypes.ProjectDBHandle,
		"shared":     ApiTypes.SharedDBHandle,
		"autotester": ApiTypes.AutotesterDBHandle,
	}, []string{"project", "shared", "autotester"})

	return c.JSON(http.StatusOK, dbConnectionsResponse{
		Status:     true,
		SampledAt:  nowFn().Format(time.RFC3339),
		Server:     srv,
		ByDatabase: byDB,
		Pools:      pools,
	})
}

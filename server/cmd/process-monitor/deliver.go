package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/chendingplano/deepdoc/server/api/processhealthalarms"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/databaseutil"
	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/chendingplano/shared/go/api/sysdatastores"
	"github.com/joho/godotenv"
	toml "github.com/pelletier/go-toml/v2"
)

// openAlertDB opens the application's database when --app-dir is set and its settings are
// usable. The pool connects lazily, so a database that is down costs nothing until it is used.
// It returns nil when delivery is not wanted or not possible; supervision never depends on it.
func openAlertDB(logger ApiTypes.JimoLogger, appDir string) *sql.DB {
	if appDir == "" {
		return nil
	}
	cfg, dbName, err := databaseSettings(appDir)
	if err != nil {
		logger.Error("alert delivery skipped: database settings unavailable (MID-20261210-30)", "error", err)
		return nil
	}
	db, err := databaseutil.NamedPostgresPool(cfg, dbName)
	if err != nil {
		logger.Error("alert delivery skipped: database pool unavailable (MID-20261210-35)", "error", err)
		return nil
	}
	return db
}

// installAlertSink records every WARN and ERROR the monitor logs in public.jimo_alert_log, the
// table behind the Alert Logs page. The server's background writer would lose records still
// queued when this short-lived process exits, so each record is stored before the logging call
// returns. After the first failed insert the sink stops for this run, so an unreachable
// database costs at most one short wait. It must not log through the logger it serves.
func installAlertSink(db *sql.DB) {
	var failed atomic.Bool
	loggerutil.SetAlertSink(func(r loggerutil.AlertRecord) {
		if failed.Load() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := sysdatastores.InsertAlertLog(ctx, db, r); err != nil {
			failed.Store(true)
			fmt.Fprintln(os.Stderr, "process-monitor: alert log insert failed; later records of this run are skipped:", err)
		}
	})
}

// deliverToAlertTable writes the monitor's incidents (alarms, recoveries) to the alert table and
// its restart requests to the system log, the same rows the server's own periodic copy writes,
// so delivery does not wait for the server and still happens when the server is down. It is best
// effort: every failure is logged and the next pass tries again.
func deliverToAlertTable(ctx context.Context, logger ApiTypes.JimoLogger, db *sql.DB, statePath string) {
	// Nothing here may take down a supervision run, not even a panic in shared code.
	defer func() {
		if r := recover(); r != nil {
			logger.Error("alert table delivery panicked; local incidents retained (MID-20261210-69)", "panic", r)
		}
	}()
	deliverCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := db.PingContext(deliverCtx); err != nil {
		logger.Error("alert table delivery skipped: database unreachable (MID-20261210-75)", "error", err)
		return
	}
	if err := processhealthalarms.Sync(deliverCtx, db, statePath); err != nil {
		logger.Error("alert table delivery failed; local incidents retained (MID-20261210-79)", "error", err)
		return
	}
	if err := processhealthalarms.SyncRestarts(deliverCtx, db, processhealthalarms.RestartsPath(statePath), time.Now().UTC()); err != nil {
		logger.Error("restart record delivery failed; local records retained (MID-20261210-83)", "error", err)
	}
}

// databaseSettings reads the host and port from <appDir>/config.toml ([postgres]) and the user,
// password and database name from <appDir>/.env; PG_HOST and PG_PORT in the environment win.
func databaseSettings(appDir string) (ApiTypes.DatabaseConfig, string, error) {
	cfg := ApiTypes.DatabaseConfig{Host: "127.0.0.1", Port: 5432, MaxConnections: 2}
	if raw, err := os.ReadFile(appDir + "/config.toml"); err == nil {
		var parsed struct {
			Postgres struct {
				Host string `toml:"host"`
				Port int    `toml:"port"`
			} `toml:"postgres"`
		}
		if err := toml.Unmarshal(raw, &parsed); err != nil {
			return cfg, "", fmt.Errorf("read config.toml: %w", err)
		}
		if parsed.Postgres.Host != "" {
			cfg.Host = parsed.Postgres.Host
		}
		if parsed.Postgres.Port != 0 {
			cfg.Port = parsed.Postgres.Port
		}
	}
	_ = godotenv.Load(appDir + "/.env")
	if v := os.Getenv("PG_HOST"); v != "" {
		cfg.Host = v
	}
	if v := os.Getenv("PG_PORT"); v != "" {
		port, err := strconv.Atoi(v)
		if err != nil {
			return cfg, "", fmt.Errorf("PG_PORT is not a number")
		}
		cfg.Port = port
	}
	cfg.UserName, cfg.Password = os.Getenv("PG_USER_NAME"), os.Getenv("PG_PASSWORD")
	dbName := os.Getenv("PG_DB_NAME")
	if cfg.UserName == "" || dbName == "" {
		return cfg, "", fmt.Errorf("PG_USER_NAME and PG_DB_NAME are not set in %s/.env", appDir)
	}
	return cfg, dbName, nil
}

package app

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/chendingplano/shared/go/api/loggerutil"

	"github.com/chendingplano/deepdoc/server/syncdriver/engine"
)

// SetupLogging sends the shared logger to <config dir>/logs with size rotation (5 files of 10 MB,
// kept 30 days) and nowhere else: the terminal shows only the driver's own output. It must run
// before the first logger is made.
func SetupLogging(dir string) engine.Logger {
	logDir := filepath.Join(dir, "logs")
	_ = os.MkdirAll(logDir, 0o700)
	// The server's library settings do not apply to the driver; an unset value is skipped quietly.
	os.Unsetenv("SHARED_LIB_CONFIG_DIR")
	for k, v := range map[string]string{"FILE_LOGGER": "lumberjack", "LOG_FILE_DIR": logDir, "MAX_SIZE_IN_MB": "10",
		"NUM_LOG_FILES": "5", "MAX_AGE_IN_DAYS": "30"} {
		os.Setenv(k, v)
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	loggerutil.SetStdioOutputEnabled(false)
	return loggerutil.CreateDefaultLogger("MID-20261207-28")
}

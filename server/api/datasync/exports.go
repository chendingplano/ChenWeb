package datasync

import (
	"context"
	"database/sql"

	"github.com/labstack/echo/v4"
)

// Helpers for other packages that exchange data with the same hub, under the
// same settings and shared secret (e.g. the crawler site lists in kbhandler).

// AuthenticateSharedSecret checks a request's data-sync bearer token and
// writes the error response itself; return immediately when it is false.
func AuthenticateSharedSecret(c echo.Context) bool { return authenticatePullRequest(c) }

// HubConfig returns DATA_SYNC_SOURCE_URL and DATA_SYNC_SHARED_SECRET, or an
// error when either is missing.
func HubConfig() (sourceURL, sharedSecret string, err error) { return sourceConfig() }

// SyncCursor returns the last cursor saved for itemID ("" when none).
func SyncCursor(ctx context.Context, db *sql.DB, itemID string) (string, error) {
	state, err := getSyncState(ctx, db, itemID)
	if err != nil {
		return "", err
	}
	return state.LastCursor.String, nil
}

// SaveSyncSuccess and SaveSyncError record an exchange's outcome in kb.data_sync_state.
func SaveSyncSuccess(ctx context.Context, db *sql.DB, itemID, cursor string, rowCount int) error {
	return saveSyncSuccess(ctx, db, itemID, cursor, rowCount)
}

func SaveSyncError(ctx context.Context, db *sql.DB, itemID, message string) error {
	return saveSyncError(ctx, db, itemID, message)
}

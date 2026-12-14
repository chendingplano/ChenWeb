package kbhandler

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/chendingplano/deepdoc/server/api/datasync"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/labstack/echo/v4"
)

// The site lists travel through the data-sync hub (DATA_SYNC_SOURCE_URL). A
// deployment sends its own changes and receives everyone else's in one call;
// the newer content (update_time) wins. The hub serves changes by its own
// sync_time, so a row that arrives late with an old update_time still reaches
// deployments whose cursor is past it. See design.md decision 13.
const (
	crawlSiteSyncItem      = "crawl_site_restrictions"
	crawlSiteExchangePath  = "/api/internal/crawl-sites/exchange"
	crawlSiteExchangePage  = 1000
	crawlSiteSendBatch     = 500
	crawlSiteCursorOverlap = 5 * time.Minute
)

type crawlSiteRow struct {
	Host        string    `json:"host"`
	Restriction string    `json:"restriction"`
	Reason      string    `json:"reason"`
	Note        string    `json:"note"`
	Origin      string    `json:"origin"`
	LearnedBy   string    `json:"learned_by"`
	IsActive    bool      `json:"is_active"`
	UpdateTime  time.Time `json:"update_time"`
}

type crawlSiteExchangeRequest struct {
	Rows  []crawlSiteRow `json:"rows"`
	Since string         `json:"since"`
}

type crawlSiteExchangeResponse struct {
	Rows       []crawlSiteRow `json:"rows"`
	NextCursor string         `json:"next_cursor"`
	HasMore    bool           `json:"has_more"`
}

// valid rejects rows the table would refuse, and never accepts a site in China
// for the blocked-in-China list, whoever sent it.
func (row *crawlSiteRow) valid() bool {
	row.Host = crawlSiteKey(row.Host)
	reasons := map[string]bool{"unreachable": true, "refused": true, "legal": true, "robots": true, "admin": true}
	return row.Host != "" && len(row.Host) <= 253 && !strings.ContainsAny(row.Host, "/:@ ") &&
		(row.Restriction == crawlNotCollectable || (row.Restriction == crawlBlockedInChina && !crawlChineseDomain(row.Host))) &&
		reasons[row.Reason] && (row.Origin == "learned" || row.Origin == "admin") && !row.UpdateTime.IsZero() && len(row.Note) <= 2000
}

// mergeCrawlSiteRows stores each row whose content is newer than the local
// copy, or new. Used on the hub for received rows and on deployments for the
// hub's answer. It returns how many rows changed.
func mergeCrawlSiteRows(ctx context.Context, db *sql.DB, rows []crawlSiteRow) (int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	changed := 0
	for _, row := range rows {
		if !row.valid() {
			crawlSiteLogger.Warn("site-list row skipped as invalid (MID-20261208-75)", "host", row.Host, "restriction", row.Restriction, "loc", "MID-20261208-75")
			continue
		}
		result, err := tx.ExecContext(ctx, `
			INSERT INTO kb.crawl_site_restrictions (host, restriction, reason, note, origin, learned_by, is_active, update_time, sync_time, pending_push)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, clock_timestamp(), FALSE)
			ON CONFLICT (host, restriction) DO UPDATE SET reason=EXCLUDED.reason, note=EXCLUDED.note, origin=EXCLUDED.origin,
				learned_by=EXCLUDED.learned_by, is_active=EXCLUDED.is_active, update_time=EXCLUDED.update_time,
				sync_time=clock_timestamp(), pending_push=FALSE
			WHERE kb.crawl_site_restrictions.update_time < EXCLUDED.update_time`,
			row.Host, row.Restriction, row.Reason, row.Note, row.Origin, row.LearnedBy, row.IsActive, row.UpdateTime)
		if err != nil {
			return 0, err
		}
		if n, _ := result.RowsAffected(); n > 0 {
			changed++
		}
	}
	return changed, tx.Commit()
}

// crawlSiteChangesSince returns rows stored after since. A page never ends
// inside a group of rows with the same sync_time, so none is skipped.
func crawlSiteChangesSince(ctx context.Context, db *sql.DB, since string) (crawlSiteExchangeResponse, error) {
	if since == "" {
		since = "-infinity"
	}
	rows, err := db.QueryContext(ctx, `
		WITH last AS (SELECT sync_time FROM kb.crawl_site_restrictions WHERE sync_time > $1::timestamptz ORDER BY sync_time OFFSET $2 - 1 LIMIT 1)
		SELECT host, restriction, reason, note, origin, learned_by, is_active, update_time, sync_time
		FROM kb.crawl_site_restrictions
		WHERE sync_time > $1::timestamptz AND (NOT EXISTS (SELECT 1 FROM last) OR sync_time <= (SELECT sync_time FROM last))
		ORDER BY sync_time, id`, since, crawlSiteExchangePage)
	if err != nil {
		return crawlSiteExchangeResponse{}, err
	}
	defer rows.Close()
	out := crawlSiteExchangeResponse{Rows: []crawlSiteRow{}}
	var last time.Time
	for rows.Next() {
		var row crawlSiteRow
		if err := rows.Scan(&row.Host, &row.Restriction, &row.Reason, &row.Note, &row.Origin, &row.LearnedBy, &row.IsActive, &row.UpdateTime, &last); err != nil {
			return crawlSiteExchangeResponse{}, err
		}
		out.Rows = append(out.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return crawlSiteExchangeResponse{}, err
	}
	if len(out.Rows) == 0 {
		out.NextCursor = strings.TrimPrefix(since, "-infinity")
		return out, nil
	}
	out.NextCursor = last.UTC().Format(time.RFC3339Nano)
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kb.crawl_site_restrictions WHERE sync_time > $1)`, last).Scan(&out.HasMore)
	return out, err
}

// HandleCrawlSiteExchange serves POST /api/internal/crawl-sites/exchange on
// the hub. Deployments authenticate with the data-sync shared secret.
func HandleCrawlSiteExchange(c echo.Context) error {
	if !datasync.AuthenticateSharedSecret(c) {
		return nil
	}
	db := ApiTypes.ProjectDBHandle
	if db == nil {
		return c.JSON(http.StatusServiceUnavailable, errorResponse{Status: false, ErrorMsg: "site-list database unavailable (MID-20261208-41)"})
	}
	var request crawlSiteExchangeRequest
	decoder := json.NewDecoder(http.MaxBytesReader(c.Response().Writer, c.Request().Body, 8*1024*1024))
	if err := decoder.Decode(&request); err != nil || len(request.Rows) > crawlSiteExchangePage {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid site-list exchange request (MID-20261208-46)"})
	}
	if request.Since != "" {
		if _, err := time.Parse(time.RFC3339Nano, request.Since); err != nil {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid site-list cursor (MID-20261208-50)"})
		}
	}
	ctx := c.Request().Context()
	stored, err := mergeCrawlSiteRows(ctx, db, request.Rows)
	if err != nil {
		crawlSiteLogger.Error("site-list exchange could not store rows (MID-20261208-56)", "error", err, "loc", "MID-20261208-56")
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "could not store site-list changes (MID-20261208-57)"})
	}
	out, err := crawlSiteChangesSince(ctx, db, request.Since)
	if err != nil {
		crawlSiteLogger.Error("site-list exchange could not read changes (MID-20261208-61)", "error", err, "loc", "MID-20261208-61")
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "could not read site-list changes (MID-20261208-62)"})
	}
	crawlSiteLogger.Info("site-list exchange served (MID-20261208-64)", "received", len(request.Rows), "stored", stored, "sent", len(out.Rows), "loc", "MID-20261208-64")
	return c.JSON(http.StatusOK, out)
}

// exchangeCrawlSites runs one exchange with the hub and returns how many rows
// changed locally. The first request reaches back a few minutes before the
// saved cursor, so a hub transaction that committed late is not missed;
// merging the same row twice changes nothing.
func exchangeCrawlSites(ctx context.Context, db *sql.DB, client *http.Client, hubURL, secret string) (int, error) {
	cursor, err := datasync.SyncCursor(ctx, db, crawlSiteSyncItem)
	if err != nil {
		return 0, err
	}
	since := ""
	if cursor != "" {
		// Postgres prints the stored cursor in its own text form.
		var parsed time.Time
		for _, layout := range []string{"2006-01-02 15:04:05.999999-07", "2006-01-02 15:04:05.999999-07:00", time.RFC3339Nano} {
			if parsed, err = time.Parse(layout, cursor); err == nil {
				break
			}
		}
		if err != nil {
			return 0, fmt.Errorf("saved site-list cursor is unreadable (MID-20261208-87)")
		}
		since = parsed.Add(-crawlSiteCursorOverlap).UTC().Format(time.RFC3339Nano)
	}
	received := 0
	for round := 0; round < 1000; round++ {
		pending, err := pendingCrawlSiteRows(ctx, db)
		if err != nil {
			return received, err
		}
		body, _ := json.Marshal(crawlSiteExchangeRequest{Rows: pending, Since: since})
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(hubURL, "/")+crawlSiteExchangePath, bytes.NewReader(body))
		if err != nil {
			return received, err
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer "+secret)
		response, err := client.Do(request)
		if err != nil {
			return received, fmt.Errorf("data-sync hub unreachable (MID-20261208-06)")
		}
		var answer crawlSiteExchangeResponse
		decodeErr := json.NewDecoder(response.Body).Decode(&answer)
		response.Body.Close()
		if response.StatusCode != http.StatusOK || decodeErr != nil {
			return received, fmt.Errorf("data-sync hub answered HTTP %d to the site-list exchange (MID-20261208-12)", response.StatusCode)
		}
		changed, err := mergeCrawlSiteRows(ctx, db, answer.Rows)
		if err != nil {
			return received, err
		}
		received += changed
		// The hub has the sent rows now, unless they changed here again meanwhile.
		for _, row := range pending {
			if _, err := db.ExecContext(ctx, `UPDATE kb.crawl_site_restrictions SET pending_push=FALSE WHERE host=$1 AND restriction=$2 AND update_time=$3`, row.Host, row.Restriction, row.UpdateTime); err != nil {
				return received, err
			}
		}
		if answer.NextCursor != "" {
			since, cursor = answer.NextCursor, answer.NextCursor
		}
		if !answer.HasMore && len(pending) < crawlSiteSendBatch {
			break
		}
	}
	return received, datasync.SaveSyncSuccess(ctx, db, crawlSiteSyncItem, cursor, received)
}

func pendingCrawlSiteRows(ctx context.Context, db *sql.DB) ([]crawlSiteRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT host, restriction, reason, note, origin, learned_by, is_active, update_time
		FROM kb.crawl_site_restrictions WHERE pending_push ORDER BY id LIMIT $1`, crawlSiteSendBatch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []crawlSiteRow{}
	for rows.Next() {
		var row crawlSiteRow
		if err := rows.Scan(&row.Host, &row.Restriction, &row.Reason, &row.Note, &row.Origin, &row.LearnedBy, &row.IsActive, &row.UpdateTime); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// crawlSiteRetryDelay is the wait before a second try after a failed exchange. A hub
// restart lasts seconds; without it the exchange waited a full hour (ChenWeb#153).
var crawlSiteRetryDelay = time.Minute

// exchangeCrawlSitesWithRetry runs exchange and, if it fails, tries once more after
// crawlSiteRetryDelay. It returns the second try's result.
func exchangeCrawlSitesWithRetry(ctx context.Context, exchange func() (int, error)) (int, error) {
	changed, err := exchange()
	if err == nil || ctx.Err() != nil {
		return changed, err
	}
	crawlSiteLogger.Info("site-list exchange failed; trying again in a minute (ChenWeb#153) (MID-20261214-64)", "error", err.Error(), "loc", "MID-20261214-64")
	select {
	case <-ctx.Done():
		return changed, err
	case <-time.After(crawlSiteRetryDelay):
	}
	return exchange()
}

// runCrawlSiteExchange exchanges the lists with the hub one minute after
// startup and then hourly, when DATA_SYNC_SOURCE_URL and the secret are set.
func runCrawlSiteExchange(ctx context.Context, db *sql.DB) {
	hubURL, secret, err := datasync.HubConfig()
	if err != nil {
		crawlSiteLogger.Info("site lists are not exchanged: no data-sync hub configured (MID-20261208-58)", "loc", "MID-20261208-58")
		return
	}
	client := &http.Client{Timeout: 2 * time.Minute}
	wait := time.Minute
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = time.Hour
		changed, err := exchangeCrawlSitesWithRetry(ctx, func() (int, error) {
			return exchangeCrawlSites(ctx, db, client, hubURL, secret)
		})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			crawlSiteLogger.Warn("site-list exchange failed again; retrying in an hour (ChenWeb#153) (MID-20261208-75)", "error", err.Error(), "loc", "MID-20261208-75")
			if saveErr := datasync.SaveSyncError(ctx, db, crawlSiteSyncItem, err.Error()); saveErr != nil {
				crawlSiteLogger.Warn("could not record the site-list exchange error (MID-20261208-77)", "error", saveErr, "loc", "MID-20261208-77")
			}
			continue
		}
		crawlSiteLogger.Info("site lists exchanged with the data-sync hub (MID-20261208-81)", "changed", changed, "loc", "MID-20261208-81")
	}
}

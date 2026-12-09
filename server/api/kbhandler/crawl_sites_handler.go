package kbhandler

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
	"github.com/lib/pq"
)

type crawlSiteEntry struct {
	ID          int64     `json:"id"`
	Host        string    `json:"host"`
	Restriction string    `json:"restriction"`
	Reason      string    `json:"reason"`
	Note        string    `json:"note"`
	Origin      string    `json:"origin"`
	LearnedBy   string    `json:"learned_by"`
	IsActive    bool      `json:"is_active"`
	UpdateTime  time.Time `json:"update_time"`
}

const crawlSiteEntryColumns = `id, host, restriction, reason, note, origin, learned_by, is_active, update_time`

func scanCrawlSiteEntries(rows *sql.Rows) ([]crawlSiteEntry, error) {
	defer rows.Close()
	out := []crawlSiteEntry{}
	for rows.Next() {
		var e crawlSiteEntry
		if err := rows.Scan(&e.ID, &e.Host, &e.Restriction, &e.Reason, &e.Note, &e.Origin, &e.LearnedBy, &e.IsActive, &e.UpdateTime); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// activeNotCollectable returns the active not-collectable entries for the
// given site keys, keyed by site.
func activeNotCollectable(ctx context.Context, db *sql.DB, keys []string) (map[string]crawlSiteEntry, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+crawlSiteEntryColumns+` FROM kb.crawl_site_restrictions WHERE restriction=$1 AND is_active AND host = ANY($2)`, crawlNotCollectable, pq.Array(keys))
	if err != nil {
		return nil, err
	}
	entries, err := scanCrawlSiteEntries(rows)
	if err != nil {
		return nil, err
	}
	out := make(map[string]crawlSiteEntry, len(entries))
	for _, e := range entries {
		out[e.Host] = e
	}
	return out, nil
}

// crawlSiteAdmin opens a site-list request for an administrator.
func crawlSiteAdmin(c echo.Context, loc string) (*sql.DB, func(), error) {
	rc := EchoFactory.NewFromEcho(c, loc)
	user := rc.IsAuthenticated()
	if user == nil || strings.TrimSpace(user.UserId) == "" || user.UserId == "-" {
		rc.Close()
		return nil, nil, c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261208-70)"})
	}
	if !canManageStoreAccess(user) {
		rc.Close()
		return nil, nil, c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "only administrators may manage the site lists (MID-20261208-74)"})
	}
	if ApiTypes.ProjectDBHandle == nil {
		rc.Close()
		return nil, nil, c.JSON(http.StatusServiceUnavailable, errorResponse{Status: false, ErrorMsg: "site-list database unavailable (MID-20261208-78)"})
	}
	return ApiTypes.ProjectDBHandle, rc.Close, nil
}

// ListCrawlSites serves GET /kb/crawl-sites: both lists, newest change first.
func ListCrawlSites(c echo.Context) error {
	db, done, err := crawlSiteAdmin(c, "20261208-673")
	if db == nil {
		return err
	}
	defer done()
	rows, err := db.QueryContext(c.Request().Context(), `SELECT `+crawlSiteEntryColumns+` FROM kb.crawl_site_restrictions ORDER BY update_time DESC, id DESC LIMIT 5000`)
	if err == nil {
		var entries []crawlSiteEntry
		if entries, err = scanCrawlSiteEntries(rows); err == nil {
			return c.JSON(http.StatusOK, map[string]any{"status": true, "sites": entries})
		}
	}
	crawlSiteLogger.Error("could not read the site lists (MID-20261208-97)", "error", err, "loc", "MID-20261208-97")
	return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "could not read the site lists (MID-20261208-98)"})
}

// crawlSiteInputHost accepts a host name or an address and returns its site key.
func crawlSiteInputHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.Contains(raw, "://") {
		raw = crawlURLHost(raw)
	}
	key := crawlSiteKey(raw)
	if key == "" || len(key) > 253 || strings.ContainsAny(key, "/:@ ?#") || !strings.Contains(key, ".") {
		return ""
	}
	return key
}

// AddCrawlSite serves POST /kb/crawl-sites: an administrator entry, active.
// An existing entry for the same site and list becomes this administrator entry.
func AddCrawlSite(c echo.Context) error {
	db, done, err := crawlSiteAdmin(c, "20261208-905")
	if db == nil {
		return err
	}
	defer done()
	var request struct {
		Host        string `json:"host"`
		Restriction string `json:"restriction"`
		Reason      string `json:"reason"`
		Note        string `json:"note"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(c.Response().Writer, c.Request().Body, 64*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid site-list request (MID-20261208-31)"})
	}
	host := crawlSiteInputHost(request.Host)
	if host == "" {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "enter a site name such as example.org, or an address on the site (MID-20261208-35)"})
	}
	if request.Restriction != crawlBlockedInChina && request.Restriction != crawlNotCollectable {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "choose the blocked-in-China or the not-collectable list (MID-20261208-38)"})
	}
	if request.Restriction == crawlBlockedInChina && crawlChineseDomain(host) {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "sites in China cannot be on the blocked-in-China list (MID-20261208-41)"})
	}
	if request.Reason != "legal" && request.Reason != "admin" {
		request.Reason = "admin"
	}
	note := strings.TrimSpace(request.Note)
	if len(note) > 2000 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "the note may be at most 2,000 characters (MID-20261208-48)"})
	}
	learnedBy, _ := os.Hostname()
	var entry crawlSiteEntry
	err = db.QueryRowContext(c.Request().Context(), `
		INSERT INTO kb.crawl_site_restrictions (host, restriction, reason, note, origin, learned_by, is_active, update_time, sync_time, pending_push)
		VALUES ($1, $2, $3, $4, 'admin', $5, TRUE, NOW(), NOW(), TRUE)
		ON CONFLICT (host, restriction) DO UPDATE SET reason=EXCLUDED.reason, note=EXCLUDED.note, origin='admin', learned_by=EXCLUDED.learned_by,
			is_active=TRUE, update_time=NOW(), sync_time=NOW(), pending_push=TRUE
		RETURNING `+crawlSiteEntryColumns, host, request.Restriction, request.Reason, note, learnedBy).
		Scan(&entry.ID, &entry.Host, &entry.Restriction, &entry.Reason, &entry.Note, &entry.Origin, &entry.LearnedBy, &entry.IsActive, &entry.UpdateTime)
	if err != nil {
		crawlSiteLogger.Error("could not add a site-list entry (MID-20261208-60)", "host", host, "error", err, "loc", "MID-20261208-60")
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "could not save the site-list entry (MID-20261208-61)"})
	}
	crawlSiteLogger.Info("site-list entry added by an administrator (MID-20261208-63)", "host", host, "restriction", request.Restriction, "loc", "MID-20261208-63")
	return c.JSON(http.StatusOK, map[string]any{"status": true, "site": entry})
}

// SetCrawlSiteActive serves PUT /kb/crawl-sites/:id: switch an entry on or
// off. The entry becomes an administrator entry, so learning no longer changes it.
func SetCrawlSiteActive(c echo.Context) error {
	db, done, err := crawlSiteAdmin(c, "20261208-956")
	if db == nil {
		return err
	}
	defer done()
	id, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
	var request struct {
		IsActive *bool `json:"is_active"`
	}
	if parseErr != nil || json.NewDecoder(http.MaxBytesReader(c.Response().Writer, c.Request().Body, 4096)).Decode(&request) != nil || request.IsActive == nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid site-list change (MID-20261208-80)"})
	}
	learnedBy, _ := os.Hostname()
	var entry crawlSiteEntry
	err = db.QueryRowContext(c.Request().Context(), `UPDATE kb.crawl_site_restrictions SET is_active=$2, origin='admin', learned_by=$3, update_time=NOW(), sync_time=NOW(), pending_push=TRUE
		WHERE id=$1 RETURNING `+crawlSiteEntryColumns, id, *request.IsActive, learnedBy).
		Scan(&entry.ID, &entry.Host, &entry.Restriction, &entry.Reason, &entry.Note, &entry.Origin, &entry.LearnedBy, &entry.IsActive, &entry.UpdateTime)
	if err == sql.ErrNoRows {
		return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "site-list entry not found (MID-20261208-88)"})
	}
	if err != nil {
		crawlSiteLogger.Error("could not change a site-list entry (MID-20261208-91)", "id", id, "error", err, "loc", "MID-20261208-91")
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "could not change the site-list entry (MID-20261208-92)"})
	}
	crawlSiteLogger.Info("site-list entry switched by an administrator (MID-20261208-94)", "host", entry.Host, "is_active", entry.IsActive, "loc", "MID-20261208-94")
	return c.JSON(http.StatusOK, map[string]any{"status": true, "site": entry})
}

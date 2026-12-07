package kbhandler

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/chendingplano/shared/go/api/loggerutil"
)

var crawlStoreLogger = loggerutil.CreateDefaultLogger("20261207-463")

// createCrawlJob persists the job and all its URLs as one transaction. The
// caller obtains id from the shared ID manager before calling this function.
func createCrawlJob(ctx context.Context, db *sql.DB, id, storeID int64, userID string, urls []crawlURL) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		crawlStoreLogger.Error("begin crawl job transaction failed (MID-20261207-19)", "error", err, "loc", "MID-20261207-19")
		return fmt.Errorf("could not start crawl job transaction: %w (MID-20261207-20)", err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO kb.crawl_jobs (id, knowledge_store_id, user_id) VALUES ($1, $2, $3)`, id, storeID, userID); err != nil {
		crawlStoreLogger.Error("insert crawl job failed (MID-20261207-24)", "job_id", id, "error", err, "loc", "MID-20261207-24")
		return fmt.Errorf("could not save crawl job: %w (MID-20261207-25)", err)
	}
	for _, page := range urls {
		aliases := page.Aliases
		if len(aliases) == 0 {
			aliases = []string{page.Requested}
		}
		encoded, err := json.Marshal(aliases)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO kb.crawl_job_urls (crawl_job_id, requested_url, canonical_url, requested_urls) VALUES ($1, $2, $3, $4::jsonb)`, id, page.Requested, page.Canonical, string(encoded)); err != nil {
			crawlStoreLogger.Error("insert crawl job URL failed (MID-20261207-37)", "job_id", id, "error", err, "loc", "MID-20261207-37")
			return fmt.Errorf("could not save crawl job URL: %w (MID-20261207-38)", err)
		}
	}
	if err = tx.Commit(); err != nil {
		crawlStoreLogger.Error("commit crawl job failed (MID-20261207-42)", "job_id", id, "error", err, "loc", "MID-20261207-42")
		return fmt.Errorf("could not commit crawl job: %w (MID-20261207-43)", err)
	}
	crawlStoreLogger.Info("crawl job saved (MID-20261207-45)", "job_id", id, "url_count", len(urls), "loc", "MID-20261207-45")
	return nil
}

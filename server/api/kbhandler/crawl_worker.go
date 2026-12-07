package kbhandler

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	"net/url"
	"strings"
	"time"
)

type crawlWorkItem struct {
	ID               int64
	JobID            int64
	KnowledgeStoreID int64
	UserID           string
	RequestedURL     string
	CanonicalURL     string
}

type crawlRecordResult struct {
	InputID int64
	State   string
}

type crawlPageRecorder interface {
	Record(context.Context, crawlWorkItem, crawlFetchedPage) (crawlRecordResult, error)
}

// Admission is reserved using database time, shared by all worker processes.
// Cancelled reservations leave a gap rather than allowing a burst.
func (s *crawlService) waitForSite(ctx context.Context, raw string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	var seconds float64
	err = s.db.QueryRowContext(ctx, `INSERT INTO kb.crawl_site_requests(host,next_request_at) VALUES($1,now()+($2*interval '1 millisecond')) ON CONFLICT(host) DO UPDATE SET next_request_at=GREATEST(kb.crawl_site_requests.next_request_at,now())+($2*interval '1 millisecond') RETURNING extract(epoch FROM(next_request_at-now()))`, host, s.config.SiteInterval.Milliseconds()).Scan(&seconds)
	if err != nil {
		return err
	}
	delay := time.Duration(seconds*float64(time.Second)) - s.config.SiteInterval
	if delay < 0 {
		delay = 0
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// The persisted attempt count is checked before every fetch, including recovery.
func (s *crawlService) collect(ctx context.Context, item crawlWorkItem, attempts int) (crawlRecordResult, error) {
	for ; attempts <= s.config.Retries; attempts++ {
		if err := ctx.Err(); err != nil {
			return crawlRecordResult{}, err
		}
		if s.beforeAttempt != nil {
			if err := s.beforeAttempt(ctx, item); err != nil {
				return crawlRecordResult{}, err
			}
		}
		page, err := s.fetcher.Fetch(ctx, item.CanonicalURL)
		if err == nil {
			if page.Settings == nil {
				page.Settings = map[string]any{}
			}
			page.Settings["max_concurrency"] = s.config.Concurrency
			page.Settings["site_interval_ms"] = s.config.SiteInterval.Milliseconds()
			page.Settings["retry_limit"] = s.config.Retries
			page.Settings["attempt_number"] = attempts + 1
			page.Settings["canonical_converter_version"] = "markdown-1.0.0/goldmark-1.7.13"
			timeout := s.config.Timeout
			if timeout <= 0 {
				timeout = 60 * time.Second
			}
			recordCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			for {
				result, recordErr := s.recorder.Record(recordCtx, item, page)
				if !errors.Is(recordErr, docprocessing.ErrDocumentBusy) {
					return result, recordErr
				}
				if !crawlWait(recordCtx, 250*time.Millisecond) {
					return crawlRecordResult{}, &crawlFetchError{State: "failed", Reason: "previous document processing is still busy (MID-20261207-96)"}
				}
			}
		}
		var failure *crawlFetchError
		if !errors.As(err, &failure) || !failure.Retryable || ctx.Err() != nil {
			return crawlRecordResult{}, err
		}
		if attempts == s.config.Retries {
			return crawlRecordResult{}, err
		}
	}
	return crawlRecordResult{}, &crawlFetchError{State: "failed", Reason: "crawl retry limit exhausted (MID-20261207-08)"}
}

// A session advisory lock gives each configured worker slot one owner across
// processes. A replacement owner recovers only that slot's interrupted URLs.
// Connection loss cancels in-flight work; recorder idempotency covers a crash
// after its commit and before the URL result is finalized.
func (s *crawlService) runSlot(ctx context.Context, slot int) {
	for ctx.Err() == nil {
		err := s.ownSlot(ctx, slot)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			crawlWorkerLogger.Warn("crawler worker slot restarting (MID-20261207-22)", "slot", slot, "error", err, "loc", "MID-20261207-22")
		}
		if !crawlWait(ctx, time.Second) {
			return
		}
	}
}
func crawlWait(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
func (s *crawlService) ownSlot(ctx context.Context, slot int) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	key := fmt.Sprintf("chenweb/crawl-worker-slot/%d", slot)
	var owned bool
	if err = conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1,0))`, key).Scan(&owned); err != nil || !owned {
		return err
	}
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	monitorDone := make(chan struct{})
	go func() {
		defer close(monitorDone)
		for crawlWait(workCtx, time.Second) {
			pingCtx, stop := context.WithTimeout(workCtx, 3*time.Second)
			e := conn.PingContext(pingCtx)
			stop()
			if e != nil {
				cancel()
				return
			}
		}
	}()
	defer func() {
		cancel()
		<-monitorDone
		unlockCtx, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		if _, e := conn.ExecContext(unlockCtx, `SELECT pg_advisory_unlock(hashtextextended($1,0))`, key); e != nil {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
	}()
	if _, err = conn.ExecContext(workCtx, `UPDATE kb.crawl_job_urls SET state='pending',worker_slot=NULL WHERE state='running' AND worker_slot=$1`, slot); err != nil {
		return err
	}
	s.workers.Add(1)
	defer s.workers.Add(-1)
	for workCtx.Err() == nil {
		item, attempts, err := s.claim(workCtx, slot)
		if errors.Is(err, sql.ErrNoRows) {
			if !crawlWait(workCtx, 500*time.Millisecond) {
				return workCtx.Err()
			}
			continue
		}
		if err != nil {
			return err
		}
		previous, err := s.recorded(workCtx, item.ID)
		var result crawlRecordResult
		if errors.Is(err, sql.ErrNoRows) {
			result, err = s.collect(workCtx, item, attempts)
		} else if err != nil {
			return err
		} else {
			result = previous
		}
		if workCtx.Err() != nil {
			return workCtx.Err()
		}
		reason := ""
		if err != nil {
			result = crawlRecordResult{State: "failed"}
			reason = "could not collect or record page (MID-20261207-05)"
			var failure *crawlFetchError
			if errors.As(err, &failure) {
				result.State = failure.State
				reason = failure.Reason
			}
			crawlWorkerLogger.Warn("crawler URL failed (MID-20261207-11)", "job_id", item.JobID, "url_id", item.ID, "error", err, "loc", "MID-20261207-11")
		}
		if err = s.finish(workCtx, item, slot, result, reason); err != nil {
			return err
		}
	}
	return workCtx.Err()
}

func (s *crawlService) claim(ctx context.Context, slot int) (crawlWorkItem, int, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var item crawlWorkItem
	var attempts int
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return item, 0, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `SELECT u.id,u.crawl_job_id,j.knowledge_store_id,j.user_id,u.requested_url,u.canonical_url,u.attempt_count FROM kb.crawl_job_urls u JOIN kb.crawl_jobs j ON j.id=u.crawl_job_id WHERE u.state='pending' ORDER BY j.created_at,u.id FOR UPDATE OF u SKIP LOCKED LIMIT 1`).Scan(&item.ID, &item.JobID, &item.KnowledgeStoreID, &item.UserID, &item.RequestedURL, &item.CanonicalURL, &attempts)
	if err != nil {
		return item, 0, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE kb.crawl_job_urls SET state='running',worker_slot=$2 WHERE id=$1`, item.ID, slot); err != nil {
		return item, 0, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE kb.crawl_jobs SET status='running' WHERE id=$1 AND status='pending'`, item.JobID); err != nil {
		return item, 0, err
	}
	if err = tx.Commit(); err != nil {
		return item, 0, err
	}
	return item, attempts, nil
}
func (s *crawlService) recorded(ctx context.Context, urlID int64) (crawlRecordResult, error) {
	var result crawlRecordResult
	err := s.db.QueryRowContext(ctx, `SELECT p.input_id,f.state FROM kb.crawl_fetches f JOIN kb.crawl_pages p ON p.id=f.crawl_page_id WHERE f.crawl_job_url_id=$1`, urlID).Scan(&result.InputID, &result.State)
	return result, err
}
func (s *crawlService) finish(ctx context.Context, item crawlWorkItem, slot int, result crawlRecordResult, reason string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var inputID any
	if result.InputID > 0 {
		inputID = result.InputID
	}
	changed, err := tx.ExecContext(ctx, `UPDATE kb.crawl_job_urls SET state=$2,reason=$3,input_id=$4,worker_slot=NULL WHERE id=$1 AND state='running' AND worker_slot=$5`, item.ID, result.State, reason, inputID, slot)
	if err != nil {
		return err
	}
	n, err := changed.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("crawl worker no longer owns URL (MID-20261207-71)")
	}
	// Serialize the job completion test so concurrent final URLs cannot both
	// observe the other's uncommitted running state and leave the job running.
	if _, err = tx.ExecContext(ctx, `SELECT id FROM kb.crawl_jobs WHERE id=$1 FOR UPDATE`, item.JobID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE kb.crawl_jobs SET status='completed',completed_at=now() WHERE id=$1 AND NOT EXISTS(SELECT 1 FROM kb.crawl_job_urls WHERE crawl_job_id=$1 AND state IN ('pending','running'))`, item.JobID); err != nil {
		return err
	}
	return tx.Commit()
}

// Lowering configured concurrency must not strand an interrupted retired slot.
// Existing owners are skipped; an acquired session lock proves it is idle.
func (s *crawlService) recoverRetiredSlots(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT worker_slot FROM kb.crawl_job_urls WHERE state='running' AND (worker_slot IS NULL OR worker_slot >= $1)`, s.config.Concurrency)
	if err != nil {
		return err
	}
	var slots []sql.NullInt64
	for rows.Next() {
		var slot sql.NullInt64
		if err := rows.Scan(&slot); err != nil {
			rows.Close()
			return err
		}
		slots = append(slots, slot)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, slot := range slots {
		if !slot.Valid {
			if _, err := s.db.ExecContext(ctx, `UPDATE kb.crawl_job_urls SET state='pending' WHERE state='running' AND worker_slot IS NULL`); err != nil {
				return err
			}
			continue
		}
		conn, err := s.db.Conn(ctx)
		if err != nil {
			return err
		}
		key := fmt.Sprintf("chenweb/crawl-worker-slot/%d", slot.Int64)
		var owned bool
		err = conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1,0))`, key).Scan(&owned)
		if err == nil && owned {
			_, err = conn.ExecContext(ctx, `UPDATE kb.crawl_job_urls SET state='pending',worker_slot=NULL WHERE state='running' AND worker_slot=$1`, slot.Int64)
			unlockCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			if _, unlockErr := conn.ExecContext(unlockCtx, `SELECT pg_advisory_unlock(hashtextextended($1,0))`, key); unlockErr != nil {
				_ = conn.Raw(func(any) error { return driver.ErrBadConn })
			}
			cancel()
		}
		conn.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

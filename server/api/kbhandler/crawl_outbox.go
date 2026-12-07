package kbhandler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	fileconverters "github.com/chendingplano/deepdoc/server/api/file-converters"
)

type crawlNATSPublisher struct {
	subscriber *fileconverters.NATSSubscriber
}

func newCrawlNATSPublisher() (*crawlNATSPublisher, error) {
	url := strings.TrimSpace(os.Getenv("NATS_URL"))
	if url == "" {
		return nil, fmt.Errorf("crawler requires NATS_URL (MID-20261207-25)")
	}
	subscriber, err := fileconverters.NewNATSSubscriber(url)
	if err != nil {
		return nil, fmt.Errorf("crawler could not connect to durable processing queue (MID-20261207-29)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := subscriber.RequireDurableSubject(ctx, "kb.line-file-generated"); err != nil {
		subscriber.Close()
		return nil, fmt.Errorf("crawler requires a durable kb.line-file-generated stream (MID-20261207-35)")
	}
	if err := subscriber.RequireDurableSubject(ctx, "kb.pdf.staged"); err != nil {
		subscriber.Close()
		return nil, fmt.Errorf("crawler requires a durable kb.pdf.staged stream (MID-20261207-39)")
	}
	return &crawlNATSPublisher{subscriber: subscriber}, nil
}
func (p *crawlNATSPublisher) Publish(ctx context.Context, id int64, subject string, payload []byte) error {
	return p.subscriber.PublishDurableWithID(ctx, subject, payload, "crawl-event/"+strconv.FormatInt(id, 10))
}
func (p *crawlNATSPublisher) Ready() bool { return p.subscriber.Connected() }
func (p *crawlNATSPublisher) Close()      { p.subscriber.Close() }

func (s *crawlService) runOutbox(ctx context.Context, stagingDir string) {
	for ctx.Err() == nil {
		found, err := s.publishOne(ctx, stagingDir)
		if err != nil {
			crawlWorkerLogger.Warn("crawl processing delivery deferred (MID-20261207-53)", "error", err, "loc", "MID-20261207-53")
		}
		if (!found || err != nil) && !crawlWait(ctx, time.Second) {
			return
		}
	}
}

// The row stays pending on failure. A crash after acknowledgement can replay
// the row; its stable message ID and execution key preserve delivery identity.
func (s *crawlService) publishOne(ctx context.Context, stagingDir string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var id int64
	var subject string
	var payload []byte
	err = tx.QueryRowContext(ctx, `SELECT id,subject,payload FROM kb.crawl_processing_events WHERE published_at IS NULL AND (next_attempt_at IS NULL OR next_attempt_at<=now()) ORDER BY id FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&id, &subject, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if subject == "crawl.publish-staged-file" {
		err = publishCrawlStagedFile(stagingDir, payload)
		if errors.Is(err, os.ErrNotExist) {
			var action struct {
				RecordID int64 `json:"record_id"`
			}
			if json.Unmarshal(payload, &action) == nil && action.RecordID > 0 {
				var staged bool
				if queryErr := tx.QueryRowContext(ctx, `SELECT COALESCE(backup_filename,'')<>'' FROM kb.inputs WHERE id=$1`, action.RecordID).Scan(&staged); queryErr == nil && staged {
					err = nil
				}
			}
		}
	} else if subject == "kb.line-file-generated" || subject == "kb.pdf.staged" {
		err = s.publisher.Publish(ctx, id, subject, payload)
	} else {
		err = fmt.Errorf("unsupported crawl processing event subject (MID-20261207-97)")
	}
	if err != nil {
		if _, deferErr := tx.ExecContext(ctx, `UPDATE kb.crawl_processing_events SET attempt_count=attempt_count+1,next_attempt_at=now()+interval '5 seconds' WHERE id=$1`, id); deferErr != nil {
			return true, deferErr
		}
		if commitErr := tx.Commit(); commitErr != nil {
			return true, commitErr
		}
		return true, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE kb.crawl_processing_events SET published_at=now() WHERE id=$1`, id); err != nil {
		return true, err
	}
	return true, tx.Commit()
}

func publishCrawlStagedFile(stagingDir string, payload []byte) error {
	var event struct {
		Pending   string `json:"pending_path"`
		Published string `json:"published_path"`
	}
	if err := json.Unmarshal(payload, &event); err != nil {
		return fmt.Errorf("invalid crawl staging event (MID-20261207-20)")
	}
	root, err := filepath.Abs(stagingDir)
	if err != nil {
		return err
	}
	pending, err := filepath.Abs(event.Pending)
	if err != nil {
		return err
	}
	published, err := filepath.Abs(event.Published)
	if err != nil {
		return err
	}
	if event.Pending == "" || event.Published == "" || filepath.Dir(pending) != root || filepath.Dir(published) != root || pending == published || !strings.HasSuffix(pending, ".pending") {
		return fmt.Errorf("crawl staging event escapes its configured directory (MID-20261207-35)")
	}
	if err := os.Rename(pending, published); err != nil {
		// The watcher may already have consumed a successfully published file. It
		// also updates the input before moving it, so the persisted processing
		// record is responsible for its own recovery after a publication replay.
		if errors.Is(err, os.ErrNotExist) {
			if info, statErr := os.Stat(published); statErr == nil && info.Mode().IsRegular() {
				return nil
			}
		}

		return err
	}
	return nil
}

package main

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// A Word download reaches this service through the staging directory, so its
// durable crawler identity must be recovered from the persisted processing owner.
// The latest observed fetch can be newer after an unchanged refetch.
func withCrawlStageIdentity(ctx context.Context, db *sql.DB, event stageEvent) (stageEvent, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var origin, userID string
	var fetchID int64
	err := db.QueryRowContext(ctx, `SELECT COALESCE(doc_origin,''),COALESCE(user_id,''),COALESCE(NULLIF(doc_metadata #>> '{web_fetch,processing_fetch_id}','')::bigint,NULLIF(doc_metadata #>> '{web_fetch,crawl_fetch_id}','')::bigint,0) FROM kb.inputs WHERE id=$1`, event.RecordID).Scan(&origin, &userID, &fetchID)
	if err != nil {
		return event, fmt.Errorf("could not read staged document processing identity: %w (MID-20261208-21)", err)
	}
	if origin != "web" {
		return event, nil
	}
	if fetchID < 1 || strings.TrimSpace(userID) == "" || userID == "-" {
		return event, fmt.Errorf("web document has incomplete crawler processing identity (MID-20261208-27)")
	}
	var executionKey string
	err = db.QueryRowContext(ctx, `SELECT COALESCE(payload->>'llm_execution_key','') FROM kb.crawl_processing_events WHERE input_id=$1 AND crawl_fetch_id=$2 ORDER BY id DESC LIMIT 1`, event.RecordID, fetchID).Scan(&executionKey)
	if err != nil {
		return event, fmt.Errorf("could not read crawler execution identity: %w (MID-20261208-32)", err)
	}
	if strings.TrimSpace(executionKey) == "" {
		return event, fmt.Errorf("crawler execution identity is missing (MID-20261208-35)")
	}
	event.UserID, event.CrawlFetchID, event.LLMExecutionKey = userID, fetchID, executionKey
	event.Force, event.RunScope, event.StartReason = true, "force", "web_collection"
	return event, nil
}

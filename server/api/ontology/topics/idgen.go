package topics

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/idmanager"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

// TopicIDSequence is the shared.id_mgr sequence name for canonical topic IDs.
const TopicIDSequence = "ontology_topic_id"

// KeywordIDSequence is the shared.id_mgr sequence name for canonical keyword IDs.
const KeywordIDSequence = "ontology_keyword_id"

var (
	topicIDManagers   sync.Map
	keywordIDManagers sync.Map
	topicLogger       = loggerutil.CreateDefaultLogger("20261211-401")
)

// ProvisionTopicSequence ensures the ontology_topic_id sequence exists in
// shared.id_mgr. Safe to call repeatedly on startup.
func ProvisionTopicSequence(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return fmt.Errorf("topic sequence provisioning database is nil (MID-20261211-26)")
	}
	_, err := db.ExecContext(ctx, `INSERT INTO shared.id_mgr
    (id_name, id_desc, next_id, start_id, max_id, allocate_size, allow_reuse, creator)
VALUES ('ontology_topic_id', 'Canonical ontology topic immutable identifier',
        1, 1, 9223372036854775806, 50, FALSE, 'chenweb-startup')
ON CONFLICT (id_name) DO NOTHING;`)
	if err != nil {
		topicLogger.Error("provision ontology topic sequence failed", "loc", "MID-20261211-34", "sequence", TopicIDSequence, "error", err)
		return fmt.Errorf("provision ontology topic sequence: %w (MID-20261211-35)", err)
	}
	topicLogger.Info("ontology topic sequence provisioned", "sequence", TopicIDSequence)
	return nil
}

// NextTopicTermID allocates a stable, language-independent immutable Canonical
// Topic ID using shared/go/api/idmanager (format: topic:<tenant_id>:<seq>).
func NextTopicTermID(ctx context.Context, tenantID string) (string, error) {
	db := ApiTypes.SharedDBHandle
	if db == nil {
		return "", fmt.Errorf("shared database handle unavailable for topic ID allocation (MID-20261211-45)")
	}
	cached, ok := topicIDManagers.Load(db)
	if !ok {
		if err := ProvisionTopicSequence(ctx, db); err != nil {
			return "", err
		}
		host, _ := os.Hostname()
		mgr, err := idmanager.New(db, fmt.Sprintf("chenweb-topics@%s:%d", host, os.Getpid()))
		if err != nil {
			topicLogger.Error("create topic ID manager failed", "loc", "MID-20261211-54", "error", err)
			return "", fmt.Errorf("create topic ID manager: %w (MID-20261211-55)", err)
		}
		cached, _ = topicIDManagers.LoadOrStore(db, mgr)
	}
	seq, err := cached.(*idmanager.Manager).Next(ctx, TopicIDSequence)
	if err != nil {
		topicLogger.Error("allocate canonical topic ID failed", "loc", "MID-20261211-61", "sequence", TopicIDSequence, "error", err)
		return "", fmt.Errorf("allocate canonical topic ID: %w (MID-20261211-62)", err)
	}
	t := strings.TrimSpace(tenantID)
	if t == "" {
		t = DefaultTenant
	}
	return fmt.Sprintf("topic:%s:%d", t, seq), nil
}

// ProvisionKeywordSequence ensures the ontology_keyword_id sequence exists in
// shared.id_mgr. Safe to call repeatedly on startup.
func ProvisionKeywordSequence(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return fmt.Errorf("keyword sequence provisioning database is nil (MID-20261211-84)")
	}
	_, err := db.ExecContext(ctx, `INSERT INTO shared.id_mgr
    (id_name, id_desc, next_id, start_id, max_id, allocate_size, allow_reuse, creator)
VALUES ('ontology_keyword_id', 'Canonical ontology keyword immutable identifier',
        1, 1, 9223372036854775806, 50, FALSE, 'chenweb-startup')
ON CONFLICT (id_name) DO NOTHING;`)
	if err != nil {
		topicLogger.Error("provision ontology keyword sequence failed", "loc", "MID-20261211-92", "sequence", KeywordIDSequence, "error", err)
		return fmt.Errorf("provision ontology keyword sequence: %w (MID-20261211-93)", err)
	}
	topicLogger.Info("ontology keyword sequence provisioned", "sequence", KeywordIDSequence)
	return nil
}

// NextKeywordTermID allocates a stable, language-independent immutable Canonical
// Keyword ID using shared/go/api/idmanager (format: keyword:<tenant_id>:<seq>).
func NextKeywordTermID(ctx context.Context, tenantID string) (string, error) {
	db := ApiTypes.SharedDBHandle
	if db == nil {
		return "", fmt.Errorf("shared database handle unavailable for keyword ID allocation (MID-20261211-04)")
	}
	cached, ok := keywordIDManagers.Load(db)
	if !ok {
		if err := ProvisionKeywordSequence(ctx, db); err != nil {
			return "", err
		}
		host, _ := os.Hostname()
		mgr, err := idmanager.New(db, fmt.Sprintf("chenweb-keywords@%s:%d", host, os.Getpid()))
		if err != nil {
			topicLogger.Error("create keyword ID manager failed", "loc", "MID-20261211-14", "error", err)
			return "", fmt.Errorf("create keyword ID manager: %w (MID-20261211-15)", err)
		}
		cached, _ = keywordIDManagers.LoadOrStore(db, mgr)
	}
	seq, err := cached.(*idmanager.Manager).Next(ctx, KeywordIDSequence)
	if err != nil {
		topicLogger.Error("allocate canonical keyword ID failed", "loc", "MID-20261211-21", "sequence", KeywordIDSequence, "error", err)
		return "", fmt.Errorf("allocate canonical keyword ID: %w (MID-20261211-22)", err)
	}
	t := strings.TrimSpace(tenantID)
	if t == "" {
		t = DefaultTenant
	}
	return fmt.Sprintf("keyword:%s:%d", t, seq), nil
}

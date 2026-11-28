package kbhandler

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/lib/pq"
	"strconv"
	"strings"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
)

// AgentKnowledgeSearchResult is the bounded evidence shape exposed to ChenWeb's
// internal agent-tool boundary. It deliberately excludes the full search record.
type AgentKnowledgeSearchResult struct {
	KnowledgeStoreID  string
	DocumentGroup     string
	DocumentID        string
	ArtifactID        string
	ArtifactType      string
	SourceTitle       string
	SourceVersion     string
	SourceFingerprint string
	SourceLineSpans   json.RawMessage
	ValidationStatus  string
	PrimaryLabel      string
	SecondaryLabel    string
	Snippet           string
	Score             float64
}

// SearchAgentKnowledge uses the same flag-gated hybrid retrieval and lexical
// fallback as ChenWeb's normal artifact search, while applying agent scope in
// every candidate query before ranking.
func SearchAgentKnowledge(ctx context.Context, db *sql.DB, query, storeID, documentGroup, documentID, artifactType string, limit int) ([]AgentKnowledgeSearchResult, error) {
	storeIDNum, err := strconv.ParseInt(strings.TrimSpace(storeID), 10, 64)
	if err != nil || storeIDNum <= 0 {
		return nil, fmt.Errorf("invalid knowledge store id")
	}
	return SearchAgentKnowledgeStores(ctx, db, query, []int64{storeIDNum}, documentGroup, documentID, artifactType, limit)
}

// SearchAgentKnowledgeStores applies the union of authorized stores before ranking once.
func SearchAgentKnowledgeStores(ctx context.Context, db *sql.DB, query string, storeIDs []int64, documentGroup, documentID, artifactType string, limit int) ([]AgentKnowledgeSearchResult, error) {
	if db == nil || strings.TrimSpace(query) == "" || len(storeIDs) == 0 || limit < 1 || limit > 20 {
		return nil, fmt.Errorf("invalid bounded agent search")
	}
	filters := artifactSearchFilters{KnowledgeStoreIDs: storeIDs, DocumentGroup: strings.TrimSpace(documentGroup)}
	if strings.TrimSpace(documentID) != "" {
		id, err := strconv.ParseInt(strings.TrimSpace(documentID), 10, 64)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("invalid document id")
		}
		filters.InputRecordID = &id
	}
	cfg := loadRegistrySearchConfig()
	cfg.call = newSearchCall(ctx, db, docprocessing.LLMUserIDFromContext(ctx))
	hits, err := queryRegistrySearchResults(db, strings.TrimSpace(artifactType), strings.TrimSpace(query), filters, 1, limit, cfg)
	if err != nil {
		return nil, err
	}
	out := make([]AgentKnowledgeSearchResult, 0, len(hits))
	for _, hit := range hits {
		var item AgentKnowledgeSearchResult
		item.DocumentID = strconv.FormatInt(hit.InputRecordID, 10)
		item.ArtifactID, item.ArtifactType = hit.ArtifactID, hit.ArtifactType
		item.SourceLineSpans = hit.SourceLineSpans
		item.PrimaryLabel, item.SecondaryLabel, item.Snippet = hit.PrimaryLabel, hit.SecondaryLabel, hit.Snippet
		item.Score = hit.Score
		err := db.QueryRowContext(ctx, `SELECT ks.id::text, COALESCE(i.type, ''), COALESCE(NULLIF(sa.source_title, ''), i.title, ''),
i.modify_time::text, COALESCE(NULLIF(i.md5, ''), 'input:' || i.id::text || ':' || EXTRACT(EPOCH FROM i.modify_time)::bigint::text),
COALESCE(NULLIF(sa.semantic_payload->>'validation_status', ''), 'unreviewed')
FROM kb.search_artifacts sa
JOIN kb.inputs i ON i.id=sa.input_record_id
JOIN kb.knowledge_store_inputs m ON m.input_id=i.id
JOIN kb.knowledge_stores ks ON ks.id=m.knowledge_store_id
WHERE sa.artifact_type=$1 AND sa.artifact_id=$2 AND i.id=$3
  AND ks.status='active' AND ks.id=ANY($4) AND ($5='' OR i.type=$5) ORDER BY ks.id LIMIT 1`,
			hit.ArtifactType, hit.ArtifactID, hit.InputRecordID, pq.Array(storeIDs), filters.DocumentGroup).
			Scan(&item.KnowledgeStoreID, &item.DocumentGroup, &item.SourceTitle, &item.SourceVersion, &item.SourceFingerprint, &item.ValidationStatus)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, nil
}

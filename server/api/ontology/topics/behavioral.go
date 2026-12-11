package topics

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/chendingplano/deepdoc/server/clickhouseconn"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// ClickHouseClient sends raw topic interaction events to ClickHouse over its native
// HTTP interface and runs time-decayed, k-anonymous aggregations into PostgreSQL
// kb.ontology_topic_relations (Confirmed Decision #2).
type ClickHouseClient struct {
	BaseURL    string
	Database   string
	Table      string
	Username   string
	Password   string
	HTTPClient *http.Client
}

// NewClickHouseClientFromEnv builds a ClickHouseClient from environment variables:
//   - CLICKHOUSE_HOST / CLICKHOUSE_PORT, or legacy CLICKHOUSE_HTTP_URL
//   - CLICKHOUSE_DATABASE (default "default")
//   - CLICKHOUSE_TOPIC_EVENTS_TABLE (default "topic_interaction_events")
//   - CLICKHOUSE_USERNAME / CLICKHOUSE_PASSWORD (legacy CLICKHOUSE_USER supported)
func NewClickHouseClientFromEnv() *ClickHouseClient {
	cfg := clickhouseconn.FromEnv()
	baseURL := cfg.URL
	db := strings.TrimSpace(os.Getenv("CLICKHOUSE_DATABASE"))
	if db == "" {
		db = "default"
	}
	tbl := strings.TrimSpace(os.Getenv("CLICKHOUSE_TOPIC_EVENTS_TABLE"))
	if tbl == "" {
		tbl = "topic_interaction_events"
	}
	return &ClickHouseClient{
		BaseURL:  baseURL,
		Database: db,
		Table:    tbl,
		Username: cfg.Username,
		Password: cfg.Password,
		HTTPClient: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
}

// Enabled reports whether a ClickHouse endpoint is configured.
func (c *ClickHouseClient) Enabled() bool {
	return c != nil && strings.TrimSpace(c.BaseURL) != ""
}

// HashIdentifier produces a one-way truncated SHA-256 hash so raw user/session IDs
// are never stored in telemetry or exposed in relation evidence.
func HashIdentifier(raw string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(raw)))
	return hex.EncodeToString(sum[:12])
}

func (c *ClickHouseClient) execHTTP(ctx context.Context, query string, body []byte) ([]byte, error) {
	if !c.Enabled() {
		return nil, fmt.Errorf("ClickHouse HTTP URL is not configured (MID-20261211-74)")
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("invalid CLICKHOUSE_HTTP_URL: %w (MID-20261211-78)", err)
	}
	q := u.Query()
	if c.Database != "" {
		q.Set("database", c.Database)
	}
	q.Set("query", query)
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build ClickHouse request: %w (MID-20261211-89)", err)
	}
	if c.Username != "" {
		req.SetBasicAuth(c.Username, c.Password)
	}
	client := c.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ClickHouse HTTP call failed: %w (MID-20261211-00)", err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ClickHouse HTTP %d: %s (MID-20261211-05)", resp.StatusCode, strings.TrimSpace(string(out)))
	}
	return out, nil
}

// EnsureTable creates the ClickHouse topic_interaction_events MergeTree table with 180-day TTL.
func (c *ClickHouseClient) EnsureTable(ctx context.Context) error {
	if !c.Enabled() {
		return nil
	}
	ddl := fmt.Sprintf(`
		CREATE TABLE IF NOT EXISTS %s (
			tenant_id          String,
			session_hash       String,
			actor_hash         String,
			canonical_topic_id String,
			artifact_type      LowCardinality(String),
			artifact_id        String,
			event_type         LowCardinality(String),
			dwell_ms           Int64,
			occurred_at        DateTime64(3, 'UTC')
		)
		ENGINE = MergeTree()
		ORDER BY (tenant_id, occurred_at, canonical_topic_id)
		TTL occurred_at + INTERVAL 180 DAY
	`, c.Table)
	_, err := c.execHTTP(ctx, ddl, nil)
	return err
}

// RecordInteractionEvent appends one viewing/navigation event to ClickHouse (JSONEachRow).
func (c *ClickHouseClient) RecordInteractionEvent(ctx context.Context, ev TopicInteractionEvent) error {
	if !c.Enabled() {
		return nil
	}
	if strings.TrimSpace(ev.CanonicalTopicID) == "" {
		return fmt.Errorf("canonical_topic_id is required for interaction event (MID-20261211-41)")
	}
	ev.TenantID = normalizeTenant(ev.TenantID)
	if ev.OccurredAt.IsZero() {
		ev.OccurredAt = time.Now().UTC()
	}
	if ev.EventType == "" {
		ev.EventType = "view"
	}

	payload := map[string]any{
		"tenant_id":          ev.TenantID,
		"session_hash":       ev.SessionHash,
		"actor_hash":         ev.ActorHash,
		"canonical_topic_id": ev.CanonicalTopicID,
		"artifact_type":      ev.ArtifactType,
		"artifact_id":        ev.ArtifactID,
		"event_type":         ev.EventType,
		"dwell_ms":           ev.DwellMs,
		"occurred_at":        ev.OccurredAt.UTC().Format("2006-01-02 15:04:05.000"),
	}
	line, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal interaction event: %w (MID-20261211-64)", err)
	}
	line = append(line, '\n')
	_, err = c.execHTTP(ctx, fmt.Sprintf("INSERT INTO %s FORMAT JSONEachRow", c.Table), line)
	return err
}

type chBehavioralRow struct {
	Subj           string  `json:"subj"`
	Obj            string  `json:"obj"`
	DecayedSupport float64 `json:"decayed_support"`
	SessionCount   int     `json:"session_count"`
	ActorCount     int     `json:"actor_count"`
}

// AggregateBehavioralRelations queries ClickHouse for time-decayed, k-anonymous
// co_viewed_with and followed_by_view patterns for one tenant and writes them into PostgreSQL.
func (c *ClickHouseClient) AggregateBehavioralRelations(
	ctx context.Context,
	store *Store,
	tenantID string,
	opts ComputeRelationsOptions,
) (int, int, error) {
	if !c.Enabled() {
		return 0, 0, nil
	}
	tenant := normalizeTenant(tenantID)
	minSessions := opts.MinSessions
	if minSessions <= 0 {
		minSessions = 5
	}
	minActors := opts.MinActors
	if minActors <= 0 {
		minActors = 3
	}
	halfLife := opts.HalfLifeDays
	if halfLife <= 0 {
		halfLife = 30
	}
	topK := opts.TopK
	if topK <= 0 {
		topK = 10
	}
	lambda := math.Ln2 / halfLife
	safeTenant := strings.ReplaceAll(tenant, "'", "''")

	// 1. Symmetric co_viewed_with within the same session (ignoring sub-1s accidental bounces).
	coViewSQL := fmt.Sprintf(`
		WITH filtered AS (
			SELECT session_hash, actor_hash, canonical_topic_id,
			       exp(-%f * greatest(dateDiff('second', occurred_at, now()) / 86400.0, 0)) AS decay
			FROM %s
			WHERE tenant_id = '%s'
			  AND occurred_at >= now() - INTERVAL 180 DAY
			  AND (event_type <> 'view' OR dwell_ms >= 1000)
		),
		session_topics AS (
			SELECT session_hash, any(actor_hash) AS actor_hash, canonical_topic_id, max(decay) AS decay
			FROM filtered
			GROUP BY session_hash, canonical_topic_id
		)
		SELECT a.canonical_topic_id AS subj,
		       b.canonical_topic_id AS obj,
		       sum(least(a.decay, b.decay)) AS decayed_support,
		       uniqExact(a.session_hash) AS session_count,
		       uniqExact(a.actor_hash) AS actor_count
		FROM session_topics a
		INNER JOIN session_topics b
		  ON a.session_hash = b.session_hash
		 AND a.canonical_topic_id < b.canonical_topic_id
		GROUP BY subj, obj
		HAVING session_count >= %d AND actor_count >= %d
		ORDER BY decayed_support DESC
		LIMIT %d
		FORMAT JSONEachRow
	`, lambda, c.Table, safeTenant, minSessions, minActors, topK*100)

	rawCo, err := c.execHTTP(ctx, coViewSQL, nil)
	if err != nil {
		return 0, 0, fmt.Errorf("query ClickHouse co_viewed_with: %w (MID-20261211-43)", err)
	}
	coRows := parseCHBehavioralRows(rawCo)
	coEdges := make([]computedEdge, 0, len(coRows))
	maxSupport := 1.0
	for _, r := range coRows {
		if r.DecayedSupport > maxSupport {
			maxSupport = r.DecayedSupport
		}
	}
	for _, r := range coRows {
		w := clampUnit(r.DecayedSupport / maxSupport)
		coEdges = append(coEdges, computedEdge{
			SubjectTermID: r.Subj,
			ObjectTermID:  r.Obj,
			RelationKind:  RelKindCoViewedWith,
			Family:        RelationFamilyBehavioral,
			Source:        RelSourceComputedBehavioral,
			Weight:        w,
			Confidence:    clampUnit(float64(r.SessionCount) / float64(r.SessionCount+minSessions)),
			Evidence: map[string]any{
				"session_count":   r.SessionCount,
				"actor_count":     r.ActorCount,
				"decayed_support": roundScore(r.DecayedSupport),
			},
		})
	}
	coWritten, err := store.replaceComputedEdgesForKind(ctx, tenant, RelKindCoViewedWith, RelSourceComputedBehavioral, coEdges)
	if err != nil {
		return 0, 0, err
	}

	// 2. Directed followed_by_view: topic A immediately followed by topic B within 30 minutes in the same session.
	followSQL := fmt.Sprintf(`
		WITH ordered AS (
			SELECT session_hash, actor_hash, canonical_topic_id, occurred_at,
			       leadInFrame(canonical_topic_id) OVER (PARTITION BY session_hash ORDER BY occurred_at ASC ROWS BETWEEN CURRENT ROW AND 1 FOLLOWING) AS next_topic,
			       leadInFrame(occurred_at) OVER (PARTITION BY session_hash ORDER BY occurred_at ASC ROWS BETWEEN CURRENT ROW AND 1 FOLLOWING) AS next_at,
			       exp(-%f * greatest(dateDiff('second', occurred_at, now()) / 86400.0, 0)) AS decay
			FROM %s
			WHERE tenant_id = '%s'
			  AND occurred_at >= now() - INTERVAL 180 DAY
			  AND (event_type <> 'view' OR dwell_ms >= 1000)
		)
		SELECT canonical_topic_id AS subj,
		       next_topic AS obj,
		       sum(decay) AS decayed_support,
		       uniqExact(session_hash) AS session_count,
		       uniqExact(actor_hash) AS actor_count
		FROM ordered
		WHERE next_topic <> ''
		  AND next_topic <> canonical_topic_id
		  AND dateDiff('minute', occurred_at, next_at) <= 30
		GROUP BY subj, obj
		HAVING session_count >= %d AND actor_count >= %d
		ORDER BY decayed_support DESC
		LIMIT %d
		FORMAT JSONEachRow
	`, lambda, c.Table, safeTenant, minSessions, minActors, topK*100)

	rawFollow, err := c.execHTTP(ctx, followSQL, nil)
	if err != nil {
		return coWritten, 0, fmt.Errorf("query ClickHouse followed_by_view: %w (MID-20261211-05)", err)
	}
	fRows := parseCHBehavioralRows(rawFollow)
	fEdges := make([]computedEdge, 0, len(fRows))
	maxFSupport := 1.0
	for _, r := range fRows {
		if r.DecayedSupport > maxFSupport {
			maxFSupport = r.DecayedSupport
		}
	}
	for _, r := range fRows {
		w := clampUnit(r.DecayedSupport / maxFSupport)
		fEdges = append(fEdges, computedEdge{
			SubjectTermID: r.Subj,
			ObjectTermID:  r.Obj,
			RelationKind:  RelKindFollowedByView,
			Family:        RelationFamilyBehavioral,
			Source:        RelSourceComputedBehavioral,
			Weight:        w,
			Confidence:    clampUnit(float64(r.SessionCount) / float64(r.SessionCount+minSessions)),
			Evidence: map[string]any{
				"session_count":   r.SessionCount,
				"actor_count":     r.ActorCount,
				"decayed_support": roundScore(r.DecayedSupport),
			},
		})
	}
	fWritten, err := store.replaceComputedEdgesForKind(ctx, tenant, RelKindFollowedByView, RelSourceComputedBehavioral, fEdges)
	if err != nil {
		return coWritten, 0, err
	}
	return coWritten, fWritten, nil
}

func parseCHBehavioralRows(raw []byte) []chBehavioralRow {
	var out []chBehavioralRow
	for _, line := range bytes.Split(raw, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var r chBehavioralRow
		if json.Unmarshal(line, &r) == nil && r.Subj != "" && r.Obj != "" {
			out = append(out, r)
		}
	}
	return out
}

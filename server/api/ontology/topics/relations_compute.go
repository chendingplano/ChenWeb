package topics

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
)

// RecomputeTopicRelations refreshes computed topic-to-topic relations for a tenant
// (shared_keywords, semantically_similar, co_occurs_with, and optionally ClickHouse behavioral).
// Curated edges (source IN ('manual', 'import')) and curator-suppressed tombstones are never overwritten.
func (s *Store) RecomputeTopicRelations(ctx context.Context, opts ComputeRelationsOptions, ch *ClickHouseClient) (ComputeRelationsReport, error) {
	if s.DB == nil {
		return ComputeRelationsReport{}, fmt.Errorf("database handle is nil (MID-20261211-18)")
	}
	tenant := normalizeTenant(opts.TenantID)
	if opts.TopK <= 0 {
		opts.TopK = 10
	}
	if opts.MinSemanticScore <= 0 {
		opts.MinSemanticScore = 0.72
	}
	if opts.MinKeywordJaccard <= 0 {
		opts.MinKeywordJaccard = 0.15
	}
	if opts.MinCoOccurrence <= 0 {
		opts.MinCoOccurrence = 2
	}

	report := ComputeRelationsReport{TenantID: tenant}

	kwCount, err := s.computeSharedKeywordRelations(ctx, tenant, opts.TopK, opts.MinKeywordJaccard)
	if err != nil {
		return report, err
	}
	report.SharedKeywordEdges = kwCount

	semCount, err := s.computeSemanticRelations(ctx, tenant, opts.TopK, opts.MinSemanticScore)
	if err != nil {
		return report, err
	}
	report.SemanticEdges = semCount

	coCount, err := s.computeCoOccurrenceRelations(ctx, tenant, opts.TopK, opts.MinCoOccurrence)
	if err != nil {
		return report, err
	}
	report.CoOccurrenceEdges = coCount

	if opts.IncludeBehavioral {
		if ch == nil || !ch.Enabled() {
			report.BehavioralSkipped = true
			report.BehavioralSkipCause = "ClickHouse endpoint is not configured"
		} else {
			coView, followed, bErr := ch.AggregateBehavioralRelations(ctx, s, tenant, opts)
			if bErr != nil {
				return report, bErr
			}
			report.BehavioralCoView = coView
			report.BehavioralFollowed = followed
		}
	}

	return report, nil
}

type computedEdge struct {
	SubjectTermID string
	ObjectTermID  string
	RelationKind  string
	Family        string
	Source        string
	Weight        float64
	Confidence    float64
	Evidence      map[string]any
}

// replaceComputedEdgesForKind atomically refreshes active computed edges for one (tenant, relation_kind, source)
// without touching manual/import edges or suppressed tombstones.
func (s *Store) replaceComputedEdgesForKind(ctx context.Context, tenant, kind, source string, edges []computedEdge) (int, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin replace computed relations tx (%s): %w (MID-20261211-88)", kind, err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `
		DELETE FROM kb.ontology_topic_relations
		WHERE tenant_id = $1
		  AND relation_kind = $2
		  AND source = $3
		  AND status = 'active'
	`, tenant, kind, source); err != nil {
		return 0, fmt.Errorf("delete stale computed relations (%s): %w (MID-20261211-99)", kind, err)
	}

	written := 0
	for _, e := range edges {
		subj, obj := e.SubjectTermID, e.ObjectTermID
		if subj == "" || obj == "" || subj == obj {
			continue
		}
		if IsSymmetricRelationKind(e.RelationKind) && subj > obj {
			subj, obj = obj, subj
		}
		evBytes := []byte("{}")
		if len(e.Evidence) > 0 {
			evBytes, _ = json.Marshal(e.Evidence)
		}
		res, err := tx.ExecContext(ctx, `
			INSERT INTO kb.ontology_topic_relations (
				tenant_id, subject_term_id, relation_family, relation_kind, object_term_id,
				context_key, weight, confidence, source, status, evidence, computed_at, created_by
			) VALUES ($1, $2, $3, $4, $5, '', $6, $7, $8, 'active', $9::jsonb, NOW(), 'system')
			ON CONFLICT (tenant_id, subject_term_id, relation_kind, object_term_id, context_key)
			DO UPDATE SET
				weight = EXCLUDED.weight,
				confidence = EXCLUDED.confidence,
				evidence = EXCLUDED.evidence,
				computed_at = NOW(),
				updated_at = NOW()
			WHERE kb.ontology_topic_relations.status = 'active'
			  AND kb.ontology_topic_relations.source = EXCLUDED.source
		`, tenant, subj, e.Family, e.RelationKind, obj, clampUnit(e.Weight), clampUnit(e.Confidence), e.Source, string(evBytes))
		if err != nil {
			return 0, fmt.Errorf("upsert computed relation (%s %s->%s): %w (MID-20261211-31)", e.RelationKind, subj, obj, err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			written++
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit computed relations (%s): %w (MID-20261211-39)", kind, err)
	}
	return written, nil
}

// computeSharedKeywordRelations computes IDF-weighted Jaccard overlap across keywords
// attached to kb.topics rows (resolved to canonical_topic_id) within the tenant.
func (s *Store) computeSharedKeywordRelations(ctx context.Context, tenant string, topK int, minScore float64) (int, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT tp.canonical_topic_id, tp.keywords, tp.keywords_en
		FROM kb.topics tp
		JOIN kb.ontology_terms_current t
		  ON t.tenant_id = tp.tenant_id
		 AND t.term_id = tp.canonical_topic_id
		 AND t.term_kind = $2
		 AND t.status IN ('proposed', 'approved')
		WHERE tp.tenant_id = $1
		  AND tp.canonical_topic_id IS NOT NULL
	`, tenant, TermKindTopic)
	if err != nil {
		return 0, fmt.Errorf("load topic keywords for shared_keywords: %w (MID-20261211-62)", err)
	}
	defer rows.Close()

	topicKws := make(map[string]map[string]bool)
	kwDF := make(map[string]int)

	for rows.Next() {
		var topicID string
		var kwRaw, kwEnRaw []byte
		if err := rows.Scan(&topicID, &kwRaw, &kwEnRaw); err != nil {
			continue
		}
		set := topicKws[topicID]
		if set == nil {
			set = make(map[string]bool)
			topicKws[topicID] = set
		}
		for _, raw := range [][]byte{kwRaw, kwEnRaw} {
			var list []string
			if len(raw) > 0 && json.Unmarshal(raw, &list) == nil {
				for _, kw := range list {
					norm := NormalizeLabel(kw)
					if norm != "" && !set[norm] {
						set[norm] = true
					}
				}
			}
		}
	}
	for _, set := range topicKws {
		for kw := range set {
			kwDF[kw]++
		}
	}
	numTopics := float64(len(topicKws))
	if numTopics < 2 {
		return s.replaceComputedEdgesForKind(ctx, tenant, RelKindSharedKeywords, RelSourceComputedKeyword, nil)
	}

	ids := make([]string, 0, len(topicKws))
	for tid := range topicKws {
		ids = append(ids, tid)
	}
	sort.Strings(ids)

	type scoredPair struct {
		other  string
		weight float64
		shared []string
	}
	perTopic := make(map[string][]scoredPair)

	for i := 0; i < len(ids); i++ {
		a := ids[i]
		setA := topicKws[a]
		if len(setA) == 0 {
			continue
		}
		for j := i + 1; j < len(ids); j++ {
			b := ids[j]
			setB := topicKws[b]
			if len(setB) == 0 {
				continue
			}
			var interW, unionW float64
			var shared []string
			for kw := range setA {
				idf := math.Log(1.0 + numTopics/(1.0+float64(kwDF[kw])))
				unionW += idf
				if setB[kw] {
					interW += idf
					shared = append(shared, kw)
				}
			}
			for kw := range setB {
				if !setA[kw] {
					unionW += math.Log(1.0 + numTopics/(1.0+float64(kwDF[kw])))
				}
			}
			if unionW == 0 || len(shared) == 0 {
				continue
			}
			score := interW / unionW
			if score < minScore {
				continue
			}
			sort.Strings(shared)
			if len(shared) > 10 {
				shared = shared[:10]
			}
			perTopic[a] = append(perTopic[a], scoredPair{other: b, weight: score, shared: shared})
			perTopic[b] = append(perTopic[b], scoredPair{other: a, weight: score, shared: shared})
		}
	}

	// Keep top-K per topic and deduplicate symmetric pairs.
	seenPair := make(map[string]bool)
	edges := make([]computedEdge, 0)
	for tid, list := range perTopic {
		sort.Slice(list, func(i, j int) bool { return list[i].weight > list[j].weight })
		if len(list) > topK {
			list = list[:topK]
		}
		for _, item := range list {
			a, b := tid, item.other
			if a > b {
				a, b = b, a
			}
			key := a + "|" + b
			if seenPair[key] {
				continue
			}
			seenPair[key] = true
			edges = append(edges, computedEdge{
				SubjectTermID: a,
				ObjectTermID:  b,
				RelationKind:  RelKindSharedKeywords,
				Family:        RelationFamilyLexical,
				Source:        RelSourceComputedKeyword,
				Weight:        item.weight,
				Confidence:    item.weight,
				Evidence: map[string]any{
					"shared_keywords": item.shared,
					"shared_count":    len(item.shared),
				},
			})
		}
	}

	return s.replaceComputedEdgesForKind(ctx, tenant, RelKindSharedKeywords, RelSourceComputedKeyword, edges)
}

// computeSemanticRelations uses pgvector cosine similarity over active topic prefLabel embeddings.
func (s *Store) computeSemanticRelations(ctx context.Context, tenant string, topK int, minScore float64) (int, error) {
	rows, err := s.DB.QueryContext(ctx, `
		WITH topic_emb AS (
			SELECT DISTINCT ON (l.term_id) l.term_id, l.embedding
			FROM kb.ontology_term_labels l
			JOIN kb.ontology_terms_current t
			  ON t.tenant_id = l.tenant_id AND t.term_id = l.term_id AND t.term_kind = $2
			WHERE l.tenant_id = $1
			  AND l.embedding IS NOT NULL
			  AND l.label_role = 'prefLabel'
			  AND t.status IN ('proposed', 'approved')
			ORDER BY l.term_id, l.id ASC
		),
		pairs AS (
			SELECT a.term_id AS subj, b.term_id AS obj,
			       (1.0 - (a.embedding <=> b.embedding))::double precision AS sim,
			       ROW_NUMBER() OVER (PARTITION BY a.term_id ORDER BY a.embedding <=> b.embedding ASC) AS rn
			FROM topic_emb a
			JOIN topic_emb b ON a.term_id < b.term_id
			WHERE (1.0 - (a.embedding <=> b.embedding)) >= $3
		)
		SELECT subj, obj, sim
		FROM pairs
		WHERE rn <= $4
	`, tenant, TermKindTopic, minScore, topK)
	if err != nil {
		// If pgvector operator is unavailable in a minimal test DB, skip gracefully.
		if strings.Contains(err.Error(), "operator does not exist") {
			return 0, nil
		}
		return 0, fmt.Errorf("compute semantic topic relations: %w (MID-20261211-11)", err)
	}
	defer rows.Close()

	edges := make([]computedEdge, 0)
	for rows.Next() {
		var subj, obj string
		var sim float64
		if scanErr := rows.Scan(&subj, &obj, &sim); scanErr != nil {
			continue
		}
		edges = append(edges, computedEdge{
			SubjectTermID: subj,
			ObjectTermID:  obj,
			RelationKind:  RelKindSemanticallySimilar,
			Family:        RelationFamilySemantic,
			Source:        RelSourceComputedEmbedding,
			Weight:        sim,
			Confidence:    sim,
			Evidence: map[string]any{
				"cosine_similarity": roundScore(sim),
			},
		})
	}
	return s.replaceComputedEdgesForKind(ctx, tenant, RelKindSemanticallySimilar, RelSourceComputedEmbedding, edges)
}

// computeCoOccurrenceRelations computes Normalized PMI (NPMI) over shared artifacts in kb.topic_artifact_links.
func (s *Store) computeCoOccurrenceRelations(ctx context.Context, tenant string, topK int, minSupport int) (int, error) {
	var totalArtifacts float64
	if err := s.DB.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT (artifact_type || ':' || artifact_id))::double precision
		FROM kb.topic_artifact_links
		WHERE tenant_id = $1 AND status = 'active'
	`, tenant).Scan(&totalArtifacts); err != nil {
		return 0, fmt.Errorf("count artifacts for co_occurs_with: %w (MID-20261211-49)", err)
	}
	if totalArtifacts < float64(minSupport) {
		return s.replaceComputedEdgesForKind(ctx, tenant, RelKindCoOccursWith, RelSourceComputedCoOccurrence, nil)
	}

	rows, err := s.DB.QueryContext(ctx, `
		WITH active_links AS (
			SELECT l.canonical_topic_id, l.artifact_type, l.artifact_id
			FROM kb.topic_artifact_links l
			JOIN kb.ontology_terms_current t
			  ON t.tenant_id = l.tenant_id AND t.term_id = l.canonical_topic_id AND t.term_kind = $2
			WHERE l.tenant_id = $1
			  AND l.status = 'active'
			  AND t.status IN ('proposed', 'approved')
		),
		topic_counts AS (
			SELECT canonical_topic_id, COUNT(*)::double precision AS cnt
			FROM active_links
			GROUP BY canonical_topic_id
		),
		pair_counts AS (
			SELECT a.canonical_topic_id AS subj, b.canonical_topic_id AS obj,
			       COUNT(*)::int AS co_cnt
			FROM active_links a
			JOIN active_links b
			  ON a.artifact_type = b.artifact_type
			 AND a.artifact_id = b.artifact_id
			 AND a.canonical_topic_id < b.canonical_topic_id
			GROUP BY a.canonical_topic_id, b.canonical_topic_id
			HAVING COUNT(*) >= $3
		)
		SELECT p.subj, p.obj, p.co_cnt, ta.cnt, tb.cnt
		FROM pair_counts p
		JOIN topic_counts ta ON ta.canonical_topic_id = p.subj
		JOIN topic_counts tb ON tb.canonical_topic_id = p.obj
	`, tenant, TermKindTopic, minSupport)
	if err != nil {
		return 0, fmt.Errorf("query co_occurs_with pairs: %w (MID-20261211-91)", err)
	}
	defer rows.Close()

	type coCand struct {
		subj, obj string
		npmi      float64
		lift      float64
		coCnt     int
	}
	byTopic := make(map[string][]coCand)
	for rows.Next() {
		var subj, obj string
		var coCnt int
		var cntA, cntB float64
		if scanErr := rows.Scan(&subj, &obj, &coCnt, &cntA, &cntB); scanErr != nil {
			continue
		}
		pAB := float64(coCnt) / totalArtifacts
		pA := cntA / totalArtifacts
		pB := cntB / totalArtifacts
		if pAB <= 0 || pA <= 0 || pB <= 0 {
			continue
		}
		lift := pAB / (pA * pB)
		var npmi float64
		if pAB >= 1.0 {
			npmi = 1.0
		} else {
			pmi := math.Log(lift)
			npmi = pmi / (-math.Log(pAB))
		}
		// Normalize NPMI from [-1, 1] -> [0, 1], keeping positive association (npmi > 0).
		if npmi <= 0 {
			continue
		}
		c := coCand{subj: subj, obj: obj, npmi: clampUnit(npmi), lift: roundScore(lift), coCnt: coCnt}
		byTopic[subj] = append(byTopic[subj], c)
		byTopic[obj] = append(byTopic[obj], c)
	}

	seen := make(map[string]bool)
	edges := make([]computedEdge, 0)
	for _, list := range byTopic {
		sort.Slice(list, func(i, j int) bool { return list[i].npmi > list[j].npmi })
		if len(list) > topK {
			list = list[:topK]
		}
		for _, c := range list {
			key := c.subj + "|" + c.obj
			if seen[key] {
				continue
			}
			seen[key] = true
			edges = append(edges, computedEdge{
				SubjectTermID: c.subj,
				ObjectTermID:  c.obj,
				RelationKind:  RelKindCoOccursWith,
				Family:        RelationFamilyCoOccurrence,
				Source:        RelSourceComputedCoOccurrence,
				Weight:        c.npmi,
				Confidence:    clampUnit(float64(c.coCnt) / float64(c.coCnt+3)),
				Evidence: map[string]any{
					"co_occurrence_count": c.coCnt,
					"npmi":                c.npmi,
					"lift":                c.lift,
				},
			})
		}
	}

	return s.replaceComputedEdgesForKind(ctx, tenant, RelKindCoOccursWith, RelSourceComputedCoOccurrence, edges)
}

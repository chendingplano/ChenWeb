package docprocessing

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	ontologytopics "github.com/chendingplano/deepdoc/server/api/ontology/topics"
)

type topicReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func topicRecordTenant(ctx context.Context, db topicReader, recordID int64, lock bool) (string, error) {
	q := `SELECT btrim(ks.tenant_id) FROM kb.inputs i JOIN kb.knowledge_stores ks ON ks.id=i.home_knowledge_store_id WHERE i.id=$1 AND btrim(ks.tenant_id)<>''`
	if lock {
		q += " FOR UPDATE OF i FOR SHARE OF ks"
	}
	var tenant string
	if err := db.QueryRowContext(ctx, q, recordID).Scan(&tenant); err != nil {
		return "", fmt.Errorf("Cannot determine organization for document %d: %w (MID-20261212-25)", recordID, err)
	}
	return tenant, nil
}

type topicReview struct {
	id     int64
	item   TopicItem
	result ontologytopics.BatchResolveResult
	by     sql.NullString
	at     sql.NullTime
}

func loadTopicReviews(ctx context.Context, db topicReader, recordID int64, tenant string, lock bool) ([]topicReview, error) {
	q := `SELECT id,topic_label,topic_lang,source_line_spans,topic_desc,
 coalesce(canonical_topic_id,''),match_method,is_semantic_auto_link,coalesce(match_score,0),
 extracted_surface_text,reviewed_by,reviewed_at,tenant_id,topic_label_en,resolution_candidates FROM kb.topics WHERE input_record_id=$1`
	// Lock all occurrences at publication, including those being reviewed concurrently.
	if lock {
		q += " ORDER BY id FOR UPDATE"
	} else {
		q += " AND (reviewed_at IS NOT NULL OR match_method='ambiguous' OR topic_label<>'')"
	}
	rows, err := db.QueryContext(ctx, q, recordID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var reviews []topicReview
	for rows.Next() {
		var r topicReview
		var spans, candidates []byte
		var owner string
		if err := rows.Scan(&r.id, &r.item.Label, &r.item.Lang, &spans, &r.item.Topic, &r.result.CanonicalTopicID, &r.result.MatchMethod, &r.result.IsSemanticAutoLink, &r.result.MatchScore, &r.result.ExtractedSurfaceText, &r.by, &r.at, &owner, &r.item.LabelEn, &candidates); err != nil {
			return nil, err
		}
		if owner != "" && owner != tenant {
			return nil, ontologytopics.ErrTenantMismatch
		}
		if !r.at.Valid && r.item.Label == "" && r.result.MatchMethod != "ambiguous" {
			continue
		}
		if err := json.Unmarshal(candidates, &r.result.Candidates); err != nil {
			return nil, err
		}
		if owner != tenant {
			return nil, ontologytopics.ErrTenantMismatch
		}
		if err := json.Unmarshal(spans, &r.item.Lines); err != nil {
			return nil, err
		}
		reviews = append(reviews, r)
	}
	return reviews, rows.Err()
}

func topicEvidenceKey(t TopicItem) (string, string) {
	var lines []int
	for _, span := range t.Lines {
		a, b, ok := parseSummaryLineSpan(span)
		if !ok || b-a > 100000 {
			return "", strings.Join(t.Lines, ",")
		}
		for n := 0; n <= b-a; n++ {
			lines = append(lines, a+n)
		}
	}
	label := ontologytopics.NormalizeLabel(t.Label)
	if label == "" {
		label = "legacy:" + strings.TrimSpace(t.Topic)
	}
	return ontologytopics.NormalizeLang(t.Lang) + "|" + label, formatLineNumberRanges(lines)
}

// Sequence numbers are presentation order. Only unique unchanged evidence inherits a decision.
func matchTopicReviews(old []topicReview, items []TopicItem) []*topicReview {
	type key struct{ subject, lines string }
	keys := make([]key, len(items))
	counts := map[key]int{}
	oldKeys := make([]key, len(old))
	byEvidence := map[key][]int{}
	for j, r := range old {
		oldKeys[j].subject, oldKeys[j].lines = topicEvidenceKey(r.item)
		evidence := key{r.item.Topic, oldKeys[j].lines}
		byEvidence[evidence] = append(byEvidence[evidence], j)
	}
	for i, t := range items {
		k := &keys[i]
		k.subject, k.lines = topicEvidenceKey(t)
		// An old file can restore the description and lines without erasing a backfilled label.
		if t.Label == "" && t.Lang == "" && t.LabelEn == "" {
			if matches := byEvidence[key{t.Topic, k.lines}]; len(matches) == 1 {
				previous := old[matches[0]].item
				items[i].Label, items[i].LabelEn, items[i].Lang = previous.Label, previous.LabelEn, previous.Lang
				*k = oldKeys[matches[0]]
			}
		}
		counts[*k]++
	}
	out := make([]*topicReview, len(items))
	for i, k := range keys {
		var related []ontologytopics.TopicCandidate
		exact := 0
		for j := range old {
			r := &old[j]
			previous := oldKeys[j]
			same := previous == k && k.subject != "" && k.lines != "[]" && counts[k] == 1
			if !r.at.Valid {
				// A pending choice must survive repeated imports until a reviewer acts.
				if same && r.result.MatchMethod == "ambiguous" {
					related = append(related, r.result.Candidates...)
				}
				continue
			}
			if previous.subject != k.subject && previous.lines != k.lines && r.item.Topic != items[i].Topic {
				continue
			}
			// A separate passage on the same subject does not inherit or invalidate an existing decision.
			if previous != k && counts[previous] > 0 {
				continue
			}
			if same {
				exact++
				out[i] = r
			}
			related = append(related, ontologytopics.TopicCandidate{TermID: r.result.CanonicalTopicID, MatchedLabel: r.item.Label, Definition: r.item.Topic, MatchType: "previous_review"})
		}
		if len(related) > 0 && exact != 1 {
			out[i] = &topicReview{result: ontologytopics.BatchResolveResult{MatchMethod: "ambiguous", ExtractedSurfaceText: items[i].Label, Candidates: related}}
		}
	}
	return out
}

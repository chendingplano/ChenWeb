package docprocessing

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sync/errgroup"

	ontologytopics "github.com/chendingplano/deepdoc/server/api/ontology/topics"
	"github.com/chendingplano/shared/go/api/ApiTypes"
)

// TopicPreview keeps the original evidence separate from the proposed assignment.
type TopicPreview struct {
	RecordID, ID                              int64
	Tenant, Description, Label, English, Lang string
	ExactMatches                              []ontologytopics.TopicCandidate
}

func PreviewTopicLabels(ctx context.Context, recordID int64, limit int) ([]TopicPreview, error) {
	ctx = withLLMRecordID(ctx, recordID)
	db := ApiTypes.ProjectDBHandle
	tenant, err := topicRecordTenant(ctx, db, recordID, false)
	if err != nil {
		return nil, err
	}
	lines, err := LoadRecordLinesByID(ctx, db, recordID)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id,topic_desc,source_line_spans FROM kb.topics
 WHERE input_record_id=$1 AND tenant_id=$2 AND resolution_state='needs_label' ORDER BY id LIMIT $3`, recordID, tenant, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type passage struct{ Key, Description, Excerpt string }
	var inputs []passage
	var result []TopicPreview
	byLine := map[int]string{}
	for _, l := range lines {
		byLine[l.LineNo] = l.Content
	}
	for rows.Next() {
		p := TopicPreview{Tenant: tenant, RecordID: recordID}
		var raw []byte
		if err := rows.Scan(&p.ID, &p.Description, &raw); err != nil {
			return nil, err
		}
		var spans []string
		if err := json.Unmarshal(raw, &spans); err != nil {
			return nil, err
		}
		var excerpt strings.Builder
		for _, s := range spans {
			a, b, ok := parseSummaryLineSpan(s)
			if !ok {
				continue
			}
			for n := 0; n <= b-a && n < 1000 && excerpt.Len() < 1600; n++ {
				excerpt.WriteString(truncateRunes(byLine[a+n], 500))
				excerpt.WriteString(" ")
			}
		}
		if strings.TrimSpace(excerpt.String()) == "" {
			continue
		}
		inputs = append(inputs, passage{strconv.FormatInt(p.ID, 10), p.Description, excerpt.String()})
		result = append(result, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(inputs) == 0 {
		return result, nil
	}
	_, _, model, err := loadFixedSizeTopicModelFromEnv()
	if err != nil {
		return nil, err
	}

	const ref = "prompt-backfill-topic-labels-v1.md"
	prompt, err := os.ReadFile(filepath.Join("prompts", ref))
	if err != nil {
		return nil, err
	}
	store := ontologytopics.NewStore(db, nil)
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(6)
	for start := 0; start < len(inputs); start += 20 {
		group.Go(func() error {
			client := newOpenAIJSONClientForStructureModel(model, 0)
			batch := inputs[start:min(start+20, len(inputs))]
			body, err := json.Marshal(batch)
			if err != nil {
				return err
			}
			contract := newDocProcessingContract("topic_backfill", map[string]any{
				"type": "object", "required": []string{"topics"}, "additionalProperties": false, "properties": map[string]any{
					"topics": schemaArrayOfObjects(map[string]any{"key": schemaString(), "topic_label": schemaString(), "topic_lang": schemaString(), "topic_label_en": schemaString()}, []string{"key", "topic_label", "topic_lang"}, false)}})
			contract.CheckParsed = func(data map[string]any) error {
				items, _ := data["topics"].([]any)
				if len(items) != len(batch) {
					return fmt.Errorf("Return exactly %d subjects in input order (MID-20261212-09)", len(batch))
				}
				for i, r := range items {
					m, _ := r.(map[string]any)
					if asString(m["key"]) != batch[i].Key {
						return fmt.Errorf("Item %d must copy key %s (MID-20261212-14)", i+1, batch[i].Key)
					}
					if strings.TrimSpace(asString(m["topic_label"])) == "" {
						continue
					}
					if issue := topicLabelIssue(asString(m["topic_label"]), asString(m["topic_lang"]), asString(m["topic_label_en"])); issue != "" {
						return fmt.Errorf("Item %d: %s", i+1, issue)
					}
				}
				return nil
			}
			answer, err := client.ExtractStructuredJSON(ctx, newLLMJSONInput(withLLMRecordID(ctx, recordID), ref, string(prompt), model.ModelName, string(body), "generate_topics", "MID-20261212-25"), contract)
			if err != nil {
				return err
			}
			for i, r := range answer.Parsed["topics"].([]any) {
				m := r.(map[string]any)
				p := &result[start+i]
				p.Label, p.English, p.Lang = asString(m["topic_label"]), asString(m["topic_label_en"]), asString(m["topic_lang"])
				if strings.TrimSpace(p.Label) == "" {
					continue
				}
				p.ExactMatches, err = store.ExactMatch(ctx, tenant, p.Label, p.Lang)
				if err == nil && len(p.ExactMatches) == 0 && p.English != "" {
					p.ExactMatches, err = store.ExactMatch(ctx, tenant, p.English, "en")
				}
				if err != nil {
					return err
				}
			}
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	return result, nil
}

func ApplyTopicLabels(ctx context.Context, recordID int64, preview []TopicPreview, logger ApiTypes.JimoLogger) error {
	ctx = withLLMRecordID(ctx, recordID)
	db := ApiTypes.ProjectDBHandle
	tenant, err := topicRecordTenant(ctx, db, recordID, false)
	if err != nil {
		return err
	}
	store := newExtractionTopicStore(db)
	resolved := make([]ontologytopics.BatchResolveResult, len(preview))
	for i, p := range preview {
		if p.Tenant != tenant || p.RecordID != recordID {
			return ontologytopics.ErrTenantMismatch
		}
		if strings.TrimSpace(p.Label) == "" {
			continue
		}
		if issue := topicLabelIssue(p.Label, p.Lang, p.English); issue != "" {
			return fmt.Errorf("%s", issue)
		}
		var eligible bool
		if err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kb.topics WHERE id=$1 AND tenant_id=$2 AND input_record_id=$3 AND topic_desc=$4 AND resolution_state='needs_label')`, p.ID, tenant, recordID, p.Description).Scan(&eligible); err != nil {
			return err
		}
		if !eligible {
			continue
		}
		resolved[i], err = store.ResolveBatch(ctx, ontologytopics.BatchResolveRequest{TenantID: tenant, SurfaceText: p.Label, Lang: p.Lang, AltText: p.English, AltLang: "en", Definition: p.Description, Actor: "llm-topic-extractor"})
		if err != nil {
			return err
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	owner, err := topicRecordTenant(ctx, tx, recordID, true)
	if err != nil {
		return err
	}
	if owner != tenant {
		return ontologytopics.ErrTenantMismatch
	}
	for i, p := range preview {
		r := resolved[i]
		if r.MatchMethod == "" {
			continue
		}
		_, err = tx.ExecContext(ctx, `UPDATE kb.topics SET topic_label=$1,topic_label_en=$2,topic_lang=$3,extracted_surface_text=$1,
 canonical_topic_id=nullif($4,''),match_method=$5,is_semantic_auto_link=$6,match_score=nullif($7::float8,0),
 resolution_candidates=$8::jsonb,updated_at=now()
 WHERE id=$9 AND tenant_id=$10 AND input_record_id=$11 AND topic_desc=$12 AND resolution_state='needs_label'
 AND ($4='' OR EXISTS(SELECT 1 FROM kb.ontology_terms_current WHERE term_id=$4 AND tenant_id=$10 AND term_kind='topic' AND status IN ('approved','proposed')))`,
			p.Label, p.English, p.Lang, r.CanonicalTopicID, r.MatchMethod, r.IsSemanticAutoLink, r.MatchScore, mustJSONString(r.Candidates, []ontologytopics.TopicCandidate{}), p.ID, tenant, recordID, p.Description)
		if err != nil {
			return err
		}
	}
	if _, err = RefreshTopicLinksTx(ctx, tx, tenant, recordID); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return ReindexTopicSearchForRecord(ctx, recordID, logger)
}

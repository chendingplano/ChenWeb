package harnessproviders

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	projectmigrations "github.com/chendingplano/deepdoc/project_migrations"
)

type Repository interface {
	Load(context.Context, string) (Document, error)
	Save(context.Context, string, []Provider, string) error
	SetSync(context.Context, string, SyncStatus) error
}
type Store struct{ DB func() *sql.DB }

func EnsureTables(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return errors.New("database unavailable")
	}
	up := strings.Split(projectmigrations.HarnessProviderSchema, "-- Seed editable placeholders.")[0]
	_, err := db.ExecContext(ctx, up)
	return err
}
func (s *Store) Load(ctx context.Context, h string) (Document, error) {
	db := s.DB()
	if db == nil {
		return Document{}, errors.New("database unavailable")
	}
	d := Document{Providers: []Provider{}, Sync: SyncStatus{Status: "pending"}}
	err := db.QueryRowContext(ctx, `SELECT initialized, sync_status, sync_error FROM kb.harness_provider_state WHERE harness_name=$1`, h).Scan(&d.Initialized, &d.Sync.Status, &d.Sync.Error)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return d, err
	}
	var raw []byte
	err = db.QueryRowContext(ctx, `SELECT COALESCE(jsonb_agg(definition ORDER BY sort_order),'[]'::jsonb) FROM (
 SELECT p.sort_order, jsonb_strip_nulls(jsonb_build_object('id',p.provider_id,'name',p.display_name,'api',p.api,'enabled',p.enabled,'lastCheck',p.last_check,
 'plans',COALESCE((SELECT jsonb_agg(jsonb_strip_nulls(jsonb_build_object('id',x.plan_id,'label',x.label,'billing',x.billing,'baseUrl',x.base_url,'env',x.extra_env,'priority',x.priority,'models',x.model_aliases)) ORDER BY x.sort_order) FROM kb.harness_provider_plans x WHERE x.provider_pk=p.id),'[]'::jsonb),
 'models',COALESCE((SELECT jsonb_agg(jsonb_strip_nulls(jsonb_build_object('alias',m.alias,'displayName',m.display_name,'modelId',m.model_id,'description',m.description,'contextWindow',m.context_window,'tiers',m.tier_mapping,'reasoningLevels',m.reasoning_levels)) ORDER BY m.sort_order) FROM kb.harness_provider_models m WHERE m.provider_pk=p.id),'[]'::jsonb))) AS definition
 FROM kb.harness_providers p WHERE p.harness_name=$1) definitions`, h).Scan(&raw)
	if err != nil {
		return d, err
	}
	err = json.Unmarshal(raw, &d.Providers)
	return d, err
}
func jsonValue(value any) any {
	if value == nil {
		return nil
	}
	raw, _ := json.Marshal(value)
	if string(raw) == "null" {
		return nil
	}
	return string(raw)
}
func (s *Store) Save(ctx context.Context, h string, providers []Provider, user string) error {
	db := s.DB()
	if db == nil {
		return errors.New("database unavailable")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `DELETE FROM kb.harness_providers WHERE harness_name=$1`, h); err != nil {
		return err
	}
	for i, p := range definitions(providers) {
		var id int64
		err = tx.QueryRowContext(ctx, `INSERT INTO kb.harness_providers(harness_name,provider_id,display_name,api,enabled,last_check,sort_order,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`, h, p.ID, p.Name, p.API, p.Enabled, jsonValue(p.LastCheck), i, user).Scan(&id)
		if err != nil {
			return err
		}
		for j, plan := range p.Plans {
			env := plan.Env
			if env == nil {
				env = map[string]string{}
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO kb.harness_provider_plans(provider_pk,plan_id,label,billing,base_url,key_name,extra_env,priority,model_aliases,sort_order) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, id, plan.ID, plan.Label, plan.Billing, plan.BaseURL, keyName(p.ID, plan.ID), jsonValue(env), plan.Priority, jsonValue(plan.Models), j)
			if err != nil {
				return err
			}
		}
		for j, m := range p.Models {
			_, err = tx.ExecContext(ctx, `INSERT INTO kb.harness_provider_models(provider_pk,alias,display_name,model_id,description,context_window,tier_mapping,reasoning_levels,sort_order) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, m.Alias, m.DisplayName, m.ModelID, m.Description, m.ContextWindow, jsonValue(m.Tiers), jsonValue(m.ReasoningLevels), j)
			if err != nil {
				return err
			}
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO kb.harness_provider_state(harness_name,initialized,sync_status,sync_error) VALUES($1,TRUE,'pending','') ON CONFLICT(harness_name) DO UPDATE SET initialized=TRUE,sync_status='pending',sync_error='',updated_at=NOW()`, h)
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) SetSync(ctx context.Context, h string, status SyncStatus) error {
	db := s.DB()
	if db == nil {
		return errors.New("database unavailable")
	}
	_, err := db.ExecContext(ctx, `UPDATE kb.harness_provider_state SET sync_status=$2,sync_error=$3,updated_at=NOW() WHERE harness_name=$1`, h, status.Status, status.Error)
	return err
}

package features

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sync"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/idmanager"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

// FeatureIDSequencePrefix is the shared.id_mgr sequence prefix for per-tenant feature IDs.
const FeatureIDSequencePrefix = "ontology_feature:"

var (
	featureIDManagers sync.Map // *sql.DB -> *idmanager.Manager
	provisionedSeqs   sync.Map // string (db+seq) -> struct{}
	featureLogger     = loggerutil.CreateDefaultLogger("20261212-401")
)

// SequenceNameForTenant returns the per-tenant shared.id_mgr sequence name.
func SequenceNameForTenant(tenantID string) string {
	return FeatureIDSequencePrefix + normalizeTenant(tenantID)
}

// ProvisionFeatureSequence ensures the per-tenant ontology_feature:<tenant_id>
// sequence exists in shared.id_mgr. Safe to call repeatedly.
func ProvisionFeatureSequence(ctx context.Context, db *sql.DB, tenantID string) error {
	if db == nil {
		return fmt.Errorf("feature sequence provisioning database is nil (MID-20261212-32)")
	}
	t := normalizeTenant(tenantID)
	seqName := SequenceNameForTenant(t)
	cacheKey := fmt.Sprintf("%p:%s", db, seqName)
	if _, ok := provisionedSeqs.Load(cacheKey); ok {
		return nil
	}
	_, err := db.ExecContext(ctx, `INSERT INTO shared.id_mgr
    (id_name, id_desc, next_id, start_id, max_id, allocate_size, allow_reuse, creator)
VALUES ($1, $2, 1, 1, 9223372036854775806, 20, FALSE, 'chenweb-features')
ON CONFLICT (id_name) DO NOTHING;`,
		seqName, fmt.Sprintf("Per-tenant ontology feature ID sequence for tenant %s", t))
	if err != nil {
		featureLogger.Error("provision ontology feature sequence failed", "loc", "MID-20261212-46", "sequence", seqName, "error", err)
		return fmt.Errorf("provision ontology feature sequence: %w (MID-20261212-47)", err)
	}
	provisionedSeqs.Store(cacheKey, struct{}{})
	featureLogger.Info("ontology feature sequence provisioned", "sequence", seqName)
	return nil
}

// NextFeatureID allocates the next per-tenant immutable Feature ID
// (feature-001, feature-002, ..., feature-1000, ...) via shared/go/api/idmanager.
func NextFeatureID(ctx context.Context, tenantID string) (string, error) {
	return NextFeatureIDWithDB(ctx, ApiTypes.SharedDBHandle, tenantID)
}

// NextFeatureIDWithDB allocates the next per-tenant Feature ID using an explicit shared DB handle.
func NextFeatureIDWithDB(ctx context.Context, sharedDB *sql.DB, tenantID string) (string, error) {
	if sharedDB == nil {
		return "", fmt.Errorf("shared database handle unavailable for feature ID allocation (MID-20261212-63)")
	}
	if err := ProvisionFeatureSequence(ctx, sharedDB, tenantID); err != nil {
		return "", err
	}
	cached, ok := featureIDManagers.Load(sharedDB)
	if !ok {
		host, _ := os.Hostname()
		mgr, err := idmanager.New(sharedDB, fmt.Sprintf("chenweb-features@%s:%d", host, os.Getpid()))
		if err != nil {
			featureLogger.Error("create feature ID manager failed", "loc", "MID-20261212-73", "error", err)
			return "", fmt.Errorf("create feature ID manager: %w (MID-20261212-74)", err)
		}
		cached, _ = featureIDManagers.LoadOrStore(sharedDB, mgr)
	}
	seqName := SequenceNameForTenant(tenantID)
	seq, err := cached.(*idmanager.Manager).Next(ctx, seqName)
	if err != nil {
		featureLogger.Error("allocate feature ID failed", "loc", "MID-20261212-81", "sequence", seqName, "error", err)
		return "", fmt.Errorf("allocate feature ID: %w (MID-20261212-82)", err)
	}
	return FormatFeatureID(seq), nil
}

package database

import (
	"context"
	"time"

	"github.com/chendingplano/deepdoc/server/api/appdatastores"
	"github.com/chendingplano/deepdoc/server/api/harnessproviders"
	ontologytopics "github.com/chendingplano/deepdoc/server/api/ontology/topics"
	"github.com/chendingplano/shared/go/api/ApiTypes"
)

func CreateTables(logger ApiTypes.JimoLogger) error {
	if err := harnessproviders.EnsureTables(context.Background(), ApiTypes.ProjectDBHandle); err != nil {
		return err
	}
	appdatastores.CreateProcessStatusTable(logger)
	appdatastores.CreateDocumentsTable(logger)
	if err := appdatastores.CreateFlowsTable(logger); err != nil {
		return err
	}
	appdatastores.CreateDspyPromptsTable(logger)
	if err := appdatastores.CreateDocGenQueriesTable(logger); err != nil {
		return err
	}
	if err := appdatastores.CreateDocGenJobsTable(logger); err != nil {
		return err
	}
	if err := appdatastores.CreateDocGenLogTable(logger); err != nil {
		return err
	}
	if err := appdatastores.CreateDocBenchmarkAdminConfigTable(logger); err != nil {
		return err
	}
	if err := appdatastores.CreateDocBenchmarkAdminJobsTable(logger); err != nil {
		return err
	}
	ensureTopicInteractionEventsTable(logger)
	return nil
}

// ensureTopicInteractionEventsTable creates the ClickHouse table that records
// topic viewing events. ClickHouse is optional telemetry, so a failure is logged
// and startup continues; the record handler then reports the missing table.
func ensureTopicInteractionEventsTable(logger ApiTypes.JimoLogger) {
	ch := ontologytopics.NewClickHouseClientFromEnv()
	if !ch.Enabled() {
		logger.Info("ClickHouse not configured; skip topic interaction events table", "loc", "MID-20261215-48")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := ch.EnsureTable(ctx); err != nil {
		logger.Warn("create ClickHouse topic interaction events table failed", "table", ch.Table, "error", err, "loc", "MID-20261215-54")
		return
	}
	logger.Info("ClickHouse topic interaction events table ready", "table", ch.Table, "loc", "MID-20261215-57")
}

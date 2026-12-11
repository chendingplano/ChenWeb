package docprocessing

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
)

func (p *SceneBlocksProcessor) PostProcessIndex(ctx context.Context, recordID int64) error {
	rec, err := p.InputStore.GetInputRecord(ctx, recordID)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return fmt.Errorf("(APID_26060601) load kb.inputs record %d: %w", recordID, err)
	}

	exists, err := p.Store.SceneObjectsExist(ctx, recordID)
	if err != nil {
		return fmt.Errorf("(APID_26060602) check scene blocks exist for record %d: %w", recordID, err)
	}
	if !exists {
		return nil
	}

	chunks, chunkErr := p.loadRecordChunks(rec, recordID)
	if chunkErr != nil {
		p.Logger.Warn("post-process scene blocks: load chunks failed; indexing without chunk overlap",
			"record_id", recordID, "error", chunkErr)
	}

	if reindexErr := ReindexSceneBlockSearchForRecord(ctx, recordID, p.Logger); reindexErr != nil {
		p.Logger.Warn("reindex scene block search registry failed", "record_id", recordID, "error", reindexErr)
	}
	if connErr := WriteLineOverlapConnectionsFromRegistry(ctx, recordID, searchArtifactSceneBlock, RelationHasScene, chunks); connErr != nil {
		p.Logger.Warn("write has-scene connections failed", "record_id", recordID, "error", connErr)
	}
	IndexSceneBlocksForRecord(ctx, recordID, chunks, p.Logger)
	if refreshErr := refreshSceneBlockArtifactFile(ctx, ApiTypes.ProjectDBHandle, p.ArtifactDir, recordID, rec); refreshErr != nil {
		p.Logger.Warn("refresh scene block artifact failed", "record_id", recordID, "error", refreshErr)
	}
	return nil
}

func (p *SceneBlocksProcessor) loadRecordChunks(rec DocMetadataInputRecord, recordID int64) ([]Block, error) {
	lines, err := p.resolveInputLines(context.Background(), LineFileGeneratedEvent{RecordID: recordID}, rec)
	if err != nil {
		return nil, err
	}
	chunks, err := BuildChunks(lines, ChunkOptions{ChunkSize: p.ChunkSize, OverlapPercent: p.OverlapPercent})
	if err != nil {
		return nil, err
	}
	return chunksToBlocks(chunks), nil
}

func (p *GenerateSummariesProcessor) PostProcessIndex(ctx context.Context, recordID int64) error {
	rec, err := p.InputStore.GetInputRecord(ctx, recordID)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return fmt.Errorf("(APID_26060603) load kb.inputs record %d: %w", recordID, err)
	}

	chunks, chunkErr := loadFixedSizeChunkBlocks(p.ArtifactDir, rec, recordID)
	if chunkErr != nil {
		p.Logger.Warn("post-process summaries: load chunks failed; indexing without chunk overlap",
			"record_id", recordID, "error", chunkErr)
	}

	if reindexErr := ReindexSummarySearchForRecord(ctx, recordID, p.Logger); reindexErr != nil {
		p.Logger.Warn("reindex summary search registry failed", "record_id", recordID, "error", reindexErr)
	}
	IndexSummariesForRecord(ctx, recordID, chunks, p.Logger)
	return nil
}

func (p *GenerateTopicsProcessor) PostProcessIndex(ctx context.Context, recordID int64) error {
	rec, err := p.InputStore.GetInputRecord(ctx, recordID)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return fmt.Errorf("(APID_26060604) load kb.inputs record %d: %w", recordID, err)
	}

	chunks, chunkErr := p.loadRecordChunks(rec, recordID)
	if chunkErr != nil {
		p.Logger.Warn("post-process topics: load chunks failed; indexing without chunk overlap",
			"record_id", recordID, "error", chunkErr)
	}

	if reindexErr := ReindexTopicSearchForRecord(ctx, recordID, p.Logger); reindexErr != nil {
		p.Logger.Warn("reindex topic search registry failed", "record_id", recordID, "error", reindexErr)
	}
	IndexTopicsForRecord(ctx, recordID, chunks, p.Logger)
	// Line-overlap artifact edges: topic <- {entity, metric, provision, inventory_item,
	// semantic_projection} that share source lines. Reviewers traverse these; anchor rows are
	// already registered from Phase B.
	sharedEdges := writeSharedArtifactEdges(ctx, ApiTypes.ProjectDBHandle, recordID, searchArtifactTopic,
		[]string{searchArtifactEntity, searchArtifactMetric, searchArtifactProvision, searchArtifactInventoryItem, searchArtifactSemanticProjection},
		topicIndexConfig.InstanceSource, p.Logger)
	if p.Logger != nil {
		p.Logger.Info("topic indexing: shared-artifact edges written", "record_id", recordID, "edges", sharedEdges)
	}
	if linked, linkErr := LinkArtifactsToTopicsForRecord(ctx, ApiTypes.ProjectDBHandle, "", recordID, p.Logger); linkErr != nil {
		if p.Logger != nil {
			p.Logger.Warn("phase-c topic-artifact linking failed", "loc", "MID-20261211-14", "record_id", recordID, "error", linkErr)
		}
	} else if p.Logger != nil {
		p.Logger.Info("phase-c topic-artifact linking completed", "loc", "MID-20261211-18", "record_id", recordID, "links", linked)
	}
	return nil
}

func (p *GenerateTopicsProcessor) loadRecordChunks(rec DocMetadataInputRecord, recordID int64) ([]Block, error) {
	switch svc := p.Service.(type) {
	case *SemanticChunkingService:
		lineFilePath, err := ResolveInputFilePath(LineFileGeneratedEvent{RecordID: recordID}, rec.ResultFilename, rec.ParserName, rec.StagingFilename)
		if err != nil {
			return nil, fmt.Errorf("resolve line file: %w", err)
		}
		body, err := os.ReadFile(lineFilePath)
		if err != nil {
			return nil, fmt.Errorf("read line file: %w", err)
		}
		lines, err := ParseInputLinesIncludingTOC(body)
		if err != nil {
			return nil, fmt.Errorf("parse line file: %w", err)
		}
		return semanticBlocksToBlocks(BuildSemanticPageBlocks(lines, svc.FileBlockSize)), nil
	default:
		return loadFixedSizeChunkBlocks(p.ArtifactDir, rec, recordID)
	}
}

func (p *ProvisionsProcessor) PostProcessIndex(ctx context.Context, recordID int64) error {
	rec, err := p.InputStore.GetInputRecord(ctx, recordID)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return fmt.Errorf("(APID_26060605) load kb.inputs record %d: %w", recordID, err)
	}

	exists, err := p.Store.ProvisionsExist(ctx, recordID, "")
	if err != nil {
		return fmt.Errorf("(APID_26060606) check provisions exist for record %d: %w", recordID, err)
	}
	if !exists {
		return nil
	}

	chunks, chunkErr := p.loadRecordChunks(rec, recordID)
	if chunkErr != nil {
		p.Logger.Warn("post-process provisions: load chunks failed; indexing without chunk overlap",
			"record_id", recordID, "error", chunkErr)
	}

	if reindexErr := ReindexProvisionSearchForRecord(ctx, recordID, p.Logger); reindexErr != nil {
		p.Logger.Warn("reindex provision search registry failed", "record_id", recordID, "error", reindexErr)
	}
	IndexProvisionsForRecord(ctx, recordID, chunks, p.Logger)
	// Line-overlap artifact edges: provision <- {entity, metric, inventory_item, topic,
	// semantic_projection} that share source lines (spec 3.1.1). The document reviewers
	// traverse these; anchor rows are already registered from Phase B.
	sharedEdges := writeSharedArtifactEdges(ctx, ApiTypes.ProjectDBHandle, recordID, searchArtifactProvision,
		[]string{searchArtifactEntity, searchArtifactMetric, searchArtifactInventoryItem, searchArtifactTopic, searchArtifactSemanticProjection},
		provisionIndexConfig.InstanceSource, p.Logger)
	if p.Logger != nil {
		p.Logger.Info("provision indexing: shared-artifact edges written", "record_id", recordID, "edges", sharedEdges)
	}
	if refreshErr := refreshProvisionArtifactFile(ctx, ApiTypes.ProjectDBHandle, p.ArtifactDir, recordID, rec); refreshErr != nil {
		p.Logger.Warn("refresh provision artifact failed", "record_id", recordID, "error", refreshErr)
	}
	return nil
}

func (p *ProvisionsProcessor) loadRecordChunks(rec DocMetadataInputRecord, recordID int64) ([]Block, error) {
	evt := LineFileGeneratedEvent{RecordID: recordID}
	if p.ExtractProvisionsInput == "blocks" {
		blocks, err := p.resolveBlocks(context.Background(), evt, rec)
		if err != nil {
			return nil, err
		}
		return blocks, nil
	}
	chunks, err := p.resolveChunks(context.Background(), evt, rec)
	if err != nil {
		return nil, err
	}
	return chunksToBlocks(chunks), nil
}

func (p *EntityRelationProcessor) PostProcessIndex(ctx context.Context, recordID int64) error {
	start := time.Now()
	if p.Logger != nil {
		p.Logger.Info("entity-relation post-process start", "record_id", recordID)
	}
	rec, err := p.InputStore.GetInputRecord(ctx, recordID)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return fmt.Errorf("(APID_26060607) load kb.inputs record %d: %w", recordID, err)
	}

	entitiesExist, err := p.Store.EntitiesExist(ctx, recordID)
	if err != nil {
		return fmt.Errorf("(APID_26060608) check entities exist for record %d: %w", recordID, err)
	}
	relationsExist, err := p.Store.RelationsExist(ctx, recordID)
	if err != nil {
		return fmt.Errorf("(APID_26060609) check relations exist for record %d: %w", recordID, err)
	}
	if !entitiesExist && !relationsExist {
		if p.Logger != nil {
			p.Logger.Info("entity-relation post-process skipped: no artifacts",
				"record_id", recordID,
				"ms_used", time.Since(start).Milliseconds(),
			)
		}
		return nil
	}

	chunkStart := time.Now()
	chunks, chunkErr := p.loadRecordChunks(rec, recordID)
	if chunkErr != nil {
		p.Logger.Warn("post-process entity relation: load chunks failed; indexing without chunk overlap",
			"record_id", recordID, "error", chunkErr)
	} else if p.Logger != nil {
		p.Logger.Info("entity-relation post-process chunks loaded",
			"record_id", recordID,
			"chunks", len(chunks),
			"ms_used", time.Since(chunkStart).Milliseconds(),
		)
	}

	entityReindexStart := time.Now()
	if reindexErr := ReindexEntitySearchForRecord(ctx, recordID, p.Logger); reindexErr != nil {
		p.Logger.Warn("reindex entity search registry failed", "record_id", recordID, "error", reindexErr)
	} else if p.Logger != nil {
		p.Logger.Info("entity-relation post-process entity reindex finished",
			"record_id", recordID,
			"ms_used", time.Since(entityReindexStart).Milliseconds(),
		)
	}
	relationReindexStart := time.Now()
	if reindexErr := ReindexRelationSearchForRecord(ctx, recordID, p.Logger); reindexErr != nil {
		p.Logger.Warn("reindex relation search registry failed", "record_id", recordID, "error", reindexErr)
	} else if p.Logger != nil {
		p.Logger.Info("entity-relation post-process relation reindex finished",
			"record_id", recordID,
			"ms_used", time.Since(relationReindexStart).Milliseconds(),
		)
	}
	if semClusterErr := semClusterEntities(ctx, ApiTypes.ProjectDBHandle, recordID, p.Logger); semClusterErr != nil {
		p.Logger.Warn("semantic clustering failed (non-fatal)", "record_id", recordID, "error", semClusterErr)
	}
	entityIndexStart := time.Now()
	IndexEntitiesForRecord(ctx, recordID, chunks, p.Logger)
	IndexEntityNamesForRecord(ctx, recordID, p.Logger)
	// Entity -> object-node linking (ADR 2026070101 Phase 3 Amendment / Phase
	// 4): match-only against existing kb.object_nodes for this record's
	// entities. Confident matches persist as kb.artifact_objects rows, which
	// the object-connection indexing call right below turns into the same
	// belong_to edges metrics/provisions/inventory items already produce.
	// Non-fatal: this must not block the rest of entity indexing.
	if entityObjectErr := ReconcileEntityObjectsForRecord(ctx,
		EntityObjectSQLStore{DB: ApiTypes.ProjectDBHandle},
		ArtifactObjectSQLStore{DB: ApiTypes.ProjectDBHandle},
		ObjectReconciler{Store: ObjectNodeSQLStore{DB: ApiTypes.ProjectDBHandle}, Options: ObjectReconcileOptionsFromEnv()},
		recordID, p.Logger,
	); entityObjectErr != nil && p.Logger != nil {
		p.Logger.Warn("entity object-link reconciliation failed (non-fatal)", "record_id", recordID, "error", entityObjectErr)
	}
	entityObjectEdges := indexArtifactObjectConnections(ctx, ApiTypes.ProjectDBHandle, recordID, entityObjectConnectionConfig, p.Logger)
	// Category membership edges: entities carry `categories` keys (like metrics/inventory),
	// so resolve them via kb.artifact_categories and write belong_to / category_name edges.
	entityCategoryConns := indexEntityCategoryMembership(ctx, ApiTypes.ProjectDBHandle, recordID, p.ModelName, p.PromptRef, p.Logger)
	// Line-overlap artifact edges: entity <- {metric, provision, inventory_item, topic,
	// semantic_projection} that share source lines. Reviewers traverse these; anchor rows are
	// already registered from Phase B.
	entitySharedEdges := writeSharedArtifactEdges(ctx, ApiTypes.ProjectDBHandle, recordID, searchArtifactEntity,
		[]string{searchArtifactMetric, searchArtifactProvision, searchArtifactInventoryItem, searchArtifactTopic, searchArtifactSemanticProjection},
		entityIndexConfig.InstanceSource, p.Logger)
	if p.Logger != nil {
		p.Logger.Info("entity-relation post-process entity indexing finished",
			"record_id", recordID,
			"category_connections", entityCategoryConns,
			"object_edges", entityObjectEdges,
			"shared_artifact_edges", entitySharedEdges,
			"ms_used", time.Since(entityIndexStart).Milliseconds(),
		)
	}
	relationIndexStart := time.Now()
	IndexRelationsForRecord(ctx, recordID, chunks, p.Logger)
	// Canonical relation store (ADR 2026061401): materialize subject->object and
	// predicate-of edges into kb.artifact_connections. Relation categories are written
	// separately as category_name edges.
	IndexRelationGraphForRecord(ctx, recordID, p.Logger)
	if p.Logger != nil {
		p.Logger.Info("entity-relation post-process relation indexing finished",
			"record_id", recordID,
			"ms_used", time.Since(relationIndexStart).Milliseconds(),
		)
		p.Logger.Info("entity-relation post-process finished",
			"record_id", recordID,
			"entities_exist", entitiesExist,
			"relations_exist", relationsExist,
			"total_ms", time.Since(start).Milliseconds(),
		)
	}
	if refreshErr := refreshEntityArtifactFile(ctx, ApiTypes.ProjectDBHandle, p.ArtifactDir, recordID, rec); refreshErr != nil {
		p.Logger.Warn("refresh entity artifact failed", "record_id", recordID, "error", refreshErr)
	}
	if refreshErr := refreshRelationArtifactFile(ctx, ApiTypes.ProjectDBHandle, p.ArtifactDir, recordID, rec); refreshErr != nil {
		p.Logger.Warn("refresh relation artifact failed", "record_id", recordID, "error", refreshErr)
	}
	return nil
}

func (p *EntityRelationProcessor) loadRecordChunks(rec DocMetadataInputRecord, recordID int64) ([]Block, error) {
	return loadFixedSizeChunkBlocks(p.ArtifactDir, rec, recordID)
}

func loadFixedSizeChunkBlocks(artifactDir string, rec DocMetadataInputRecord, recordID int64) ([]Block, error) {
	lineFilePath, err := ResolveInputFilePath(LineFileGeneratedEvent{RecordID: recordID}, rec.ResultFilename, rec.ParserName, rec.StagingFilename)
	if err != nil {
		return nil, fmt.Errorf("resolve line file: %w", err)
	}
	body, err := os.ReadFile(lineFilePath)
	if err != nil {
		return nil, fmt.Errorf("read line file: %w", err)
	}
	lines, err := ParseInputLinesIncludingTOC(body)
	if err != nil {
		return nil, fmt.Errorf("parse line file: %w", err)
	}
	artifactDir = strings.TrimSpace(artifactDir)
	if artifactDir == "" {
		artifactDir = strings.TrimSpace(os.Getenv("ARTIFACT_DIR"))
	}
	artifactBase := buildChunkArtifactBaseName(rec.StagingFilename, rec.ParserName)
	chunks, err := loadChunksFromArtifactFile(artifactDir, recordID, artifactBase+".chunks", lines)
	if err != nil {
		return nil, fmt.Errorf("load chunks: %w", err)
	}
	return chunksToBlocks(chunks), nil
}

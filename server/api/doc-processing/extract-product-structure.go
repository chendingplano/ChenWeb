package docprocessing

import (
	"context"
	"time"

	"github.com/chendingplano/deepdoc/server/api/ontology/assertions"
	"github.com/chendingplano/shared/go/api/ApiTypes"
)

// ProductStructureProcessor is a routed post-processing processor. Relation
// extraction and entity-object reconciliation produce its governed inputs, so
// it intentionally has no per-chunk LLM pass of its own.
type ProductStructureProcessor struct{}

func NewProductStructureProcessor() *ProductStructureProcessor                 { return &ProductStructureProcessor{} }
func (p *ProductStructureProcessor) Name() string                              { return "extract_product_structure" }
func (p *ProductStructureProcessor) HandleEvent(context.Context, []byte) error { return nil }

// PostProcessDependsOn declares that structural relation harvesting must wait
// for entity-object reconciliation (run inside EntityRelationProcessor's own
// Phase C step) to finish, since it reads the kb.artifact_objects rows that
// step writes.
func (p *ProductStructureProcessor) PostProcessDependsOn() []string {
	return []string{"extract_entity_relation"}
}

func (p *ProductStructureProcessor) PostProcessIndex(ctx context.Context, recordID int64) error {
	if ApiTypes.ProjectDBHandle == nil {
		return nil
	}
	started := time.Now()
	err := HarvestProductStructureFromRelations(ctx, ApiTypes.ProjectDBHandle, recordID, assertions.DecisionCandidateStore{DB: ApiTypes.ProjectDBHandle})
	recordProcessorStep(ctx, "2_harvest_structure", started, err, nil)
	return err
}

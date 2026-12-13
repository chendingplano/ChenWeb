import test from 'node:test';
import assert from 'node:assert/strict';

import {
	retainUnchangedData,
	buildStageDefs,
	computeStages,
	manualUnfinishedPreStage,
	activeProcessorStages,
	isActiveRecord,
	isMappingTriageFailure,
	MANDATORY_PROCESSOR_IDS,
	MANDATORY_DISPLAY_STAGES,
	buildManualLaunchOperations,
	visibleStages,
	enforceEntityBeforeRelation,
	entityExtractionSucceeded,
	processorSelectionForPackage,
	recordConfiguredProcessors,
	failedProcessorIdsFromStatus,
	buildManualLaunchPayload,
	defaultRestartProcessorSelection,
	createLaunchedRun,
	reconcileLaunchedRun,
	type StatusEntry
} from './doc-processor-dashboard-state';

test('package selection keeps every processor visible and checks package members', () => {
	const selectable = ['static_analyzer', 'chunking', 'extract_metrics', 'extract_products'];
	const selected = processorSelectionForPackage('Minimal', {
		Default: ['extract_metrics'],
		Minimal: ['extract_products']
	}, selectable);

	assert.deepEqual(selected, {
		static_analyzer: true,
		chunking: true,
		extract_metrics: false,
		extract_products: true
	});
});

test('missing package configuration preserves the existing all-selected behavior', () => {
	assert.deepEqual(
		processorSelectionForPackage('Default', {}, ['static_analyzer', 'extract_metrics']),
		{ static_analyzer: true, extract_metrics: true }
	);
});

test('Default package launch still sends the explicitly checked processors', () => {
	assert.deepEqual(buildManualLaunchPayload(42, 'Default', ['extract_metrics'], false, false), {
		record_id: '42',
		force: false,
		force_clear: false,
		operation: ['extract_metrics']
	});
});

test('named package launch sends explicit processor operations', () => {
	assert.deepEqual(buildManualLaunchPayload(42, 'Minimal', ['extract_products'], false, false), {
		record_id: '42',
		force: false,
		force_clear: false,
		operation: ['extract_products']
	});
});

test('restart selects the processors requested by the original run', () => {
	const selectable = [...MANDATORY_PROCESSOR_IDS, 'extract_metrics', 'extract_products', 'extract_provisions'];
	const selected = defaultRestartProcessorSelection({
		doc_processing_plan: { plan_facts: { RequestedProcessors: ['extract_metrics', 'extract_products'] } }
	}, selectable);

	assert.deepEqual(selected, {
		static_analyzer: true,
		chunking: true,
		extract_doc_metadata: true,
		extract_metrics: true,
		extract_products: true,
		extract_provisions: false
	});
});

function makeRecord(status: StatusEntry[]) {
	return { status };
}

test('only blocking is locked in the processor selection UI', () => {
	assert.deepEqual(MANDATORY_DISPLAY_STAGES.map((stage) => stage.id), ['blocking']);
	for (const processorID of ['static_analyzer', 'chunking', 'extract_doc_metadata']) {
		assert.equal(MANDATORY_PROCESSOR_IDS.includes(processorID), true);
	}
});

test('manual launch operations preserve explicit selection when scene blocks is unchecked', () => {
	const selectable = [
		...MANDATORY_PROCESSOR_IDS,
		'extract_metrics',
		'extract_provisions',
		'extract_semantic_projections',
		'extract_entity',
		'extract_relation',
		'generate_topics',
		'generate_summaries',
		'generate_scene_blocks',
		'extract_inventory_items'
	];
	const checked = Object.fromEntries(selectable.map((id) => [id, id !== 'generate_scene_blocks']));

	const operations = buildManualLaunchOperations(selectable, checked, true);

	assert.equal(operations.includes('generate_scene_blocks'), false);
	assert.deepEqual(operations, selectable.filter((id) => id !== 'generate_scene_blocks'));
});

// buildStageDefs is the sole source of stage metadata: a hard-coded entry for the
// small set of pipeline pre-stages/mandatory processors (plus generate_scene_blocks,
// whose success status the backend currently writes under a different operation
// name — see generate-scene-blocks-processor.go), and a generic entry (derived
// label, operations == [id]) for anything else. This is what fixes the "Processors
// to run" checklist not reflecting new entries in config.toml's required_processors:
// there is no longer a static catalog that can silently drop an unrecognized id.
test('buildStageDefs generates a usable stage def for any processor id not hard-coded', () => {
	const defs = buildStageDefs(['extract_metric_definitions']);
	const def = defs.find((d) => d.id === 'extract_metric_definitions');

	assert.ok(def, 'expected a generated stage def for an id outside the known set');
	assert.equal(def?.label, 'Extract Metric Definitions');
	assert.deepEqual(def?.operations, ['extract_metric_definitions']);
});

test('computeStages reports status for a dynamically configured processor id', () => {
	const record = makeRecord([{ operation: 'extract_metric_definitions', proc_status: 'success' }]);
	const stages = computeStages(record, ['extract_metric_definitions']);
	const stage = stages.find((s) => s.id === 'extract_metric_definitions');

	assert.ok(stage);
	assert.equal(stage?.status, 'success');
});

test('scene blocks stage treats extract_scene_blocks success as finished', () => {
	const record = makeRecord([
		{ operation: 'static_analyzer', proc_status: 'success' },
		{ operation: 'chunking', proc_status: 'success' },
		{ operation: 'extract_doc_metadata', proc_status: 'success' },
		{ operation: 'extract_metrics', proc_status: 'success' },
		{ operation: 'extract_provisions', proc_status: 'success' },
		{ operation: 'generate_summaries', proc_status: 'success' },
		{ operation: 'generate_topics', proc_status: 'success' },
		{ operation: 'extract_scene_blocks', proc_status: 'success' },
		{ operation: 'extract_products', proc_status: 'success' }
	]);

	const configuredIds = [...MANDATORY_PROCESSOR_IDS, 'extract_metrics', 'extract_provisions',
		'generate_summaries', 'generate_topics', 'generate_scene_blocks', 'extract_products'];
	const stages = computeStages(record, configuredIds);
	const sceneBlocks = stages.find((stage) => stage.id === 'generate_scene_blocks');

	assert.ok(sceneBlocks);
	assert.equal(sceneBlocks.status, 'success');
	assert.equal(isActiveRecord(record, configuredIds), false);
});

test('record is finished when extract_products is not in expected set and all others are done', () => {
	const record = makeRecord([
		{ operation: 'static_analyzer', proc_status: 'success' },
		{ operation: 'chunking', proc_status: 'success' },
		{ operation: 'extract_doc_metadata', proc_status: 'success' },
		{ operation: 'extract_metrics', proc_status: 'success' },
		{ operation: 'extract_provisions', proc_status: 'success' },
		{ operation: 'generate_summaries', proc_status: 'success' },
		{ operation: 'generate_topics', proc_status: 'success' },
		{ operation: 'extract_scene_blocks', proc_status: 'success' }
		// extract_products intentionally absent — not configured
	]);

	const expected = [...MANDATORY_PROCESSOR_IDS, 'extract_metrics', 'extract_provisions',
		'generate_summaries', 'generate_topics', 'generate_scene_blocks'];
	assert.equal(isActiveRecord(record, expected), false, 'should be finished without extract_products');
});

test('record is still active when a processor is missing', () => {
	const record = makeRecord([
		{ operation: 'static_analyzer', proc_status: 'success' },
		// chunking missing
		{ operation: 'extract_doc_metadata', proc_status: 'success' }
	]);

	assert.equal(isActiveRecord(record, ['static_analyzer', 'chunking', 'extract_doc_metadata']), true, 'missing chunking keeps record active');
});

test('semantic projections stage recognizes legacy hyphenated in-progress status and progress', () => {
	const record = makeRecord([
		{ operation: 'extract-semantic-projections', proc_status: 'running', progress: '42% (pass 1: 8/19)' }
	]);

	const stages = computeStages(record, ['extract_semantic_projections']);
	const semanticProjection = stages.find((stage) => stage.id === 'extract_semantic_projections');

	assert.ok(semanticProjection);
	assert.equal(semanticProjection.status, 'in-progress');
	assert.equal(semanticProjection.entry?.progress, '42% (pass 1: 8/19)');
});

test('chunking stage recognizes topic chunking and fix-size chunking as in-progress', () => {
	for (const docProcessorName of ['topic_chunking', 'fix_size_chunking']) {
		const record = makeRecord([
			{ operation: 'doc_processing', proc_status: 'running', doc_processor_name: docProcessorName }
		]);

		const stages = computeStages(record);
		const chunking = stages.find((stage) => stage.id === 'chunking');

		assert.ok(chunking, 'chunking stage missing');
		assert.equal(chunking.status, 'in-progress');
		assert.equal(chunking.entry?.doc_processor_name, docProcessorName);
	}
});

test('visible stages hide processors that are not enabled in config', () => {
	// extract_products / extract_structured_knowledge are computed (e.g. because an
	// older record's status still references them) but not in the current required
	// list, so visibleStages must still hide them.
	const configuredIds = [
		'extract_metrics', 'extract_provisions', 'generate_summaries', 'generate_topics',
		'extract_semantic_projections', 'extract_entity', 'extract_relation',
		'extract_products', 'extract_structured_knowledge'
	];
	const requiredIds = [
		'extract_metrics', 'extract_provisions', 'generate_summaries', 'generate_topics',
		'extract_semantic_projections', 'extract_entity', 'extract_relation'
	];
	const stages = visibleStages(computeStages(makeRecord([]), configuredIds), requiredIds);

	const stageIds = stages.map((stage) => stage.id);

	assert.equal(stageIds.includes('extract_products'), false);
	assert.equal(stageIds.includes('extract_structured_knowledge'), false);
	assert.equal(stageIds.includes('extract_semantic_projections'), true);
	assert.equal(stageIds.includes('generate_summaries'), true);
	assert.equal(stageIds.includes('extract_doc_metadata'), true);
	assert.equal(stageIds.includes('extract_entity'), true);
	assert.equal(stageIds.includes('extract_relation'), true);
});

// extract_entity / extract_relation are fully config-driven (no hard-coded alias
// table) since EntityProcessor/RelationProcessor always write status under their
// own canonical op name today (entity-relation-split.go). The legacy combined
// "extract_entity_relation" op was only ever written by the pre-split processor,
// so records created before that split display as pending for these two stages
// rather than in-progress/success — an accepted, intentional gap.
test('legacy combined entity/relation op is no longer recognized (pre-split records only)', () => {
	const record = makeRecord([
		{ operation: 'extract-entity-relation', proc_status: 'running', progress: '67% (8/12)' }
	]);

	const stages = computeStages(record, ['extract_entity', 'extract_relation']);
	for (const id of ['extract_entity', 'extract_relation']) {
		const stage = stages.find((s) => s.id === id);
		assert.ok(stage, `${id} stage missing`);
		assert.equal(stage.status, 'pending');
	}
});

test('extract_entity stage recognizes its own doc_processing entry', () => {
	const record = makeRecord([
		{ operation: 'doc_processing', proc_status: 'running', doc_processor_name: 'extract_entity' }
	]);

	const stages = computeStages(record, ['extract_entity']);
	const entity = stages.find((stage) => stage.id === 'extract_entity');

	assert.ok(entity);
	assert.equal(entity.status, 'in-progress');
	assert.equal(entity.entry?.doc_processor_name, 'extract_entity');
});

test('live doc_processing entry overrides stale stage success for the running processor', () => {
	const record = makeRecord([
		{ operation: 'extract_inventory_items', proc_status: 'success' },
		{ operation: 'doc_processing', proc_status: 'running', doc_processor_name: 'extract_inventory_items' }
	]);

	const stages = computeStages(record, ['extract_inventory_items']);
	const inventoryItems = stages.find((stage) => stage.id === 'extract_inventory_items');

	assert.ok(inventoryItems);
	assert.equal(inventoryItems.status, 'in-progress');
	assert.equal(inventoryItems.entry?.doc_processor_name, 'extract_inventory_items');
});

test('enforceEntityBeforeRelation forces extract_entity when relation chosen and entity not done', () => {
	const out = enforceEntityBeforeRelation(['extract_relation'], false);
	assert.deepEqual(out, ['extract_relation', 'extract_entity']);
});

test('enforceEntityBeforeRelation is a no-op when extract_entity already succeeded', () => {
	const out = enforceEntityBeforeRelation(['extract_relation'], true);
	assert.deepEqual(out, ['extract_relation']);
});

test('enforceEntityBeforeRelation is a no-op when extract_entity already chosen', () => {
	const out = enforceEntityBeforeRelation(['extract_relation', 'extract_entity'], false);
	assert.deepEqual(out, ['extract_relation', 'extract_entity']);
});

test('enforceEntityBeforeRelation is a no-op when relation not chosen', () => {
	const out = enforceEntityBeforeRelation(['extract_metrics'], false);
	assert.deepEqual(out, ['extract_metrics']);
});

test('entityExtractionSucceeded reads the record status', () => {
	assert.equal(
		entityExtractionSucceeded(makeRecord([{ operation: 'extract_entity', proc_status: 'success' }])),
		true
	);
	assert.equal(
		entityExtractionSucceeded(makeRecord([{ operation: 'extract_entity', proc_status: 'running' }])),
		false
	);
	assert.equal(entityExtractionSucceeded(makeRecord([])), false);
});

test('isMappingTriageFailure recognizes the known extract_metrics mapping-backlog error', () => {
	assert.equal(
		isMappingTriageFailure({
			operation: 'extract_metrics',
			proc_status: 'failed',
			error: 'extract_metrics: 3 metric(s) blocked on ungoverned value_range_type vocabulary awaiting review'
		}),
		true
	);
});

test('isMappingTriageFailure recognizes the mapping-backlog error from extract_metrics_simple', () => {
	assert.equal(
		isMappingTriageFailure({
			operation: 'extract_metrics_simple',
			proc_status: 'failed',
			error: 'extract_metrics: 3 metric(s) blocked on ungoverned value_range_type vocabulary awaiting review'
		}),
		true
	);
});

test('isMappingTriageFailure is false for a different extract_metrics failure', () => {
	assert.equal(
		isMappingTriageFailure({
			operation: 'extract_metrics',
			proc_status: 'failed',
			error: 'LLM service unavailable'
		}),
		false
	);
});

test('isMappingTriageFailure is false for a different processor with the same-shaped error', () => {
	assert.equal(
		isMappingTriageFailure({
			operation: 'associate_semantics',
			proc_status: 'failed',
			error: 'blocked on ungoverned value_range_type vocabulary awaiting review'
		}),
		false
	);
});

test('isMappingTriageFailure is false when there is no error text', () => {
	assert.equal(isMappingTriageFailure({ operation: 'extract_metrics', proc_status: 'failed' }), false);
});

test('refresh retains unchanged data and replaces changed data', () => {
	const current = [{ id: 1, status: [{ progress: '25%' }] }];
	assert.equal(retainUnchangedData(current, [{ id: 1, status: [{ progress: '25%' }] }]), current);
	const changed = [{ id: 1, status: [{ progress: '50%' }] }];
	assert.equal(retainUnchangedData(current, changed), changed);
});

test('recordConfiguredProcessors reads the pipeline snapshot from the doc_processing entry', () => {
	const record = {
		status: [
			{ operation: 'doc_processing', processor_pipeline_spec: { Processors: ['extract_metrics', 'extract_provisions'] } }
		] as StatusEntry[]
	};
	assert.deepEqual(recordConfiguredProcessors(record), ['extract_metrics', 'extract_provisions']);
});

test('legacy empty pipeline uses the processors requested in the saved plan', () => {
	const requested = ['extract_metrics_simple', 'extract_products', 'extract_provisions', 'extract_references', 'extract_doc_metadata'];
	const record = { status: [{ operation: 'doc_processing', processor_pipeline_spec: { Processors: [] }, processor_plan_facts: { RequestedProcessors: requested } }] };
	assert.deepEqual(recordConfiguredProcessors(record), requested);
});

test('active processor confirmation identifies selected active steps only', () => {
	const record = makeRecord([
		{ operation: 'extract_products', proc_status: 'active' },
		{ operation: 'extract_provisions', proc_status: 'active', progress: '66%' },
		{ operation: 'extract_references', proc_status: 'active' },
		{ operation: 'extract_metrics_simple', proc_status: 'success' }
	]);
	assert.deepEqual(activeProcessorStages(record, ['extract_products', 'extract_provisions', 'extract_metrics_simple']).map((s) => s.id), ['extract_products', 'extract_provisions']);
	assert.deepEqual(activeProcessorStages(record, ['extract_products', 'extract_provisions', 'extract_references']).map((s) => s.id), ['extract_products', 'extract_provisions', 'extract_references']);
});

test('recordConfiguredProcessors returns null for records without a doc_processing snapshot', () => {
	assert.equal(recordConfiguredProcessors({ status: [{ operation: 'extract_metrics', proc_status: 'failed' }] }), null);
	assert.equal(recordConfiguredProcessors({}), null);
});

test('failedProcessorIdsFromStatus returns failed catalog processors from the status entries', () => {
	const record = {
		status: [
			{ operation: 'extract_metrics', proc_status: 'failed' },
			{ operation: 'extract_summaries', proc_status: 'success' },
			{ operation: 'parse_file', proc_status: 'failed' }
		] as StatusEntry[]
	};
	assert.deepEqual(failedProcessorIdsFromStatus(record, ['extract_metrics', 'extract_summaries']), ['extract_metrics']);
});


test('unfinished launch resumes an active parser before later stages', () => {
	const record = { type: 'pdf', doc_origin: 'local', status: [{ operation: 'parsed', proc_status: 'active' }] };
	assert.equal(manualUnfinishedPreStage(record, 'unfinished'), 'parsing');
});

test('unfinished launch skips completed parsing and resumes conversion', () => {
	const record = { type: 'pdf', doc_origin: 'local', status: [{ operation: 'parsed', proc_status: 'success' }] };
	assert.equal(manualUnfinishedPreStage(record, 'unfinished'), 'converting');
});

test('unfinished launch does not parse remote or failed records', () => {
	assert.equal(manualUnfinishedPreStage({type: 'pdf', doc_origin: 'remote', status: []}, 'unfinished'), null);
	assert.equal(manualUnfinishedPreStage({type: 'pdf', status: [{operation: 'parsed', proc_status: 'failed'}]}, 'unfinished'), null);
});

test('createLaunchedRun and reconcileLaunchedRun track queued -> running -> failed with error', () => {
	const initial = makeRecord([
		{
			operation: 'analyze_images',
			proc_status: 'failed',
			start_time: '2026-12-07T16:20:00Z',
			error: 'old error'
		}
	]);
	let run = createLaunchedRun(874, 'Test Doc', initial, ['analyze_images'], ['analyze_images'], 1000);
	assert.equal(run.status, 'queued');
	assert.equal(run.error, '');

	// Before the new run updates the record, stale failure must not prematurely mark it failed.
	run = reconcileLaunchedRun(run, initial, ['analyze_images']);
	assert.equal(run.status, 'queued');

	// While running:
	const runningRec = makeRecord([
		{
			operation: 'analyze_images',
			proc_status: 'active',
			start_time: '2026-12-07T16:25:00Z',
			progress: '1/4'
		}
	]);
	run = reconcileLaunchedRun(run, runningRec, ['analyze_images']);
	assert.equal(run.status, 'running');
	assert.equal(run.stages[0].progress, '1/4');

	// When the new run fails with a new timestamp/error:
	const failedRec = makeRecord([
		{
			operation: 'analyze_images',
			proc_status: 'failed',
			start_time: '2026-12-07T16:25:00Z',
			error: 'invalid ANALYZE_IMAGES_TIMEOUT "180": must be positive duration (MID-20261207-24)'
		}
	]);
	run = reconcileLaunchedRun(run, failedRec, ['analyze_images']);
	assert.equal(run.status, 'failed');
	assert.match(run.error, /ANALYZE_IMAGES_TIMEOUT/);
});

test('reconcileLaunchedRun marks run as succeeded when all launched stages complete', () => {
	const initial = makeRecord([]);
	let run = createLaunchedRun(101, 'Doc 101', initial, ['analyze_images'], ['analyze_images'], 1000);
	const doneRec = makeRecord([
		{
			operation: 'analyze_images',
			proc_status: 'success',
			start_time: '2026-12-07T16:26:00Z',
			progress: '2/2'
		}
	]);
	run = reconcileLaunchedRun(run, doneRec, ['analyze_images']);
	assert.equal(run.status, 'success');
	assert.equal(run.error, '');
});

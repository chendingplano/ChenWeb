import { m } from '$lib/paraglide/messages.js';
import {
	MOCK_CATEGORY_SUMMARIES,
	MOCK_SUMMARY_GRAPH_NODES,
	MOCK_SUMMARY_TREE_RECORDS
} from '$lib/components/home3/summary-mock-data';
import type {
	SummaryCategoryNode,
	SummaryRecordCard,
	SummaryTreeRecord
} from '$lib/components/home3/summary-types';
import type { TableContextWindow } from '$lib/components/home3/metric-table-context';

const BASE = '/api/v1/kb';

export type ParseState = 'all' | 'pending' | 'parsing' | 'parsed_success' | 'parsed_failed';

export type KbInputOrigin = 'local' | 'remote';

export type KbInputRecord = {
	gold_metric_runs?: Array<{ skill_version: string; model_name: string; run_id: string }>;
	id: number;
	name?: string;
	parser_name?: string;
	type: string;
	user_id?: string;
	home_knowledge_store_id?: number;
	/** Every store the document belongs to, home store included. */
	knowledge_store_ids?: number[];
	title?: string;
	doc_no?: string;
	doc_origin?: KbInputOrigin;
	processing_mode?: string;
	source?: string;
	file_name?: string;
	backup_filename?: string;
	result_filename?: string;
	publish_date?: string;
	authors?: string;
	owner?: number;
	status: Array<{
		operation?: string;
		doc_processor_name?: string;
		'doc-processor-name'?: string;
		time?: string;
		start_time?: string;
		status?: string;
		proc_status?: string;
		'proc-status'?: string;
		/** Set on a duplicated image: the record it was duplicated from. */
		dup_rcd_id?: number;
		error?: string;
		progress?: string;
	}>;
	doc_processing_plan?: {
		plan_facts?: {
			RequestedProcessors?: string[];
			requested_processors?: string[];
		};
	};
	create_time: string;
	modify_time: string;
	public_info?: unknown;
	private_info?: unknown;
	doc_metadata?: unknown;
	notes?: string;
	error_msg?: string;
};

export type ListKbInputsParams = {
	docType: string;
	parseState: ParseState;
	fileName: string;
	startTime: string;
	endTime: string;
	page: number;
	pageSize: number;
	knowledgeStoreId?: number | null;
	recordId?: string;
	name?: string;
	title?: string;
	docNo?: string;
	parserName?: string;
	operation?: string;
	procStatus?: string;
	showFailed?: boolean;
	failedProcessorsOnly?: boolean;
	noDocProcessors?: boolean;
	pipelineFilter?: string;
	excludeDocType?: string;
	modifyStartTime?: string;
	modifyEndTime?: string;
	idLike?: string;
	// userIds are the users whose display name matched the User filter; set
	// userFilter when the filter is active, even if no user matched.
	userFilter?: boolean;
	userIds?: string[];
	statusLike?: string;
	docOrigin?: string;
	processingMode?: string;
	orderBy?: string;
	orderDir?: 'asc' | 'desc';
	// Keep only inputs that have gold benchmark rows, optionally for one skill
	// version and/or model. goldKind picks the gold set; omitted means metrics.
	hasGoldMetrics?: boolean;
	goldKind?: GoldKind;
	goldBenchmarkEntries?: boolean;
	goldSkillVersion?: string;
	goldModelName?: string;
};

export type ListKbInputsResponse = {
	status: boolean;
	results: KbInputRecord[];
	page: number;
	page_size: number;
	total: number;
};

function buildQuery(params: ListKbInputsParams): string {
	const query = new URLSearchParams();
	query.set('doc_type', params.docType);
	query.set('parse_state', params.parseState);
	if (params.knowledgeStoreId != null) query.set('knowledge_store_id', String(params.knowledgeStoreId));
	if (params.recordId?.trim()) query.set('record_id', params.recordId.trim());
	if (params.name?.trim()) query.set('name', params.name.trim());
	if (params.title?.trim()) query.set('title', params.title.trim());
	if (params.docNo?.trim()) query.set('doc_no', params.docNo.trim());
	if (params.fileName.trim()) query.set('file_name', params.fileName.trim());
	if (params.parserName?.trim()) query.set('parser_name', params.parserName.trim());
	if (params.operation?.trim()) query.set('operation', params.operation.trim());
	if (params.procStatus?.trim()) query.set('proc_status', params.procStatus.trim());
	if (params.showFailed) query.set('show_failed', 'true');
	if (params.failedProcessorsOnly) query.set('failed_processors_only', 'true');
	if (params.noDocProcessors) query.set('no_doc_processors', 'true');
	if (params.pipelineFilter?.trim()) query.set('pipeline_filter', params.pipelineFilter.trim());
	if (params.excludeDocType?.trim()) query.set('exclude_doc_type', params.excludeDocType.trim());
	if (params.startTime.trim()) query.set('start_time', params.startTime.trim());
	if (params.endTime.trim()) query.set('end_time', params.endTime.trim());
	if (params.modifyStartTime?.trim()) query.set('modify_start_time', params.modifyStartTime.trim());
	if (params.modifyEndTime?.trim()) query.set('modify_end_time', params.modifyEndTime.trim());
	if (params.idLike?.trim()) query.set('id_like', params.idLike.trim());
	if (params.userFilter) {
		query.set('user_filter', 'true');
		query.set('user_ids', (params.userIds ?? []).join(','));
	}
	if (params.statusLike?.trim()) query.set('status_like', params.statusLike.trim());
	if (params.docOrigin?.trim()) query.set('doc_origin', params.docOrigin.trim());
	if (params.processingMode?.trim()) query.set('processing_mode', params.processingMode.trim());
	if (params.orderBy?.trim()) query.set('order_by', params.orderBy.trim());
	if (params.orderDir?.trim()) query.set('order_dir', params.orderDir.trim());
	if (params.hasGoldMetrics) query.set('has_gold_metrics', 'true');
	if (params.goldKind) query.set('gold_kind', params.goldKind);
	if (params.goldBenchmarkEntries) query.set('gold_benchmark_entries', 'true');
	if (params.goldSkillVersion?.trim()) query.set('gold_skill_version', params.goldSkillVersion.trim());
	if (params.goldModelName?.trim()) query.set('gold_model_name', params.goldModelName.trim());
	query.set('page', String(params.page));
	query.set('page_size', String(params.pageSize));
	return query.toString();
}

export type DocProcLogRecord = {
	id: number;
	call_reason: string;
	doc_proc_name: string;
	record_id?: number;
	proc_progress?: string;
	entry_type: string;
	create_time: string;
};

export type ListDocProcLogsResponse = {
	status: boolean;
	results: DocProcLogRecord[];
	page: number;
	page_size: number;
	total: number;
};

export async function listKbInputs(params: ListKbInputsParams): Promise<ListKbInputsResponse> {
	const response = await fetch(`${BASE}/inputs?${buildQuery(params)}`, {
		method: 'GET',
		credentials: 'same-origin'
	});
	if (!response.ok) {
		const payload = await response.json().catch(() => null);
		const msg =
			payload && typeof payload.error_msg === 'string'
				? payload.error_msg
				: `Failed to list kb inputs (${response.status})`;
		throw new Error(msg);
	}
	return response.json();
}

export async function listAllKbInputOrigins(
	params: Omit<ListKbInputsParams, 'page' | 'pageSize'>
): Promise<Array<Pick<KbInputRecord, 'id' | 'doc_origin'>>> {
	const pageSize = 500;
	const inputs: Array<Pick<KbInputRecord, 'id' | 'doc_origin'>> = [];
	let page = 1;
	let total = 0;
	do {
		const result = await listKbInputs({ ...params, page, pageSize });
		const records = result.results ?? [];
		if (records.length === 0) break;
		inputs.push(...records.map(({ id, doc_origin }) => ({ id, doc_origin })));
		total = result.total ?? 0;
		page++;
	} while (inputs.length < total);
	return inputs;
}

export async function listDocProcLogs(params: {
	docProcName?: string;
	recordId?: number;
	page?: number;
	pageSize?: number;
	orderBy?: string;
	orderDir?: 'asc' | 'desc';
}): Promise<ListDocProcLogsResponse> {
	const query = new URLSearchParams();
	if (params.docProcName?.trim()) query.set('doc_proc_name', params.docProcName.trim());
	if (params.recordId != null) query.set('record_id', String(params.recordId));
	query.set('page', String(params.page ?? 1));
	query.set('page_size', String(params.pageSize ?? 1));
	query.set('order_by', params.orderBy ?? 'create_time');
	query.set('order_dir', params.orderDir ?? 'desc');
	return fetchOrThrow<ListDocProcLogsResponse>(
		`${BASE}/doc-proc-logs?${query.toString()}`,
		'Failed to list doc proc logs'
	);
}

// ---------- kb.metrics / raw-lines / single input ----------

export type SourceLineSpan = { page_number: number; line_number: number } | string | number;


/** One resource of a metric frame: an agent, apparatus, reagent, … with its own specification. */
export interface KbMetricFrameResource {
	role: string;
	name: string;
	name_en?: string;
	spec?: { property: string; property_en?: string; value: string; unit?: string }[];
}

/** kb.metrics.frame (openspec change metric-frame). */
export interface KbMetricFrame {
	uses?: KbMetricFrameResource[];
	method?: { label: string; value: string; label_en?: string; value_en?: string }[];
	procedure?: { step?: string; stage?: string; stage_en?: string; after?: string; after_en?: string };
}
export type KbMetricRecord = {
	id: number;
	input_record_id: number;
	metric_id?: string | null;
	event_id?: string | null;
	input_filename?: string;
	metric_name?: string;
	metric_name_en?: string;
	source_line_spans?: SourceLineSpan[];
	metric_subject?: string;
	metric_subject_en?: string;
	metric_desc?: string;
	metric_desc_en?: string;
	metric_context?: string;
	metric_context_en?: string;
	metric_keywords?: string[];
	metric_keywords_en?: string[];
	search_document?: string | null;
	model_name?: string;
	location_type?: string;
	metric_unit?: string;
	metric_unit_en?: string;
	metric_value?: string;
	value_data_type?: string;
	value_range_type?: string;
	value_class?: string;
	value_class_en?: string;
	formula_or_definition?: string;
	threshold_or_target?: string;
	/** When, where, for whom or how the value holds (kb.metrics / testbed.metrics.condition). */
	condition?: string | null;
	/** English rendering of condition for non-English documents. */
	condition_en?: string | null;
	/** Resources the value uses, its method and its place in a procedure (kb.metrics.frame). */
	frame?: KbMetricFrame | null;
	measurement_frequency?: string;
	confidence?: number;
	is_explicit_metric?: boolean;
	document_title?: string;
	document_doc_no?: string;
	object_name?: string;
	table_name_or_section?: string;
	reasoning_tags?: string[];
	created_at?: string;
	keyword_concept_id?: string | null;
	metric_definition_term_id?: string | null;
	value_range_type_error?: string | null;
	source_table_rows?: { line: number; rows: string[]; row_hash?: Record<string, string> }[] | null;
	/** kb.metrics.provision_id (ADR 2026100603 DR2); null until linked. */
	provision_id?: number | null;
	table_context?: TableContextWindow[];
	/** Set on production drops or benchmark candidates (only with includeDropped). */
	dropped?: boolean;
	run_id?: string;
	skill_name?: string;
	skill_version?: string;
	drop_stage?: 'llm_tag' | 'statement_kind' | 'decision_model' | string;
	drop_reason?: string;
	drop_decision?: { choice?: string; probabilities?: Record<string, number>; error?: string; decision?: string; rule_id?: string; reason?: string } | null;
};

export type ListKbMetricsResponse = {
	status: boolean;
	results: KbMetricRecord[];
	total: number;
	run_id?: string;
};

export type KbReferenceMention = {
	id: number;
	ref_id: string;
	section?: string;
	source_line_spans?: string[];
	source_table_rows?: { line: number; rows: string[]; row_hash?: Record<string, string> }[] | null;
	evidence?: string;
	cited_raw?: string;
	target_type: string;
	target_subtype: string;
	target_title?: string;
	target_version?: string;
	target_content: string;
	normativity: string;
	list_kind?: string;
	list_mismatch?: string;
	r1_state?: string;
	r2_state?: string;
	target_input_id?: number | null;
	target_input_title?: string;
	target_locations?: { source_line_spans: unknown[]; source_table_rows?: { line: number; rows: string[]; row_hash?: Record<string, string> }[] | null }[];
	metric_state?: string;
	resource_title?: string;
	identity_key?: string;
	identifiers: string[];
	// Gold references only (testbed.ref_mentions).
	ref_form?: string;
	mechanism?: string;
	in_requirement?: boolean;
	internal?: boolean;
	confidence?: number;
};

// A candidate a gold reference run excluded or merged (testbed.ref_mentions_dropped).
export type KbDroppedReference = {
	id: number;
	candidate_id: string;
	decision: string;
	drop_reason: string;
	reason?: string;
	cited_raw?: string;
	source_line_spans: string[];
	ref_ids: string[];
};

export type KbReferenceDetails =
	| { kind: 'reference'; item: KbReferenceMention }
	| { kind: 'dropped'; item: KbDroppedReference };

export type GoldRun = { skill_version: string; model_name: string; run_id: string };

// Without goldRun: production references (kb.ref_mentions). With goldRun: that
// benchmark run's gold references plus its dropped candidates.
export async function listKbReferences(
	inputRecordId: number,
	goldRun?: GoldRun
): Promise<{ status: boolean; results: KbReferenceMention[]; dropped?: KbDroppedReference[] }> {
	const query = new URLSearchParams({ input_record_id: String(inputRecordId) });
	if (goldRun) {
		query.set('source', 'testbed');
		query.set('skill_version', goldRun.skill_version);
		query.set('model_name', goldRun.model_name);
		query.set('run_id', goldRun.run_id);
	}
	return fetchOrThrow(`${BASE}/references?${query}`, 'Failed to list references');
}

export type GetKbMetricResponse = {
	status: boolean;
	record: KbMetricRecord;
};

async function fetchOrThrow<T>(url: string, fallback: string): Promise<T> {
	const response = await fetch(url, { method: 'GET', credentials: 'same-origin', cache: 'no-store' });
	if (!response.ok) {
		const payload = await response.json().catch(() => null);
		const msg =
			payload && typeof payload.error_msg === 'string'
				? payload.error_msg
				: `${fallback} (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<T>;
}

// 'kb' reads kb.metrics; 'testbed' reads gold metrics (latest benchmark run in testbed.metrics).
export type KbMetricSource = 'kb' | 'testbed';

// Gold-metrics filters (source 'testbed' only). An empty skillVersion means the
// newest version; an empty modelName means any model. Omit runId to load the latest run.
export type GoldMetricFilters = { skillVersion?: string; modelName?: string; runId?: string };

export async function listKbMetrics(
	inputRecordId: number,
	source: KbMetricSource = 'kb',
	gold: GoldMetricFilters = {},
	opts: { includeDropped?: boolean } = {}
): Promise<ListKbMetricsResponse> {
	const params = new URLSearchParams({ input_record_id: String(inputRecordId) });
	if (source !== 'kb') params.set('source', source);
	if (opts.includeDropped) params.set('include_dropped', 'true');
	if (source === 'testbed') {
		if (gold.skillVersion) params.set('skill_version', gold.skillVersion);
		if (gold.modelName) params.set('model_name', gold.modelName);
		if (gold.runId) params.set('run_id', gold.runId);
	}
	return fetchOrThrow<ListKbMetricsResponse>(
		`${BASE}/metrics?${params.toString()}`,
		'Failed to list kb metrics'
	);
}

export type GoldMetricOption = {
	skill_version: string;
	model_name: string;
	record_count: number;
	run_count: number;
};

export type GoldMetricOptionsResponse = {
	status: boolean;
	// Newest first.
	skill_versions: string[];
	options: GoldMetricOption[];
};

// Which gold benchmark set a gold view reads: testbed.metrics or the
// other testbed benchmark tables.
export type GoldKind = 'metrics' | 'references' | 'summaries' | 'topics' | 'provisions' | 'products' | 'compliance';

export type GoldTopicRecord = {
	topic_id: string;
	topic_seq_no: number;
	topic_type: string;
	topic_keywords: string[];
	topic_keywords_en: string[];
	topic_label: string;
	topic_label_en: string;
	topic_desc: string;
	topic_desc_en: string;
	source_line_spans: string[];
};

export async function listGoldTopics(inputRecordId: number, runId: string) {
	const params = new URLSearchParams({ input_record_id: String(inputRecordId), run_id: runId });
	return fetchOrThrow<{ topics: GoldTopicRecord[] }>(`${BASE}/topics/gold?${params}`, m.tgv_failed());
}

export type ComplianceGoldLabel = 'governs' | 'topical' | 'unrelated' | 'ambiguous';
export type ComplianceGoldJudgement = {
	id: number; artifact_type: string; artifact_id: string; candidate_record: number;
	cosine: number | null; final_label: ComplianceGoldLabel; label_1: string; reason_1: string;
	label_2: string | null; reason_2: string; adjudicated: boolean; rationale: string; found_by: string;
	source_title: string; passage: string; source_line_spans: unknown; source_available: boolean;
};
export type ComplianceGoldActivity = {
	id: number; activity: string; object: string; line_start: number; line_end: number;
	document_level: boolean; agreement: string; rationale: string; queries: string[]; cited_docs: string[];
	judgements: ComplianceGoldJudgement[];
};
export type ComplianceGoldData = {
	run: { id: number; run_key: string; method: string; snapshot_id: number; rules_version: string;
		rules_file: string; rules_sha256: string; annotator_1: string; annotator_2: string | null;
		adjudicator: string | null; max_candidates: number; audit_notes: string; created_at: string;
		base_run_id: number | null; review_run_id: number | null };
	activities: ComplianceGoldActivity[];
};
export async function getGoldCompliance(inputRecordId: number, runId: string): Promise<ComplianceGoldData> {
	const params = new URLSearchParams({ input_record_id: String(inputRecordId), run_id: runId });
	const response = await fetchOrThrow<{ status: boolean; data: ComplianceGoldData }>(
		`${BASE}/compliance/gold?${params}`, m.cgv_load_failed()
	);
	return response.data;
}

// Skill versions and models present in a gold set, for the gold views' filters.
export async function listGoldOptions(kind: GoldKind): Promise<GoldMetricOptionsResponse> {
	return fetchOrThrow<GoldMetricOptionsResponse>(
		`${BASE}/${kind}/gold-options`,
		kind === 'topics' ? m.tgv_failed() : kind === 'metrics'
			? 'Failed to list gold metric options'
			: kind === 'references'
				? 'Failed to list gold reference options'
				: kind === 'provisions'
					? 'Failed to list gold provision options'
					: kind === 'products'
						? 'Failed to list gold product options'
						: kind === 'compliance'
							? m.cgv_load_failed()
							: 'Failed to list gold summary options'
	);
}

export type GoldSummaryRecord = {
	id: number;
	skill_name: string;
	skill_version: string;
	model_name: string;
	run_id: string;
	input_record_id: number;
	summary_id: string;
	summary_level: number;
	summary_seq_no: number;
	source_line_spans: unknown;
	overlap_lines: unknown;
	regular_lines: unknown;
	summary_text: string;
	summary_text_en: string;
	language: string;
	keywords: unknown;
	keywords_en: unknown;
	units: unknown;
	empty_reason: string;
	completeness_review: unknown;
	correctness_review: unknown;
	created_at: string;
};

export async function listGoldSummaries(
	inputRecordId: number,
	filters: GoldMetricFilters = {}
): Promise<{ status: boolean; record_id: number; summaries: GoldSummaryRecord[] }> {
	const params = new URLSearchParams({ input_record_id: String(inputRecordId) });
	if (filters.skillVersion) params.set('skill_version', filters.skillVersion);
	if (filters.modelName) params.set('model_name', filters.modelName);
	if (filters.runId) params.set('run_id', filters.runId);
	return fetchOrThrow(
		`${BASE}/summaries/gold?${params.toString()}`,
		'Failed to list gold summaries'
	);
}

export type UpdateKbMetricPayload = {
	metric_name?: string | null;
	metric_name_en?: string | null;
	source_line_spans?: unknown;
	metric_subject?: string | null;
	metric_subject_en?: string | null;
	metric_desc?: string | null;
	metric_desc_en?: string | null;
	metric_context?: string | null;
	metric_context_en?: string | null;
	metric_keywords?: unknown;
	metric_keywords_en?: unknown;
	model_name?: string | null;
	location_type?: string | null;
	metric_unit?: string | null;
	metric_unit_en?: string | null;
	metric_value?: string | null;
	value_data_type?: string | null;
	value_range_type?: string | null;
	value_class?: string | null;
	value_class_en?: string | null;
	formula_or_definition?: string | null;
	threshold_or_target?: string | null;
	measurement_frequency?: string | null;
	confidence?: number | null;
	is_explicit_metric?: boolean | null;
	table_name_or_section?: string | null;
	reasoning_tags?: unknown;
};

export async function updateKbMetric(
	id: number,
	payload: UpdateKbMetricPayload
): Promise<GetKbMetricResponse> {
	const response = await fetch(`${BASE}/metrics/${encodeURIComponent(String(id))}`, {
		method: 'PUT',
		credentials: 'same-origin',
		headers: {
			'Content-Type': 'application/json'
		},
		body: JSON.stringify(payload)
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to update kb metric (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<GetKbMetricResponse>;
}

export type GetKbInputResponse = {
	status: boolean;
	record: KbInputRecord;
};

export async function getKbInput(id: number): Promise<GetKbInputResponse> {
	return fetchOrThrow<GetKbInputResponse>(
		`${BASE}/inputs/${encodeURIComponent(String(id))}`,
		'Failed to retrieve kb input'
	);
}

export type UpdateKbInputPayload = {
	user_id?: string | null;
	home_knowledge_store_id?: string | number | null;
	title?: string | null;
	doc_no?: string | null;
	source?: string | null;
	publish_date?: string | null;
	authors?: string[] | string | null;
	owner?: string | number | null;
	public_info?: unknown;
	private_info?: unknown;
	doc_metadata?: unknown;
	notes?: string | null;
	error_msg?: string | null;
};

export async function updateKbInput(
	id: number,
	payload: UpdateKbInputPayload
): Promise<GetKbInputResponse> {
	const response = await fetch(`${BASE}/inputs/${encodeURIComponent(String(id))}`, {
		method: 'PUT',
		credentials: 'same-origin',
		headers: {
			'Content-Type': 'application/json'
		},
		body: JSON.stringify(payload)
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to update kb input (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<GetKbInputResponse>;
}

export type UploadKbInputsPayload = {
	type: string;
	title?: string;
	doc_no?: string;
	authors?: string;
	public_info?: string;
	private_info?: string;
	notes?: string;
	parser_name: 'paddleocr' | 'opendata' | 'mineru' | 'docling';
	processing_mode?: 'auto_offpeak' | 'auto' | 'upload_only' | 'pdf_parsing';
	/** The stores the files go into, in order; the first is the home store of new documents. */
	knowledge_store_ids: number[];
	files: File[];
};

export type UploadKbInputsResponse = {
	status: boolean;
	count: number;
	ids: number[];
	/** Existing documents with the same content, which gained the upload's stores instead. */
	joined_ids?: number[];
};

export async function uploadKbInputs(
	payload: UploadKbInputsPayload
): Promise<UploadKbInputsResponse> {
	const form = new FormData();
	form.set('type', payload.type);
	form.set('parser_name', payload.parser_name);
	for (const storeId of payload.knowledge_store_ids) {
		form.append('knowledge_store_ids', String(storeId));
	}
	form.set('processing_mode', payload.processing_mode ?? 'auto_offpeak');
	if (payload.title?.trim()) form.set('title', payload.title.trim());
	if (payload.doc_no?.trim()) form.set('doc_no', payload.doc_no.trim());
	if (payload.authors?.trim()) form.set('authors', payload.authors.trim());
	if (payload.public_info?.trim()) form.set('public_info', payload.public_info.trim());
	if (payload.private_info?.trim()) form.set('private_info', payload.private_info.trim());
	if (payload.notes?.trim()) form.set('notes', payload.notes);
	for (const file of payload.files) {
		form.append('files', file);
	}

	const response = await fetch(`${BASE}/inputs/upload`, {
		method: 'POST',
		credentials: 'same-origin',
		body: form
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to upload kb inputs (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<UploadKbInputsResponse>;
}

export type PendingFileEntry = {
	name: string;
	pending_name: string;
	mod_time: string;
};

export type ListPendingFilesResponse = {
	status: boolean;
	files: PendingFileEntry[];
};

// Admin-only: lists files copied directly into the staging directory with a
// `.pending` suffix, waiting to be claimed. A 401/403 here means the caller
// isn't an admin.
export async function listPendingFiles(): Promise<ListPendingFilesResponse> {
	return fetchOrThrow<ListPendingFilesResponse>(
		`${BASE}/pending-files`,
		'Failed to list pending files'
	);
}

export type ClaimPendingFilesPayload = {
	filenames: string[];
	processing_mode?: 'auto_offpeak' | 'auto' | 'upload_only' | 'pdf_parsing';
	parser_name: 'paddleocr' | 'opendata' | 'mineru' | 'docling';
	/** The stores the files go into, in order; the first is the home store of new documents. */
	knowledge_store_ids: number[];
};

export type ClaimPendingFilesResult = {
	filename: string;
	status: boolean;
	id?: number;
	/** True when the file's content was already a document, which gained the stores. */
	joined?: boolean;
	error_msg?: string;
};

export type ClaimPendingFilesResponse = {
	status: boolean;
	results: ClaimPendingFilesResult[];
};

// Admin-only: claims selected pending files, ingesting each through the same
// insert path a browser upload uses so user_id is attributed correctly.
export async function claimPendingFiles(
	payload: ClaimPendingFilesPayload
): Promise<ClaimPendingFilesResponse> {
	const response = await fetch(`${BASE}/pending-files/claim`, {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to claim pending files (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<ClaimPendingFilesResponse>;
}

export async function checkKbInputMD5s(md5s: string[]): Promise<Set<string>> {
	if (md5s.length === 0) return new Set();
	const response = await fetch(`${BASE}/inputs/check-md5`, {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ md5s })
	});
	if (!response.ok) return new Set();
	const data = await response.json();
	return new Set<string>((data.existing ?? []) as string[]);
}

export type RawLine = {
	line_number: number;
	page_number: number;
	line_type: string;
	content: string;
	coords: number[];
};

export type GetRawLinesResponse = {
	status: boolean;
	input_id: number;
	file_name?: string;
	lines: RawLine[];
	pages: number;
};

export async function getRawLines(inputRecordId: number): Promise<GetRawLinesResponse> {
	return fetchOrThrow<GetRawLinesResponse>(
		`${BASE}/raw-lines?input_record_id=${encodeURIComponent(String(inputRecordId))}`,
		'Failed to retrieve raw lines'
	);
}

export type UpdateRawLinePayload = {
	input_record_id: number;
	page_number: number;
	line_number: number;
	content: string;
};

export type UpdateRawLineResponse = {
	status: boolean;
	line: RawLine;
};

export async function updateRawLine(payload: UpdateRawLinePayload): Promise<UpdateRawLineResponse> {
	const response = await fetch(`${BASE}/raw-lines`, {
		method: 'PATCH',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to update raw line (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<UpdateRawLineResponse>;
}

export type CreateKbMetricPayload = {
	input_record_id: number;
	metric_name?: string;
	source_line_spans?: SourceLineSpan[];
};

export type CreateKbMetricResponse = {
	status: boolean;
	record: KbMetricRecord;
};

export async function createKbMetric(
	payload: CreateKbMetricPayload
): Promise<CreateKbMetricResponse> {
	const response = await fetch(`${BASE}/metrics`, {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to create kb metric (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<CreateKbMetricResponse>;
}

export type ExtractKbMetricsPayload = {
	record_id: number;
	lines: string[];
};

export type ExtractedKbMetric = {
	metric_name?: string;
	metric_name_en?: string;
	source_line_spans?: SourceLineSpan[];
	metric_subject?: string;
	metric_subject_en?: string;
	metric_desc?: string;
	metric_desc_en?: string;
	metric_context?: string;
	metric_context_en?: string;
	metric_keywords?: unknown;
	metric_keywords_en?: unknown;
	location_type?: string;
	metric_unit?: string;
	metric_unit_en?: string;
	metric_value?: string;
	value_data_type?: string;
	value_range_type?: string;
	value_class?: string;
	value_class_en?: string;
	formula_or_definition?: string;
	threshold_or_target?: string;
	measurement_frequency?: string;
	confidence?: number;
	is_explicit_metric?: boolean;
	table_name_or_section?: string;
	reasoning_tags?: unknown;
};

export type ExtractKbMetricsResponse = {
	status: boolean;
	metrics?: ExtractedKbMetric[];
	error?: string;
};

export async function extractKbMetrics(
	payload: ExtractKbMetricsPayload
): Promise<ExtractKbMetricsResponse> {
	const response = await fetch(`${BASE}/metrics/extract`, {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error === 'string'
				? parsed.error
				: `Failed to extract metrics (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<ExtractKbMetricsResponse>;
}

export type SaveExtractedKbMetricsPayload = {
	record_id: number;
	metrics: ExtractedKbMetric[];
};

export type SaveExtractedKbMetricsResponse = {
	status: boolean;
	inserted?: number;
	error?: string;
};

export async function saveExtractedKbMetrics(
	payload: SaveExtractedKbMetricsPayload
): Promise<SaveExtractedKbMetricsResponse> {
	const response = await fetch(`${BASE}/metrics/save`, {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error === 'string'
				? parsed.error
				: `Failed to save extracted metrics (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<SaveExtractedKbMetricsResponse>;
}

// ---------- kb.doc-structure ----------

export type DocStructureLine = {
	line_number: number;
	page_number: number;
	line_type: string;
	corrected_line_type: string;
	font: string;
	font_size: string;
	coords: number[];
	content: string;
};

export type GetDocStructureResponse = {
	status: boolean;
	input_id: number;
	file_name?: string;
	corrected_file?: string;
	lines: DocStructureLine[];
	pages: number;
	total: number;
};

export async function getKbDocStructure(inputRecordId: number): Promise<GetDocStructureResponse> {
	return fetchOrThrow<GetDocStructureResponse>(
		`${BASE}/doc-structure?input_record_id=${encodeURIComponent(String(inputRecordId))}`,
		'Failed to retrieve document structure'
	);
}

export type UpdateDocStructureLinePayload = {
	input_record_id: number;
	page_number: number;
	line_number: number;
	corrected_line_type?: string;
	content?: string;
	coords?: number[];
};

export async function updateKbDocStructureLine(
	payload: UpdateDocStructureLinePayload
): Promise<GetDocStructureResponse> {
	const response = await fetch(`${BASE}/doc-structure`, {
		method: 'PATCH',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to update doc structure line (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<GetDocStructureResponse>;
}

export type SplitDocStructureLinePayload = {
	input_record_id: number;
	page_number: number;
	line_number: number;
	contents: string[];
	line_type: string;
};

export async function splitKbDocStructureLines(
	payload: SplitDocStructureLinePayload
): Promise<GetDocStructureResponse> {
	const response = await fetch(`${BASE}/doc-structure/split`, {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to split doc structure line (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<GetDocStructureResponse>;
}

export type DeleteDocStructureLinePayload = {
	input_record_id: number;
	page_number: number;
	line_number: number;
};

export async function deleteKbDocStructureLine(
	payload: DeleteDocStructureLinePayload
): Promise<GetDocStructureResponse> {
	const params = new URLSearchParams({
		input_record_id: String(payload.input_record_id),
		page_number: String(payload.page_number),
		line_number: String(payload.line_number)
	});
	const response = await fetch(`${BASE}/doc-structure?${params}`, {
		method: 'DELETE',
		credentials: 'same-origin'
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to delete doc structure line (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<GetDocStructureResponse>;
}

export async function renumberKbDocStructureLines(
	inputRecordId: number
): Promise<GetDocStructureResponse> {
	const response = await fetch(`${BASE}/doc-structure/renumber`, {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ input_record_id: inputRecordId })
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to renumber doc structure lines (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<GetDocStructureResponse>;
}

// ---------- kb.chunks ----------

export type KbChunkSpan = {
	page_number: number;
	line_number: number;
};

export type KbChunkBBox = {
	page_number: number;
	coords: number[];
};

export type KbTopicChunkRecord = {
	seqno: number;
	topic_type: string;
	topic: string;
	keywords: string[];
	line_tokens: string[];
	source_line_numbers: number[];
	source_line_spans: KbChunkSpan[];
	content_lines: RawLine[];
	bounding_boxes: KbChunkBBox[];
};

export type ListKbTopicChunksResponse = {
	status: boolean;
	input_id: number;
	file_name?: string;
	results: KbTopicChunkRecord[];
	total: number;
};

export async function listKbChunks(inputRecordId: number): Promise<ListKbTopicChunksResponse> {
	const result = await fetchOrThrow<ListKbTopicChunksResponse>(
		`${BASE}/chunks?input_record_id=${encodeURIComponent(String(inputRecordId))}`,
		'Failed to retrieve chunks'
	);
	return result;
}

// ---------- kb.scene_objects ----------

export type KbSceneActor = { type?: string; name?: string };
export type KbSceneResource = { type?: string; name?: string };
export type KbSceneAction = { sequence?: number; actor?: string; action?: string };
export type KbSceneRelationship = { type?: string; target?: string };
export type KbSceneSourceRef = {
	source_id?: string;
	evidence_type?: string;
	reference?: string;
};
export type KbSceneDiscriminator = {
	intent?: string;
	domain?: string[];
	discriminators?: Array<{
		category?: string;
		value?: string;
		confidence?: number;
		reason?: string;
	}>;
	exploration_plan?: string[];
};

export type KbSceneBlockRecord = {
	id: number;
	object_id: string;
	event_id: string;
	scene_id: string;
	scene_type: string;
	title: string;
	title_en?: string;
	summary: string;
	summary_en?: string;
	line_spans?: SourceLineSpan[];
	actors: KbSceneActor[];
	resources: KbSceneResource[];
	preconditions: string[];
	triggers: string[];
	states: string[];
	states_en?: string[];
	actions: KbSceneAction[];
	constraints: string[];
	decisions: string[];
	outcomes: string[];
	failure_modes: string[];
	root_causes: string[];
	resolutions: string[];
	relationships: KbSceneRelationship[];
	discriminators: KbSceneDiscriminator[];
	keywords: string[];
	keywords_en?: string[];
	confidence: number;
	source_refs: KbSceneSourceRef[];
	model_name: string;
	prompt_name: string;
	create_time: string;
	modify_time: string;
};

export type ListKbSceneBlocksResponse = {
	status: boolean;
	input_id: number;
	file_name?: string;
	results: KbSceneBlockRecord[];
	total: number;
};

export async function listKbSceneBlocks(inputRecordId: number): Promise<ListKbSceneBlocksResponse> {
	const result = await fetchOrThrow<ListKbSceneBlocksResponse>(
		`${BASE}/scene-blocks?input_record_id=${encodeURIComponent(String(inputRecordId))}`,
		'Failed to retrieve scene blocks'
	);
	return result;
}

// ---------- kb.products ----------

export type KbProductRecord = {
	id: number;
	product_rel_id: string;
	product_name: string;
	product_name_en?: string;
	canonical_name: string;
	canonical_name_en?: string;
	product_type?: string;
	relation_type?: string;
	relation_summary?: string;
	relation_summary_en?: string;
	evidence_quote?: string;
	evidence_lines?: SourceLineSpan[];
	obligation_level?: string;
	requirement_text?: string;
	requirement_text_en?: string;
	conditions: string[];
	exceptions: string[];
	parameters: string[];
	related_products: string[];
	responsible_actor?: string;
	confidence: number;
	confidence_reason?: string;
	model_name: string;
	prompt_name: string;
	create_time: string;
	modify_time: string;
	// Gold-only fields (source=testbed).
	product_key?: string;
	section?: string;
	rule_id?: string;
};

// A candidate a gold product run excluded or merged (testbed.products_dropped).
export type KbDroppedProduct = {
	id: number;
	candidate_id: string;
	decision: string;
	drop_reason: string;
	reason?: string;
	text?: string;
	source_line_spans: string[];
	product_keys: string[];
};

export type ListKbProductsResponse = {
	status: boolean;
	input_id: number;
	file_name?: string;
	results: KbProductRecord[];
	total: number;
	dropped?: KbDroppedProduct[];
};

// Without goldRun: production product relations (kb.products). With goldRun: that
// benchmark run's gold product relations plus its dropped candidates.
export async function listKbProducts(inputRecordId: number, goldRun?: GoldRun): Promise<ListKbProductsResponse> {
	const query = new URLSearchParams({ input_record_id: String(inputRecordId) });
	if (goldRun) {
		query.set('source', 'testbed');
		query.set('skill_version', goldRun.skill_version);
		query.set('model_name', goldRun.model_name);
		query.set('run_id', goldRun.run_id);
	}
	return fetchOrThrow<ListKbProductsResponse>(`${BASE}/products?${query}`, 'Failed to retrieve products');
}

// ---------- kb.stores ----------

export type KnowledgeStoreStatus = 'active' | 'suspended' | 'inactive' | string;
export type KnowledgeStoreSyncMode = 'auto' | 'manual' | string;

export type KnowledgeStoreRecord = {
	id: number;
	tenant_id?: string;
	store_type?: string;
	name: string;
	description?: string;
	sync_mode?: KnowledgeStoreSyncMode;
	sources?: string[];
	status?: KnowledgeStoreStatus;
	notes?: string;
	error_msg?: string;
	public_info?: unknown;
	private_info?: unknown;
	create_time?: string;
	modify_time?: string;
	/** What the store is about; searches can name it instead of store IDs. */
	subject?: string | null;
	/** Roles that may search and upload into the store; empty means no one. */
	access_role?: string[];
	/** Whether the signed-in user may use the store. */
	accessible?: boolean;
};

export type ListKnowledgeStoresResponse = {
	status: boolean;
	results: KnowledgeStoreRecord[];
	total?: number;
};

export type KnowledgeStoreResponse = {
	status: boolean;
	record: KnowledgeStoreRecord;
};

export type CreateKnowledgeStorePayload = {
	tenant_id?: string | null;
	store_type?: string | null;
	name: string;
	description?: string | null;
	sync_mode?: KnowledgeStoreSyncMode | null;
	sources?: string[] | null;
	status?: KnowledgeStoreStatus | null;
	notes?: string | null;
	public_info?: unknown;
	private_info?: unknown;
	subject?: string | null;
	/** Only administrators may set this. */
	access_role?: string[];
};

export type UpdateKnowledgeStorePayload = Partial<CreateKnowledgeStorePayload>;

export type InputStoresResponse = {
	status: boolean;
	knowledge_store_ids: number[];
};

/** Replaces the stores a document belongs to; the list must keep its home store. */
export async function updateKbInputStores(id: number, knowledgeStoreIds: number[]): Promise<InputStoresResponse> {
	const response = await fetch(`${BASE}/inputs/${encodeURIComponent(String(id))}/stores`, {
		method: 'PUT',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ knowledge_store_ids: knowledgeStoreIds })
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to update document stores (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<InputStoresResponse>;
}

export async function listKnowledgeStores(): Promise<ListKnowledgeStoresResponse> {
	return fetchOrThrow<ListKnowledgeStoresResponse>(
		`${BASE}/stores`,
		'Failed to list knowledge stores'
	);
}

export type DefaultKnowledgeStoreResponse = {
	status: boolean;
	record?: KnowledgeStoreRecord;
	error_msg?: string;
};

// getDefaultKnowledgeStore resolves [frontend].default_knowledge_store. When the
// config is missing or the name matches none/several stores, the backend returns
// status=false with a reason instead of an error, and no store is preselected.
export async function getDefaultKnowledgeStore(): Promise<DefaultKnowledgeStoreResponse> {
	const response = await fetch(`${BASE}/default-store`, { credentials: 'same-origin' });
	if (!response.ok) {
		return { status: false, error_msg: `Failed to resolve default knowledge store (${response.status})` };
	}
	return response.json() as Promise<DefaultKnowledgeStoreResponse>;
}

export async function createKnowledgeStore(
	payload: CreateKnowledgeStorePayload
): Promise<KnowledgeStoreResponse> {
	const response = await fetch(`${BASE}/stores`, {
		method: 'POST',
		credentials: 'same-origin',
		headers: {
			'Content-Type': 'application/json'
		},
		body: JSON.stringify(payload)
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to create knowledge store (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<KnowledgeStoreResponse>;
}

export async function updateKnowledgeStore(
	id: number,
	payload: UpdateKnowledgeStorePayload
): Promise<KnowledgeStoreResponse> {
	const response = await fetch(`${BASE}/stores/${encodeURIComponent(String(id))}`, {
		method: 'PUT',
		credentials: 'same-origin',
		headers: {
			'Content-Type': 'application/json'
		},
		body: JSON.stringify(payload)
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to update knowledge store (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<KnowledgeStoreResponse>;
}

export async function deleteKbInput(id: number, deleteFile = false): Promise<{ status: boolean }> {
	const query = deleteFile ? '?delete_file=true' : '';
	const response = await fetch(`${BASE}/inputs/${encodeURIComponent(String(id))}${query}`, {
		method: 'DELETE',
		credentials: 'same-origin'
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to delete kb input (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<{ status: boolean }>;
}

export async function deleteKnowledgeStore(id: number): Promise<{ status: boolean }> {
	const response = await fetch(`${BASE}/stores/${encodeURIComponent(String(id))}`, {
		method: 'DELETE',
		credentials: 'same-origin'
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to delete knowledge store (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<{ status: boolean }>;
}

// ---------- kb.document-summaries (phase 1 mock adapters) ----------

export type ListSummaryGraphResponse = {
	status: boolean;
	results: SummaryCategoryNode[];
};

export type GetSummaryCategoryResponse = {
	status: boolean;
	categoryPath: string;
	summaries: SummaryRecordCard[];
};

export type SearchSummaryTreeParams = {
	recordId?: string;
	title?: string;
	docNo?: string;
	fileName?: string;
	docType?: string;
	parserName?: string;
	operation?: string;
	procStatus?: string;
	createStart?: string;
	createEnd?: string;
	modifyStart?: string;
	modifyEnd?: string;
	knowledgeStoreId?: number | null;
};

export type SearchSummaryTreeResponse = {
	status: boolean;
	results: SummaryTreeRecord[];
	total: number;
};

export type GetRecordSummariesResponse = {
	status: boolean;
	recordId: number;
	summaries: SummaryRecordCard[];
};

export async function listSummaryGraph(): Promise<ListSummaryGraphResponse> {
	return fetchOrThrow<ListSummaryGraphResponse>(
		`${BASE}/summary-graph`,
		'Failed to list summary graph'
	);
}

export async function listSummaryGraphMock(): Promise<ListSummaryGraphResponse> {
	return Promise.resolve({
		status: true,
		results: structuredClone(MOCK_SUMMARY_GRAPH_NODES)
	});
}

export async function getSummaryCategory(
	categoryPath: string
): Promise<GetSummaryCategoryResponse> {
	return fetchOrThrow<GetSummaryCategoryResponse>(
		`${BASE}/summary-category?category_path=${encodeURIComponent(categoryPath)}`,
		'Failed to load summary category'
	);
}

export async function getSummaryCategoryMock(
	categoryPath: string
): Promise<GetSummaryCategoryResponse> {
	return Promise.resolve({
		status: true,
		categoryPath,
		summaries: structuredClone(MOCK_CATEGORY_SUMMARIES[categoryPath] ?? [])
	});
}

function summaryTreeStatusText(
	record: KbInputRecord,
	operation: string
): { operation: string; procStatus: string } {
	const items = record.status ?? [];
	const desiredOperation = operation.trim().toLowerCase();
	const matched =
		desiredOperation !== ''
			? [...items]
					.reverse()
					.find((item) => (item?.operation ?? '').trim().toLowerCase() === desiredOperation)
			: [...items].reverse().find((item) => item != null);

	if (!matched) {
		return { operation: '—', procStatus: 'pending' };
	}

	return {
		operation: matched.operation?.trim() || '—',
		procStatus:
			matched.proc_status?.trim() ||
			matched['proc-status']?.trim() ||
			matched.status?.trim() ||
			'pending'
	};
}

function mapKbInputToSummaryTreeRecord(
	record: KbInputRecord,
	operation: string
): SummaryTreeRecord {
	const statusSummary = summaryTreeStatusText(record, operation);
	return {
		id: record.id,
		title:
			record.title?.trim() ||
			record.name?.trim() ||
			record.file_name?.trim() ||
			`Record #${record.id}`,
		fileName: record.file_name?.trim() || record.name?.trim() || '—',
		docType: record.type?.trim() || '—',
		docNo: record.doc_no?.trim() || '—',
		parserName: record.parser_name?.trim() || '—',
		procStatus: statusSummary.procStatus,
		createTime: record.create_time ? new Date(record.create_time).toLocaleString() : '—',
		modifyTime: record.modify_time ? new Date(record.modify_time).toLocaleString() : '—',
		summaries: []
	};
}

export async function searchSummaryTree(
	params: SearchSummaryTreeParams
): Promise<SearchSummaryTreeResponse> {
	const response = await listKbInputs({
		docType: params.docType?.trim() || 'all',
		parseState: 'all',
		fileName: params.fileName?.trim() || '',
		startTime: params.createStart?.trim() || '',
		endTime: params.createEnd?.trim() || '',
		page: 1,
		pageSize: 100,
		knowledgeStoreId: params.knowledgeStoreId ?? null,
		recordId: params.recordId?.trim() || '',
		title: params.title?.trim() || '',
		docNo: params.docNo?.trim() || '',
		parserName: params.parserName?.trim() || '',
		operation: params.operation?.trim() || '',
		procStatus: params.procStatus?.trim() || '',
		modifyStartTime: params.modifyStart?.trim() || '',
		modifyEndTime: params.modifyEnd?.trim() || ''
	});

	return {
		status: response.status,
		results: response.results.map((record) =>
			mapKbInputToSummaryTreeRecord(record, params.operation?.trim() || '')
		),
		total: response.total
	};
}

export async function getRecordSummaries(recordId: number): Promise<GetRecordSummariesResponse> {
	return fetchOrThrow<GetRecordSummariesResponse>(
		`${BASE}/record-summaries?record_id=${encodeURIComponent(String(recordId))}`,
		'Failed to load record summaries'
	);
}

// ---------- kb.topic-graph / topic-category / record-topics ----------

export type TopicCategoryNodeApi = {
	id: string;
	categoryPath: string;
	label: string;
	metadata: {
		desc: string;
		confidence: number;
		keywords: string[];
		create_time: string;
	};
	childIds: string[];
	topicIds: string[];
	hasTopicsFile: boolean;
	expanded: boolean;
};

export type TopicCardApi = {
	id: string;
	pdfFileName: string;
	topicKeywords: string[];
	topicKeywordsEn?: string[];
	topicText: string;
	topicDescEn?: string;
	topicType: string;
	categoryPaths?: string[];
	categoryPathsEn?: string[];
	sourceLineSpecs?: string[];
	inputId: number;
	page: number;
	coords: number[];
	targets: Array<{ page: number; coords: number[] }>;
};

export type ListTopicGraphResponse = {
	status: boolean;
	results: TopicCategoryNodeApi[];
};

export type GetTopicCategoryResponse = {
	status: boolean;
	categoryPath: string;
	topics: TopicCardApi[];
};

export type GetRecordTopicsResponse = {
	status: boolean;
	recordId: number;
	topics: TopicCardApi[];
};

export type FilterGraphNodesRequest = {
	mode: 'summary' | 'topic';
	candidatePaths: string[];
	semanticText: string;
	threshold: number;
};

export type FilterGraphNodesResponse = {
	status: boolean;
	matches: Array<{ categoryPath: string; score: number }>;
};

export async function listTopicGraph(): Promise<ListTopicGraphResponse> {
	return fetchOrThrow<ListTopicGraphResponse>(`${BASE}/topic-graph`, 'Failed to list topic graph');
}

export async function getTopicCategory(categoryPath: string): Promise<GetTopicCategoryResponse> {
	return fetchOrThrow<GetTopicCategoryResponse>(
		`${BASE}/topic-category?category_path=${encodeURIComponent(categoryPath)}`,
		'Failed to load topic category'
	);
}

export async function getRecordTopics(recordId: number): Promise<GetRecordTopicsResponse> {
	return fetchOrThrow<GetRecordTopicsResponse>(
		`${BASE}/record-topics?record_id=${encodeURIComponent(String(recordId))}`,
		'Failed to load record topics'
	);
}

export type UpdateRecordTopicPayload = {
	record_id: number;
	topic_id: string;
	topic_type: string;
	topic_text: string;
	topic_desc_en: string;
	topic_keywords: string[];
	topic_keywords_en: string[];
	category_paths: string[];
	category_paths_en: string[];
};

export type KbFrontendConfig = {
	topic_types: string[];
	supported_languages: string[];
	default_language: string[];
	mandatory_processors: string[];
	available_processors?: string[];
	required_processors: string[];
	default_processors: string[];
	default_processing_mode: 'auto_offpeak' | 'auto' | 'upload_only' | 'pdf_parsing';
	processor_packages: Record<string, string[]>;
	max_doc_process_pipelines: number;
	image_generation_models: string[];
};

export function imageGenerationModelLabel(model: string): string {
	if (model === 'Qwen') return 'Qwen · Aliyun';
	if (model === 'OpenAI') return 'OpenAI · ChatGPT Image 2.5';
	return model;
}

export async function getKbFrontendConfig(): Promise<KbFrontendConfig> {
	const response = await fetchOrThrow<{ status: boolean; config: KbFrontendConfig }>(
		`${BASE}/config`,
		'Failed to load kb frontend config'
	);
	return response.config;
}

// Knowledge page content id (Wiki sidebar menu item, masthead banner, etc.)
// -> enabled. Ids absent from the map default to enabled on the frontend.
// See config.local.toml's [knowledge-content] section.
export type KbMenuConfig = Record<string, boolean>;

// Knowledge page content id -> label override for the requested language.
// Ids absent from the map keep their hardcoded default label. See
// config/knowledge-content/labels-<lang>.toml.
export type KbMenuLabels = Record<string, string>;

export async function getKbMenuConfig(
	lang?: string
): Promise<{ menus: KbMenuConfig; labels: KbMenuLabels }> {
	const query = lang ? `?lang=${encodeURIComponent(lang)}` : '';
	const response = await fetchOrThrow<{
		status: boolean;
		menus: KbMenuConfig;
		labels: KbMenuLabels;
	}>(`${BASE}/menu-config${query}`, 'Failed to load kb menu config');
	return { menus: response.menus, labels: response.labels };
}

export async function updateRecordTopic(
	payload: UpdateRecordTopicPayload
): Promise<{ status: boolean }> {
	const response = await fetch(`${BASE}/record-topic`, {
		method: 'PUT',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	if (!response.ok) {
		const text = await response.text().catch(() => '');
		throw new Error(text || `Failed to update record topic (${response.status})`);
	}
	return response.json() as Promise<{ status: boolean }>;
}

export type ListProvisionGraphResponse = ListTopicGraphResponse;
export type GetProvisionCategoryResponse = GetTopicCategoryResponse;
export type GetRecordProvisionsResponse = GetRecordTopicsResponse;

export async function listProvisionGraph(
	knowledgeStoreId?: number | null
): Promise<ListProvisionGraphResponse> {
	const query = new URLSearchParams();
	if (knowledgeStoreId != null) query.set('knowledge_store_id', String(knowledgeStoreId));
	const suffix = query.toString();
	const result = await fetchOrThrow<ListProvisionGraphResponse>(
		`${BASE}/provision-graph${suffix ? `?${suffix}` : ''}`,
		'Failed to list provision graph'
	);
	const provisionIds = new Set((result.results ?? []).flatMap((node) => node.topicIds ?? []));
	return result;
}

export async function getProvisionCategory(
	categoryPath: string,
	knowledgeStoreId?: number | null
): Promise<GetProvisionCategoryResponse> {
	const query = new URLSearchParams();
	query.set('category_path', categoryPath);
	if (knowledgeStoreId != null) query.set('knowledge_store_id', String(knowledgeStoreId));
	const result = await fetchOrThrow<GetProvisionCategoryResponse>(
		`${BASE}/provision-category?${query.toString()}`,
		'Failed to load provision category'
	);
	return result;
}

export async function getRecordProvisions(recordId: number): Promise<GetRecordProvisionsResponse> {
	const result = await fetchOrThrow<GetRecordProvisionsResponse>(
		`${BASE}/record-provisions?record_id=${encodeURIComponent(String(recordId))}`,
		'Failed to load record provisions'
	);
	return result;
}

// ---------- kb.artifact-category (multi-type category lookups) ----------

export type ArtifactCategoryItem = {
	id: string;
	label: string;
	sublabel?: string;
	inputId: number;
	page: number;
	// Extended metric fields (populated only for metrics)
	category_paths?: string[];
	category_paths_en?: string[];
	value?: string;
	desc?: string;
	desc_en?: string;
	confidence?: number;
	context?: string;
	context_en?: string;
	keywords?: string[];
	keywords_en?: string[];
	is_explicit_metric?: boolean;
	location_type?: string;
	measurement_frequency?: string;
	reasoning_tags?: unknown[];
	source_line_spans?: unknown[];
	subject?: string;
	subject_en?: string;
	source?: string;
	threshold?: string;
	unit?: string;
	unit_en?: string;
	value_class?: string;
	value_class_en?: string;
	value_data_type?: string;
	value_range_type?: string;
	formula_or_definition?: string;
};

export type GetArtifactCategoryResponse = {
	status: boolean;
	categoryPath: string;
	type: string;
	items: ArtifactCategoryItem[];
};

export type ArtifactCategoryCount = {
	type: string;
	count: number;
};

export type GetArtifactCategoryCountsResponse = {
	status: boolean;
	categoryPath: string;
	counts: ArtifactCategoryCount[];
};

export async function getMetricCategory(
	categoryPath: string,
	knowledgeStoreId?: number | null
): Promise<GetArtifactCategoryResponse> {
	const query = new URLSearchParams();
	query.set('category_path', categoryPath);
	if (knowledgeStoreId != null) query.set('knowledge_store_id', String(knowledgeStoreId));
	return fetchOrThrow<GetArtifactCategoryResponse>(
		`${BASE}/metric-category?${query.toString()}`,
		'Failed to load metric category'
	);
}

export async function getSceneCategory(
	categoryPath: string,
	knowledgeStoreId?: number | null
): Promise<GetArtifactCategoryResponse> {
	const query = new URLSearchParams();
	query.set('category_path', categoryPath);
	if (knowledgeStoreId != null) query.set('knowledge_store_id', String(knowledgeStoreId));
	return fetchOrThrow<GetArtifactCategoryResponse>(
		`${BASE}/scene-category?${query.toString()}`,
		'Failed to load scene category'
	);
}

export async function getProductCategory(
	categoryPath: string,
	knowledgeStoreId?: number | null
): Promise<GetArtifactCategoryResponse> {
	const query = new URLSearchParams();
	query.set('category_path', categoryPath);
	if (knowledgeStoreId != null) query.set('knowledge_store_id', String(knowledgeStoreId));
	return fetchOrThrow<GetArtifactCategoryResponse>(
		`${BASE}/product-category?${query.toString()}`,
		'Failed to load product category'
	);
}

export async function getArtifactCategoryCounts(
	categoryPath: string
): Promise<GetArtifactCategoryCountsResponse> {
	return fetchOrThrow<GetArtifactCategoryCountsResponse>(
		`${BASE}/artifact-category-counts?category_path=${encodeURIComponent(categoryPath)}`,
		'Failed to load artifact category counts'
	);
}

export async function filterGraphNodes(
	params: FilterGraphNodesRequest
): Promise<FilterGraphNodesResponse> {
	const response = await fetch(`${BASE}/graph-node-filter`, {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(params)
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to filter graph nodes (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<FilterGraphNodesResponse>;
}

// ---------- kb.provisions ----------

export type KbProvisionObjectLink = {
	artifact_object: string;
	object_node?: string;
};

export type KbProvisionRecord = {
	id: number;
	input_record_id: number;
	prov_id: string;
	input_filename?: string;
	prov_name?: string;
	prov_name_en?: string;
	provision_type?: string;
	source_text?: string;
	source_line_spans?: Array<string | SourceLineSpan>;
	provision?: string;
	provision_en?: string;
	provision_subject?: string;
	provision_subject_en?: string;
	prov_desc?: string;
	prov_desc_en?: string;
	prov_context?: string;
	prov_context_en?: string;
	provision_keywords?: string[];
	provision_keywords_en?: string[];
	category_paths?: unknown;
	category_paths_en?: unknown;
	location_type?: string;
	confidence?: number;
	is_explicit?: boolean;
	need_verify?: boolean;
	model_name?: string;
	prompt_name?: string;
	created_at?: string;
	objects?: KbProvisionObjectLink[];
	// Gold-only fields (testbed.provisions).
	section?: string;
	provision_kind?: string;
	evidence?: string;
	source_table_rows?: Array<{
		line: number;
		rows?: string[];
		cells?: string[];
		row_hash?: Record<string, string>;
	}>;
};

// A candidate a gold provision run excluded or merged (testbed.provisions_dropped).
export type KbDroppedProvision = {
	id: number;
	candidate_id: string;
	decision: string;
	drop_reason: string;
	reason?: string;
	text?: string;
	source_line_spans: string[];
	prov_ids: string[];
};

export type ListKbProvisionsResponse = {
	status: boolean;
	results: KbProvisionRecord[];
	total: number;
	dropped?: KbDroppedProvision[];
};

// Without goldRun: production provisions (kb.provisions). With goldRun: that
// benchmark run's gold provisions plus its dropped candidates.
export async function listKbProvisions(inputRecordId: number, goldRun?: GoldRun): Promise<ListKbProvisionsResponse> {
	const query = new URLSearchParams({ input_record_id: String(inputRecordId) });
	if (goldRun) {
		query.set('source', 'testbed');
		query.set('skill_version', goldRun.skill_version);
		query.set('model_name', goldRun.model_name);
		query.set('run_id', goldRun.run_id);
	}
	return fetchOrThrow<ListKbProvisionsResponse>(`${BASE}/provisions?${query}`, 'Failed to list kb provisions');
}

export type CreateKbProvisionPayload = {
	input_record_id: number;
	provision_name?: string;
	source_line_spans?: SourceLineSpan[];
};

export type CreateKbProvisionResponse = {
	status: boolean;
	prov_id: string;
	provision_name: string;
	span_count: number;
	message?: string;
};

export async function createKbProvision(
	payload: CreateKbProvisionPayload
): Promise<CreateKbProvisionResponse> {
	const response = await fetch(`${BASE}/provisions`, {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to create kb provision (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<CreateKbProvisionResponse>;
}

export type ExtractedKbProvision = {
	prov_name?: string;
	prov_name_en?: string;
	provision_type?: string;
	source_text?: string;
	source_line_spans?: SourceLineSpan[];
	provision?: string;
	provision_en?: string;
	provision_subject?: string;
	provision_subject_en?: string;
	prov_desc?: string;
	prov_desc_en?: string;
	prov_context?: string;
	prov_context_en?: string;
	provision_keywords?: unknown;
	provision_keywords_en?: unknown;
	category_paths?: unknown;
	category_paths_en?: unknown;
	location_type?: string;
	confidence?: number;
	is_explicit?: boolean;
	need_verify?: boolean;
};

export type ExtractKbProvisionsPayload = {
	record_id: number;
	source_line_spans: { page_number: number; line_number: number }[];
};

export type ExtractKbProvisionsResponse = {
	status: boolean;
	provisions?: ExtractedKbProvision[];
	language?: string;
	error?: string;
};

export async function extractKbProvisions(
	payload: ExtractKbProvisionsPayload
): Promise<ExtractKbProvisionsResponse> {
	const response = await fetch(`${BASE}/provisions/extract`, {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error === 'string'
				? parsed.error
				: `Failed to extract provisions (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<ExtractKbProvisionsResponse>;
}

export type SaveExtractedKbProvisionsPayload = {
	record_id: number;
	provisions: ExtractedKbProvision[];
};

export type SaveExtractedKbProvisionsResponse = {
	status: boolean;
	inserted?: number;
	error?: string;
};

export async function saveExtractedKbProvisions(
	payload: SaveExtractedKbProvisionsPayload
): Promise<SaveExtractedKbProvisionsResponse> {
	const response = await fetch(`${BASE}/provisions/save`, {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error === 'string'
				? parsed.error
				: `Failed to save extracted provisions (${response.status})`;
		throw new Error(msg);
	}
	return response.json() as Promise<SaveExtractedKbProvisionsResponse>;
}

export async function searchSummaryTreeMock(
	params: SearchSummaryTreeParams
): Promise<SearchSummaryTreeResponse> {
	const q = {
		recordId: params.recordId?.trim().toLowerCase() ?? '',
		title: params.title?.trim().toLowerCase() ?? '',
		docNo: params.docNo?.trim().toLowerCase() ?? '',
		fileName: params.fileName?.trim().toLowerCase() ?? '',
		docType: params.docType?.trim().toLowerCase() ?? '',
		parserName: params.parserName?.trim().toLowerCase() ?? '',
		procStatus: params.procStatus?.trim().toLowerCase() ?? ''
	};

	const results = MOCK_SUMMARY_TREE_RECORDS.filter((record) => {
		if (q.recordId && !String(record.id).includes(q.recordId)) return false;
		if (q.title && !record.title.toLowerCase().includes(q.title)) return false;
		if (q.docNo && !record.docNo.toLowerCase().includes(q.docNo)) return false;
		if (q.fileName && !record.fileName.toLowerCase().includes(q.fileName)) return false;
		if (q.docType && q.docType !== 'all' && record.docType.toLowerCase() !== q.docType)
			return false;
		if (q.parserName && !record.parserName.toLowerCase().includes(q.parserName)) return false;
		if (q.procStatus && q.procStatus !== 'all' && record.procStatus.toLowerCase() !== q.procStatus)
			return false;
		return true;
	});

	return Promise.resolve({
		status: true,
		results: structuredClone(results),
		total: results.length
	});
}

export async function stopKbInput(id: number): Promise<void> {
	const response = await fetch(`${BASE}/inputs/${encodeURIComponent(String(id))}/stop`, {
		method: 'POST',
		credentials: 'same-origin'
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to stop pipeline (${response.status})`;
		throw new Error(msg);
	}
}

// ---------- Inventory Items (extracted item instances) ----------

export type InventoryItemSpec = {
	name?: string;
	value?: string | number;
	unit?: string;
};

export type KbInventoryItemRecord = {
	id: number;
	inventory_item_id: string;
	input_record_id?: number;
	item_name?: string;
	canonical_name?: string;
	item_category?: string;
	manufacturer?: string;
	brand?: string;
	model_number?: string;
	part_number?: string;
	normalized_specs?: InventoryItemSpec[];
	raw_specs?: InventoryItemSpec[];
	standards?: string[];
	aliases?: string[];
	evidence_quote?: string;
	source_line_spans?: SourceLineSpan[];
	validation_flags?: string[];
	missing_required_attrs?: string[];
	dedupe_key?: string;
	schema_version?: string;
	dictionary_version?: string;
	confidence?: number;
	confidence_reason?: string;
	model_name?: string;
	prompt_name?: string;
	create_time?: string;
	modify_time?: string;
};

export type ListKbInventoryItemsResponse = {
	status: boolean;
	input_id?: number;
	file_name?: string;
	results: KbInventoryItemRecord[];
	total: number;
};

/** List the persisted inventory item rows for a single `kb.inputs` record. */
export async function listKbInventoryItems(
	inputRecordId: number
): Promise<ListKbInventoryItemsResponse> {
	return fetchOrThrow<ListKbInventoryItemsResponse>(
		`${BASE}/inventory-items?input_record_id=${encodeURIComponent(String(inputRecordId))}`,
		'Failed to list kb inventory items'
	);
}

// ---------- Semantic Projections (extracted, read-only) ----------

/** One node in a category path: a category name with its keywords and score. */
export type SemanticCategoryNode = {
	name?: string;
	keywords?: string[];
	confidence?: number;
};

/** A single ranked category path attached to a semantic projection. */
export type SemanticCategoryPath = {
	category_path?: SemanticCategoryNode[];
	path_keywords?: string[];
	path_confidence?: number;
};

export type KbSemanticProjectionRecord = {
	id: number;
	semantic_proj_id: string;
	input_record_id?: number;
	event_id?: string;
	language?: string;
	descriptive_name?: string;
	descriptive_name_en?: string;
	keywords?: string[];
	keywords_en?: string[];
	semantic_projection?: string;
	semantic_projection_en?: string;
	category_paths?: SemanticCategoryPath[];
	category_paths_en?: SemanticCategoryPath[];
	line_spans?: SourceLineSpan[];
	model_name?: string;
	prompt_name?: string;
	create_time?: string;
};

export type ListKbSemanticProjectionsResponse = {
	status: boolean;
	input_id?: number;
	file_name?: string;
	results: KbSemanticProjectionRecord[];
	total: number;
};

/** List the persisted semantic-projection rows for a single `kb.inputs` record. */
export async function listKbSemanticProjections(
	inputRecordId: number
): Promise<ListKbSemanticProjectionsResponse> {
	return fetchOrThrow<ListKbSemanticProjectionsResponse>(
		`${BASE}/semantic-projections?input_record_id=${encodeURIComponent(String(inputRecordId))}`,
		'Failed to list kb semantic projections'
	);
}

// ---------- Inventory Categories (Category Review) ----------

export type InventoryCategoryStatus = 'pending_review' | 'approved' | 'rejected' | 'merged';

export type InventorySpecSchema = {
	canonical_unit: string;
	aliases: string[];
};

export type InventoryPlausibleRange = {
	min?: number | null;
	max?: number | null;
	unit?: string;
};

export type InventoryCategoryRecord = {
	category_key: string;
	status: InventoryCategoryStatus;
	canonical_of?: string;
	display_names: string[];
	required_attrs: string[];
	specs: Record<string, InventorySpecSchema>;
	plausible_ranges: Record<string, InventoryPlausibleRange>;
	seen_count: number;
};

export type ListInventoryCategoriesResponse = {
	status: boolean;
	results: InventoryCategoryRecord[];
	total: number;
};

export type UpdateInventoryCategoryPayload = {
	status?: InventoryCategoryStatus;
	canonical_of?: string;
	required_attrs?: string[];
	specs?: Record<string, InventorySpecSchema>;
	plausible_ranges?: Record<string, InventoryPlausibleRange>;
};

/**
 * List inventory categories from the ontology registry. When `status` is
 * `pending_review`, results are ordered by `seen_count` descending
 * (highest-impact first), matching the Category Review workflow.
 */
export async function listInventoryCategories(
	status: InventoryCategoryStatus | 'all' = 'pending_review',
	limit = 100
): Promise<ListInventoryCategoriesResponse> {
	const params = new URLSearchParams();
	if (status && status !== 'all') params.set('status', status);
	params.set('limit', String(limit));
	return fetchOrThrow<ListInventoryCategoriesResponse>(
		`${BASE}/inventory-categories?${params.toString()}`,
		'Failed to list inventory categories'
	);
}

/**
 * Update (approve / reject / merge / edit schema of) an inventory category.
 * All payload fields are optional — only supplied fields are updated.
 */
export async function updateInventoryCategory(
	key: string,
	payload: UpdateInventoryCategoryPayload
): Promise<{ status: boolean; result: InventoryCategoryRecord }> {
	const response = await fetch(`${BASE}/inventory-categories/${encodeURIComponent(key)}`, {
		method: 'PATCH',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to update category (${response.status})`;
		throw new Error(msg);
	}
	return response.json();
}

// ---------- Deep Wiki entrance ----------

export type WikiCounts = {
	documents: number;
	content_segments: number;
	topics: number;
	semantic_projections: number;
	metrics: number;
	provisions: number;
	parts_components: number;
	scenes: number;
	entities: number;
	relations: number;
};

export type WikiRecentDoc = {
	id: number;
	title: string;
	type: string;
	time: string | null;
};

export type WikiProcessed = {
	record_id: number | null;
	title: string;
	processor: string;
	time: string;
};

export type WikiError = {
	record_id: number | null;
	title: string;
	processor: string;
	message: string;
	time: string;
};

export type WikiOverviewResponse = {
	status: boolean;
	counts: WikiCounts;
	recent_adds: WikiRecentDoc[];
	recent_edits: WikiRecentDoc[];
	recent_processed: WikiProcessed[];
	errors: WikiError[];
};

/**
 * Fetches the corpus-wide counts and recent activity that power the SemOS
 * Deep Wiki entrance page (Panels A and C).
 */
export async function getWikiOverview(): Promise<WikiOverviewResponse> {
	const response = await fetch(`${BASE}/wiki-overview`, {
		method: 'GET',
		credentials: 'same-origin'
	});
	if (!response.ok) {
		const parsed = await response.json().catch(() => null);
		const msg =
			parsed && typeof parsed.error_msg === 'string'
				? parsed.error_msg
				: `Failed to load wiki overview (${response.status})`;
		throw new Error(msg);
	}
	return response.json();
}

export async function savePipelineDefaults(mode: KbFrontendConfig['default_processing_mode']): Promise<void> {
 const response = await fetch(`${BASE}/pipeline-defaults`, {
  method: 'PUT', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ mode })
 });
 if (!response.ok) throw new Error(`HTTP ${response.status}`);
}

export async function saveDocProcessorDefaults(
 requiredProcessors: string[],
 defaultProcessors: string[]
): Promise<KbFrontendConfig | null> {
 const response = await fetch(`${BASE}/doc-processor-defaults`, {
  method: 'PUT',
  credentials: 'same-origin',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({
   required_processors: requiredProcessors,
   default_processors: defaultProcessors
  })
 });
 const payload = (await response.json().catch(() => null)) as {
  status?: boolean;
  error_msg?: string;
  config?: KbFrontendConfig;
 } | null;
 if (!response.ok || payload?.status === false) {
  throw new Error(payload?.error_msg || `HTTP ${response.status}`);
 }
 return payload?.config ?? null;
}

export interface AnalyzeImagesConfigPayload {
 config: Record<string, string>;
 inherited: Record<string, string>;
 models: string[];
 vision_models: string[];
 prompts: string[];
}

export async function getAnalyzeImagesConfig(): Promise<AnalyzeImagesConfigPayload> {
 const response = await fetch(`${BASE}/analyze-images-config`, {
  credentials: 'same-origin'
 });
 const payload = (await response.json().catch(() => null)) as
  | (AnalyzeImagesConfigPayload & { status?: boolean; error_msg?: string })
  | null;
 if (!response.ok || payload?.status === false || !payload) {
  throw new Error(payload?.error_msg || `HTTP ${response.status}`);
 }
 return {
  config: payload.config ?? {},
  inherited: payload.inherited ?? {},
  models: payload.models ?? [],
  vision_models: payload.vision_models ?? [],
  prompts: payload.prompts ?? []
 };
}

export async function saveAnalyzeImagesConfig(
 config: Record<string, string>
): Promise<Record<string, string>> {
 const response = await fetch(`${BASE}/analyze-images-config`, {
  method: 'PUT',
  credentials: 'same-origin',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify(config)
 });
 const payload = (await response.json().catch(() => null)) as {
  status?: boolean;
  error_msg?: string;
  config?: Record<string, string>;
 } | null;
 if (!response.ok || payload?.status === false) {
  throw new Error(payload?.error_msg || `HTTP ${response.status}`);
 }
 return payload?.config ?? config;
}

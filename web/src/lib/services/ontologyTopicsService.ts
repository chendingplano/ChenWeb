export interface TopicLabel {
	id: number;
	term_id: string;
	tenant_id: string;
	label: string;
	normalized_key: string;
	lang: string;
	label_role: 'prefLabel' | 'altLabel' | 'hiddenLabel';
	status: string;
	create_time?: string;
	create_by?: string;
}

export interface LabelInput {
	label: string;
	lang: string;
	label_role: 'prefLabel' | 'altLabel' | 'hiddenLabel';
}

export interface TopicCandidate {
	term_id: string;
	pref_label: string;
	pref_label_lang: string;
	matched_label: string;
	matched_label_role: string;
	matched_lang: string;
	status: string;
	definition?: string;
	scope_note?: string;
	lexical_score: number;
	semantic_score: number;
	score: number;
	match_type: string;
	redirected_from?: string;
}

export interface TopicRevision {
	id: number;
	tenant_id: string;
	term_id: string;
	action: string;
	actor: string;
	reason?: string;
	detail?: Record<string, unknown>;
	created_at: string;
}

export interface CanonicalTopic {
	id: number;
	term_id: string;
	version: number;
	tenant_id: string;
	status: 'proposed' | 'approved' | 'merged' | 'rejected' | 'deprecated' | string;
	source: string;
	display_label: string;
	display_lang: string;
	definition?: string;
	scope_note?: string;
	definitions_by_lang?: Record<string, string>;
	scope_notes_by_lang?: Record<string, string>;
	broader_term_id?: string;
	redirect_target_id?: string;
	labels: TopicLabel[];
	candidate_matches?: TopicCandidate[];
	usage_count: number;
	create_time: string;
	create_by?: string;
	modify_time: string;
	modify_by?: string;
	reviewed_by?: string;
	reviewed_at?: string;
	revisions?: TopicRevision[];
}

export interface ResolveTopicResult {
	query: string;
	normalized_key: string;
	resolution: 'exact_unique' | 'exact_homonyms' | 'candidates' | 'no_match';
	exact_matches?: TopicCandidate[];
	candidates?: TopicCandidate[];
}

export interface SemanticAutoLinkItem {
	candidates?: TopicCandidate[];
	resolution_state?: string;
	lines?: string[];
	topic_lang?: string;
	id: number;
	input_record_id: number;
	topic_id: string;
	tenant_id: string;
	canonical_topic_id: string;
	canonical_label: string;
	canonical_status: string;
	extracted_surface_text: string;
	match_method: string;
	match_score: number;
	topic_desc: string;
	reviewed_by?: string;
	reviewed_at?: string;
	updated_at: string;
}

export interface ListTopicsResponse {
	status: boolean;
	results: CanonicalTopic[];
	total: number;
	is_curator: boolean;
	tenant_id: string;
	error_msg?: string;
}

const BASE = '/api/v1/kb/ontology/topics';
let topicTenant = '';
export function selectTopicTenant(id: string) {
	topicTenant = id;
}
function topicFetch(url: string, options: RequestInit) {
	const headers = new Headers(options.headers);
	if (topicTenant) headers.set('X-Tenant-ID', topicTenant);
	return fetch(url, { ...options, headers });
}

async function parseJSON<T>(res: Response): Promise<T> {
	const data = await res.json().catch(() => ({}));
	if (!res.ok || data?.status === false) {
		throw new Error(data?.error_msg || data?.error || `HTTP ${res.status} (MID-20261211-112)`);
	}
	return data as T;
}

export async function listCanonicalTopics(params: {
	status?: string;
	source?: string;
	search?: string;
	sort_by?: string;
	lang?: string;
	has_candidates?: boolean;
	limit?: number;
	offset?: number;
}): Promise<ListTopicsResponse> {
	const qs = new URLSearchParams();
	if (params.status) qs.set('status', params.status);
	if (params.source) qs.set('source', params.source);
	if (params.search) qs.set('search', params.search);
	if (params.sort_by) qs.set('sort_by', params.sort_by);
	if (params.lang) qs.set('lang', params.lang);
	if (params.has_candidates !== undefined) qs.set('has_candidates', String(params.has_candidates));
	if (params.limit) qs.set('limit', String(params.limit));
	if (params.offset) qs.set('offset', String(params.offset));
	const res = await topicFetch(`${BASE}?${qs.toString()}`, { credentials: 'include' });
	return parseJSON<ListTopicsResponse>(res);
}

export async function getCanonicalTopic(
	termId: string,
	lang?: string
): Promise<{ topic: CanonicalTopic; is_curator: boolean }> {
	const qs = lang ? `?lang=${encodeURIComponent(lang)}` : '';
	const res = await topicFetch(`${BASE}/${encodeURIComponent(termId)}${qs}`, {
		credentials: 'include'
	});
	return parseJSON<{ status: boolean; topic: CanonicalTopic; is_curator: boolean }>(res);
}

export async function resolveCanonicalTopic(payload: {
	query: string;
	lang?: string;
	top_k?: number;
}): Promise<ResolveTopicResult> {
	const res = await topicFetch(`${BASE}/resolve`, {
		method: 'POST',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	const data = await parseJSON<{ status: boolean; result: ResolveTopicResult }>(res);
	return data.result;
}

export async function pickCanonicalTopicCandidate(payload: {
	term_id: string;
	entered_text: string;
	lang?: string;
	add_alias: boolean;
}): Promise<{ topic: CanonicalTopic; alias_added: boolean }> {
	const res = await topicFetch(`${BASE}/pick`, {
		method: 'POST',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	return parseJSON<{ status: boolean; topic: CanonicalTopic; alias_added: boolean }>(res);
}

export async function createCanonicalTopic(payload: {
	label: string;
	lang?: string;
	definition?: string;
	scope_note?: string;
	direct_approve?: boolean;
	candidate_matches?: TopicCandidate[];
}): Promise<{ topic: CanonicalTopic; created: boolean }> {
	const res = await topicFetch(BASE, {
		method: 'POST',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	return parseJSON<{ status: boolean; topic: CanonicalTopic; created: boolean }>(res);
}

export async function updateCanonicalTopic(
	termId: string,
	payload: {
		labels?: LabelInput[];
		definition?: string;
		scope_note?: string;
		reason?: string;
	}
): Promise<CanonicalTopic> {
	const res = await topicFetch(`${BASE}/${encodeURIComponent(termId)}`, {
		method: 'PUT',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	const data = await parseJSON<{ status: boolean; topic: CanonicalTopic }>(res);
	return data.topic;
}

export async function approveCanonicalTopic(
	termId: string,
	payload?: {
		labels?: LabelInput[];
		definition?: string;
		scope_note?: string;
		reason?: string;
	}
): Promise<CanonicalTopic> {
	const res = await topicFetch(`${BASE}/${encodeURIComponent(termId)}/approve`, {
		method: 'POST',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload ?? {})
	});
	const data = await parseJSON<{ status: boolean; topic: CanonicalTopic }>(res);
	return data.topic;
}

export async function mergeCanonicalTopic(
	sourceTermId: string,
	payload: { target_term_id: string; reason?: string }
): Promise<CanonicalTopic> {
	const res = await topicFetch(`${BASE}/${encodeURIComponent(sourceTermId)}/merge`, {
		method: 'POST',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	const data = await parseJSON<{ status: boolean; topic: CanonicalTopic }>(res);
	return data.topic;
}

export async function rejectCanonicalTopic(
	termId: string,
	payload: {
		target_status?: 'rejected' | 'deprecated';
		remap_to_term_id?: string;
		unlink_assignments?: boolean;
		reason?: string;
	}
): Promise<CanonicalTopic> {
	const res = await topicFetch(`${BASE}/${encodeURIComponent(termId)}/reject`, {
		method: 'POST',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	const data = await parseJSON<{ status: boolean; topic: CanonicalTopic }>(res);
	return data.topic;
}

export async function listSemanticAutoLinks(params?: {
	filter?: string;
	lang?: string;
	limit?: number;
	offset?: number;
}): Promise<{ results: SemanticAutoLinkItem[]; total: number }> {
	const qs = new URLSearchParams();
	if (params?.lang) qs.set('lang', params.lang);
	if (params?.limit) qs.set('limit', String(params.limit));
	if (params?.offset) qs.set('offset', String(params.offset));
	if (params?.filter) qs.set('filter', params.filter);
	const res = await topicFetch(`${BASE}/semantic-auto-links?${qs.toString()}`, {
		credentials: 'include'
	});
	return parseJSON<{ status: boolean; results: SemanticAutoLinkItem[]; total: number }>(res);
}

export async function overrideSemanticAutoLink(
	assignmentId: number,
	payload: {
		action: 'confirm' | 'remap' | 'unlink';
		new_canonical_topic_id?: string;
		add_alias_on_target?: boolean;
		lang?: string;
	}
): Promise<void> {
	const res = await topicFetch(`${BASE}/semantic-auto-links/${assignmentId}/override`, {
		method: 'POST',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	await parseJSON<{ status: boolean }>(res);
}

// --- Topic-Artifact Connections & Multi-Modal Topic Relations (20261211-03-rqmt) ---

export interface TopicArtifactLink {
	id: number;
	tenant_id: string;
	canonical_topic_id: string;
	topic_label?: string;
	topic_status?: string;
	via_topic_id?: string;
	artifact_type: string;
	artifact_id: string;
	input_record_id?: number;
	role: 'primary' | 'secondary' | 'mentioned';
	relevance_score: number;
	assignment_method: string;
	is_semantic_auto_link: boolean;
	status: 'active' | 'suppressed';
	evidence?: Record<string, unknown>;
	assigned_by?: string;
	reviewed_by?: string;
	reviewed_at?: string;
	created_at: string;
	updated_at: string;
}

export interface TopicArtifactFacet {
	artifact_type: string;
	count: number;
}

export interface TopicCollectionResponse {
	status: boolean;
	canonical_topic_id: string;
	results: TopicArtifactLink[];
	facets: TopicArtifactFacet[];
	total: number;
	is_curator: boolean;
}

export interface TopicRelationItem {
	id: number;
	tenant_id: string;
	subject_term_id: string;
	object_term_id: string;
	related_term_id: string;
	related_label: string;
	related_status: string;
	direction: 'outgoing' | 'incoming' | 'symmetric';
	relation_family: string;
	relation_kind: string;
	context_key?: string;
	weight: number;
	confidence: number;
	blended_score?: number;
	explainability_tag?: string;
	source: string;
	status: 'active' | 'proposed' | 'suppressed';
	evidence?: Record<string, unknown>;
	created_by?: string;
	created_at: string;
	updated_at: string;
}

export interface ComputeRelationsReport {
	tenant_id: string;
	shared_keyword_edges: number;
	semantic_edges: number;
	co_occurrence_edges: number;
	behavioral_co_view_edges: number;
	behavioral_followed_edges: number;
	behavioral_skipped: boolean;
	behavioral_skip_cause?: string;
}

const ONTOLOGY_BASE = '/api/v1/kb/ontology';

export async function listTopicArtifacts(
	termId: string,
	params?: {
		artifact_type?: string;
		role?: string;
		status?: string;
		include_narrower?: boolean;
		sort_by?: string;
		lang?: string;
		limit?: number;
		offset?: number;
	}
): Promise<TopicCollectionResponse> {
	const qs = new URLSearchParams();
	if (params?.artifact_type) qs.set('artifact_type', params.artifact_type);
	if (params?.role) qs.set('role', params.role);
	if (params?.status) qs.set('status', params.status);
	if (params?.include_narrower) qs.set('include_narrower', 'true');
	if (params?.sort_by) qs.set('sort_by', params.sort_by);
	if (params?.lang) qs.set('lang', params.lang);
	if (params?.limit) qs.set('limit', String(params.limit));
	if (params?.offset) qs.set('offset', String(params.offset));
	const res = await topicFetch(`${BASE}/${encodeURIComponent(termId)}/artifacts?${qs.toString()}`, {
		credentials: 'include'
	});
	return parseJSON<TopicCollectionResponse>(res);
}

export interface TopicArtifactDetail {
	artifact_type: string;
	artifact_id: string;
	title: string;
	input_record_id?: number;
	fields: { name: string; value: string }[];
}

export async function getTopicArtifactDetail(
	artifactType: string,
	artifactId: string
): Promise<TopicArtifactDetail> {
	const res = await topicFetch(
		`/api/v1/kb/ontology/artifacts/${encodeURIComponent(artifactType)}/${encodeURIComponent(artifactId)}`,
		{ credentials: 'include' }
	);
	const data = await parseJSON<{ status: boolean; artifact: TopicArtifactDetail }>(res);
	return data.artifact;
}

export async function updateTopicArtifactLink(
	linkId: number,
	payload: { role?: string; status?: 'active' | 'suppressed'; confirm?: boolean }
): Promise<TopicArtifactLink> {
	const res = await topicFetch(`${ONTOLOGY_BASE}/topic-artifact-links/${linkId}`, {
		method: 'PATCH',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	const data = await parseJSON<{ status: boolean; link: TopicArtifactLink }>(res);
	return data.link;
}

export async function listTopicRelations(
	termId: string,
	params?: {
		family?: string;
		kind?: string;
		status?: string;
		context_key?: string;
		blended?: boolean;
		lang?: string;
		limit?: number;
	}
): Promise<{ results: TopicRelationItem[]; total: number; is_curator: boolean }> {
	const qs = new URLSearchParams();
	if (params?.family) qs.set('family', params.family);
	if (params?.kind) qs.set('kind', params.kind);
	if (params?.status) qs.set('status', params.status);
	if (params?.context_key) qs.set('context_key', params.context_key);
	if (params?.blended) qs.set('blended', 'true');
	if (params?.lang) qs.set('lang', params.lang);
	if (params?.limit) qs.set('limit', String(params.limit));
	const res = await topicFetch(`${BASE}/${encodeURIComponent(termId)}/relations?${qs.toString()}`, {
		credentials: 'include'
	});
	return parseJSON<{
		status: boolean;
		results: TopicRelationItem[];
		total: number;
		is_curator: boolean;
	}>(res);
}

export async function createTopicRelation(
	subjectTermId: string,
	payload: {
		object_term_id: string;
		relation_kind: string;
		context_key?: string;
		weight?: number;
	}
): Promise<TopicRelationItem> {
	const res = await topicFetch(`${BASE}/${encodeURIComponent(subjectTermId)}/relations`, {
		method: 'POST',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	const data = await parseJSON<{ status: boolean; relation: TopicRelationItem }>(res);
	return data.relation;
}

export async function updateTopicRelation(
	relationId: number,
	payload: { status?: 'active' | 'proposed' | 'suppressed'; confirm?: boolean; weight?: number }
): Promise<TopicRelationItem> {
	const res = await topicFetch(`${ONTOLOGY_BASE}/topic-relations/${relationId}`, {
		method: 'PATCH',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	const data = await parseJSON<{ status: boolean; relation: TopicRelationItem }>(res);
	return data.relation;
}

export async function deleteTopicRelation(relationId: number): Promise<void> {
	const res = await topicFetch(`${ONTOLOGY_BASE}/topic-relations/${relationId}`, {
		method: 'DELETE',
		credentials: 'include'
	});
	await parseJSON<{ status: boolean }>(res);
}

export async function recomputeTopicRelations(payload?: {
	include_behavioral?: boolean;
}): Promise<ComputeRelationsReport> {
	const res = await topicFetch(`${BASE}/recompute-relations`, {
		method: 'POST',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload ?? {})
	});
	const data = await parseJSON<{ status: boolean; report: ComputeRelationsReport }>(res);
	return data.report;
}

export async function recordTopicInteractionEvent(payload: {
	canonical_topic_id: string;
	artifact_type?: string;
	artifact_id?: string;
	event_type?: string;
	dwell_ms?: number;
}): Promise<void> {
	try {
		await topicFetch(`${BASE}/events`, {
			method: 'POST',
			credentials: 'include',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify(payload)
		});
	} catch {
		// Telemetry is best-effort and never blocks UI navigation.
	}
}

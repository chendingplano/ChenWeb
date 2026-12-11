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
	const res = await fetch(`${BASE}?${qs.toString()}`, { credentials: 'include' });
	return parseJSON<ListTopicsResponse>(res);
}

export async function getCanonicalTopic(termId: string, lang?: string): Promise<{ topic: CanonicalTopic; is_curator: boolean }> {
	const qs = lang ? `?lang=${encodeURIComponent(lang)}` : '';
	const res = await fetch(`${BASE}/${encodeURIComponent(termId)}${qs}`, { credentials: 'include' });
	return parseJSON<{ status: boolean; topic: CanonicalTopic; is_curator: boolean }>(res);
}

export async function resolveCanonicalTopic(payload: {
	query: string;
	lang?: string;
	top_k?: number;
}): Promise<ResolveTopicResult> {
	const res = await fetch(`${BASE}/resolve`, {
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
	const res = await fetch(`${BASE}/pick`, {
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
	const res = await fetch(BASE, {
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
	const res = await fetch(`${BASE}/${encodeURIComponent(termId)}`, {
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
	const res = await fetch(`${BASE}/${encodeURIComponent(termId)}/approve`, {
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
	const res = await fetch(`${BASE}/${encodeURIComponent(sourceTermId)}/merge`, {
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
	const res = await fetch(`${BASE}/${encodeURIComponent(termId)}/reject`, {
		method: 'POST',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	const data = await parseJSON<{ status: boolean; topic: CanonicalTopic }>(res);
	return data.topic;
}

export async function listSemanticAutoLinks(params?: {
	lang?: string;
	limit?: number;
	offset?: number;
}): Promise<{ results: SemanticAutoLinkItem[]; total: number }> {
	const qs = new URLSearchParams();
	if (params?.lang) qs.set('lang', params.lang);
	if (params?.limit) qs.set('limit', String(params.limit));
	if (params?.offset) qs.set('offset', String(params.offset));
	const res = await fetch(`${BASE}/semantic-auto-links?${qs.toString()}`, { credentials: 'include' });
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
	const res = await fetch(`${BASE}/semantic-auto-links/${assignmentId}/override`, {
		method: 'POST',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	await parseJSON<{ status: boolean }>(res);
}

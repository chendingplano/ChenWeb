import type {
	CanonicalTopic,
	LabelInput,
	ResolveTopicResult,
	SemanticAutoLinkItem,
	TopicCandidate,
	TopicLabel,
	TopicRevision
} from '$lib/services/ontologyTopicsService';

export type KeywordLabel = TopicLabel;
export type KeywordLabelInput = LabelInput;
export type KeywordCandidate = TopicCandidate;
export type KeywordRevision = TopicRevision;
export type CanonicalKeyword = CanonicalTopic;
export type ResolveKeywordResult = ResolveTopicResult;
export type KeywordSemanticAutoLinkItem = SemanticAutoLinkItem;

export interface ListKeywordsResponse {
	status: boolean;
	results: CanonicalKeyword[];
	total: number;
	is_curator: boolean;
	tenant_id: string;
	error_msg?: string;
}

const BASE = '/api/v1/kb/ontology/keywords';

async function parseJSON<T>(res: Response): Promise<T> {
	const data = await res.json().catch(() => ({}));
	if (!res.ok || data?.status === false) {
		throw new Error(data?.error_msg || data?.error || `HTTP ${res.status} (MID-20261211-33)`);
	}
	return data as T;
}

export async function listCanonicalKeywords(params: {
	status?: string;
	source?: string;
	search?: string;
	sort_by?: string;
	lang?: string;
	has_candidates?: boolean;
	limit?: number;
	offset?: number;
}): Promise<ListKeywordsResponse> {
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
	return parseJSON<ListKeywordsResponse>(res);
}

export async function getCanonicalKeyword(
	termId: string,
	lang?: string
): Promise<{ keyword: CanonicalKeyword; is_curator: boolean }> {
	const qs = lang ? `?lang=${encodeURIComponent(lang)}` : '';
	const res = await fetch(`${BASE}/${encodeURIComponent(termId)}${qs}`, { credentials: 'include' });
	return parseJSON<{ status: boolean; keyword: CanonicalKeyword; is_curator: boolean }>(res);
}

export async function resolveCanonicalKeyword(payload: {
	query: string;
	lang?: string;
	top_k?: number;
}): Promise<ResolveKeywordResult> {
	const res = await fetch(`${BASE}/resolve`, {
		method: 'POST',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	const data = await parseJSON<{ status: boolean; result: ResolveKeywordResult }>(res);
	return data.result;
}

export async function pickCanonicalKeywordCandidate(payload: {
	term_id: string;
	entered_text: string;
	lang?: string;
	add_alias: boolean;
}): Promise<{ keyword: CanonicalKeyword; alias_added: boolean }> {
	const res = await fetch(`${BASE}/pick`, {
		method: 'POST',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	return parseJSON<{ status: boolean; keyword: CanonicalKeyword; alias_added: boolean }>(res);
}

export async function createCanonicalKeyword(payload: {
	label: string;
	lang?: string;
	definition?: string;
	scope_note?: string;
	direct_approve?: boolean;
	candidate_matches?: KeywordCandidate[];
}): Promise<{ keyword: CanonicalKeyword; created: boolean }> {
	const res = await fetch(BASE, {
		method: 'POST',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	return parseJSON<{ status: boolean; keyword: CanonicalKeyword; created: boolean }>(res);
}

export async function updateCanonicalKeyword(
	termId: string,
	payload: {
		labels?: KeywordLabelInput[];
		definition?: string;
		scope_note?: string;
		reason?: string;
	}
): Promise<CanonicalKeyword> {
	const res = await fetch(`${BASE}/${encodeURIComponent(termId)}`, {
		method: 'PUT',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	const data = await parseJSON<{ status: boolean; keyword: CanonicalKeyword }>(res);
	return data.keyword;
}

export async function approveCanonicalKeyword(
	termId: string,
	payload?: {
		labels?: KeywordLabelInput[];
		definition?: string;
		scope_note?: string;
		reason?: string;
	}
): Promise<CanonicalKeyword> {
	const res = await fetch(`${BASE}/${encodeURIComponent(termId)}/approve`, {
		method: 'POST',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload ?? {})
	});
	const data = await parseJSON<{ status: boolean; keyword: CanonicalKeyword }>(res);
	return data.keyword;
}

export async function mergeCanonicalKeyword(
	sourceTermId: string,
	payload: { target_term_id: string; reason?: string }
): Promise<CanonicalKeyword> {
	const res = await fetch(`${BASE}/${encodeURIComponent(sourceTermId)}/merge`, {
		method: 'POST',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	const data = await parseJSON<{ status: boolean; keyword: CanonicalKeyword }>(res);
	return data.keyword;
}

export async function rejectCanonicalKeyword(
	termId: string,
	payload: {
		target_status?: 'rejected' | 'deprecated';
		remap_to_term_id?: string;
		unlink_assignments?: boolean;
		reason?: string;
	}
): Promise<CanonicalKeyword> {
	const res = await fetch(`${BASE}/${encodeURIComponent(termId)}/reject`, {
		method: 'POST',
		credentials: 'include',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	const data = await parseJSON<{ status: boolean; keyword: CanonicalKeyword }>(res);
	return data.keyword;
}

export async function listKeywordSemanticAutoLinks(params?: {
	lang?: string;
	limit?: number;
	offset?: number;
}): Promise<{ results: KeywordSemanticAutoLinkItem[]; total: number }> {
	const qs = new URLSearchParams();
	if (params?.lang) qs.set('lang', params.lang);
	if (params?.limit) qs.set('limit', String(params.limit));
	if (params?.offset) qs.set('offset', String(params.offset));
	const res = await fetch(`${BASE}/semantic-auto-links?${qs.toString()}`, { credentials: 'include' });
	return parseJSON<{ status: boolean; results: KeywordSemanticAutoLinkItem[]; total: number }>(res);
}

export async function overrideKeywordSemanticAutoLink(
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

export type KbSearchArtifactType =
	| 'all'
	| 'metrics'
	| 'summaries'
	| 'topics'
	| 'content-segments'
	| 'semantic-projections'
	| 'entities'
	| 'relations'
	| 'scene-blocks'
	| 'provisions';

export type KbSearchParams = {
	q: string;
	/** Stores to search; callers pass the store selected on the Knowledge page. */
	knowledgeStoreIds?: number[];
	/** Store subjects to search; every store with one of these subjects is searched. */
	subjects?: string[];
	inputRecordId?: string;
	page?: number;
	pageSize?: number;
	artifactTypes?: string;
	categoryPath?: string;
	topicType?: string;
	sceneType?: string;
	provisionType?: string;
	productType?: string;
	relationType?: string;
};

export type KbSearchResult = {
	artifact_id?: string;
	artifact_type?: string;
	id?: string | number;
	input_record_id?: number;
	inputId?: number;
	primary_label?: string;
	snippet?: string;
	score?: number;
	source_title?: string;
	source_filename?: string;
	secondary_label?: string;
	/** The searched stores this result's document belongs to. */
	knowledge_store_ids?: number[];
	[key: string]: unknown;
};

export type KbSearchResponse = {
	status: boolean;
	query: string;
	artifact_type?: string;
	page?: number;
	page_size?: number;
	total?: number;
	results?: KbSearchResult[];
	[key: string]: unknown;
};

export type KbSearchHistorySnapshot = {
	query: string;
	submittedQuery: string;
	artifactType: KbSearchArtifactType;
	pageNumber: number;
	currentLocale: string;
	error: string;
	payload: KbSearchResponse | null;
	/** The stores and subjects the search covered. */
	knowledgeStoreIds?: number[];
	subjectsText?: string;
};

const KB_SEARCH_ENDPOINT = '/api/v1/kb/search';
const KB_SEARCH_PAGE_PATH = '/home3/knowledge';
const kbSearchArtifactTypeValues = new Set<KbSearchArtifactType>([
	'all',
	'metrics',
	'summaries',
	'topics',
	'content-segments',
	'semantic-projections',
	'entities',
	'relations',
	'scene-blocks',
	'provisions'
]);

const artifactTypeFilterByScope: Partial<Record<KbSearchArtifactType, string>> = {
	metrics: 'metric',
	summaries: 'summary',
	topics: 'topic',
	'content-segments': 'chunk',
	'semantic-projections': 'semantic_projection',
	entities: 'entity',
	relations: 'relation',
	'scene-blocks': 'scene_block',
	provisions: 'provision'
};

export function parseKbSearchArtifactType(value: string | null | undefined): KbSearchArtifactType {
	const trimmed = value?.trim() as KbSearchArtifactType | undefined;
	return trimmed && kbSearchArtifactTypeValues.has(trimmed) ? trimmed : 'all';
}

export function buildKbSearchPageHref({
	q,
	page = 1,
	artifactType = 'all'
}: {
	q: string;
	page?: number;
	artifactType?: KbSearchArtifactType;
}): string {
	const params = new URLSearchParams({ section: 'kb-search' });
	if (q.trim()) params.set('q', q.trim());
	if (page > 1) params.set('page', String(page));
	if (artifactType !== 'all') params.set('scope', artifactType);
	return `${KB_SEARCH_PAGE_PATH}?${params.toString()}`;
}

export function matchesKbSearchHistorySnapshot(
	snapshot: KbSearchHistorySnapshot | null | undefined,
	params: {
		query: string;
		pageNumber: number;
		artifactType: KbSearchArtifactType;
	}
): snapshot is KbSearchHistorySnapshot {
	if (!snapshot) return false;
	return (
		snapshot.submittedQuery.trim() === params.query.trim() &&
		snapshot.pageNumber === params.pageNumber &&
		snapshot.artifactType === params.artifactType
	);
}

/**
 * Adds the stores and subjects a search covers (openspec knowledge-store-membership). Callers pass
 * the store selected on the Knowledge page; a request with neither searches the server's default
 * store during the transition.
 */
export function appendStoreScope(search: URLSearchParams, knowledgeStoreIds?: number[], subjects?: string[]) {
	const ids = (knowledgeStoreIds ?? []).filter((id) => Number.isInteger(id) && id > 0);
	const subjectList = (subjects ?? []).map((subject) => subject.trim()).filter(Boolean);
	if (ids.length > 0) search.set('knowledge_store_ids', ids.join(','));
	if (subjectList.length > 0) search.set('subjects', subjectList.join(','));
}

export function buildKbArtifactSearchUrl(
	artifactType: KbSearchArtifactType,
	params: KbSearchParams
): string {
	const search = new URLSearchParams();
	search.set('q', params.q);
	search.set('page', String(params.page ?? 1));
	search.set('page_size', String(params.pageSize ?? 20));
	if (params.inputRecordId?.trim()) {
		search.set('input_record_id', params.inputRecordId.trim());
	}
	if (params.artifactTypes?.trim()) {
		search.set('artifact_types', params.artifactTypes.trim());
	} else {
		const scopedArtifactType = artifactTypeFilterByScope[artifactType];
		if (scopedArtifactType) {
			search.set('artifact_types', scopedArtifactType);
		}
	}
	if (params.categoryPath?.trim()) {
		search.set('category_path', params.categoryPath.trim());
	}
	if (params.topicType?.trim()) {
		search.set('topic_type', params.topicType.trim());
	}
	if (params.sceneType?.trim()) {
		search.set('scene_type', params.sceneType.trim());
	}
	if (params.provisionType?.trim()) {
		search.set('provision_type', params.provisionType.trim());
	}
	if (params.productType?.trim()) {
		search.set('product_type', params.productType.trim());
	}
	if (params.relationType?.trim()) {
		search.set('relation_type', params.relationType.trim());
	}
	appendStoreScope(search, params.knowledgeStoreIds, params.subjects);

	return `${KB_SEARCH_ENDPOINT}?${search.toString()}`;
}

export async function searchKbArtifacts(
	artifactType: KbSearchArtifactType,
	params: KbSearchParams
): Promise<KbSearchResponse> {
	// A search with no matches is a valid outcome, and the backend (or a proxy in
	// front of it) may answer with a dropped connection or an empty body rather
	// than a JSON envelope. Treat those as "zero results" instead of surfacing a
	// raw network error. Genuine HTTP error statuses that carry a body still throw.
	const emptyResponse: KbSearchResponse = {
		status: true,
		query: params.q,
		page: params.page ?? 1,
		page_size: params.pageSize ?? 20,
		total: 0,
		results: []
	};

	let res: Response;
	try {
		res = await fetch(buildKbArtifactSearchUrl(artifactType, params), {
			method: 'GET',
			headers: { Accept: 'application/json' }
		});
	} catch {
		// Network-level failure (e.g. ERR_EMPTY_RESPONSE): the connection closed
		// before any response. Acceptable here — report it as no results.
		return emptyResponse;
	}

	const body = (await res.text()).trim();
	if (!body) {
		// Empty body (including 204 / dropped payload) — also no results.
		return emptyResponse;
	}

	const payload = JSON.parse(body) as KbSearchResponse;
	if (!res.ok) {
		throw new Error(String(payload.error ?? payload.error_msg ?? `HTTP ${res.status}`));
	}
	return payload;
}

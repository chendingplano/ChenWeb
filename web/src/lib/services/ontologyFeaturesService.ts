export interface FeatureReferenceLink {
	url: string;
	title?: string;
	link_type?: string;
	notes?: string;
}

export interface OntologyFeature {
	id: number;
	tenant_id: string;
	feature_id: string;
	name: string;
	summary: string;
	description: string;
	keywords: string[];
	feature_type: string;
	feature_subtype: string;
	status: string;
	status_reason: string;
	priority: string;
	target_apps: string[];
	parent_feature_id?: string;
	creator_id: string;
	creator_name?: string;
	owner_id: string;
	owner_name?: string;
	source_type: string;
	source_detail: string;
	source_ref: string;
	links: FeatureReferenceLink[];
	metadata?: Record<string, unknown>;
	updated_by: string;
	created_at: string;
	updated_at: string;
	document_count?: number;
	module_count?: number;
	child_count?: number;
}

export interface FeatureDocumentLink {
	id: number;
	tenant_id: string;
	feature_id: string;
	doc_kind: string;
	doc_ref: string;
	doc_role: string;
	notes: string;
	created_by: string;
	created_at: string;
	doc_title?: string;
	doc_type?: string;
	doc_summary?: string;
	doc_id?: number;
	doc_updated_at?: string;
}

export interface FeatureModuleLink {
	id: number;
	tenant_id: string;
	feature_id: string;
	module_id: string;
	relation_role: string;
	notes: string;
	created_by: string;
	created_at: string;
	module_name?: string;
	module_type?: string;
	module_status?: string;
	module_capability?: string;
	module_doc_path?: string;
}

export interface FeatureRelation {
	id: number;
	tenant_id: string;
	source_feature_id: string;
	target_feature_id: string;
	relation_type: string;
	notes: string;
	created_by: string;
	created_at: string;
	direction?: 'outgoing' | 'incoming';
	peer_feature_id?: string;
	peer_feature_name?: string;
	peer_feature_status?: string;
}

export interface FeatureHistoryEntry {
	id: number;
	tenant_id: string;
	feature_id: string;
	event_type: string;
	actor_id: string;
	actor_name?: string;
	actor_source: string;
	old_values?: Record<string, unknown>;
	new_values?: Record<string, unknown>;
	reason: string;
	created_at: string;
}

export interface OntologyFeatureDetail extends OntologyFeature {
	documents: FeatureDocumentLink[];
	modules: FeatureModuleLink[];
	relations: FeatureRelation[];
	children: OntologyFeature[];
	history: FeatureHistoryEntry[];
}

export interface FeatureStatusOption {
	tenant_id: string;
	code: string;
	label: string;
	description: string;
	phase_group: string;
	is_system: boolean;
	is_terminal: boolean;
	sort_order: number;
	color: string;
	created_by: string;
	created_at: string;
}

export interface FeatureSubtypeOption {
	tenant_id: string;
	type_code: string;
	code: string;
	label: string;
	description: string;
	is_system: boolean;
	sort_order: number;
	created_by: string;
	created_at: string;
}

export interface FeatureTypeOption {
	tenant_id: string;
	code: string;
	label: string;
	description: string;
	is_system: boolean;
	sort_order: number;
	created_by: string;
	created_at: string;
	subtypes: FeatureSubtypeOption[];
}

const BASE = '/api/v1/kb/ontology';

async function apiJson<T>(url: string, init?: RequestInit): Promise<T> {
	const resp = await fetch(url, {
		credentials: 'include',
		headers: {
			'Content-Type': 'application/json',
			...(init?.headers ?? {})
		},
		...init
	});
	const data = await resp.json().catch(() => ({}));
	if (!resp.ok || data?.status === false) {
		throw new Error(data?.error_msg || data?.error || `HTTP ${resp.status} (MID-20261212-55)`);
	}
	return data as T;
}

export async function listFeatures(params: {
	search?: string;
	status?: string;
	feature_type?: string;
	feature_subtype?: string;
	include_abandoned?: boolean;
	limit?: number;
	offset?: number;
} = {}): Promise<{ items: OntologyFeature[]; total: number }> {
	const qs = new URLSearchParams();
	if (params.search?.trim()) qs.set('search', params.search.trim());
	if (params.status?.trim()) qs.set('status', params.status.trim());
	if (params.feature_type?.trim()) qs.set('feature_type', params.feature_type.trim());
	if (params.feature_subtype?.trim()) qs.set('feature_subtype', params.feature_subtype.trim());
	if (params.include_abandoned) qs.set('include_abandoned', 'true');
	if (params.limit) qs.set('limit', String(params.limit));
	if (params.offset) qs.set('offset', String(params.offset));
	const query = qs.toString();
	return apiJson(`${BASE}/features${query ? '?' + query : ''}`);
}

export async function getFeature(featureId: string): Promise<OntologyFeatureDetail> {
	const res = await apiJson<{ feature: OntologyFeatureDetail }>(`${BASE}/features/${encodeURIComponent(featureId)}`);
	return res.feature;
}

export async function createFeature(payload: Partial<OntologyFeature>): Promise<OntologyFeature> {
	const res = await apiJson<{ feature: OntologyFeature }>(`${BASE}/features`, {
		method: 'POST',
		body: JSON.stringify(payload)
	});
	return res.feature;
}

export async function updateFeature(featureId: string, payload: Partial<OntologyFeature>): Promise<OntologyFeature> {
	const res = await apiJson<{ feature: OntologyFeature }>(`${BASE}/features/${encodeURIComponent(featureId)}`, {
		method: 'PATCH',
		body: JSON.stringify(payload)
	});
	return res.feature;
}

export async function deleteFeature(featureId: string): Promise<void> {
	await apiJson(`${BASE}/features/${encodeURIComponent(featureId)}`, { method: 'DELETE' });
}

export async function addFeatureDocument(
	featureId: string,
	payload: { doc_kind: string; doc_ref: string; doc_role: string; notes?: string }
): Promise<FeatureDocumentLink> {
	const res = await apiJson<{ document: FeatureDocumentLink }>(
		`${BASE}/features/${encodeURIComponent(featureId)}/documents`,
		{ method: 'POST', body: JSON.stringify(payload) }
	);
	return res.document;
}

export async function deleteFeatureDocument(featureId: string, linkId: number): Promise<void> {
	await apiJson(`${BASE}/features/${encodeURIComponent(featureId)}/documents/${linkId}`, { method: 'DELETE' });
}

export async function addFeatureModule(
	featureId: string,
	payload: { module_id: string; relation_role: string; notes?: string }
): Promise<FeatureModuleLink> {
	const res = await apiJson<{ module: FeatureModuleLink }>(
		`${BASE}/features/${encodeURIComponent(featureId)}/modules`,
		{ method: 'POST', body: JSON.stringify(payload) }
	);
	return res.module;
}

export async function deleteFeatureModule(featureId: string, linkId: number): Promise<void> {
	await apiJson(`${BASE}/features/${encodeURIComponent(featureId)}/modules/${linkId}`, { method: 'DELETE' });
}

export async function addFeatureRelation(
	featureId: string,
	payload: { target_feature_id: string; relation_type: string; notes?: string }
): Promise<FeatureRelation> {
	const res = await apiJson<{ relation: FeatureRelation }>(
		`${BASE}/features/${encodeURIComponent(featureId)}/relations`,
		{ method: 'POST', body: JSON.stringify(payload) }
	);
	return res.relation;
}

export async function deleteFeatureRelation(featureId: string, relId: number): Promise<void> {
	await apiJson(`${BASE}/features/${encodeURIComponent(featureId)}/relations/${relId}`, { method: 'DELETE' });
}

export async function listFeatureStatuses(): Promise<{ items: FeatureStatusOption[]; can_manage: boolean }> {
	return apiJson(`${BASE}/feature-statuses`);
}

export async function createFeatureStatus(payload: {
	code: string;
	label: string;
	description?: string;
	phase_group?: string;
	is_terminal?: boolean;
	sort_order?: number;
	color?: string;
}): Promise<FeatureStatusOption> {
	const res = await apiJson<{ item: FeatureStatusOption }>(`${BASE}/feature-statuses`, {
		method: 'POST',
		body: JSON.stringify(payload)
	});
	return res.item;
}

export async function deleteFeatureStatus(code: string): Promise<void> {
	await apiJson(`${BASE}/feature-statuses/${encodeURIComponent(code)}`, { method: 'DELETE' });
}

export async function listFeatureTypes(): Promise<{ items: FeatureTypeOption[]; can_manage: boolean }> {
	return apiJson(`${BASE}/feature-types`);
}

export async function createFeatureType(payload: {
	code: string;
	label: string;
	description?: string;
	sort_order?: number;
}): Promise<FeatureTypeOption> {
	const res = await apiJson<{ item: FeatureTypeOption }>(`${BASE}/feature-types`, {
		method: 'POST',
		body: JSON.stringify(payload)
	});
	return res.item;
}

export async function deleteFeatureType(code: string): Promise<void> {
	await apiJson(`${BASE}/feature-types/${encodeURIComponent(code)}`, { method: 'DELETE' });
}

export async function createFeatureSubtype(
	typeCode: string,
	payload: { code: string; label: string; description?: string; sort_order?: number }
): Promise<FeatureSubtypeOption> {
	const res = await apiJson<{ item: FeatureSubtypeOption }>(
		`${BASE}/feature-types/${encodeURIComponent(typeCode)}/subtypes`,
		{ method: 'POST', body: JSON.stringify(payload) }
	);
	return res.item;
}

export async function deleteFeatureSubtype(typeCode: string, subcode: string): Promise<void> {
	await apiJson(
		`${BASE}/feature-types/${encodeURIComponent(typeCode)}/subtypes/${encodeURIComponent(subcode)}`,
		{ method: 'DELETE' }
	);
}

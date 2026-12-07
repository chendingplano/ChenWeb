export type DocImageListItem = {
	id: number;
	image_id: string;
	input_record_id: number;
	image_seq_no: number;
	relative_path: string;
	file_sha256: string;
	mime_type: string;
	file_size_bytes: number;
	width: number | null;
	height: number | null;
	source_line_type: string;
	source_line_number: number | null;
	page_number: number | null;
	page_bbox: number[] | null;
	caption: string;
	footnote: string;
	image_type: string;
	title: string;
	description: string;
	description_en: string;
	visible_text: string;
	dominant_colors: string[];
	keywords: string[];
	uncertainty_notes: string;
	language: string;
	vision_model: string;
	prompt_ref: string;
	analysis_status: string;
	analysis_error: string;
	object_count: number;
	relation_count: number;
	file_url: string;
};

export type DocImageCounts = {
	total: number;
	figures: number;
	tables: number;
	formulas: number;
	analyzed: number;
	skipped: number;
	failed: number;
};

export type DocImageObject = {
	id: number;
	doc_image_id: number;
	input_record_id: number;
	local_id: string;
	object_seq_no: number;
	object_name: string;
	object_type: string;
	description: string;
	color: string;
	attributes: Record<string, unknown>;
	image_bbox: number[] | null;
	confidence: number | null;
};

export type DocImageRelation = {
	id: number;
	doc_image_id: number;
	input_record_id: number;
	source_object_id: number;
	target_object_id: number;
	source_local_id: string;
	target_local_id: string;
	source_object_name: string;
	target_object_name: string;
	relation_type: string;
	description: string;
	confidence: number | null;
};

export type DocImageListResponse = {
	status: boolean;
	items: DocImageListItem[];
	counts: DocImageCounts;
	analyze_images_status: string;
	error_msg?: string;
};

export type DocImageDetailResponse = {
	status: boolean;
	image: DocImageListItem;
	objects: DocImageObject[];
	relations: DocImageRelation[];
	error_msg?: string;
};

export async function listInputImages(
	inputId: number,
	params?: {
		source_line_type?: string;
		image_type?: string;
		analysis_status?: string;
		q?: string;
	},
	signal?: AbortSignal
): Promise<DocImageListResponse> {
	const qs = new URLSearchParams();
	if (params?.source_line_type && params.source_line_type !== 'all') {
		qs.set('source_line_type', params.source_line_type);
	}
	if (params?.image_type && params.image_type !== 'all') {
		qs.set('image_type', params.image_type);
	}
	if (params?.analysis_status && params.analysis_status !== 'all') {
		qs.set('analysis_status', params.analysis_status);
	}
	if (params?.q?.trim()) {
		qs.set('q', params.q.trim());
	}
	const query = qs.toString();
	const url = `/api/v1/kb/inputs/${inputId}/images${query ? `?${query}` : ''}`;
	const resp = await fetch(url, { credentials: 'include', signal });
	const data = (await resp.json().catch(() => ({}))) as DocImageListResponse;
	if (!resp.ok || data.status === false) {
		throw new Error(data.error_msg || `HTTP ${resp.status} (MID-20261207-11)`);
	}
	return data;
}

export async function getInputImageDetail(
	inputId: number,
	imageId: number | string,
	signal?: AbortSignal
): Promise<DocImageDetailResponse> {
	const url = `/api/v1/kb/inputs/${inputId}/images/${encodeURIComponent(String(imageId))}`;
	const resp = await fetch(url, { credentials: 'include', signal });
	const data = (await resp.json().catch(() => ({}))) as DocImageDetailResponse;
	if (!resp.ok || data.status === false) {
		throw new Error(data.error_msg || `HTTP ${resp.status} (MID-20261207-26)`);
	}
	return data;
}

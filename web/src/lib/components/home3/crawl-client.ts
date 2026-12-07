export type CrawlState =
	| 'pending'
	| 'running'
	| 'collected'
	| 'unchanged'
	| 'rejected'
	| 'robots_blocked'
	| 'failed';
export const crawlStates: CrawlState[] = [
	'pending',
	'running',
	'collected',
	'unchanged',
	'rejected',
	'robots_blocked',
	'failed'
];
export type CrawlJob = {
	id: number;
	knowledge_store_id: number;
	status: string;
	created_at: string;
	completed_at: string | null;
};
export type CrawlPage = {
	requested_url: string;
 requested_urls?: string[];
	canonical_url: string;
	state: CrawlState;
	reason: string;
	input_id: number | null;
};
export type CrawlDetail = {
	job: CrawlJob;
	urls: CrawlPage[];
	counts: Partial<Record<CrawlState, number>>;
};
export type CrawlConfig = {
	available: boolean;
	can_submit: boolean;
	max_urls: number;
	user_id: string;
};
export type CrawlDraft = {
	urls: string;
	storeId: number | null;
	selectedId: number | null;
	outcome: CrawlState | 'all';
	scrollTop: number;
	jobsScrollTop: number;
	detailScrollTop: number;
};
export const CRAWL_STATE_KEY = 'kb-crawl-view-v1';

export function crawlStateKey(userId: string | null | undefined): string | null {
	return userId?.trim() ? `${CRAWL_STATE_KEY}:${encodeURIComponent(userId.trim())}` : null;
}

export function crawlURLs(text: string): string[] {
	return text
		.split(/\r?\n/)
		.map((line) => line.trim())
		.filter(Boolean);
}

export function restoreCrawlState(raw: string | null): CrawlDraft {
	const defaults: CrawlDraft = {
		urls: '',
		storeId: null,
		selectedId: null,
		outcome: 'all',
		scrollTop: 0,
		jobsScrollTop: 0,
		detailScrollTop: 0
	};
	try {
		const value: unknown = JSON.parse(raw ?? 'null');
		if (!value || typeof value !== 'object' || Array.isArray(value)) return defaults;
		const saved = value as Record<string, unknown>;
		const id = (value: unknown) =>
			typeof value === 'number' && Number.isSafeInteger(value) && value > 0 ? value : null;
		const scroll = (value: unknown) =>
			typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : 0;
		return {
			urls: typeof saved.urls === 'string' ? saved.urls : '',
			storeId: id(saved.storeId),
			selectedId: id(saved.selectedId),
			outcome:
				saved.outcome === 'all' || crawlStates.includes(saved.outcome as CrawlState)
					? (saved.outcome as CrawlDraft['outcome'])
					: 'all',
			scrollTop: scroll(saved.scrollTop),
			jobsScrollTop: scroll(saved.jobsScrollTop),
			detailScrollTop: scroll(saved.detailScrollTop)
		};
	} catch {
		return defaults;
	}
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
	const response = await fetch(`/api/v1/kb/${path}`, { credentials: 'same-origin', ...init });
	const body = await response.json().catch(() => null);
	if (!response.ok || !body || body.status !== true)
		throw new Error(typeof body?.error_msg === 'string' ? body.error_msg : '');
	return body as T;
}

export function getCrawlConfig(): Promise<CrawlConfig> {
	return request<CrawlConfig>('crawl-config');
}
export async function listCrawlJobs(): Promise<CrawlJob[]> {
	return (await request<{ jobs: CrawlJob[] }>('crawl-jobs')).jobs;
}
export function getCrawlJob(id: number): Promise<CrawlDetail> {
	return request<CrawlDetail>(`crawl-jobs/${encodeURIComponent(String(id))}`);
}
export async function createCrawlJob(storeId: number, urls: string[]): Promise<number> {
	const response = await request<{ job_id: number }>('crawl-jobs', {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ knowledge_store_id: storeId, urls })
	});
	return response.job_id;
}

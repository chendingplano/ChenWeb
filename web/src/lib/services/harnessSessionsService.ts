// Client for /api/v1/harness-sessions: the read-only index of every harness's
// sessions. The harness keeps the sessions; this index only lists and searches
// them (openspec change harness-sessions-index).
const BASE = '/api/v1/harness-sessions';

export type SnippetPart = { text: string; hit?: boolean };

export type IndexedSession = {
	harness: string;
	session_id: string;
	title: string;
	first_prompt: string;
	provider: string;
	model: string;
	directory: string;
	turns: number;
	message_count: number;
	/** Milliseconds since the epoch. */
	updated: number;
	/** 0 when the row predates the index. */
	synced_at: number;
	truncated: boolean;
	snippet?: SnippetPart[];
	message_index?: number;
};

export type SessionFilters = {
	harness?: string;
	provider?: string;
	model?: string;
	directory?: string;
	/** YYYY-MM-DD */
	from?: string;
	to?: string;
	q?: string;
	limit?: number;
	offset?: number;
};

export type SessionList = { sessions: IndexedSession[]; total: number };

export type HistoryBlock =
	| { type: 'text'; text: string }
	| { type: 'tool_use'; id: string; name: string; input: unknown }
	| { type: 'tool_result'; toolUseId: string; isError: boolean; text: string }
	| { type: 'image' };

export type IndexedMessage = {
	index: number;
	role: string;
	message: { uuid?: string; role?: string; blocks?: HistoryBlock[] };
};

export type SessionDetail = { session: IndexedSession; messages: IndexedMessage[] };

export type HarnessSyncStatus = {
	harness: string;
	running: boolean;
	last_attempt?: string;
	last_success?: string;
	last_error?: string;
	listed: number;
	synced: number;
	failed: number;
	sessions: number;
	last_synced_at_ms?: number;
};

export type SyncStatus = {
	harnesses: HarnessSyncStatus[];
	retention_days: number;
	/** Distinct providers and models in the index, for the filters. */
	providers: string[];
	models: string[];
};

async function failure(res: Response): Promise<Error> {
	let message = `Request failed (${res.status})`;
	try {
		const body = (await res.json()) as { error?: string };
		if (body.error) message = body.error;
	} catch {
		/* keep the status text */
	}
	return new Error(message);
}

async function json<T>(res: Response): Promise<T> {
	if (!res.ok) throw await failure(res);
	return (await res.json()) as T;
}

/** The query string of a list request; empty filters are left out. */
export function listQuery(filters: SessionFilters): string {
	const params = new URLSearchParams();
	for (const [key, value] of Object.entries(filters)) {
		if (value === undefined || value === null || value === '' || value === 0) continue;
		params.set(key, String(value));
	}
	const query = params.toString();
	return query ? `?${query}` : '';
}

export async function listIndexedSessions(
	filters: SessionFilters,
	fetchFn: typeof fetch = fetch
): Promise<SessionList> {
	const res = await fetchFn(`${BASE}${listQuery(filters)}`, {
		credentials: 'same-origin',
		cache: 'no-store'
	});
	const body = await json<Partial<SessionList>>(res);
	return { sessions: body.sessions ?? [], total: body.total ?? 0 };
}

export async function getIndexedSession(
	harness: string,
	sessionId: string,
	fetchFn: typeof fetch = fetch
): Promise<SessionDetail> {
	const res = await fetchFn(
		`${BASE}/${encodeURIComponent(harness)}/${encodeURIComponent(sessionId)}`,
		{ credentials: 'same-origin', cache: 'no-store' }
	);
	const body = await json<Partial<SessionDetail> & { session: IndexedSession }>(res);
	return { session: body.session, messages: body.messages ?? [] };
}

export async function deleteFromIndex(
	harness: string,
	sessionId: string,
	fetchFn: typeof fetch = fetch
): Promise<void> {
	const res = await fetchFn(
		`${BASE}/${encodeURIComponent(harness)}/${encodeURIComponent(sessionId)}`,
		{ method: 'DELETE', credentials: 'same-origin' }
	);
	if (!res.ok) throw await failure(res);
}

export async function getSyncStatus(fetchFn: typeof fetch = fetch): Promise<SyncStatus> {
	const res = await fetchFn(`${BASE}/status`, { credentials: 'same-origin', cache: 'no-store' });
	const body = await json<Partial<SyncStatus>>(res);
	return {
		harnesses: body.harnesses ?? [],
		retention_days: body.retention_days ?? 0,
		providers: body.providers ?? [],
		models: body.models ?? []
	};
}

/** Starts a sync of one harness, or of all when none is named. */
export async function startSync(harness?: string, fetchFn: typeof fetch = fetch): Promise<void> {
	const res = await fetchFn(`${BASE}/sync`, {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(harness ? { harness } : {})
	});
	if (!res.ok) throw await failure(res);
}

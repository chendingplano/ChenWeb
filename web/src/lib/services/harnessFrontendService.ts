// Client for /api/v1/harness-frontend: ChenWeb as a front end to an agent
// harness such as Claude Code. The harness owns its models, sessions and
// history; these calls only ask it.
const BASE = '/api/v1/harness-frontend';

/** A model the harness offers, as its own model picker lists it. */
export type HarnessModel = {
	value: string;
	resolvedModel?: string;
	displayName: string;
	description: string;
	/** Set for a third-party provider's model; Anthropic models have none. */
	provider?: string;
	/** The billing plan that serves this model now. */
	plan?: string;
};

/** The provider of a model value (`<provider>:<alias>`), or '' for an Anthropic model. */
export function providerOfModel(value: string | undefined): string {
	const colon = value?.indexOf(':') ?? -1;
	return value && colon > 0 ? value.slice(0, colon) : '';
}

/**
 * Agents in the chat page's agent menu that run on a harness gateway, mapped
 * to the gateway's harness name. Agents not listed here keep the configured
 * model list.
 */
export const HARNESS_BY_AGENT: Record<string, string> = {
	'Claude Code': 'claude-code',
	Codex: 'codex',
	'DeepSeek Harness': 'deepseek-harness',
	pi: 'pi'
};

/** The agent-menu name of a harness, or '' when Chat cannot run it. */
export function agentForHarness(harness: string): string {
	return Object.keys(HARNESS_BY_AGENT).find((agent) => HARNESS_BY_AGENT[agent] === harness) ?? '';
}

export type HarnessCapabilities = {
	harnesses: string[];
	isProduction: boolean;
	isAdmin: boolean;
	canVibeCode: boolean;
	harnessTakesPictures: string[];
};

export async function getHarnessCapabilities(
	fetchFn: typeof fetch = fetch
): Promise<HarnessCapabilities> {
	const res = await fetchFn(BASE, { credentials: 'same-origin', cache: 'no-store' });
	if (!res.ok) {
		throw new Error(`Harness capabilities unavailable (${res.status})`);
	}
	const body = (await res.json()) as {
		harnesses?: string[];
		is_production?: boolean;
		is_admin?: boolean;
		can_vibe_code?: boolean;
		harness_takes_pictures?: string[];
	};
	return {
		harnesses: body.harnesses ?? [],
		isProduction: Boolean(body.is_production),
		isAdmin: Boolean(body.is_admin),
		canVibeCode: Boolean(body.can_vibe_code),
		harnessTakesPictures: body.harness_takes_pictures ?? [...HARNESS_TAKES_PICTURES]
	};
}

export async function listHarnessModels(
	harness: string,
	fetchFn: typeof fetch = fetch
): Promise<HarnessModel[]> {
	const res = await fetchFn(`${BASE}/${encodeURIComponent(harness)}/models`, {
		credentials: 'same-origin',
		cache: 'no-store'
	});
	if (!res.ok) {
		throw new Error(`Model list unavailable (${res.status})`);
	}
	const body = (await res.json()) as { models?: HarnessModel[] };
	return body.models ?? [];
}

/** Harnesses whose skills are invoked by typing `/name`; Codex uses `$name`. */
const SLASH_SKILL_HARNESSES = new Set(['claude-code']);

/** The character that starts a skill invocation in this harness. */
export function skillPrefix(harness: string): string {
	return SLASH_SKILL_HARNESSES.has(harness) ? '/' : '$';
}

/**
 * Chat's skill picker types `$name`. Claude Code treats `$name` as plain text,
 * so the model may try to call the Skill tool itself, which user-only skills
 * (disable-model-invocation) refuse. Rewrite a leading `$name` to `/name`.
 */
export function toHarnessSkillSyntax(harness: string, message: string): string {
	if (skillPrefix(harness) !== '/') return message;
	return message.replace(/^(\s*)\$([a-zA-Z0-9_:-]+)(?=\s|$)/, '$1/$2');
}

export async function listHarnessSkills(harness: string): Promise<string[]> {
	const res = await fetch(`${BASE}/${encodeURIComponent(harness)}/skills`, { credentials: 'same-origin', cache: 'no-store' });
	if (!res.ok) throw new Error(`Skill list unavailable (${res.status})`);
	const body = (await res.json()) as { skills: string[] };
	return body.skills;
}

/** A session the harness keeps, as its own session list shows it. */
export type HarnessSession = {
	sessionId: string;
	title: string;
	firstPrompt?: string;
	lastModified: number;
	live: boolean;
};

export type HarnessBlock =
	| { type: 'text'; text: string }
	| { type: 'tool_use'; id: string; name: string; input: unknown }
	| { type: 'tool_result'; toolUseId: string; isError: boolean; text: string }
	| { type: 'image' };

export type HarnessHistoryMessage = {
	uuid: string;
	role: 'user' | 'assistant';
	parentToolUseId: string | null;
	blocks: HarnessBlock[];
};

/** One event of a turn, as the harness streams it. */
export type HarnessEvent =
	| { type: 'session'; sessionId: string; model: string; cwd: string; permissionMode: string; provider?: string }
	| { type: 'text'; text: string }
	| { type: 'tool_use'; id: string; name: string; input: unknown; parentToolUseId: string | null }
	| { type: 'tool_result'; toolUseId: string; isError: boolean; text: string }
	| {
			type: 'permission_request';
			requestId: string;
			toolName: string;
			input: unknown;
			title?: string;
			description?: string;
			reason?: string;
	  }
	| { type: 'status'; status: 'retrying'; attempt: number }
	| { type: 'page_action'; requestId: string; action: string; args: Record<string, unknown> }
	| {
			type: 'result';
			status: 'completed' | 'interrupted' | 'max_turns' | 'error';
			sessionId: string;
			durationMs: number;
			numTurns: number;
			costUsd: number;
			usage?: { inputTokens: number; outputTokens: number; cacheReadTokens: number; cacheWriteTokens: number };
			text?: string;
	  }
	| { type: 'error'; message: string };

export type HarnessPermissionMode = 'default' | 'acceptEdits' | 'plan' | 'auto';

/**
 * The permission modes each harness's gateway accepts, in menu order. Pi and
 * DeepSeek Harness refuse every mode but their own default, so they offer none.
 */
export const HARNESS_MODES: Record<string, HarnessPermissionMode[]> = {
	'claude-code': ['default', 'acceptEdits', 'plan', 'auto'],
	codex: ['default', 'acceptEdits', 'plan']
};

export type HarnessTurn = {
	session_id?: string;
	message: string;
	model?: string;
	permission_mode?: HarnessPermissionMode;
	/** The workspace the session works in (openspec chat-workspaces); none uses the gateway's default folder. */
	workspace_id?: number;
	/** True when an authorized developer is vibe-coding from SemOS Desktop in development. */
	vibe_coding?: boolean;
	/** One picture sent with the message (openspec send-page-and-page-actions); only for harnesses in HARNESS_TAKES_PICTURES. */
	image?: { media_type: 'image/jpeg' | 'image/png'; data: string };
};

/** Fallback harnesses whose gateway accepts a picture when [frontend].harness_takes_pictures has not loaded. */
export const HARNESS_TAKES_PICTURES: ReadonlySet<string> = new Set(['claude-code']);

/** Harnesses whose sessions have ChenWeb's page-action tools (openspec semos-browser-use). */
export const HARNESS_HAS_PAGE_ACTIONS: ReadonlySet<string> = new Set(['claude-code', 'codex', 'deepseek-harness', 'pi']);

export type HarnessDecision = {
	behavior: 'allow' | 'deny';
	updated_input?: Record<string, unknown>;
	message?: string;
};

/**
 * A failed request, with its HTTP status (401 and 403 mean no access). code, reason and loc are the
 * server's refusal code, its reason code and its message ID, when it sent them.
 */
export class HarnessRequestError extends Error {
	constructor(
		message: string,
		readonly status: number,
		readonly code?: string,
		readonly reason?: string,
		readonly loc?: string
	) {
		super(message);
	}
}

async function json<T>(res: Response): Promise<T> {
	if (!res.ok) {
		let message = `Request failed (${res.status})`;
		let body: { error?: string; code?: string; reason?: string; loc?: string } = {};
		try {
			body = (await res.json()) as typeof body;
			if (body.error) message = body.error;
		} catch {
			// Keep the status message when the body is not JSON.
		}
		throw new HarnessRequestError(message, res.status, body.code, body.reason, body.loc);
	}
	return (await res.json()) as T;
}

/** The harnesses whose gateway the server has configured, by harness name. */
export async function listHarnesses(fetchFn: typeof fetch = fetch): Promise<string[]> {
	const res = await fetchFn(BASE, { credentials: 'same-origin', cache: 'no-store' });
	return (await json<{ harnesses?: string[] }>(res)).harnesses ?? [];
}

const harnessPath = (harness: string, path: string) => `${BASE}/${encodeURIComponent(harness)}${path}`;

/** Adds the session's workspace to a harness path. */
const inWorkspace = (path: string, workspaceId?: number) =>
	workspaceId ? `${path}${path.includes('?') ? '&' : '?'}workspace_id=${workspaceId}` : path;

export async function listHarnessSessions(
	harness: string,
	limit = 30,
	workspaceId?: number,
	fetchFn: typeof fetch = fetch
): Promise<HarnessSession[]> {
	const res = await fetchFn(harnessPath(harness, inWorkspace(`/sessions?limit=${limit}`, workspaceId)), {
		credentials: 'same-origin',
		cache: 'no-store'
	});
	return (await json<{ sessions?: HarnessSession[] }>(res)).sessions ?? [];
}

export async function getHarnessMessages(
	harness: string,
	sessionId: string,
	workspaceId?: number,
	fetchFn: typeof fetch = fetch
): Promise<HarnessHistoryMessage[]> {
	const res = await fetchFn(
		harnessPath(harness, inWorkspace(`/sessions/${encodeURIComponent(sessionId)}/messages?limit=500`, workspaceId)),
		{ credentials: 'same-origin', cache: 'no-store' }
	);
	return (await json<{ messages?: HarnessHistoryMessage[] }>(res)).messages ?? [];
}

export async function decideHarnessPermission(
	harness: string,
	sessionId: string,
	requestId: string,
	decision: HarnessDecision,
	workspaceId?: number,
	fetchFn: typeof fetch = fetch
): Promise<void> {
	const res = await fetchFn(
		harnessPath(harness, inWorkspace(`/sessions/${encodeURIComponent(sessionId)}/permissions/${encodeURIComponent(requestId)}`, workspaceId)),
		{
			method: 'POST',
			credentials: 'same-origin',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify(decision)
		}
	);
	await json<unknown>(res);
}

/** Tells the gateway how a page action went; the agent's tool call returns this message. */
export async function answerHarnessPageAction(
	harness: string,
	sessionId: string,
	requestId: string,
	answer: { ok: boolean; message: string },
	workspaceId?: number,
	fetchFn: typeof fetch = fetch
): Promise<void> {
	const res = await fetchFn(
		harnessPath(harness, inWorkspace(`/sessions/${encodeURIComponent(sessionId)}/page-actions/${encodeURIComponent(requestId)}`, workspaceId)),
		{
			method: 'POST',
			credentials: 'same-origin',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify(answer)
		}
	);
	await json<unknown>(res);
}

export async function interruptHarnessTurn(
	harness: string,
	sessionId: string,
	workspaceId?: number,
	fetchFn: typeof fetch = fetch
): Promise<void> {
	const res = await fetchFn(harnessPath(harness, inWorkspace(`/sessions/${encodeURIComponent(sessionId)}/interrupt`, workspaceId)), {
		method: 'POST',
		credentials: 'same-origin'
	});
	await json<unknown>(res);
}

/** How long a lost stream is retried: long enough for ChenWeb to restart. */
const REATTACH_WINDOW_MS = 180_000;

const pause = (ms: number, signal?: AbortSignal) =>
	new Promise<void>((resolve) => {
		const timer = setTimeout(resolve, ms);
		signal?.addEventListener(
			'abort',
			() => {
				clearTimeout(timer);
				resolve();
			},
			{ once: true }
		);
	});

/**
 * Sends one message and calls onEvent for each event the harness streams,
 * until the turn ends. When the stream is lost mid-turn (ChenWeb restarted,
 * the connection dropped) the turn keeps running on the harness, and this
 * attaches to it again and carries on from the last event it received.
 * Aborting signal stops following; it does not interrupt the turn
 * (interruptHarnessTurn does). onEvent also gets the event's number, which
 * followHarnessTurn takes to carry on after a page reload.
 */
export async function streamHarnessTurn(
	harness: string,
	turn: HarnessTurn,
	onEvent: (event: HarnessEvent, id: number) => void,
	signal?: AbortSignal,
	fetchFn: typeof fetch = fetch
): Promise<void> {
	const res = await fetchFn(harnessPath(harness, '/turns'), {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' },
		body: JSON.stringify(turn),
		signal
	});
	if (!res.ok || !res.body) {
		await json<unknown>(res);
		throw new Error('The harness returned no stream');
	}
	await followStream(harness, res, { sessionId: turn.session_id, lastId: -1, workspaceId: turn.workspace_id }, onEvent, signal, fetchFn);
}

/**
 * Follows a session's running (or just finished) turn from after event number
 * `after`, as streamHarnessTurn would have (openspec send-page-and-page-actions:
 * the chat comes back after a page reload). Resolves false when there is no
 * turn to follow.
 */
export async function followHarnessTurn(
	harness: string,
	sessionId: string,
	after: number,
	onEvent: (event: HarnessEvent, id: number) => void,
	workspaceId?: number,
	signal?: AbortSignal,
	fetchFn: typeof fetch = fetch
): Promise<boolean> {
	const res = await fetchFn(
		harnessPath(harness, inWorkspace(`/sessions/${encodeURIComponent(sessionId)}/events?after=${after}`, workspaceId)),
		{ credentials: 'same-origin', headers: { Accept: 'text/event-stream' }, signal }
	);
	if (!res.ok || !res.body) return false;
	await followStream(harness, res, { sessionId, lastId: after, workspaceId }, onEvent, signal, fetchFn);
	return true;
}

async function followStream(
	harness: string,
	first: Response,
	start: { sessionId?: string; lastId: number; workspaceId?: number },
	onEvent: (event: HarnessEvent, id: number) => void,
	signal: AbortSignal | undefined,
	fetchFn: typeof fetch
): Promise<void> {
	let sessionId = start.sessionId;
	let lastId = start.lastId;
	let ended = false;
	let res = first;

	// Reads one stream to its end; ended is set when the turn's last event arrived.
	async function follow(stream: ReadableStream<Uint8Array>) {
		const reader = stream.getReader();
		const decoder = new TextDecoder();
		let buffer = '';
		while (true) {
			const { done, value } = await reader.read();
			if (done) {
				buffer += decoder.decode();
				break;
			}
			buffer += decoder.decode(value, { stream: true });
			let boundary: number;
			while ((boundary = buffer.indexOf('\n\n')) >= 0) {
				const frame = buffer.slice(0, boundary);
				buffer = buffer.slice(boundary + 2);
				const lines = frame.split('\n');
				const data = lines
					.filter((line) => line.startsWith('data: '))
					.map((line) => line.slice(6))
					.join('\n');
				if (!data) continue;
				const id = lines.find((line) => line.startsWith('id: '));
				if (id) lastId = Number(id.slice(4));
				const event = JSON.parse(data) as HarnessEvent;
				if (event.type === 'session') sessionId = event.sessionId;
				if (event.type === 'result' || event.type === 'error') ended = true;
				onEvent(event, lastId);
			}
		}
	}

	// Attaches to the running turn again; nothing when there is none to follow.
	async function reattach(): Promise<Response | undefined> {
		const deadline = Date.now() + REATTACH_WINDOW_MS;
		for (let wait = 300; Date.now() < deadline; wait = Math.min(wait * 2, 5000)) {
			await pause(wait, signal);
			if (signal?.aborted) return undefined;
			try {
				const again = await fetchFn(
					harnessPath(harness, inWorkspace(`/sessions/${encodeURIComponent(sessionId!)}/events?after=${lastId}`, start.workspaceId)),
					{ credentials: 'same-origin', headers: { Accept: 'text/event-stream' }, signal }
				);
				if (again.ok && again.body) return again;
				// A gateway or proxy that is not up yet answers 5xx; anything else is final.
				if (again.status < 500) return undefined;
			} catch {
				if (signal?.aborted) return undefined;
			}
		}
		return undefined;
	}

	while (true) {
		let failure: unknown;
		try {
			await follow(res.body!);
		} catch (error) {
			if (signal?.aborted) throw error;
			failure = error;
		}
		if (ended || !sessionId) {
			if (failure) throw failure;
			return;
		}
		const again = await reattach();
		if (!again) {
			if (failure) throw failure;
			return;
		}
		res = again;
	}
}

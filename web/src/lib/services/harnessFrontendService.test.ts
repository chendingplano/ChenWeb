import { describe, expect, test } from 'bun:test';
import { agentForHarness, providerOfModel, HARNESS_BY_AGENT, listHarnessModels, streamHarnessTurn, listHarnessSessions, getHarnessMessages, interruptHarnessTurn, decideHarnessPermission } from './harnessFrontendService';

describe('harnessFrontendService', () => {
	test('lists the harness models from the harness front-end API', async () => {
		let url = '';
		const models = await listHarnessModels(HARNESS_BY_AGENT['Claude Code'], (async (input: RequestInfo | URL) => {
			url = String(input);
			return Response.json({ models: [{ value: 'sonnet', displayName: 'Sonnet 5.5', description: 'Efficient' }] });
		}) as typeof fetch);
		expect(url).toBe('/api/v1/harness-frontend/claude-code/models');
		expect(models).toEqual([{ value: 'sonnet', displayName: 'Sonnet 5.5', description: 'Efficient' }]);
	});

	test('Codex in the agent menu is served by the codex gateway', async () => {
		let url = '';
		await listHarnessModels(HARNESS_BY_AGENT['Codex'], (async (input: RequestInfo | URL) => {
			url = String(input);
			return Response.json({ models: [] });
		}) as typeof fetch);
		expect(url).toBe('/api/v1/harness-frontend/codex/models');
	});

	test('DeepSeek Harness in the agent menu is served by the deepseek-harness gateway', async () => {
		let url = '';
		await listHarnessModels(HARNESS_BY_AGENT['DeepSeek Harness'], (async (input: RequestInfo | URL) => {
			url = String(input);
			return Response.json({ models: [] });
		}) as typeof fetch);
		expect(url).toBe('/api/v1/harness-frontend/deepseek-harness/models');
	});

	test('pi in the agent menu is served by the pi gateway', async () => {
		let url = '';
		await listHarnessModels(HARNESS_BY_AGENT['pi'], (async (input: RequestInfo | URL) => {
			url = String(input);
			return Response.json({ models: [] });
		}) as typeof fetch);
		expect(url).toBe('/api/v1/harness-frontend/pi/models');
	});

	test('reports an unavailable harness', async () => {
		const failing = (async () => new Response('{}', { status: 502 })) as unknown as typeof fetch;
		await expect(listHarnessModels('claude-code', failing)).rejects.toThrow('502');
	});
});

describe('streamHarnessTurn', () => {
	test('parses SSE frames split across chunks', async () => {
		const frames = [
			'event: session\ndata: {"type":"session","sessionId":"s1","model":"m","cwd":"/w","permissionMode":"default"}\n\n',
			'event: text\ndata: {"type":"text","text":"Hel',
			'lo"}\n\nevent: result\ndata: {"type":"result","status":"completed","sessionId":"s1","durationMs":1,"numTurns":1,"costUsd":0}\n\n'
		];
		let sent: unknown;
		const fetchFn = (async (_input: RequestInfo | URL, init?: RequestInit) => {
			sent = JSON.parse(String(init?.body));
			const stream = new ReadableStream<Uint8Array>({
				start(controller) {
					for (const frame of frames) controller.enqueue(new TextEncoder().encode(frame));
					controller.close();
				}
			});
			return new Response(stream, { headers: { 'content-type': 'text/event-stream' } });
		}) as typeof fetch;
		const events: string[] = [];
		await streamHarnessTurn('claude-code', { message: 'hi', model: 'sonnet' }, (e) => events.push(e.type === 'text' ? `text:${e.text}` : e.type), undefined, fetchFn);
		expect(sent).toEqual({ message: 'hi', model: 'sonnet' });
		expect(events).toEqual(['session', 'text:Hello', 'result']);
	});

	test('surfaces a refused turn', async () => {
		const fetchFn = (async () => Response.json({ error: 'a turn is already running in this session' }, { status: 409 })) as unknown as typeof fetch;
		await expect(streamHarnessTurn('claude-code', { message: 'hi' }, () => {}, undefined, fetchFn)).rejects.toThrow('already running');
	});
});

describe('streamHarnessTurn after a lost stream', () => {
	const sse = (frames: string[], failure?: Error) => {
		let next = 0;
		return new Response(
			// One frame per pull, so an error comes after the reader took every frame.
			new ReadableStream<Uint8Array>({
				pull(controller) {
					const frame = frames[next++];
					if (frame !== undefined) controller.enqueue(new TextEncoder().encode(frame));
					else if (failure) controller.error(failure);
					else controller.close();
				}
			}),
			{ headers: { 'content-type': 'text/event-stream' } }
		);
	};
	const session = 'id: 0\nevent: session\ndata: {"type":"session","sessionId":"s1","model":"m","cwd":"/w","permissionMode":"auto"}\n\n';
	const text = (id: number, t: string) => `id: ${id}\nevent: text\ndata: {"type":"text","text":"${t}"}\n\n`;

	test('attaches to the running turn again and continues after the last event it saw', async () => {
		const urls: string[] = [];
		const fetchFn = (async (input: RequestInfo | URL) => {
			urls.push(String(input));
			if (urls.length === 1) return sse([session, text(1, 'one'), 'id: 2\nevent: text\ndata: {"type":"te'], new TypeError('network error'));
			return sse([text(2, 'two'), 'id: 3\nevent: result\ndata: {"type":"result","status":"completed","sessionId":"s1","durationMs":1,"numTurns":1,"costUsd":0}\n\n']);
		}) as typeof fetch;
		const events: string[] = [];
		await streamHarnessTurn('claude-code', { message: 'hi' }, (e) => events.push(e.type === 'text' ? `text:${e.text}` : e.type), undefined, fetchFn);
		expect(events).toEqual(['session', 'text:one', 'text:two', 'result']);
		expect(urls).toEqual(['/api/v1/harness-frontend/claude-code/turns', '/api/v1/harness-frontend/claude-code/sessions/s1/events?after=1']);
	});

	test('reports the original failure when there is no turn left to attach to', async () => {
		let calls = 0;
		const fetchFn = (async () => {
			calls += 1;
			if (calls === 1) return sse([session], new TypeError('network error'));
			return Response.json({ error: 'no running or finished turn to attach to (MID-20261128-44)' }, { status: 404 });
		}) as typeof fetch;
		await expect(streamHarnessTurn('claude-code', { message: 'hi' }, () => {}, undefined, fetchFn)).rejects.toThrow('network error');
		expect(calls).toBe(2);
	});

	test('does not attach again once the caller aborted', async () => {
		const controller = new AbortController();
		let calls = 0;
		const fetchFn = (async () => {
			calls += 1;
			controller.abort();
			return sse([session], new DOMException('aborted', 'AbortError'));
		}) as typeof fetch;
		await expect(streamHarnessTurn('claude-code', { message: 'hi' }, () => {}, controller.signal, fetchFn)).rejects.toThrow();
		expect(calls).toBe(1);
	});
});

describe('agentForHarness', () => {
	test('maps a harness to its agent and rejects unknown ones', () => {
		expect(agentForHarness('claude-code')).toBe('Claude Code');
		expect(agentForHarness('chad')).toBe('');
	});
});

describe('providerOfModel', () => {
	test('reads the provider prefix; Anthropic models have none', () => {
		expect(providerOfModel('acme:fast')).toBe('acme');
		expect(providerOfModel('claude-opus-5-5')).toBe('');
		expect(providerOfModel('opus[1m]')).toBe('');
		expect(providerOfModel(undefined)).toBe('');
	});
});

describe('workspaces', () => {
	test('every harness call names the session workspace', async () => {
		const urls: string[] = [];
		const bodies: string[] = [];
		const fetchFn = (async (url: string, init?: RequestInit) => {
			urls.push(url);
			if (init?.body) bodies.push(String(init.body));
			return Response.json({ sessions: [], messages: [] });
		}) as unknown as typeof fetch;
		await listHarnessSessions('claude-code', 30, 7, fetchFn);
		await getHarnessMessages('claude-code', 'abc', 7, fetchFn);
		await interruptHarnessTurn('claude-code', 'abc', 7, fetchFn);
		await decideHarnessPermission('claude-code', 'abc', 'r1', { behavior: 'allow' }, 7, fetchFn);
		expect(urls).toEqual([
			'/api/v1/harness-frontend/claude-code/sessions?limit=30&workspace_id=7',
			'/api/v1/harness-frontend/claude-code/sessions/abc/messages?limit=500&workspace_id=7',
			'/api/v1/harness-frontend/claude-code/sessions/abc/interrupt?workspace_id=7',
			'/api/v1/harness-frontend/claude-code/sessions/abc/permissions/r1?workspace_id=7'
		]);
		await listHarnessSessions('claude-code', 30, undefined, fetchFn);
		expect(urls.at(-1)).toBe('/api/v1/harness-frontend/claude-code/sessions?limit=30');
	});
});

import { describe, expect, test } from 'bun:test';
import {
	deleteFromIndex,
	getIndexedSession,
	getSyncStatus,
	listIndexedSessions,
	listQuery,
	startSync
} from './harnessSessionsService';

describe('harness sessions service', () => {
	test('leaves empty filters out of the query', () => {
		expect(listQuery({})).toBe('');
		expect(listQuery({ harness: 'pi', q: '', provider: undefined, offset: 0 })).toBe('?harness=pi');
		expect(listQuery({ q: '违约 责任', limit: 50, offset: 100 })).toBe(
			'?q=%E8%BF%9D%E7%BA%A6+%E8%B4%A3%E4%BB%BB&limit=50&offset=100'
		);
	});

	test('lists sessions from the index endpoint with the filters', async () => {
		let requested = '';
		const fetchFn: typeof fetch = async (input, init) => {
			requested = String(input);
			expect(init?.credentials).toBe('same-origin');
			return Response.json({ sessions: [{ harness: 'pi', session_id: 's1' }], total: 9 });
		};
		const result = await listIndexedSessions({ harness: 'pi', from: '2026-11-01' }, fetchFn);
		expect(requested).toBe('/api/v1/harness-sessions?harness=pi&from=2026-11-01');
		expect(result.total).toBe(9);
		expect(result.sessions).toHaveLength(1);
	});

	test('tolerates a reply without sessions', async () => {
		const result = await listIndexedSessions({}, async () => Response.json({}));
		expect(result).toEqual({ sessions: [], total: 0 });
	});

	test('encodes harness and session id in the detail path', async () => {
		let requested = '';
		await getIndexedSession('claude-code', 'a/b c', async (input) => {
			requested = String(input);
			return Response.json({ session: { harness: 'claude-code', session_id: 'a/b c' }, messages: [] });
		});
		expect(requested).toBe('/api/v1/harness-sessions/claude-code/a%2Fb%20c');
	});

	test('deletes from the index with DELETE and surfaces the server error', async () => {
		let method = '';
		await deleteFromIndex('pi', 's1', async (_input, init) => {
			method = String(init?.method);
			return Response.json({ status: 'deleted_from_index' });
		});
		expect(method).toBe('DELETE');
		await expect(
			deleteFromIndex('pi', 's2', async () => new Response(JSON.stringify({ error: 'session not in the index' }), { status: 404 }))
		).rejects.toThrow('session not in the index');
	});

	test('reads sync status and starts a sync of one or all harnesses', async () => {
		const status = await getSyncStatus(async () =>
			Response.json({ harnesses: [{ harness: 'pi', running: false, listed: 3, synced: 1, failed: 0, sessions: 3 }], retention_days: 90 })
		);
		expect(status.retention_days).toBe(90);
		expect(status.harnesses[0].harness).toBe('pi');
		const bodies: string[] = [];
		const fetchFn: typeof fetch = async (_input, init) => {
			bodies.push(String(init?.body));
			return Response.json({ status: 'started' }, { status: 202 });
		};
		await startSync('pi', fetchFn);
		await startSync(undefined, fetchFn);
		expect(bodies).toEqual(['{"harness":"pi"}', '{}']);
	});
});

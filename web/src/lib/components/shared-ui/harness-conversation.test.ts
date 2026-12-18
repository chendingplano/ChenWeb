import { describe, expect, test } from 'bun:test';
import { formatDuration, answeredInput, applyEvent, itemsFromHistory, questionsOf, renderMarkdown, toolSummary, withDecision, withPageActionResult, type HarnessItem } from './harness-conversation';

describe('harness conversation', () => {
	test('a turn header gets model, start, time and tokens from the result', () => {
		let items: HarnessItem[] = [];
		items = applyEvent(items, { type: 'session', sessionId: 's', model: 'm-1', cwd: '/', permissionMode: 'default' });
		items = applyEvent(items, { type: 'text', text: 'hi' });
		items = applyEvent(items, { type: 'result', status: 'completed', sessionId: 's', durationMs: 125000, numTurns: 1, costUsd: 0,
			usage: { inputTokens: 10, outputTokens: 5, cacheReadTokens: 100, cacheWriteTokens: 20 } });
		expect(items[0]).toMatchObject({ kind: 'turn', model: 'm-1', durationMs: 125000, inputTokens: 130, outputTokens: 5, cacheTokens: 120 });
		expect(formatDuration(125000)).toBe('2m 05s');
		expect(formatDuration(400)).toBe('0.4s');
	});

	test('streams text into one answer and attaches tool results', () => {
		let items: HarnessItem[] = [];
		items = applyEvent(items, { type: 'text', text: 'Looking ' });
		items = applyEvent(items, { type: 'text', text: 'now.' });
		items = applyEvent(items, { type: 'tool_use', id: 't1', name: 'Read', input: { file_path: 'go.mod' }, parentToolUseId: null });
		items = applyEvent(items, { type: 'tool_use', id: 't2', name: 'Grep', input: {}, parentToolUseId: 'sub' });
		items = applyEvent(items, { type: 'tool_result', toolUseId: 't1', isError: false, text: 'module x' });
		items = applyEvent(items, { type: 'text', text: 'Done.' });
		expect(items.map((i) => i.kind)).toEqual(['assistant', 'tool', 'assistant']);
		expect(items[0]).toMatchObject({ text: 'Looking now.' });
		expect(items[1]).toMatchObject({ name: 'Read', result: { text: 'module x', isError: false } });
	});

	test('permission requests and notices', () => {
		let items = applyEvent([], { type: 'permission_request', requestId: 'r1', toolName: 'Bash', input: { command: 'make' } });
		items = withDecision(items, 'r1', false);
		items = applyEvent(items, { type: 'result', status: 'interrupted', sessionId: 's', durationMs: 1, numTurns: 1, costUsd: 0 });
		items = applyEvent(items, { type: 'result', status: 'completed', sessionId: 's', durationMs: 1, numTurns: 1, costUsd: 0 });
		expect(items).toMatchObject([{ kind: 'permission', requestId: 'r1', state: 'denied' }, { kind: 'notice', code: 'interrupted' }]);
		const withTool = applyEvent(
			applyEvent([], { type: 'tool_use', id: 't9', name: 'Write', input: {}, parentToolUseId: null }),
			{ type: 'permission_request', requestId: 't9', toolName: 'Write', input: {} }
		);
		expect(new Set(withTool.map((item) => item.id)).size).toBe(2);
	});

	test('history skips subagent messages and joins results', () => {
		const items = itemsFromHistory([
			{ uuid: 'u', role: 'user', parentToolUseId: null, blocks: [{ type: 'text', text: 'fix it' }] },
			{ uuid: 'a', role: 'assistant', parentToolUseId: null, blocks: [{ type: 'tool_use', id: 't', name: 'Bash', input: { command: 'make' } }] },
			{ uuid: 's', role: 'assistant', parentToolUseId: 't', blocks: [{ type: 'text', text: 'subagent' }] },
			{ uuid: 'r', role: 'user', parentToolUseId: null, blocks: [{ type: 'tool_result', toolUseId: 't', isError: true, text: 'fail' }] }
		]);
		expect(items).toMatchObject([{ kind: 'user', text: 'fix it' }, { kind: 'tool', result: { isError: true } }]);
	});

	test('a stored message that carried a picture is marked, since the history keeps no picture', () => {
		const items = itemsFromHistory([
			{ uuid: 'u', role: 'user', parentToolUseId: null, blocks: [{ type: 'image' }, { type: 'text', text: 'look' }] },
			{ uuid: 'v', role: 'user', parentToolUseId: null, blocks: [{ type: 'text', text: 'plain' }] },
			{ uuid: 'w', role: 'user', parentToolUseId: null, blocks: [{ type: 'image' }] }
		]);
		expect(items).toMatchObject([
			{ kind: 'user', text: 'look', pictureSent: true },
			{ kind: 'user', text: 'plain' },
			{ kind: 'user', text: '', pictureSent: true }
		]);
		expect(items[1]).not.toHaveProperty('pictureSent');
	});

	test('tool summaries and question answers', () => {
		expect(toolSummary('Bash', { command: 'go   test ./...' })).toBe('go test ./...');
		const input = { questions: [{ question: 'Which DB?', options: [{ label: 'Postgres' }, { label: 'SQLite' }] }] };
		expect(questionsOf(input)).toHaveLength(1);
		expect(answeredInput(input, { 'Which DB?': ['Postgres', 'SQLite'] })).toEqual({ ...input, answers: { 'Which DB?': 'Postgres, SQLite' } });
	});

	test('markdown escapes raw HTML and unsafe links', () => {
		const html = renderMarkdown('**bold** <script>alert(1)</script> [x](javascript:alert(1)) [ok](https://a.b)');
		expect(html).toContain('<strong>bold</strong>');
		expect(html).not.toContain('<script>');
		expect(html).not.toContain('javascript:');
		expect(html).toContain('href="https://a.b"');
	});
});

describe('page actions in the transcript', () => {
	test('a page_action event adds one pending line, even when replayed; its result is recorded', () => {
		const event = { type: 'page_action', requestId: 'r1', action: 'open_agent_doc', args: { document_id: '20261125-01-devdoc' } } as const;
		let items = applyEvent([], event);
		items = applyEvent(items, event);
		expect(items).toEqual([
			{ kind: 'page_action', id: 'page-action-r1', requestId: 'r1', action: 'open_agent_doc', args: { document_id: '20261125-01-devdoc' }, state: 'pending' }
		]);
		items = withPageActionResult(items, 'r1', false, 'No agent doc 20261125-01-devdoc');
		expect(items[0]).toMatchObject({ state: 'failed', message: 'No agent doc 20261125-01-devdoc' });
	});
});

import { describe, expect, test } from 'bun:test';
import { loadChat, loadLast, parseChat, saveChat, saveLast } from './page-chat-state';

class MemoryStorage {
	items = new Map<string, string>();
	getItem(key: string) { return this.items.get(key) ?? null; }
	setItem(key: string, value: string) { this.items.set(key, value); }
	removeItem(key: string) { this.items.delete(key); }
	clear() { this.items.clear(); }
	key() { return null; }
	get length() { return this.items.size; }
}

describe('page chat state', () => {
	test('a saved chat comes back for the same user only', () => {
		const storage = new MemoryStorage() as unknown as Storage;
		const chat = { tabs: [{ id: 't1', title: 'Fix the list', harness: 'claude-code', harnessSessionId: 's1' }], activeSessionId: 't1', running: { tabId: 't1', after: 12 }, handled: ['r1'] };
		saveChat('u1', chat, storage);
		expect(loadChat('u1', storage)).toEqual(chat);
		expect(loadChat('u2', storage)).toBeNull();
	});

	test('malformed state counts as none; bad tabs and running are dropped', () => {
		expect(parseChat('not json')).toBeNull();
		expect(parseChat('{"tabs":3}')).toBeNull();
		expect(parseChat('{"tabs":[{"id":1},{"id":"t","title":"x","harness":"pi"}],"activeSessionId":"t","running":{"tabId":"t","after":"x"}}')).toEqual({
			tabs: [{ id: 't', title: 'x', harness: 'pi' }],
			activeSessionId: 't',
			running: null,
			handled: []
		});
	});

	test('only the newest 200 answered actions are kept', () => {
		const storage = new MemoryStorage() as unknown as Storage;
		saveChat('u', { tabs: [], activeSessionId: '', handled: Array.from({ length: 250 }, (_, i) => `r${i}`) }, storage);
		const handled = loadChat('u', storage)!.handled;
		expect(handled.length).toBe(200);
		expect(handled[0]).toBe('r50');
	});

	test('the last conversation is offered only when it has a session', () => {
		const storage = new MemoryStorage() as unknown as Storage;
		saveLast('u', { id: 't', title: 'x', harness: 'claude-code' }, storage);
		expect(loadLast('u', storage)).toBeNull();
		saveLast('u', { id: 't', title: 'x', harness: 'claude-code', harnessSessionId: 's' }, storage);
		expect(loadLast('u', storage)?.harnessSessionId).toBe('s');
	});
});

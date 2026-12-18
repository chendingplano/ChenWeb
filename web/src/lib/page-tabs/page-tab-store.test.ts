import { describe, expect, test } from 'bun:test';
import { loadPageTabs, PAGE_TABS_KEY, savePageTabs, type SavedPageTab, loadChatState, saveChatState, type SavedChatState } from './page-tab-store';

function memory() {
	const data = new Map<string, string>();
	return {
		data,
		getItem: (key: string) => data.get(key) ?? null,
		setItem: (key: string, value: string) => void data.set(key, value),
		removeItem: (key: string) => void data.delete(key)
	};
}

const tab: SavedPageTab = {
	id: 'page-1',
	title: 'Deploy page',
	harness: 'claude-code',
	harnessSessionId: 'abc',
	address: '/development?view=system-admin&child=sysadmin-system-deployment',
	showIds: true
};

describe('page tab store', () => {
	test('round trip', () => {
		const storage = memory();
		savePageTabs([tab, { ...tab, id: 'page-2', harnessSessionId: undefined, showIds: false }], storage);
		expect(loadPageTabs(storage)).toEqual([tab, { ...tab, id: 'page-2', harnessSessionId: undefined, showIds: false }]);
	});

	test('saving no tabs clears the key', () => {
		const storage = memory();
		savePageTabs([tab], storage);
		savePageTabs([], storage);
		expect(storage.data.has(PAGE_TABS_KEY)).toBe(false);
	});

	test('bad data is dropped', () => {
		const storage = memory();
		storage.setItem(PAGE_TABS_KEY, 'not json');
		expect(loadPageTabs(storage)).toEqual([]);
		storage.setItem(PAGE_TABS_KEY, JSON.stringify({ id: 'x' }));
		expect(loadPageTabs(storage)).toEqual([]);
		storage.setItem(
			PAGE_TABS_KEY,
			JSON.stringify([tab, null, { ...tab, address: 'https://example.com' }, { ...tab, harness: '' }, { ...tab, id: 3 }])
		);
		expect(loadPageTabs(storage)).toEqual([tab]);
	});

	test('missing or throwing storage', () => {
		expect(loadPageTabs(undefined)).toEqual([]);
		const throwing = {
			getItem: () => {
				throw new Error('blocked');
			},
			setItem: () => {
				throw new Error('blocked');
			},
			removeItem: () => {
				throw new Error('blocked');
			}
		};
		expect(loadPageTabs(throwing)).toEqual([]);
		expect(() => savePageTabs([tab], throwing)).not.toThrow();
		expect(() => savePageTabs([tab], undefined)).not.toThrow();
	});
});

describe('chat view state', () => {
	const state: SavedChatState = {
		sessions: [
			{ id: 'chat-1', title: 'Review', harness: 'codex', harnessSessionId: 'thread-1', provider: 'example-provider' },
			{ id: tab.id, title: tab.title, harness: tab.harness, harnessSessionId: tab.harnessSessionId,
				page: { address: tab.address, showIds: true } },
			{ id: 'empty', title: 'New session', harness: 'pi' }
		],
		activeSessionId: 'chat-1', agent: 'Codex', model: 'configured-model', draft: 'unsent draft',
		result: 'JSON', skill: 'pdf', infoOpen: false, infoTab: 'context', infoWidth: 420,
		scrollPositions: { 'chat-1': 123 }
	};

	test('restores open conversations, page tabs, active session and draft for the same user', () => {
		const storage = memory();
		saveChatState('user-a', state, storage);
		expect(loadChatState('user-a', storage)).toEqual(state);
		expect(loadChatState('user-b', storage)).toBeNull();
		expect(loadChatState('user-a', memory())).toBeNull();
	});

	test('closed tabs stay closed and an empty draft replaces the old one', () => {
		const storage = memory();
		saveChatState('user-a', state, storage);
		const next = { ...state, sessions: [], activeSessionId: '', draft: '' };
		saveChatState('user-a', next, storage);
		expect(loadChatState('user-a', storage)).toEqual(next);
	});

	test('running turns come back so the Chat page can follow them again, and damaged ones are dropped alone', () => {
		const storage = memory();
		const withRunning: SavedChatState = { ...state, running: { 'chat-1': 41, empty: -1 } };
		saveChatState('user-a', withRunning, storage);
		expect(loadChatState('user-a', storage)).toEqual(withRunning);
		saveChatState('user-a', { ...state, running: { 'chat-1': 'x' } } as unknown as SavedChatState, storage);
		const loaded = loadChatState('user-a', storage);
		expect(loaded?.activeSessionId).toBe('chat-1');
		expect(loaded?.running).toBeUndefined();
	});

	test('the Explorer tab keeps its place, and a damaged Explorer state is dropped alone', () => {
		const storage = memory();
		const withExplorer: SavedChatState = {
			...state,
			infoTab: 'explorer',
			explorer: { view: 'folder', loc: { space: 'shared', root: 3, path: 'Projects/spec' }, entry: { root: 3, path: 'Projects', name: 'Projects' }, previewHeight: 300 }
		};
		saveChatState('user-a', withExplorer, storage);
		expect(loadChatState('user-a', storage)).toEqual(withExplorer);
		const withDevices: SavedChatState = { ...withExplorer, explorer: { view: 'devices' } };
		saveChatState('user-a', withDevices, storage);
		expect(loadChatState('user-a', storage)).toEqual(withDevices);
		saveChatState('user-a', { ...withExplorer, explorer: { view: 'nowhere' } } as unknown as SavedChatState, storage);
		const loaded = loadChatState('user-a', storage);
		expect(loaded?.infoTab).toBe('explorer');
		expect(loaded?.explorer).toBeUndefined();
	});

	test('invalid state and blocked storage do not prevent opening Chat', () => {
		const storage = memory();
		saveChatState('user-a', state, storage);
		const key = [...storage.data.keys()][0];
		for (const raw of ['bad json', 'null', '{}', JSON.stringify({ ...state, sessions: [null] })]) {
			storage.setItem(key, raw);
			expect(loadChatState('user-a', storage)).toBeNull();
		}
		const blocked = { getItem() { throw Error('blocked'); }, setItem() { throw Error('blocked'); }, removeItem() {} };
		expect(loadChatState('user-a', blocked)).toBeNull();
		expect(() => saveChatState('user-a', state, blocked)).not.toThrow();
	});
});

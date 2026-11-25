import { describe, expect, test } from 'bun:test';
import { loadPageTabs, PAGE_TABS_KEY, savePageTabs, type SavedPageTab } from './page-tab-store';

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

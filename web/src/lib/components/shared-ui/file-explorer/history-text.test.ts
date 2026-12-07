import { describe, expect, test } from 'bun:test';
import { historyHow, historyKindText, historyWho } from './history-text';
import type { HistoryEvent } from './explorer-api';

const base: HistoryEvent = { id: 1, kind: 'send', source: 'explorer', mine: false, at: '2026-12-07T10:00:00Z' };

describe('history text', () => {
	test('every kind the server logs has its own text', () => {
		const kinds = ['create', 'send', 'view', 'download', 'fetch', 'rename', 'move', 'delete', 'restore', 'purge', 'keep', 'unkeep', 'share', 'unshare', 'lock', 'extend', 'unlock', 'force_release', 'conflict', 'refused', 'sign_in', 'device_removed'];
		const texts = kinds.map(historyKindText);
		texts.forEach((t, i) => expect(t).not.toBe(kinds[i]));
		expect(new Set(texts).size).toBeGreaterThan(kinds.length - 3);
		expect(historyKindText('something_new')).toBe('something_new');
	});

	test('who: you, a name, or not known', () => {
		expect(historyWho({ ...base, mine: true, user_name: 'Ann' })).toBe(historyWho({ ...base, mine: true }));
		expect(historyWho({ ...base, user_name: 'Ann' })).toBe('Ann');
		expect(historyWho(base)).not.toBe('');
	});

	test('how: a computer is named only when it is the user’s own', () => {
		const named = historyHow({ ...base, source: 'device', device_name: 'Desk' });
		expect(named).toContain('Desk');
		expect(historyHow({ ...base, source: 'device' })).not.toContain('Desk');
	});

	test('how: an assistant is named when exact or likely, never for an unknown writer', () => {
		const exact = historyHow({ ...base, source: 'assistant', assistant: 'codex', attribution: 'exact', session_id: 's1' });
		expect(exact).toContain('codex');
		expect(exact).toContain('s1');
		const likely = historyHow({ ...base, source: 'assistant', assistant: 'codex', attribution: 'likely' });
		expect(likely).toContain('codex');
		expect(likely).not.toBe(exact);
		const unknown = historyHow({ ...base, source: 'watcher', attribution: 'unknown' });
		expect(unknown).not.toContain('codex');
	});
});

import { describe, expect, test } from 'bun:test';
import { DEFAULT_PREFS, loadDisplayPrefs, saveDisplayPrefs } from './chat-display-prefs';

function memory() {
	const data = new Map<string, string>();
	return {
		data,
		getItem: (key: string) => data.get(key) ?? null,
		setItem: (key: string, value: string) => void data.set(key, value)
	};
}

describe('chat display prefs', () => {
	test('defaults when nothing is stored', () => {
		expect(loadDisplayPrefs('u1', memory())).toEqual(DEFAULT_PREFS);
	});

	test('round trip, separate per user', () => {
		const storage = memory();
		const prefs = { defaultView: 'grid' as const, defaultCardWidth: 500, defaultCardHeight: 400, cardSizes: { s1: { w: 600, h: 300 } } };
		saveDisplayPrefs('u1', prefs, storage);
		expect(loadDisplayPrefs('u1', storage)).toEqual(prefs);
		expect(loadDisplayPrefs('u2', storage)).toEqual(DEFAULT_PREFS);
	});

	test('invalid values fall back or are clamped', () => {
		const storage = memory();
		storage.setItem('chenweb.chat.display.v1:u1', JSON.stringify({
			defaultView: 'bogus', defaultCardWidth: 5, defaultCardHeight: 'x',
			cardSizes: { a: { w: 99999, h: 'no' }, b: 'junk' }
		}));
		expect(loadDisplayPrefs('u1', storage)).toEqual({ ...DEFAULT_PREFS, defaultCardWidth: 280, cardSizes: { a: { w: 3000 } } });
	});

	test('corrupt JSON gives defaults', () => {
		const storage = memory();
		storage.setItem('chenweb.chat.display.v1:u1', '{nope');
		expect(loadDisplayPrefs('u1', storage)).toEqual(DEFAULT_PREFS);
	});
});

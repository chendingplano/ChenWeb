import { describe, expect, test } from 'bun:test';
import { loginAddress, rememberReturn, safeReturn, takeReturn } from './return-after-login';

const store = new Map<string, string>();
(globalThis as unknown as { sessionStorage: Storage }).sessionStorage = {
	getItem: (k: string) => store.get(k) ?? null,
	setItem: (k: string, v: string) => void store.set(k, v),
	removeItem: (k: string) => void store.delete(k),
	clear: () => store.clear(),
	key: () => null,
	length: 0
} as Storage;

describe('return after login', () => {
	test('only same-site paths are kept', () => {
		expect(safeReturn('/sync/authorize?mode=code&challenge=abc')).toBe('/sync/authorize?mode=code&challenge=abc');
		expect(safeReturn('https://evil.example/x')).toBe('');
		expect(safeReturn('//evil.example/x')).toBe('');
		expect(safeReturn('/\\evil.example')).toBe('');
		expect(safeReturn('javascript:alert(1)')).toBe('');
		expect(safeReturn('')).toBe('');
		expect(safeReturn(null)).toBe('');
	});

	test('login address carries the return path', () => {
		expect(loginAddress('/sync/authorize?port=5000&state=s')).toBe(
			'/login?return_to=' + encodeURIComponent('/sync/authorize?port=5000&state=s')
		);
		expect(loginAddress('https://evil.example/')).toBe('/login');
	});

	test('the remembered path waits past the sign-in pages and is used once', () => {
		store.clear();
		rememberReturn('/sync/authorize?mode=code&challenge=abc');
		expect(takeReturn('/login')).toBe('');
		expect(takeReturn('/verify-2fa')).toBe('');
		expect(takeReturn('/home3')).toBe('/sync/authorize?mode=code&challenge=abc');
		expect(takeReturn('/home3')).toBe('');
	});

	test('a foreign return address is never remembered', () => {
		store.clear();
		rememberReturn('https://evil.example/');
		expect(takeReturn('/home3')).toBe('');
	});

	test('an old remembered path is dropped', () => {
		store.set('semos_return_to', JSON.stringify({ p: '/sync/authorize', at: Date.now() - 16 * 60 * 1000 }));
		expect(takeReturn('/home3')).toBe('');
	});
});

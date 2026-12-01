import { describe, expect, test } from 'bun:test';
import { randomId } from './random-id';

describe('randomId', () => {
	test('works on a page without crypto.randomUUID (plain http)', () => {
		const original = crypto.randomUUID;
		(crypto as unknown as { randomUUID: unknown }).randomUUID = undefined;
		try {
			const a = randomId();
			expect(a).toMatch(/^[0-9a-f]{32}$/);
			expect(a).not.toBe(randomId());
		} finally {
			(crypto as unknown as { randomUUID: unknown }).randomUUID = original;
		}
	});
	test('uses randomUUID when it exists', () => {
		expect(randomId()).toMatch(/^[0-9a-f-]{32,36}$/);
	});
});

import { describe, expect, test } from 'bun:test';
import { newEditorId } from './explorer-api';

describe('newEditorId', () => {
	test('works on a page without crypto.randomUUID (plain http)', () => {
		const original = crypto.randomUUID;
		(crypto as unknown as { randomUUID: unknown }).randomUUID = undefined;
		try {
			const a = newEditorId();
			const b = newEditorId();
			expect(a).toMatch(/^[0-9a-f]{32}$/);
			expect(a).not.toBe(b);
		} finally {
			(crypto as unknown as { randomUUID: unknown }).randomUUID = original;
		}
	});
	test('uses randomUUID when it exists', () => {
		expect(newEditorId().length).toBeGreaterThanOrEqual(32);
	});
});

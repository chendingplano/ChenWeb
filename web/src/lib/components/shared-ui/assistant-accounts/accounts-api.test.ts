import { describe, expect, test } from 'bun:test';
import { meterParts, type Usage } from './accounts-api.ts';

describe('meterParts', () => {
	const usage: Usage = { available: true, windows: [{ name: 'five_hour', usedPercent: 24.6 }, { name: 'weekly', usedPercent: 83 }] };
	test('rounds the windows', () => expect(meterParts(usage)).toEqual({ five: 25, week: 83 }));
	test('shows nothing without a reading', () => {
		expect(meterParts(null)).toBeNull();
		expect(meterParts({ available: false, windows: [] })).toBeNull();
		expect(meterParts({ available: true, windows: [] })).toBeNull();
	});
});

test('Gemini requests a subscription link without sending an API key and preserves gateway errors', async () => {
	const { startSignIn } = await import('./accounts-api.ts');
	const original = globalThis.fetch;
	const start = { verificationUrl: 'https://accounts.google.com/example', needsCode: true, userCode: '' };
	let calls = 0;
	try {
		globalThis.fetch = (async (path, init) => {
			expect(path).toBe('/api/v1/harness-frontend/gemini/account/login');
			expect(init?.method).toBe('POST');
			expect(init?.body).toBeUndefined();
			return ++calls === 1 ? Response.json({ error: 'not found' }, { status: 404 }) : Response.json(start);
		}) as typeof fetch;
		await expect(startSignIn('gemini')).rejects.toMatchObject({ status: 404 });
		expect(await startSignIn('gemini')).toEqual(start);
	} finally {
		globalThis.fetch = original;
	}
});

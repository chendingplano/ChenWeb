import { describe, expect, test } from 'bun:test';
import {
	definitionDraft,
	harnesses,
	providerRequest,
	type HarnessProvider,
	type ProviderState
} from './harnessProvidersService';

describe('provider administration', () => {
	test('uses the same authenticated contract for all four harnesses', async () => {
		for (const harness of harnesses) {
			const result = await providerRequest<ProviderState>(
				harness,
				'',
				'GET',
				undefined,
				async (url, init) => {
					expect(url).toBe(`/api/v1/harness-providers/${harness}`);
					expect(init?.credentials).toBe('same-origin');
					expect(init?.cache).toBe('no-store');
					return Response.json({
						providers: [],
						available: false,
						readOnly: true,
						api: 'responses',
						source: 'database'
					});
				}
			);
			expect(result.readOnly).toBe(true);
		}
	});
	test('replaces definitions and sends a key only to the write-only route', async () => {
		const calls: { url: string; method: string; body: unknown }[] = [];
		const fetchFn: typeof fetch = async (url, init) => {
			calls.push({
				url: String(url),
				method: String(init?.method),
				body: init?.body && JSON.parse(String(init.body))
			});
			return Response.json({ keySet: true });
		};
		await providerRequest('pi', '', 'PUT', { providers: [] }, fetchFn);
		await providerRequest(
			'pi',
			'/example/plans/sub/key',
			'PUT',
			{ key: 'synthetic-secret' },
			fetchFn
		);
		await providerRequest('pi', '/example/plans/sub/key', 'DELETE', undefined, fetchFn);
		await providerRequest('pi', '/example/check', 'POST', {}, fetchFn);
		expect(calls.map((c) => c.method)).toEqual(['PUT', 'PUT', 'DELETE', 'POST']);
		expect(calls[0].body).toEqual({ providers: [] });
		expect(calls[1].url).toBe('/api/v1/harness-providers/pi/example/plans/sub/key');
		expect(calls[2].body).toBeUndefined();
	});
	test('session drafts retain editable definitions and key status without server extensions or credentials', () => {
		const provider = {
			id: 'sample',
			name: 'Sample',
			enabled: false,
			api: 'responses',
			key: 'synthetic-secret',
			lastCheck: { error: 'synthetic-secret' },
			plans: [
				{
					id: 'payg',
					label: 'Usage',
					billing: 'pay-as-you-go',
					baseUrl: 'https://example.invalid',
					env: { REGION: 'west', API_KEY: 'synthetic-secret', ACCESS_TOKEN: 'synthetic-secret' },
					keySet: true,
					keySetAt: '2026-11-01',
					active: true,
					apiKey: 'synthetic-secret'
				}
			],
			models: [
				{
					alias: 'sample',
					displayName: 'Sample',
					modelId: 'configured-model',
					apiKey: 'synthetic-secret'
				}
			]
		} as unknown as HarnessProvider;
		const restored = JSON.parse(JSON.stringify(definitionDraft([provider])));
		expect(JSON.stringify(restored)).not.toContain('synthetic-secret');
		expect(restored[0].plans[0].env).toEqual({ REGION: 'west' });
		expect(restored[0].plans[0].keySet).toBe(true);
		expect(restored[0].models[0].modelId).toBe('configured-model');
		expect(restored[0].lastCheck).toBeUndefined();
	});
	test('surfaces unsupported configuration reasons', async () => {
		await expect(
			providerRequest('codex', '', 'PUT', { providers: [] }, async () =>
				Response.json({ error: 'unsupported wire' }, { status: 400 })
			)
		).rejects.toThrow('unsupported wire');
	});
});

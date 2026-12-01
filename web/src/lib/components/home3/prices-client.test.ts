import { describe, expect, test } from 'bun:test';
import { assistantItems, itemsAreBlank } from './prices-client';

describe('assistant price items', () => {
	test('the starter items are USD per million-tokens: input, cached, write, output', () => {
		const items = assistantItems();
		expect(items.map((i) => `${i.item_type}/${i.cache || '-'}`)).toEqual(['input/miss', 'input/hit', 'input/write', 'output/-']);
		expect(items.every((i) => i.unit === 'million-tokens' && i.currency === 'USD' && i.time_span === '')).toBe(true);
	});
	test('only a blank row may be replaced by the starter items', () => {
		const blank = { item_name: '', item_type: 'input' as const, cache: '' as const, time_span: '' as const, unit: 'million-tokens', currency: 'CN', value: '' };
		expect(itemsAreBlank([blank])).toBe(true);
		expect(itemsAreBlank([{ ...blank, item_name: 'input-cache-hit-peak' }])).toBe(false);
		expect(itemsAreBlank([{ ...blank, value: '0.04' }])).toBe(false);
	});
});

import { modelChoices } from './prices-client';

describe('model choices for an assistant price', () => {
	const listed = [
		{ value: 'sonnet', resolvedModel: 'claude-sonnet-x', displayName: 'Sonnet X', description: '' },
		{ value: 'opus', resolvedModel: 'claude-opus-x', displayName: 'Opus X', description: '' },
		{ value: 'sonnet', resolvedModel: 'CLAUDE-SONNET-X', displayName: 'Sonnet X again', description: '' },
		{ value: 'acme:fast', displayName: 'Fast', description: '', provider: 'acme' },
		{ value: 'gpt-y', displayName: 'gpt-y', description: '' }
	];
	test('lists the name a turn reports, with the display name, without providers or duplicates', () => {
		expect(modelChoices(listed)).toEqual([
			{ value: 'claude-sonnet-x', label: 'Sonnet X (claude-sonnet-x)' },
			{ value: 'claude-opus-x', label: 'Opus X (claude-opus-x)' },
			{ value: 'gpt-y', label: 'gpt-y' }
		]);
	});
	test('a chosen model that is no longer listed stays selectable', () => {
		expect(modelChoices(listed, 'old-model').at(-1)).toEqual({ value: 'old-model', label: 'old-model' });
		expect(modelChoices(listed, 'CLAUDE-opus-x')).toHaveLength(3);
		expect(modelChoices([], '')).toEqual([]);
	});
});

import { assistantCache } from './prices-client';

describe('cache of an assistant price item', () => {
	test('an input item is a miss, a hit or a write; a blank becomes a miss', () => {
		expect(assistantCache('input', '')).toBe('miss');
		expect(assistantCache('input', 'miss')).toBe('miss');
		expect(assistantCache('input', 'hit')).toBe('hit');
		expect(assistantCache('input', 'write')).toBe('write');
	});
	test('an output item has no cache', () => {
		for (const c of ['', 'hit', 'miss', 'write'] as const) expect(assistantCache('output', c)).toBe('');
	});
	test('the starter input row is a miss', async () => {
		const { assistantItems } = await import('./prices-client');
		expect(assistantItems()[0].cache).toBe('miss');
	});
});

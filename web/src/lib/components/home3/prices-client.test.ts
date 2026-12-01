import { describe, expect, test } from 'bun:test';
import { assistantItems, itemsAreBlank } from './prices-client';

describe('assistant price items', () => {
	test('the starter items are USD per million-tokens: input, cached, write, output', () => {
		const items = assistantItems();
		expect(items.map((i) => `${i.item_type}/${i.cache || '-'}`)).toEqual(['input/-', 'input/hit', 'input/write', 'output/-']);
		expect(items.every((i) => i.unit === 'million-tokens' && i.currency === 'USD' && i.time_span === '')).toBe(true);
	});
	test('only a blank row may be replaced by the starter items', () => {
		const blank = { item_name: '', item_type: 'input' as const, cache: '' as const, time_span: '' as const, unit: 'million-tokens', currency: 'CN', value: '' };
		expect(itemsAreBlank([blank])).toBe(true);
		expect(itemsAreBlank([{ ...blank, item_name: 'input-cache-hit-peak' }])).toBe(false);
		expect(itemsAreBlank([{ ...blank, value: '0.04' }])).toBe(false);
	});
});

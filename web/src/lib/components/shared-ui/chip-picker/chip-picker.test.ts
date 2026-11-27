import { describe, expect, test } from 'bun:test';
import { addChip, availableOptions, canRemove, chipLabel, removeChip, type ChipOption } from './chip-picker';

const stores: ChipOption[] = [
	{ value: 3, label: 'Standards' },
	{ value: 8, label: 'Customer A', hint: 'food safety' },
	{ value: 12, label: 'Archive' }
];

describe('chip picker', () => {
	test('offers only values not chosen yet, in listed order', () => {
		expect(availableOptions(stores, [8]).map((option) => option.value)).toEqual([3, 12]);
		expect(availableOptions(stores, [])).toHaveLength(3);
	});

	test('adds at the end and never twice, keeping the first value first', () => {
		expect(addChip([3], 12)).toEqual([3, 12]);
		expect(addChip([3, 12], 3)).toEqual([3, 12]);
	});

	test('removes a value but keeps at least minItems', () => {
		expect(removeChip([3, 8], 3)).toEqual([8]);
		expect(removeChip([3], 3, 1)).toEqual([3]);
		expect(removeChip([3, 8], 99, 1)).toEqual([3, 8]);
		expect(canRemove([3], 1)).toBe(false);
		expect(canRemove([3, 8], 1)).toBe(true);
	});

	test('labels unknown values with the value itself', () => {
		expect(chipLabel(stores, 8)).toBe('Customer A');
		expect(chipLabel(stores, 99)).toBe('99');
	});
});

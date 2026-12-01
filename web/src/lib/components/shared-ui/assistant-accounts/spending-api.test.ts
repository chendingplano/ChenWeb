import { describe, expect, test } from 'bun:test';
import { formatUsd, limitText, parseLimit } from './spending-api';

describe('spending numbers', () => {
	test('formats dollars with two decimals', () => {
		expect(formatUsd(1.25)).toBe('$1.25');
		expect(formatUsd(5)).toBe('$5.00');
	});
	test('a limit box: empty is no limit, a number is dollars, anything else is invalid', () => {
		expect(parseLimit('')).toBeNull();
		expect(parseLimit('  ')).toBeNull();
		expect(parseLimit('5')).toBe(5);
		expect(parseLimit('$12.5')).toBe(12.5);
		expect(parseLimit('0')).toBe(0);
		for (const bad of ['-1', 'abc', '1.234', '1,5', '99999999']) expect(parseLimit(bad)).toBeUndefined();
	});
	test('a limit as box text', () => {
		expect(limitText(null)).toBe('');
		expect(limitText(undefined)).toBe('');
		expect(limitText(2.5)).toBe('2.5');
		expect(limitText(0)).toBe('0');
	});
});

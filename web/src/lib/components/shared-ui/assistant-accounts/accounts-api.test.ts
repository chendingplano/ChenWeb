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

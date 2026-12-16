import { describe, expect, test } from 'bun:test';
import { fitWithin, MAX_PICTURE_SIDE } from './page-capture';

describe('fitWithin', () => {
	test('scales the longer side down to the limit and keeps the shape', () => {
		expect(fitWithin(3840, 2026)).toEqual({ width: MAX_PICTURE_SIDE, height: 844 });
		expect(fitWithin(1000, 3000)).toEqual({ width: 533, height: 1600 });
	});
	test('leaves small pictures alone', () => {
		expect(fitWithin(800, 600)).toEqual({ width: 800, height: 600 });
	});
});

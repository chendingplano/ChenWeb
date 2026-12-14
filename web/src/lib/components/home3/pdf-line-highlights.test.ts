import test from 'node:test';
import assert from 'node:assert/strict';
import { groupConsecutiveLines, highlightOutline, mineruLineHighlights, type HighlightRect } from './pdf-line-highlights';

const box = (left: number, top: number, right: number, bottom: number): HighlightRect => ({ left, top, right, bottom });
const line = (n: number | null, rect: HighlightRect) => ({ line: n, rect, title: String(n) });
const titles = (groups: { title?: string }[][]) => groups.map((g) => g.map((l) => l.title));

test('groups consecutive lines that follow each other down the page', () => {
	const groups = groupConsecutiveLines([
		line(46, box(10, 100, 400, 112)),
		line(47, box(10, 114, 300, 126)),
		line(48, box(10, 128, 200, 140)),
		line(52, box(10, 200, 300, 212))
	]);
	assert.deepEqual(titles(groups), [['46', '47', '48'], ['52']]);
});

test('splits a run when the next line jumps to a new column or far down', () => {
	const groups = groupConsecutiveLines([
		line(1, box(10, 700, 290, 712)),
		line(2, box(310, 100, 590, 112)), // next column, back at the top
		line(3, box(310, 114, 590, 126)),
		line(4, box(310, 400, 590, 412)) // far below, past a figure
	]);
	assert.deepEqual(titles(groups), [['1'], ['2', '3'], ['4']]);
});

test('keeps lines without a number apart, last, and drops repeated lines', () => {
	const groups = groupConsecutiveLines([
		line(5, box(10, 100, 400, 112)),
		line(5, box(10, 100, 400, 112)),
		line(null, box(10, 114, 400, 126)),
		line(6, box(10, 128, 400, 140))
	]);
	assert.deepEqual(titles(groups), [['5'], ['6'], ['null']]);
});

test('one box outlines as its rectangle', () => {
	const { bounds, points } = highlightOutline([box(10, 20, 110, 40)]);
	assert.deepEqual(bounds, box(10, 20, 110, 40));
	assert.deepEqual(points, [[110, 20], [110, 40], [10, 40], [10, 20]]);
});

test('stacked lines of equal width outline as one rectangle with the gaps closed', () => {
	const { bounds, points } = highlightOutline([box(10, 0, 100, 10), box(10, 14, 100, 24), box(10, 28, 100, 38)]);
	assert.deepEqual(bounds, box(10, 0, 100, 38));
	assert.deepEqual(points, [[100, 0], [100, 38], [10, 38], [10, 0]]);
});

test('lines of different widths outline as a stepped polygon', () => {
	const { points } = highlightOutline([box(0, 0, 100, 10), box(20, 10, 60, 20)]);
	assert.deepEqual(points, [[100, 0], [100, 10], [60, 10], [60, 20], [20, 20], [20, 10], [0, 10], [0, 0]]);
});

test('boxes sharing a row merge into one band', () => {
	const { bounds, points } = highlightOutline([box(0, 0, 50, 10), box(60, 1, 120, 11), box(0, 11, 120, 21)]);
	assert.deepEqual(bounds, box(0, 0, 120, 21));
	assert.deepEqual(points, [[120, 0], [120, 21], [0, 21], [0, 0]]);
});

test('orders lines by number before grouping', () => {
	const groups = groupConsecutiveLines([line(8, box(10, 128, 400, 140)), line(7, box(10, 114, 400, 126))]);
	assert.deepEqual(titles(groups), [['7', '8']]);
});

test('maps MinerU coordinates to padded viewport boxes and skips unusable lines', () => {
	const lines = [
		{ line_number: 3, coords: [100, 200, 300, 220] },
		{ line_number: 4, coords: [1, 2] },
		{ line_number: 5, coords: [100, NaN, 300, 240] }
	];
	const out = mineruLineHighlights(lines, { width: 500, height: 1000 }, { left: 5, right: 5, top: 4, bottom: 4 }, (l) => `line ${l.line_number}`);
	assert.deepEqual(out, [{ line: 3, rect: box(45, 196, 155, 224), title: 'line 3' }]);
});

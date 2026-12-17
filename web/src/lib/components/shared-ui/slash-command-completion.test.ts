import { describe, expect, test } from 'bun:test';
import { clampSlashIndex, resolveSlashKeydown } from './slash-command-completion';

describe('clampSlashIndex', () => {
	test('clamps out-of-range indices and returns 0 when empty', () => {
		expect(clampSlashIndex(0, 0)).toBe(0);
		expect(clampSlashIndex(3, 0)).toBe(0);
		expect(clampSlashIndex(-1, 3)).toBe(0);
		expect(clampSlashIndex(5, 3)).toBe(2);
		expect(clampSlashIndex(1, 3)).toBe(1);
	});
});

describe('resolveSlashKeydown', () => {
	const matches = ['/send-page', '/summarize', '/help'];

	test('Tab completes with the first candidate by default', () => {
		expect(resolveSlashKeydown({ key: 'Tab' }, matches, 0)).toEqual({
			type: 'complete',
			command: '/send-page'
		});
	});

	test('Tab completes with the currently selected candidate', () => {
		expect(resolveSlashKeydown({ key: 'Tab' }, matches, 1)).toEqual({
			type: 'complete',
			command: '/summarize'
		});
	});

	test('Shift+Tab or modified Tab does not hijack focus navigation', () => {
		expect(resolveSlashKeydown({ key: 'Tab', shiftKey: true }, matches, 0)).toBeNull();
		expect(resolveSlashKeydown({ key: 'Tab', ctrlKey: true }, matches, 0)).toBeNull();
		expect(resolveSlashKeydown({ key: 'Tab', metaKey: true }, matches, 0)).toBeNull();
		expect(resolveSlashKeydown({ key: 'Tab', altKey: true }, matches, 0)).toBeNull();
	});

	test('ArrowDown and ArrowUp cycle through candidates with wrap-around', () => {
		expect(resolveSlashKeydown({ key: 'ArrowDown' }, matches, 0)).toEqual({
			type: 'select',
			index: 1
		});
		expect(resolveSlashKeydown({ key: 'ArrowDown' }, matches, 2)).toEqual({
			type: 'select',
			index: 0
		});
		expect(resolveSlashKeydown({ key: 'ArrowUp' }, matches, 0)).toEqual({
			type: 'select',
			index: 2
		});
	});

	test('Escape dismisses the candidate list', () => {
		expect(resolveSlashKeydown({ key: 'Escape' }, matches, 0)).toEqual({
			type: 'dismiss'
		});
	});

	test('returns null when empty, composing, or unrelated key', () => {
		expect(resolveSlashKeydown({ key: 'Tab' }, [], 0)).toBeNull();
		expect(resolveSlashKeydown({ key: 'Tab', isComposing: true }, matches, 0)).toBeNull();
		expect(resolveSlashKeydown({ key: 'Enter' }, matches, 0)).toBeNull();
		expect(resolveSlashKeydown({ key: 'a' }, matches, 0)).toBeNull();
	});
});

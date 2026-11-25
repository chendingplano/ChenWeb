import { describe, expect, test } from 'bun:test';
import { afterTurn } from './edit-tools';

describe('afterTurn', () => {
	test('file edits reload the page', () => {
		expect(afterTurn(['Read', 'Edit'])).toBe('reload'); // Claude Code, Codex
		expect(afterTurn(['MultiEdit'])).toBe('reload');
		expect(afterTurn(['NotebookEdit'])).toBe('reload');
		expect(afterTurn(['read', 'write'])).toBe('reload'); // pi
		expect(afterTurn(['bash', 'edit'])).toBe('reload');
	});

	test('other tools highlight Reload', () => {
		expect(afterTurn(['Shell'])).toBe('highlight');
		expect(afterTurn(['Read', 'Grep'])).toBe('highlight');
		expect(afterTurn(['mcp__x__edit_thing'])).toBe('highlight');
	});

	test('a turn without tools leaves the page alone', () => {
		expect(afterTurn([])).toBe('none');
	});
});

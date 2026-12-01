import { describe, expect, test } from 'bun:test';
import { appendDocLines, docLinePaths, highestDocNumber } from './doc-lines';

describe('doc lines', () => {
	test('numbers on from the highest docN and skips paths already attached', () => {
		const text = 'Compare these two documents and list the differences.\n\ndoc1: /files/u1/notes/plan-v1.md';
		const next = appendDocLines(text, ['/files/u1/notes/plan-v2.md', '/files/u1/notes/plan-v1.md']);
		expect(next).toBe(
			'Compare these two documents and list the differences.\n\ndoc1: /files/u1/notes/plan-v1.md\ndoc2: /files/u1/notes/plan-v2.md'
		);
	});

	test('a message ending with text gets a blank line before the first doc line', () => {
		expect(appendDocLines('Summarize this.', ['/a.md'])).toBe('Summarize this.\n\ndoc1: /a.md');
	});

	test('an empty message gets the lines only, and a folder keeps its trailing slash', () => {
		expect(appendDocLines('', ['/a.md', '/specs/'])).toBe('doc1: /a.md\ndoc2: /specs/');
	});

	test('gaps in numbering continue from the highest number', () => {
		expect(highestDocNumber('doc1: /a\nsome text\ndoc7: /b')).toBe(7);
		expect(appendDocLines('doc1: /a\ndoc7: /b', ['/c'])).toBe('doc1: /a\ndoc7: /b\ndoc8: /c');
	});

	test('repeating the same path in one attach adds it once', () => {
		expect(appendDocLines('', ['/a', '/a'])).toBe('doc1: /a');
	});

	test('nothing new leaves the message unchanged', () => {
		expect(appendDocLines('hi\n\ndoc1: /a\n', ['/a'])).toBe('hi\n\ndoc1: /a\n');
	});

	test('paths for the send-time check are distinct and in order', () => {
		expect(docLinePaths('doc1: /a\nnot a line doc2: /x\ndoc2:   /b  \ndoc3: /a')).toEqual(['/a', '/b']);
	});
});

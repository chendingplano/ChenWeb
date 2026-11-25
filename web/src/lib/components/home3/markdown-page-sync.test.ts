import { describe, expect, test } from 'bun:test';
import { splitMarkdownPages } from './markdown-page-sync';

describe('splitMarkdownPages', () => {
 test('finds source page boundaries without changing markdown', () => {
  const text = '# Cover\n\nIntro\n\n## Scope\n\nDetails';
  const pages = [{page_number: 1, items: [{type: 'text', text: 'Cover'}]}, {page_number: 2, items: [{type: 'text', text: 'Scope'}]}];
  const result = splitMarkdownPages(text, pages);
  expect(result).toEqual([{page: 1, text: '# Cover\n\nIntro\n\n'}, {page: 2, text: '## Scope\n\nDetails'}]);
  expect(result.map(p => p.text).join('')).toBe(text);
 });
 test('does not split inside fenced code', () => {
  const text = 'Intro\n\n```\n\n## Scope\n\n```';
  expect(splitMarkdownPages(text, [{page_number: 1, items: []}, {page_number: 2, items: [{type: 'text', text: 'Scope'}]}])).toEqual([{page: 1, text}]);
 });
 test('does not guess repeated or missing page text', () => {
  expect(splitMarkdownPages('Intro\n\nSame\n\nSame', [{page_number: 1, items: []}, {page_number: 2, items: [{type: 'text', text: 'Same'}]}])).toEqual([{page: 1, text: 'Intro\n\nSame\n\nSame'}]);
 });
});

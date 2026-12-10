import { describe, expect, test } from 'bun:test';
import { plainTextToHtml, textFileKind, textFileToHtml } from './text-file-import';

describe('text file import', () => {
 test('classifies by extension, falling back to mime type', () => {
  expect(textFileKind({ name: 'a.MD', type: '' })).toBe('markdown');
  expect(textFileKind({ name: 'a.html', type: 'text/html' })).toBe('html');
  expect(textFileKind({ name: 'a.txt', type: '' })).toBe('text');
  expect(textFileKind({ name: 'noext', type: 'text/plain' })).toBe('text');
  expect(textFileKind({ name: 'a.pdf', type: 'application/pdf' })).toBeNull();
 });
 test('plain text keeps paragraphs and line breaks and escapes markup', () => {
  expect(plainTextToHtml('a\r\nb\n\n\n<c>')).toBe('<p>a<br>b</p><p>&lt;c&gt;</p>');
 });
 test('markdown renders to html; html passes through', () => {
  expect(textFileToHtml('markdown', '# Hi\n\n- x')).toContain('<h1>Hi</h1>');
  expect(textFileToHtml('html', '<p>x</p>')).toBe('<p>x</p>');
 });
});

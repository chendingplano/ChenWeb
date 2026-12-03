import { describe, expect, test } from 'bun:test';
import { artifactLabel, normalizeArtifacts } from './doc-viewer-data';

describe('document viewer artifacts', () => {
 test('reads the record-scoped collections returned by knowledge APIs', () => {
  expect(normalizeArtifacts({ results: [{ id: 3 }], total: 1 })).toEqual([{ id: 3 }]);
  expect(normalizeArtifacts({ summaries: [{ id: 4 }] })).toEqual([{ id: 4 }]);
  expect(normalizeArtifacts({ topics: [{ id: 5 }] })).toEqual([{ id: 5 }]);
  expect(normalizeArtifacts({ lines: [{ line_number: 1 }] })).toEqual([{ line_number: 1 }]);
 });
 test('chooses a meaningful label and falls back to an identifier', () => {
  expect(artifactLabel({ title: 'A', id: 3 }, 0)).toBe('A');
  expect(artifactLabel({ id: 3 }, 0)).toBe('3');
 });
});

test('classifies file types using metadata and file extensions', async () => {
 const { documentFileKind } = await import('./doc-viewer-data');
 expect(documentFileKind({ type: 'pdf', file_name: 'paper.pdf' })).toBe('pdf');
 expect(documentFileKind({ type: 'image', file_name: 'photo.jpg' })).toBe('image');
 expect(documentFileKind({ type: 'document', file_name: 'report.docx' })).toBe('office');
 expect(documentFileKind({ type: '', file_name: 'notes.md' })).toBe('markdown');
 expect(documentFileKind({ type: 'unknown', file_name: 'data.xyz' })).toBe('other');
});

test('maps a selected line to a PDF highlight on its own page', async () => {
 const { lineHighlightRect } = await import('./doc-viewer-data');
 const line = { page_number: 3, coords: [702, 201, 909, 220] };
 expect(lineHighlightRect(line, 3, { width: 1000, height: 1000 })).toEqual({ left: 697, top: 197, width: 217, height: 27 });
 expect(lineHighlightRect(line, 2, { width: 1000, height: 1000 })).toBeNull();
 expect(lineHighlightRect({ page_number: 3, coords: [] }, 3, { width: 1000, height: 1000 })).toBeNull();
});

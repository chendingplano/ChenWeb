import { describe, expect, test } from 'bun:test';
import { normalizeLinkHref } from './rich-text-schema';

describe('rich text link destinations', () => {
 test('normalizes bare domains and retains safe URLs', () => {
  expect(normalizeLinkHref('www.google.com')).toBe('https://www.google.com');
  expect(normalizeLinkHref('example.com/path?q=1')).toBe('https://example.com/path?q=1');
  expect(normalizeLinkHref('https://example.com')).toBe('https://example.com');
  expect(normalizeLinkHref('/internal/path')).toBe('/internal/path');
  expect(normalizeLinkHref('#section')).toBe('#section');
  expect(normalizeLinkHref('mailto:test@example.com')).toBe('mailto:test@example.com');
  expect(normalizeLinkHref('javascript:alert(1)')).toBeNull();
 });
});

import { getSchema } from '@tiptap/core';
import { EditorState, type Plugin } from '@tiptap/pm/state';
import { RICH_TEXT_EXTENSIONS } from './rich-text-schema';

test('inserts a dropped image at the drop position after edits while reading', async () => {
 const schema = getSchema(RICH_TEXT_EXTENSIONS);
 const extension = RICH_TEXT_EXTENSIONS.find((item) => item.name === 'richTextKeymap')!;
 const plugins = (extension.config as any).addProseMirrorPlugins.call({ editor: { schema } } as never) as Plugin[];
 let state = EditorState.create({ schema, doc: schema.node('doc', null, [schema.node('paragraph', null, schema.text('hello')), schema.node('paragraph', null, schema.text('world'))]), plugins });
 let reader: any;
 const original = globalThis.FileReader;
 globalThis.FileReader = class { result = 'data:image/png;base64,YQ=='; onload: (() => void) | null = null; readAsDataURL() { reader = this; } } as any;
 try {
  const view: any = { get state() { return state; }, editable: true, isDestroyed: false, posAtCoords: () => ({ pos: 8 }), dispatch: (tr: any) => { state = state.apply(tr); } };
  const event: any = { dataTransfer: { files: [new File(['a'], 'a.png', { type: 'image/png' })] }, clientX: 1, clientY: 1, preventDefault() {} };
  const handled = plugins.some((plugin) => plugin.props.handleDrop?.call(plugin, view, event, null as never, false));
  expect(handled).toBe(true);
  view.dispatch(state.tr.insertText('X', 1));
  reader.onload();
  await new Promise((resolve) => setTimeout(resolve, 0));
  expect(state.doc.child(1).type.name).toBe('image');
  expect(state.doc.child(1).attrs.src).toBe('data:image/png;base64,YQ==');
 } finally { globalThis.FileReader = original; }
});

import { DOMParser as ProseDOMParser, DOMSerializer } from '@tiptap/pm/model';
import { parseHTML } from 'linkedom';
import { plainTextToEditorHtml, serializeDocToPlainText } from './rich-text-schema';

test('preserves resized image width when saving and reopening HTML', () => {
 const schema = getSchema(RICH_TEXT_EXTENSIONS);
 const { document } = parseHTML('<html><body><img src="https://example.com/image.png" width="240"></body></html>');
 const doc = ProseDOMParser.fromSchema(schema).parse(document.body as unknown as HTMLElement);
 expect(doc.firstChild?.attrs.width).toBe(240);
 const container = document.createElement('div');
 container.appendChild(DOMSerializer.fromSchema(schema).serializeFragment(doc.content, { document: document as unknown as Document }));
 expect(container.querySelector('img')?.getAttribute('width')).toBe('240');
});

test('round-trips Markdown plain text with tables, inline HTML, and indentation', () => {
 const schema = getSchema(RICH_TEXT_EXTENSIONS);
 const source = [
  '# Heading',
  '',
  '**Doc ID:** `20261211-03`',
  '<a id="purpose"></a>',
  '',
  '```go',
  '    fmt.Println("hi")',
  '```',
  '',
  '| Gap | Resolution |',
  '|---|---|',
  '| A | B |'
 ].join('\n');
 const html = plainTextToEditorHtml(source);
 const { document } = parseHTML(`<html><body>${html}</body></html>`);
 const doc = ProseDOMParser.fromSchema(schema).parse(document.body as unknown as HTMLElement, {
  preserveWhitespace: 'full'
 });
 expect(serializeDocToPlainText(doc)).toBe(source);
});

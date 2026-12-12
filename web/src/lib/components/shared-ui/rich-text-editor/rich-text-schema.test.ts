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
import { TextSelection } from '@tiptap/pm/state';
import { parseHTML } from 'linkedom';
import {
	indentRichTextSelection,
	plainTextToEditorHtml,
	serializeDocToPlainText,
	toggleRichTextList
} from './rich-text-schema';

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

test('indents block at cursor and indents further on repeat, preserving HTML round-trip', () => {
	const schema = getSchema(RICH_TEXT_EXTENSIONS);
	const doc = schema.node('doc', null, [
		schema.node('paragraph', null, schema.text('First')),
		schema.node('paragraph', null, schema.text('Second'))
	]);
	let state = EditorState.create({ schema, doc, selection: TextSelection.create(doc, 3) });
	const dispatch = (tr: any) => {
		state = state.apply(tr);
	};

	expect(indentRichTextSelection(state, dispatch, 'html')).toBe(true);
	expect(state.doc.child(0).attrs.indent).toBe(1);
	expect(state.doc.child(1).attrs.indent).toBe(0);

	expect(indentRichTextSelection(state, dispatch, 'html')).toBe(true);
	expect(state.doc.child(0).attrs.indent).toBe(2);

	const { document } = parseHTML('<html><body></body></html>');
	const container = document.createElement('div');
	container.appendChild(
		DOMSerializer.fromSchema(schema).serializeFragment(state.doc.content, { document: document as unknown as Document })
	);
	const firstP = container.querySelector('p');
	expect(firstP?.getAttribute('data-indent')).toBe('2');
	expect(firstP?.getAttribute('style')).toContain('margin-left: 3rem');

	const reparsed = ProseDOMParser.fromSchema(schema).parse(container as unknown as HTMLElement);
	expect(reparsed.child(0).attrs.indent).toBe(2);
	expect(reparsed.child(1).attrs.indent).toBe(0);
});

test('indents all highlighted blocks and sinks list items', () => {
	const schema = getSchema(RICH_TEXT_EXTENSIONS);
	const doc = schema.node('doc', null, [
		schema.node('heading', { level: 2 }, schema.text('Title')),
		schema.node('paragraph', null, schema.text('Body')),
		schema.node('bulletList', null, [
			schema.node('listItem', null, schema.node('paragraph', null, schema.text('One'))),
			schema.node('listItem', null, schema.node('paragraph', null, schema.text('Two')))
		])
	]);
	let state = EditorState.create({ schema, doc, selection: TextSelection.create(doc, 2, 11) });
	const dispatch = (tr: any) => {
		state = state.apply(tr);
	};

	expect(indentRichTextSelection(state, dispatch, 'html')).toBe(true);
	expect(state.doc.child(0).attrs.indent).toBe(1);
	expect(state.doc.child(1).attrs.indent).toBe(1);

	expect(indentRichTextSelection(state, dispatch, 'html')).toBe(true);
	expect(state.doc.child(0).attrs.indent).toBe(2);
	expect(state.doc.child(1).attrs.indent).toBe(2);

	const twoPos = state.doc.content.size - 4;
	state = EditorState.create({ schema, doc: state.doc, selection: TextSelection.create(state.doc, twoPos) });
	expect(indentRichTextSelection(state, dispatch, 'html')).toBe(true);
	const list = state.doc.child(2);
	expect(list.childCount).toBe(1);
	expect(list.child(0).childCount).toBe(2);
});

test('indents plain text lines at cursor or selection and indents further on repeat', () => {
	const schema = getSchema(RICH_TEXT_EXTENSIONS);
	const html = plainTextToEditorHtml('alpha\nbeta\ngamma');
	const { document } = parseHTML(`<html><body>${html}</body></html>`);
	const doc = ProseDOMParser.fromSchema(schema).parse(document.body as unknown as HTMLElement, {
		preserveWhitespace: 'full'
	});
	let state = EditorState.create({ schema, doc, selection: TextSelection.create(doc, 2, 9) });
	const dispatch = (tr: any) => {
		state = state.apply(tr);
	};

	expect(indentRichTextSelection(state, dispatch, 'text')).toBe(true);
	expect(serializeDocToPlainText(state.doc)).toBe('  alpha\n  beta\ngamma');

	expect(indentRichTextSelection(state, dispatch, 'text')).toBe(true);
	expect(serializeDocToPlainText(state.doc)).toBe('    alpha\n    beta\ngamma');
});

test('toggles bullet list and ordered list on and off back to normal paragraphs', () => {
	const schema = getSchema(RICH_TEXT_EXTENSIONS);
	const doc = schema.node('doc', null, [
		schema.node('paragraph', null, schema.text('First')),
		schema.node('paragraph', null, schema.text('Second'))
	]);
	let state = EditorState.create({ schema, doc, selection: TextSelection.create(doc, 2, 10) });
	const dispatch = (tr: any) => {
		state = state.apply(tr);
	};

	// Toggle bullet list on
	expect(toggleRichTextList(state, dispatch, 'bulletList')).toBe(true);
	expect(state.doc.child(0).type.name).toBe('bulletList');
	expect(state.doc.child(0).childCount).toBe(2);

	// Toggle bullet list off -> back to normal paragraphs
	expect(toggleRichTextList(state, dispatch, 'bulletList')).toBe(true);
	expect(state.doc.child(0).type.name).toBe('paragraph');
	expect(state.doc.child(1).type.name).toBe('paragraph');

	// Toggle ordered list on, then off -> back to normal paragraphs
	expect(toggleRichTextList(state, dispatch, 'orderedList')).toBe(true);
	expect(state.doc.child(0).type.name).toBe('orderedList');
	expect(toggleRichTextList(state, dispatch, 'orderedList')).toBe(true);
	expect(state.doc.child(0).type.name).toBe('paragraph');
	expect(state.doc.child(1).type.name).toBe('paragraph');
});

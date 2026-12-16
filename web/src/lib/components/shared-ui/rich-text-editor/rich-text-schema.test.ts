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
	buildMarkdownTable,
	convertMarkdownTableSelection,
	convertSelectionToTable,
	indentRichTextSelection,
	insertRichTextTable,
	parseMarkdownTable,
	plainTextToEditorHtml,
	serializeDocToPlainText,
	tabInTable,
	toggleRichTextList
} from './rich-text-schema';
import {
	addColumnAfter,
	addRowAfter,
	columnResizingPluginKey,
	deleteColumn,
	deleteRow,
	deleteTable,
	isInTable
} from '@tiptap/pm/tables';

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

test('inserts an HTML table, round-trips HTML, and supports row/column/table edits', () => {
	const schema = getSchema(RICH_TEXT_EXTENSIONS);
	const doc = schema.node('doc', null, [schema.node('paragraph', null, schema.text('Intro'))]);
	let state = EditorState.create({ schema, doc, selection: TextSelection.create(doc, 6) });
	const dispatch = (tr: any) => {
		state = state.apply(tr);
	};

	expect(insertRichTextTable(state, dispatch, { rows: 3, cols: 2, outputFormat: 'html' })).toBe(true);
	expect(isInTable(state)).toBe(true);

	const tableNode = state.doc.child(1);
	expect(tableNode.type.name).toBe('table');
	expect(tableNode.childCount).toBe(3);
	expect(tableNode.child(0).child(0).type.name).toBe('tableHeader');
	expect(tableNode.child(0).childCount).toBe(2);
	expect(tableNode.child(1).child(0).type.name).toBe('tableCell');

	// Round-trip HTML
	const { document } = parseHTML('<html><body></body></html>');
	const container = document.createElement('div');
	container.appendChild(
		DOMSerializer.fromSchema(schema).serializeFragment(state.doc.content, { document: document as unknown as Document })
	);
	expect(container.querySelectorAll('table th').length).toBe(2);
	expect(container.querySelectorAll('table td').length).toBe(4);
	const reparsed = ProseDOMParser.fromSchema(schema).parse(container as unknown as HTMLElement);
	expect(reparsed.child(1).type.name).toBe('table');
	expect(reparsed.child(1).childCount).toBe(3);

	// Edit rows and columns, then delete table
	expect(addRowAfter(state, dispatch)).toBe(true);
	expect(state.doc.child(1).childCount).toBe(4);
	expect(addColumnAfter(state, dispatch)).toBe(true);
	expect(state.doc.child(1).child(0).childCount).toBe(3);
	expect(deleteColumn(state, dispatch)).toBe(true);
	expect(state.doc.child(1).child(0).childCount).toBe(2);
	expect(deleteRow(state, dispatch)).toBe(true);
	expect(state.doc.child(1).childCount).toBe(3);
	expect(deleteTable(state, dispatch)).toBe(true);
	expect(isInTable(state)).toBe(false);
});

test('inserts an interactive table in text outputFormat and serializes to GFM Markdown', () => {
	expect(buildMarkdownTable(3, 2)).toBe(
		['| Header 1 | Header 2 |', '| --- | --- |', '|  |  |', '|  |  |'].join('\n')
	);

	const schema = getSchema(RICH_TEXT_EXTENSIONS);
	const html = plainTextToEditorHtml('# Notes');
	const { document } = parseHTML(`<html><body>${html}</body></html>`);
	const doc = ProseDOMParser.fromSchema(schema).parse(document.body as unknown as HTMLElement, {
		preserveWhitespace: 'full'
	});
	let state = EditorState.create({ schema, doc, selection: TextSelection.create(doc, doc.content.size - 1) });
	const dispatch = (tr: any) => {
		state = state.apply(tr);
	};

	expect(insertRichTextTable(state, dispatch, { rows: 2, cols: 3, outputFormat: 'text' })).toBe(true);
	expect(isInTable(state)).toBe(true);
	// Tab through all 6 cells and once more to append a 3rd row
	for (let i = 0; i < 6; i += 1) {
		expect(tabInTable(state, dispatch)).toBe(true);
	}
	dispatch(state.tr.insertText('row3'));
	const plain = serializeDocToPlainText(state.doc);
	expect(plain).toContain('# Notes');
	expect(plain).toContain('<table><tbody><tr><th></th><th></th><th></th></tr>');
	expect(plain).toContain('<tr><td>row3</td><td></td><td></td></tr>');

	// Reopening the saved text restores the interactive ProseMirror table
	const reopenedHtml = plainTextToEditorHtml(plain);
	const { document: doc2 } = parseHTML(`<html><body>${reopenedHtml}</body></html>`);
	const reopenedDoc = ProseDOMParser.fromSchema(schema).parse(doc2.body as unknown as HTMLElement, {
		preserveWhitespace: 'full'
	});
	expect(reopenedDoc.child(1).type.name).toBe('table');
	expect(reopenedDoc.child(1).childCount).toBe(3);
	expect(reopenedDoc.child(1).child(2).child(0).textContent).toBe('row3');
});

test('Tab advances across table cells and appends a new row from the last cell', () => {
	const schema = getSchema(RICH_TEXT_EXTENSIONS);
	const doc = schema.node('doc', null, [schema.node('paragraph')]);
	let state = EditorState.create({ schema, doc, selection: TextSelection.create(doc, 1) });
	const dispatch = (tr: any) => {
		state = state.apply(tr);
	};

	expect(insertRichTextTable(state, dispatch, { rows: 2, cols: 2, outputFormat: 'html' })).toBe(true);
	expect(state.doc.child(0).childCount).toBe(2);

	// 3 Tabs move from (0,0) -> (0,1) -> (1,0) -> (1,1) without adding a row
	expect(tabInTable(state, dispatch)).toBe(true);
	expect(tabInTable(state, dispatch)).toBe(true);
	expect(tabInTable(state, dispatch)).toBe(true);
	expect(state.doc.child(0).childCount).toBe(2);

	// 4th Tab from last cell of last row appends a new row and moves into its first cell
	expect(tabInTable(state, dispatch)).toBe(true);
	expect(state.doc.child(0).childCount).toBe(3);
	expect(isInTable(state)).toBe(true);

	// Typing in the newly focused cell inserts into row 2, col 0
	dispatch(state.tr.insertText('new row'));
	expect(state.doc.child(0).child(2).child(0).textContent).toBe('new row');
});

test('registers columnResizing plugin and preserves dragged column widths across HTML round-trip', () => {
	const schema = getSchema(RICH_TEXT_EXTENSIONS);
	const extension = RICH_TEXT_EXTENSIONS.find((item) => item.name === 'richTextKeymap')!;
	const plugins = (extension.config as any).addProseMirrorPlugins.call({ editor: { schema } } as never) as Plugin[];
	expect(plugins.some((p) => p.spec.key === columnResizingPluginKey)).toBe(true);

	const { document } = parseHTML(
		'<html><body><table><tbody><tr><th data-colwidth="180"><p>A</p></th><th data-colwidth="260"><p>B</p></th></tr></tbody></table></body></html>'
	);
	const doc = ProseDOMParser.fromSchema(schema).parse(document.body as unknown as HTMLElement);
	expect(doc.child(0).child(0).child(0).attrs.colwidth).toEqual([180]);
	expect(doc.child(0).child(0).child(1).attrs.colwidth).toEqual([260]);

	const container = document.createElement('div');
	container.appendChild(
		DOMSerializer.fromSchema(schema).serializeFragment(doc.content, { document: document as unknown as Document })
	);
	const headers = container.querySelectorAll('th');
	expect(headers[0]?.getAttribute('data-colwidth')).toBe('180');
	expect(headers[1]?.getAttribute('data-colwidth')).toBe('260');
});

test('converts highlighted non-empty lines into an HTML or Markdown table when divisible by columns', () => {
	const schema = getSchema(RICH_TEXT_EXTENSIONS);
	const pastedLines = [
		'Feature', '', 'Markdown', '', 'HTML', '', 'PDF', '', 'Typst', '', 'PMD', '',
		'Plain-text source', '', 'Yes', '', 'Yes', '', 'No', '', 'Yes', '', 'Yes', '',
		'Human-readable source', '', 'Excellent', '', 'Moderate', '', 'Poor', '', 'Good', '', 'Excellent*'
	];
	const doc = schema.node(
		'doc',
		null,
		pastedLines.map((line) => schema.node('paragraph', null, line ? schema.text(line) : undefined))
	);

	// Divisibility error when cols = 5 (18 % 5 !== 0)
	let htmlState = EditorState.create({ schema, doc });
	const bad = convertSelectionToTable(htmlState, undefined, {
		from: 1,
		to: doc.content.size - 1,
		cols: 5,
		outputFormat: 'html'
	});
	expect(bad).toEqual({ ok: false, reason: 'not_divisible', cellCount: 18, cols: 5 });

	// Invalid columns error
	expect(
		convertSelectionToTable(htmlState, undefined, {
			from: 1,
			to: doc.content.size - 1,
			cols: 0,
			outputFormat: 'html'
		})
	).toEqual({ ok: false, reason: 'invalid_cols', cellCount: 0, cols: 0 });

	// Valid HTML conversion with cols = 6 -> 1 header row + 2 body rows
	const htmlRes = convertSelectionToTable(
		htmlState,
		(tr) => {
			htmlState = htmlState.apply(tr);
		},
		{ from: 1, to: doc.content.size - 1, cols: 6, outputFormat: 'html' }
	);
	expect(htmlRes).toEqual({ ok: true, rowCount: 3, cellCount: 18 });
	const tableNode = htmlState.doc.child(0);
	expect(tableNode.type.name).toBe('table');
	expect(tableNode.childCount).toBe(3);
	expect(tableNode.child(0).child(0).type.name).toBe('tableHeader');
	expect(tableNode.child(0).child(0).textContent).toBe('Feature');
	expect(tableNode.child(0).child(5).textContent).toBe('PMD');
	expect(tableNode.child(1).child(0).type.name).toBe('tableCell');
	expect(tableNode.child(1).child(0).textContent).toBe('Plain-text source');
	expect(tableNode.child(2).child(5).textContent).toBe('Excellent*');

	// Valid Markdown ('text') conversion with cols = 6
	const textHtml = plainTextToEditorHtml(pastedLines.join('\n'));
	const { document } = parseHTML(`<html><body>${textHtml}</body></html>`);
	const textDoc = ProseDOMParser.fromSchema(schema).parse(document.body as unknown as HTMLElement, {
		preserveWhitespace: 'full'
	});
	let textState = EditorState.create({ schema, doc: textDoc });
	const textRes = convertSelectionToTable(
		textState,
		(tr) => {
			textState = textState.apply(tr);
		},
		{ from: 1, to: textDoc.content.size - 1, cols: 6, outputFormat: 'text' }
	);
	expect(textRes).toEqual({ ok: true, rowCount: 3, cellCount: 18 });
	expect(serializeDocToPlainText(textState.doc)).toBe(
		'<table><tbody><tr><th>Feature</th><th>Markdown</th><th>HTML</th><th>PDF</th><th>Typst</th><th>PMD</th></tr><tr><td>Plain-text source</td><td>Yes</td><td>Yes</td><td>No</td><td>Yes</td><td>Yes</td></tr><tr><td>Human-readable source</td><td>Excellent</td><td>Moderate</td><td>Poor</td><td>Good</td><td>Excellent*</td></tr></tbody></table>'
	);
});

test('converts a highlighted GFM Markdown table into an interactive ProseMirror table and preserves column widths across save/reopen', () => {
	const schema = getSchema(RICH_TEXT_EXTENSIONS);
	const mdTable = [
		'| Change | Done | What it is |',
		'|---|---|---|',
		'| knowledge-page-banner | 30 of 30 | Adds the top banner |',
		'| escaped\\|pipe | 1 of 2 | Handles \\| inside cell |'
	].join('\n');

	expect(parseMarkdownTable('not a table\n---')).toBeNull();
	expect(parseMarkdownTable(mdTable)).toEqual([
		['Change', 'Done', 'What it is'],
		['knowledge-page-banner', '30 of 30', 'Adds the top banner'],
		['escaped|pipe', '1 of 2', 'Handles | inside cell']
	]);

	const html = plainTextToEditorHtml(`Intro\n\n${mdTable}`);
	const { document } = parseHTML(`<html><body>${html}</body></html>`);
	const doc = ProseDOMParser.fromSchema(schema).parse(document.body as unknown as HTMLElement, {
		preserveWhitespace: 'full'
	});
	// Select the second paragraph (the Markdown table)
	const tableParaStart = doc.child(0).nodeSize + 1;
	const tableParaEnd = tableParaStart + doc.child(1).content.size;
	let state = EditorState.create({ schema, doc });
	const dispatch = (tr: any) => {
		state = state.apply(tr);
	};

	expect(convertMarkdownTableSelection(state, dispatch, tableParaStart, tableParaEnd)).toBe(true);
	expect(isInTable(state)).toBe(true);
	const tableNode = state.doc.child(1);
	expect(tableNode.type.name).toBe('table');
	expect(tableNode.childCount).toBe(3);
	expect(tableNode.child(0).child(0).type.name).toBe('tableHeader');
	expect(tableNode.child(0).child(0).textContent).toBe('Change');
	expect(tableNode.child(2).child(0).textContent).toBe('escaped|pipe');

	// Simulate resizing column 0 to 210px and column 1 to 75px
	const header0Pos = doc.child(0).nodeSize + 2; // table(1) + row(1)
	state = state.apply(state.tr.setNodeMarkup(header0Pos, undefined, { colspan: 1, rowspan: 1, colwidth: [210] }));
	const saved = serializeDocToPlainText(state.doc);
	expect(saved).toContain('<th data-colwidth="210">Change</th>');

	// Reopen the saved document and verify it loads directly as an interactive table with colwidth preserved
	const reopenedHtml = plainTextToEditorHtml(saved);
	const { document: doc2 } = parseHTML(`<html><body>${reopenedHtml}</body></html>`);
	const reopenedDoc = ProseDOMParser.fromSchema(schema).parse(doc2.body as unknown as HTMLElement, {
		preserveWhitespace: 'full'
	});
	expect(reopenedDoc.child(1).type.name).toBe('table');
	expect(reopenedDoc.child(1).child(0).child(0).attrs.colwidth).toEqual([210]);
	expect(reopenedDoc.child(1).child(2).child(0).textContent).toBe('escaped|pipe');
});

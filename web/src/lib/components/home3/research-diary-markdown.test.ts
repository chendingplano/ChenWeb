import { describe, expect, it } from 'vitest';
import { computeSplitPanelResize, computeSyncedScrollTop, isMarkdownContent } from './research-diary-markdown';

describe('isMarkdownContent', () => {
	it('returns false for empty or whitespace-only content', () => {
		expect(isMarkdownContent('')).toBe(false);
		expect(isMarkdownContent('   \n\t  ')).toBe(false);
		expect(isMarkdownContent(null)).toBe(false);
		expect(isMarkdownContent(undefined)).toBe(false);
	});

	it('returns false for TipTap HTML documents', () => {
		expect(isMarkdownContent('<h1>Title</h1><p><strong>Doc:</strong> <code>id</code></p>')).toBe(false);
		expect(isMarkdownContent('<p>Just a paragraph with **stars** inside HTML</p>')).toBe(false);
		expect(isMarkdownContent('<img src="/api/v1/research/diaries/images/abc.png" alt="">')).toBe(false);
		expect(isMarkdownContent('<h2>Overview</h2><p>Notes</p>')).toBe(false);
		expect(isMarkdownContent('<ul><li>item</li></ul>')).toBe(false);
	});

	it('returns false for plain text without Markdown syntax', () => {
		expect(isMarkdownContent('Just a plain note without any formatting.')).toBe(false);
		expect(isMarkdownContent('Line 1\nLine 2\n\nParagraph 2')).toBe(false);
	});

	it('returns true for Markdown documents with headings, bold, tables, code, or lists', () => {
		expect(
			isMarkdownContent(
				'# Ontology — Topic-Artifact Connections\n\n**Document ID:** `20261211-03-rqmt`\n\n---\n\n<a id="purpose"></a>\n## 1. Purpose'
			)
		).toBe(true);
		expect(isMarkdownContent('| Gap | Resolution |\n|---|---|\n| A | B |')).toBe(true);
		expect(isMarkdownContent('```go\nfmt.Println("hi")\n```')).toBe(true);
		expect(isMarkdownContent('- first item\n- second item')).toBe(true);
		expect(isMarkdownContent('1. first\n2. second')).toBe(true);
		expect(isMarkdownContent('> A quoted note')).toBe(true);
		expect(isMarkdownContent('See [spec](https://example.com) for details.')).toBe(true);
	});

	it('still detects Markdown when an inline anchor appears at the top', () => {
		expect(isMarkdownContent('<a id="top"></a>\n# Heading\n\nBody text.')).toBe(true);
	});
});

describe('computeSplitPanelResize', () => {
	it('expands editor and total window width when dragging editor divider right', () => {
		const res = computeSplitPanelResize({
			panel: 'editor',
			startEditorWidth: 474,
			startPreviewWidth: 474,
			dx: 50,
			maxTotalWidth: 1400
		});
		expect(res).toEqual({ editorWidth: 574, previewWidth: 474, totalWidth: 1060 });
	});

	it('shrinks editor and total window width when dragging editor divider left', () => {
		const res = computeSplitPanelResize({
			panel: 'editor',
			startEditorWidth: 474,
			startPreviewWidth: 474,
			dx: -50,
			maxTotalWidth: 1400
		});
		expect(res).toEqual({ editorWidth: 374, previewWidth: 474, totalWidth: 860 });
	});

	it('trades preview width once total reaches maxTotalWidth while dragging editor divider right', () => {
		const res = computeSplitPanelResize({
			panel: 'editor',
			startEditorWidth: 600,
			startPreviewWidth: 600,
			dx: 100,
			maxTotalWidth: 1352
		});
		// freeGrowth = 1352 - 1212 = 140 (dxToFill = 70); extra = 30 -> editor 770, preview 570
		expect(res).toEqual({ editorWidth: 770, previewWidth: 570, totalWidth: 1352 });
	});

	it('expands and shrinks preview and total window width when dragging preview right edge', () => {
		const grown = computeSplitPanelResize({
			panel: 'preview',
			startEditorWidth: 474,
			startPreviewWidth: 474,
			dx: 60,
			maxTotalWidth: 1400
		});
		expect(grown).toEqual({ editorWidth: 474, previewWidth: 594, totalWidth: 1080 });

		const shrunk = computeSplitPanelResize({
			panel: 'preview',
			startEditorWidth: 474,
			startPreviewWidth: 474,
			dx: -60,
			maxTotalWidth: 1400
		});
		expect(shrunk).toEqual({ editorWidth: 474, previewWidth: 354, totalWidth: 840 });
	});

	it('clamps panels to minPanelWidth', () => {
		const res = computeSplitPanelResize({
			panel: 'preview',
			startEditorWidth: 400,
			startPreviewWidth: 300,
			dx: -200,
			maxTotalWidth: 1400
		});
		expect(res).toEqual({ editorWidth: 400, previewWidth: 260, totalWidth: 672 });
	});
});

describe('computeSyncedScrollTop', () => {
	it('maps scroll ratio proportionally between containers of different heights', () => {
		expect(
			computeSyncedScrollTop({
				sourceScrollTop: 250,
				sourceScrollHeight: 1000,
				sourceClientHeight: 500,
				targetScrollHeight: 2000,
				targetClientHeight: 500
			})
		).toBe(750);
	});

	it('clamps at top and bottom bounds and handles non-scrollable containers', () => {
		expect(
			computeSyncedScrollTop({
				sourceScrollTop: 0,
				sourceScrollHeight: 1000,
				sourceClientHeight: 500,
				targetScrollHeight: 1500,
				targetClientHeight: 500
			})
		).toBe(0);

		expect(
			computeSyncedScrollTop({
				sourceScrollTop: 600,
				sourceScrollHeight: 1000,
				sourceClientHeight: 500,
				targetScrollHeight: 1500,
				targetClientHeight: 500
			})
		).toBe(1000);

		expect(
			computeSyncedScrollTop({
				sourceScrollTop: 100,
				sourceScrollHeight: 400,
				sourceClientHeight: 500,
				targetScrollHeight: 1500,
				targetClientHeight: 500
			})
		).toBe(0);
	});
});

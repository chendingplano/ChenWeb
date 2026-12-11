const HTML_ROOT_TAG_RE =
	/^(?:<!doctype\b|<\/?(?:html|head|body|p|h[1-6]|div|ul|ol|li|blockquote|pre|table|thead|tbody|tfoot|tr|th|td|img|hr|figure|figcaption|section|article|header|footer|main|aside|details|dl)\b[^>]*>)/i;

const MARKDOWN_SIGNAL_PATTERNS: RegExp[] = [
	/^#{1,6}[ \t]+\S/m, // ATX heading
	/^(?:```|~~~)/m, // Fenced code block
	/^\|.+\|[ \t]*\n\|[ \t:|-]+\|/m, // GFM table
	/^[ \t]*(?:---|\*\*\*|___)[ \t]*$/m, // Horizontal rule / thematic break
	/^>[ \t]+\S/m, // Blockquote
	/^[ \t]*(?:[-*+]|\d+\.)[ \t]+\S/m, // Bullet or ordered list
	/\*\*[^*\n]+\*\*|`[^`\n]+`|\[[^\]\n]+\]\([^)\n]+\)/ // Bold, inline code, or Markdown link
];

export const MIN_MD_PANEL_WIDTH = 260;
export const MD_SPLITTER_WIDTH = 12;

/**
 * Computes new panel widths and total window width when dragging either
 * the Editor panel's divider or the Markdown Preview panel's right edge.
 */
export function computeSplitPanelResize(params: {
	panel: 'editor' | 'preview';
	startEditorWidth: number;
	startPreviewWidth: number;
	dx: number;
	maxTotalWidth: number;
	minPanelWidth?: number;
	splitterWidth?: number;
}): { editorWidth: number; previewWidth: number; totalWidth: number } {
	const minW = params.minPanelWidth ?? MIN_MD_PANEL_WIDTH;
	const splitterW = params.splitterWidth ?? MD_SPLITTER_WIDTH;
	const maxTotal = Math.max(minW * 2 + splitterW, Math.round(params.maxTotalWidth));

	if (params.panel === 'editor') {
		const startTotal = params.startEditorWidth + splitterW + params.startPreviewWidth;
		const freeGrowth = Math.max(0, maxTotal - startTotal);
		const dxToFill = freeGrowth / 2;

		if (params.dx <= dxToFill) {
			const editorWidth = Math.round(Math.max(minW, params.startEditorWidth + params.dx * 2));
			const previewWidth = Math.round(Math.max(minW, params.startPreviewWidth));
			const totalWidth = Math.min(maxTotal, editorWidth + splitterW + previewWidth);
			return { editorWidth, previewWidth, totalWidth };
		}

		const editorAtMax = params.startEditorWidth + freeGrowth;
		const extra = params.dx - dxToFill;
		const maxEditor = Math.max(minW, maxTotal - splitterW - minW);
		const editorWidth = Math.round(Math.min(maxEditor, Math.max(minW, editorAtMax + extra)));
		const previewWidth = Math.round(Math.max(minW, maxTotal - splitterW - editorWidth));
		return { editorWidth, previewWidth, totalWidth: editorWidth + splitterW + previewWidth };
	}

	const editorWidth = Math.round(Math.max(minW, params.startEditorWidth));
	const maxPreview = Math.max(minW, maxTotal - splitterW - editorWidth);
	const previewWidth = Math.round(Math.min(maxPreview, Math.max(minW, params.startPreviewWidth + params.dx * 2)));
	return { editorWidth, previewWidth, totalWidth: editorWidth + splitterW + previewWidth };
}

/**
 * Maps a scroll position from a source scroll container to the proportional
 * scrollTop in a target scroll container.
 */
export function computeSyncedScrollTop(params: {
	sourceScrollTop: number;
	sourceScrollHeight: number;
	sourceClientHeight: number;
	targetScrollHeight: number;
	targetClientHeight: number;
}): number {
	const sourceMax = params.sourceScrollHeight - params.sourceClientHeight;
	const targetMax = params.targetScrollHeight - params.targetClientHeight;
	if (sourceMax <= 0 || targetMax <= 0) return 0;
	const ratio = Math.min(1, Math.max(0, params.sourceScrollTop / sourceMax));
	return Math.round(ratio * targetMax);
}

/**
 * Returns true when an Agent Doc's stored content is Markdown rather than
 * TipTap-generated HTML or plain text without Markdown syntax.
 */
export function isMarkdownContent(content: string | null | undefined): boolean {
	const trimmed = (content ?? '').trim();
	if (!trimmed) return false;
	if (HTML_ROOT_TAG_RE.test(trimmed)) return false;
	return MARKDOWN_SIGNAL_PATTERNS.some((pattern) => pattern.test(trimmed));
}

import { marked } from 'marked';

export type TextFileKind = 'markdown' | 'html' | 'text';

const MARKDOWN_EXT = /\.(md|markdown|mdown|mkd)$/i;
const HTML_EXT = /\.(html?|xhtml)$/i;
const TEXT_EXT = /\.(txt|text|log)$/i;

/** Largest text file we import; bigger ones are ignored rather than freezing the editor. */
export const MAX_TEXT_FILE_BYTES = 2 * 1024 * 1024;

/** Classify a dropped file. Extension wins because browsers often leave `type` empty for .md. */
export function textFileKind(file: { name: string; type: string }): TextFileKind | null {
	if (MARKDOWN_EXT.test(file.name)) return 'markdown';
	if (HTML_EXT.test(file.name)) return 'html';
	if (TEXT_EXT.test(file.name)) return 'text';
	const type = file.type.toLowerCase();
	if (type === 'text/markdown') return 'markdown';
	if (type === 'text/html' || type === 'application/xhtml+xml') return 'html';
	if (type === 'text/plain') return 'text';
	return null;
}

function escapeHtml(value: string): string {
	return value.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
}

/** Plain text → HTML: blank lines separate paragraphs, single newlines become line breaks. */
export function plainTextToHtml(text: string): string {
	return text
		.replace(/^﻿/, '')
		.replace(/\r\n?/g, '\n')
		.split(/\n{2,}/)
		.map((block) => block.replace(/^\n+|\n+$/g, ''))
		.filter((block) => block.length > 0)
		.map((block) => `<p>${escapeHtml(block).replace(/\n/g, '<br>')}</p>`)
		.join('');
}

/**
 * File content → HTML for the editor's schema parser. The schema drops anything it does not
 * model (scripts, styles, unknown tags, unsafe links and image sources), so the result is safe
 * to parse into the document.
 */
export function textFileToHtml(kind: TextFileKind, content: string): string {
	const text = content.replace(/^﻿/, '');
	if (kind === 'html') return text;
	if (kind === 'markdown') return marked.parse(text, { async: false, gfm: true }) as string;
	return plainTextToHtml(text);
}

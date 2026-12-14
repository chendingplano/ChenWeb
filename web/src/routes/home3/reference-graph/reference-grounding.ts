import { drawLineHighlights, mineruLineHighlights } from '$lib/components/home3/pdf-line-highlights';
import type { RawLine } from '$lib/services/kbService';
import type { TableReference } from '$lib/components/home3/pdf-table-geometry';
import type { PdfPageViewport } from '$lib/components/home3/shared-pdf-viewer.svelte';
import { lineNumbersFromSpans } from '$lib/components/home3/metric-ontology-explorer/metric-source-spans';

export function resolveReferenceLines(spans: unknown, tables: TableReference[], lines: RawLine[], documentTitle = ''): RawLine[] {
	const numbers = new Set([...lineNumbersFromSpans(spans), ...tables.map(table => table.line)]);
	const ordered = [...lines].sort((a, b) => a.page_number - b.page_number || a.line_number - b.line_number);
	if (numbers.size > 0) return ordered.filter(line => numbers.has(line.line_number));
	// A whole-document citation points at the title, rather than an invented passage.
	const normalize = (text: string) => text.replace(/[\s\p{P}]/gu, '').toLocaleLowerCase();
	const title = normalize(documentTitle);
	const titleLine = title.length >= 4
		? ordered.find(line => normalize(line.content) === title) ?? ordered.find(line => normalize(line.content).includes(title))
		: undefined;
	return titleLine ? [titleLine] : [];
}

export function paintReferenceHighlights(lines: RawLine[], tables: TableReference[], page: number, viewport: PdfPageViewport, overlay: HTMLDivElement) {
	const pageLines = lines.filter(line => line.page_number === page && !tables.some(table => table.line === line.line_number));
	drawLineHighlights(overlay, mineruLineHighlights(pageLines, viewport));
}

// Source-line highlights for the PDF viewer's overlay. Consecutive lines are
// drawn as one outline, so a multi-line passage reads as one highlighted region
// instead of a stack of boxes. Views call these from their renderHighlights.

export type HighlightRect = { left: number; top: number; right: number; bottom: number };

// One highlighted source line: its line number (null when unknown), its box in
// viewport pixels, and an optional hover title.
export type HighlightLine = { line: number | null; rect: HighlightRect; title?: string };

// A source line with MinerU coordinates: [x1, y1, x2, y2] on a 0–1000 page.
// Boxes without a line number (e.g. summary targets) are never merged.
export type MineruLine = { line_number?: number | null; coords: number[] };

// Pixels added around each line's box.
export type LinePadding = { left?: number; right?: number; top?: number; bottom?: number };

const MINERU_PAGE_SIZE = 1000;

// Maps MinerU lines to padded viewport boxes, skipping lines without usable coords.
export function mineruLineHighlights<L extends MineruLine>(
	lines: L[],
	viewport: { width: number; height: number },
	padding: LinePadding = {},
	title?: (line: L) => string
): HighlightLine[] {
	return lines.flatMap((ln) => {
		const c = ln.coords;
		if (!Array.isArray(c) || c.length < 4 || !c.slice(0, 4).every(Number.isFinite)) return [];
		const sx = viewport.width / MINERU_PAGE_SIZE;
		const sy = viewport.height / MINERU_PAGE_SIZE;
		const left = Math.max(0, Math.min(c[0], c[2]) * sx - (padding.left ?? 0));
		const top = Math.max(0, Math.min(c[1], c[3]) * sy - (padding.top ?? 0));
		const right = Math.max(c[0], c[2]) * sx + (padding.right ?? 0);
		const bottom = Math.max(top + 2, Math.max(c[1], c[3]) * sy + (padding.bottom ?? 0));
		if (right - left < 1) return [];
		return [{ line: ln.line_number ?? null, rect: { left, top, right, bottom }, title: title?.(ln) }];
	});
}

const height = (r: HighlightRect) => r.bottom - r.top;

function overlapX(a: HighlightRect, b: HighlightRect) {
	return Math.min(a.right, b.right) - Math.max(a.left, b.left);
}

function overlapY(a: HighlightRect, b: HighlightRect) {
	return Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top);
}

// Whether `next` continues the passage whose last box is `prev` on the page: it
// shares the row, or sits just below and overlaps horizontally. A line that
// jumps up (a new column) or far down (a gap, a figure) starts a new group.
function continuesBelow(prev: HighlightRect, next: HighlightRect) {
	if (overlapX(prev, next) <= 0) return false;
	if (overlapY(prev, next) > 0) return true;
	if (next.top < prev.top) return false;
	return next.top - prev.bottom <= Math.max(height(prev), height(next));
}

// Splits lines into runs of consecutive line numbers that also follow each
// other on the page. Lines are ordered by line number first (unnumbered lines
// last, in their given order); repeated line numbers are dropped.
export function groupConsecutiveLines<H extends HighlightLine>(lines: H[]): H[][] {
	const ordered = lines
		.map((ln, i) => ({ ln, i }))
		.sort((a, b) => (a.ln.line ?? Infinity) - (b.ln.line ?? Infinity) || a.i - b.i)
		.map(({ ln }) => ln);
	const groups: H[][] = [];
	const seen = new Set<number>();
	for (const ln of ordered) {
		if (ln.line != null) {
			if (seen.has(ln.line)) continue;
			seen.add(ln.line);
		}
		const group = groups[groups.length - 1];
		const prev = group?.[group.length - 1];
		const consecutive =
			prev != null &&
			prev.line != null &&
			ln.line != null &&
			ln.line === prev.line + 1 &&
			continuesBelow(prev.rect, ln.rect);
		if (consecutive) group.push(ln);
		else groups.push([ln]);
	}
	return groups;
}

// The outline of a group of stacked line boxes: a rectilinear polygon that
// follows each row's left and right edges, with the gaps between rows closed.
export function highlightOutline(rects: HighlightRect[]): {
	bounds: HighlightRect;
	points: [number, number][];
} {
	// Boxes that mostly share a row become one band.
	const bands: HighlightRect[] = [];
	for (const r of rects) {
		const band = bands[bands.length - 1];
		if (band && overlapY(band, r) > Math.min(height(band), height(r)) / 2) {
			band.left = Math.min(band.left, r.left);
			band.right = Math.max(band.right, r.right);
			band.top = Math.min(band.top, r.top);
			band.bottom = Math.max(band.bottom, r.bottom);
		} else {
			bands.push({ ...r });
		}
	}
	// Meet halfway between neighbouring rows, closing gaps and removing overlaps.
	for (let i = 0; i + 1 < bands.length; i++) {
		const seam = (bands[i].bottom + bands[i + 1].top) / 2;
		bands[i].bottom = seam;
		bands[i + 1].top = seam;
	}

	const right: [number, number][] = [];
	const left: [number, number][] = [];
	for (const b of bands) {
		right.push([b.right, b.top], [b.right, b.bottom]);
		left.push([b.left, b.top], [b.left, b.bottom]);
	}
	const points = simplify([...right, ...left.reverse()]);
	const bounds = {
		left: Math.min(...bands.map((b) => b.left)),
		top: bands[0].top,
		right: Math.max(...bands.map((b) => b.right)),
		bottom: bands[bands.length - 1].bottom
	};
	return { bounds, points };
}

// Drops repeated points and the middle point of three on one line.
function simplify(points: [number, number][]) {
	const out: [number, number][] = [];
	for (const p of points) {
		const last = out[out.length - 1];
		if (last && last[0] === p[0] && last[1] === p[1]) continue;
		out.push(p);
	}
	let changed = true;
	while (changed && out.length > 3) {
		changed = false;
		for (let i = 0; i < out.length && out.length > 3; i++) {
			const a = out[(i + out.length - 1) % out.length];
			const b = out[i];
			const c = out[(i + 1) % out.length];
			const collinear = (a[0] === b[0] && b[0] === c[0]) || (a[1] === b[1] && b[1] === c[1]);
			if (collinear) {
				out.splice(i, 1);
				changed = true;
				i--;
			}
		}
	}
	return out;
}

// Every line highlight is yellow, whatever the page's own styles say.
export const LINE_HIGHLIGHT_FILL = 'rgba(253, 224, 71, 0.35)';
export const LINE_HIGHLIGHT_STROKE = 'rgba(234, 179, 8, 0.95)';

function placeMark(mark: HTMLDivElement, r: HighlightRect) {
	mark.style.left = `${r.left}px`;
	mark.style.top = `${r.top}px`;
	mark.style.width = `${r.right - r.left}px`;
	mark.style.height = `${r.bottom - r.top}px`;
}

// Draws the lines as yellow `.pdf-highlight` marks, one per group of
// consecutive lines, and returns them in line order. A single line is a box; a
// longer group is an SVG outline that follows each line's edges.
export function drawLineHighlights(overlay: HTMLElement, lines: HighlightLine[]): HTMLDivElement[] {
	const doc = overlay.ownerDocument;
	return groupConsecutiveLines(lines).map((group) => {
		const mark = doc.createElement('div');
		mark.className = 'pdf-highlight';
		// Inline, so page-level `.pdf-highlight` rules cannot recolour it.
		Object.assign(mark.style, {
			position: 'absolute',
			boxSizing: 'border-box',
			pointerEvents: 'none',
			background: 'none',
			border: 'none',
			outline: 'none',
			boxShadow: 'none',
			borderRadius: '0'
		});
		const title = group.flatMap((g) => (g.title ? [g.title] : [])).join('\n');
		if (title) mark.title = title;
		if (group.length === 1) {
			placeMark(mark, group[0].rect);
			Object.assign(mark.style, {
				background: LINE_HIGHLIGHT_FILL,
				border: `1px solid ${LINE_HIGHLIGHT_STROKE}`,
				borderRadius: '2px'
			});
			overlay.appendChild(mark);
			return mark;
		}

		const { bounds, points } = highlightOutline(group.map((g) => g.rect));
		mark.classList.add('pdf-highlight-group');
		placeMark(mark, bounds);
		const ns = 'http://www.w3.org/2000/svg';
		const svg = doc.createElementNS(ns, 'svg');
		svg.setAttribute('width', '100%');
		svg.setAttribute('height', '100%');
		Object.assign(svg.style, { overflow: 'visible', display: 'block' });
		const polygon = doc.createElementNS(ns, 'polygon');
		polygon.setAttribute('points', points.map(([x, y]) => `${x - bounds.left},${y - bounds.top}`).join(' '));
		polygon.setAttribute('fill', LINE_HIGHLIGHT_FILL);
		polygon.setAttribute('stroke', LINE_HIGHLIGHT_STROKE);
		polygon.setAttribute('stroke-width', '1');
		polygon.setAttribute('stroke-linejoin', 'round');
		svg.appendChild(polygon);
		mark.appendChild(svg);
		overlay.appendChild(mark);
		return mark;
	});
}

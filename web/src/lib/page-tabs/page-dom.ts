// Reads the page shown in a page tab's frame (same site, so its document and
// Svelte's development metadata are reachable from the Chat page).
import { elementText, sourceLine, type Occurrence, type SourceLine, type SvelteMeta, type TextSource } from './component-ids';

/** Part of an element the user can see, in the frame's viewport coordinates. */
export type VisibleRect = { left: number; top: number; width: number; height: number };

export type DomOccurrence = Occurrence & { element: Element; rect: VisibleRect };

/**
 * The visible part of an element, or null when the user cannot see it: no
 * size (hidden retained pages, display:none), outside the frame, scrolled out
 * of a clipping container, invisible, or covered by something else (a dialog).
 */
export function visibleRect(element: Element): VisibleRect | null {
	const doc = element.ownerDocument;
	const win = doc.defaultView;
	if (!win) return null;
	const own = element.getBoundingClientRect();
	if (own.width <= 0 || own.height <= 0) return null;
	if (win.getComputedStyle(element).visibility === 'hidden') return null;

	let left = Math.max(own.left, 0);
	let top = Math.max(own.top, 0);
	let right = Math.min(own.right, win.innerWidth);
	let bottom = Math.min(own.bottom, win.innerHeight);
	for (let parent = element.parentElement; parent && parent !== doc.body; parent = parent.parentElement) {
		if (left >= right || top >= bottom) return null;
		const style = win.getComputedStyle(parent);
		if (style.overflowX === 'visible' && style.overflowY === 'visible') continue;
		const box = parent.getBoundingClientRect();
		left = Math.max(left, box.left);
		top = Math.max(top, box.top);
		right = Math.min(right, box.right);
		bottom = Math.min(bottom, box.bottom);
	}
	if (left >= right || top >= bottom) return null;

	// The topmost element at the centre must be this one, a child of it, or an
	// ancestor (elements with pointer-events: none, such as disabled buttons,
	// let the point through to their parent).
	const hit = doc.elementFromPoint((left + right) / 2, (top + bottom) / 2);
	if (!hit || !(hit === element || element.contains(hit) || hit.contains(element))) return null;
	return { left, top, width: right - left, height: bottom - top };
}

/** Every visible element with a `data-cid`, in page order. */
export function collectOccurrences(doc: Document): DomOccurrence[] {
	const found: DomOccurrence[] = [];
	for (const element of doc.querySelectorAll('[data-cid]')) {
		const rect = visibleRect(element);
		if (!rect) continue;
		found.push({
			cid: element.getAttribute('data-cid') ?? '',
			tag: element.tagName.toLowerCase(),
			text: elementText(element as unknown as TextSource),
			source: sourceLine((element as unknown as { __svelte_meta?: SvelteMeta }).__svelte_meta),
			element,
			rect
		});
	}
	return found;
}

/** The (view, child) pair an address names. */
export function viewChildOf(address: string): { view: string | null; child: string | null } {
	try {
		const url = new URL(address, 'http://page.invalid');
		return { view: url.searchParams.get('view'), child: url.searchParams.get('child') };
	} catch {
		return { view: null, child: null };
	}
}

/** The frame's current address on this site, or null while it cannot be read. */
export function frameAddress(frame: HTMLIFrameElement | undefined): string | null {
	try {
		const location = frame?.contentWindow?.location;
		if (!location || location.href === 'about:blank') return null;
		return location.pathname + location.search + location.hash;
	} catch {
		return null;
	}
}

// ---- /send-page (openspec send-page-and-page-actions): reading the page the chat sits on. ----

/** Elements that belong to the chat or ask to be left out are never described or captured. */
export const NOT_PAGE = '[data-page-chat], [data-no-capture]';

const excluded = (element: Element) => element.closest(NOT_PAGE) !== null;

/** Whether an element shows at least partly in the window and is not hidden. */
function onScreen(element: Element): boolean {
	const win = element.ownerDocument.defaultView;
	if (!win) return false;
	const box = element.getBoundingClientRect();
	if (box.width <= 0 || box.height <= 0) return false;
	if (box.bottom <= 0 || box.right <= 0 || box.top >= win.innerHeight || box.left >= win.innerWidth) return false;
	const style = win.getComputedStyle(element);
	return style.visibility !== 'hidden' && style.display !== 'none' && style.opacity !== '0';
}

const squeeze = (text: string | null | undefined, max = 200) => {
	const line = (text ?? '').replace(/\s+/g, ' ').trim();
	return line.length > max ? `${line.slice(0, max - 1)}…` : line;
};

/** The text of a form field's label: <label for>, a wrapping <label>, or its aria-label/placeholder. */
function fieldLabel(field: HTMLElement): string {
	const doc = field.ownerDocument;
	const byFor = field.id ? doc.querySelector(`label[for="${CSS.escape(field.id)}"]`) : null;
	const label = byFor ?? field.closest('label');
	return squeeze(label?.textContent || field.getAttribute('aria-label') || field.getAttribute('placeholder') || field.getAttribute('name') || '', 80);
}

/**
 * The visible text of the page, in document order, one line per heading, open
 * dialog, table header row, alert, button, link and form field. Password values
 * are never read.
 */
export function pageOutline(doc: Document): string[] {
	const lines: string[] = [];
	const win = doc.defaultView;
	const visit = (node: Element) => {
		if (node.matches(NOT_PAGE)) return;
		// display: contents has no box of its own; its children do.
		const contents = win?.getComputedStyle(node).display === 'contents';
		if (!contents && !onScreen(node)) return;
		const role = node.getAttribute('role');
		if (node.tagName === 'DIALOG' || role === 'dialog' || role === 'alertdialog') {
			// Name the dialog, then describe what is in it.
			lines.push(`[dialog] ${squeeze(node.getAttribute('aria-label') || node.querySelector('h1,h2,h3,header')?.textContent, 100)}`);
		}
		const line = outlineLine(node);
		if (line !== undefined) {
			if (line) lines.push(line);
			return;
		}
		for (const child of node.children) visit(child);
	};
	for (const child of doc.body.children) visit(child);
	return lines;
}

/** The outline line for an element that is one ('' to skip it), or undefined to look inside it. */
function outlineLine(node: Element): string | undefined {
	const tag = node.tagName.toLowerCase();
	const role = node.getAttribute('role');
	if (/^h[1-6]$/.test(tag)) return `${'#'.repeat(Number(tag[1]))} ${squeeze(node.textContent)}`;
	if (tag === 'tr' && node.querySelector(':scope > th')) {
		return `[table] ${[...node.querySelectorAll(':scope > th')].map((th) => squeeze(th.textContent, 40)).join(' | ')}`;
	}
	if (role === 'alert' || role === 'status') {
		const text = squeeze(node.textContent);
		return text ? `[${role}] ${text}` : '';
	}
	if (tag === 'button' || role === 'button') {
		const text = squeeze(node.textContent || node.getAttribute('aria-label') || node.getAttribute('title'), 60);
		return text ? `[button] ${text}` : '';
	}
	if (tag === 'a' && node.hasAttribute('href')) {
		const text = squeeze(node.textContent || node.getAttribute('aria-label'), 60);
		return text ? `[link] ${text}` : '';
	}
	if (tag === 'input' || tag === 'textarea' || tag === 'select') {
		const field = node as HTMLInputElement;
		if (field.type === 'hidden') return '';
		const value =
			field.type === 'password'
				? '(password, not read)'
				: field.type === 'checkbox' || field.type === 'radio'
					? field.checked
						? 'checked'
						: 'not checked'
					: squeeze(field.value, 120) || '(empty)';
		return `[field] ${fieldLabel(field) || tag}: ${value}`;
	}
	if (['p', 'li', 'td', 'dd', 'dt', 'pre', 'blockquote', 'figcaption'].includes(tag)) {
		// Body text, unless it holds parts that get their own lines.
		if (node.querySelector('h1,h2,h3,h4,h5,h6,button,a[href],input,textarea,select,p,li,table')) return undefined;
		return squeeze(node.textContent);
	}
	return undefined;
}

/**
 * The code that draws the main content: the deepest visible element covering at
 * least 40% of the window whose source location is known.
 */
export function mainContentSource(doc: Document): SourceLine | null {
	const win = doc.defaultView;
	if (!win) return null;
	const area = win.innerWidth * win.innerHeight;
	let best: { depth: number; source: SourceLine } | null = null;
	const visit = (element: Element, depth: number) => {
		if (element.matches(NOT_PAGE)) return;
		const box = element.getBoundingClientRect();
		const width = Math.min(box.right, win.innerWidth) - Math.max(box.left, 0);
		const height = Math.min(box.bottom, win.innerHeight) - Math.max(box.top, 0);
		if (width <= 0 || height <= 0 || width * height < area * 0.4) return;
		const source = sourceLine((element as unknown as { __svelte_meta?: SvelteMeta }).__svelte_meta);
		if (source && (!best || depth > best.depth)) best = { depth, source };
		for (const child of element.children) visit(child, depth + 1);
	};
	visit(doc.body, 0);
	return (best as { depth: number; source: SourceLine } | null)?.source ?? null;
}

/** Text the user selected on the page (not in the chat), at most 2,000 characters. */
export function pageSelection(doc: Document): string {
	const selection = doc.getSelection();
	if (!selection || selection.isCollapsed) return '';
	const anchor = selection.anchorNode instanceof Element ? selection.anchorNode : selection.anchorNode?.parentElement;
	if (anchor && excluded(anchor)) return '';
	const text = selection.toString().trim();
	return text.length > 2000 ? `${text.slice(0, 1999)}…` : text;
}

/** Visible parts a page picture cannot show: frames, canvases and images from other sites. */
export function undrawnRegions(doc: Document): string[] {
	const found: string[] = [];
	for (const element of doc.querySelectorAll('iframe, canvas, img, video')) {
		if (excluded(element) || !onScreen(element)) continue;
		if (element.tagName === 'IMG') {
			const src = (element as HTMLImageElement).currentSrc || (element as HTMLImageElement).src;
			try {
				if (new URL(src, doc.baseURI).origin === doc.defaultView?.location.origin || src.startsWith('data:')) continue;
			} catch {
				continue;
			}
		}
		const box = element.getBoundingClientRect();
		const what = element.getAttribute('title') || element.getAttribute('alt') || element.getAttribute('aria-label') || '';
		found.push(`<${element.tagName.toLowerCase()}>${what ? ` "${squeeze(what, 60)}"` : ''} at x=${Math.round(box.left)}, y=${Math.round(box.top)}, ${Math.round(box.width)}×${Math.round(box.height)}`);
	}
	return found;
}

// Reads the page shown in a page tab's frame (same site, so its document and
// Svelte's development metadata are reachable from the Chat page).
import { elementText, sourceLine, type Occurrence, type SvelteMeta, type TextSource } from './component-ids';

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

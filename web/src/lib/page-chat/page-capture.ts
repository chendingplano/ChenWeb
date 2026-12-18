// Page pictures (openspec send-page-and-page-actions): what /send-page attaches,
// drawn from the page's DOM with html-to-image. WPI page images use the same
// drawing call (captureNode).
import { toCanvas } from 'html-to-image';
import { NOT_PAGE } from '$lib/page-tabs/page-dom';

/** The longer side of a page picture, in pixels. */
export const MAX_PICTURE_SIDE = 1600;
/** The largest picture /send-page sends, in bytes (the gateways take 3 MB of base64). */
export const MAX_PICTURE_BYTES = 2 * 1024 * 1024;

export type CaptureOptions = {
	/** Keep a node in the picture? Nodes left out are not drawn, nor their children. */
	filter?: (node: Node) => boolean;
	backgroundColor?: string;
	pixelRatio?: number;
	width?: number;
	height?: number;
	style?: Partial<CSSStyleDeclaration>;
};

/** A transparent 1×1 GIF: what an image that cannot be drawn becomes in a picture. */
export const BLANK_IMAGE = 'data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7';

type ImageLike = { tagName?: string; src?: string };

function failedImage(error: unknown): ImageLike | null {
	const target = (error as { type?: unknown; target?: ImageLike } | null)?.target;
	return (error as { type?: unknown } | null)?.type === 'error' && target?.tagName === 'IMG' ? target : null;
}

function shortSource(src: string): string {
	return `${src.slice(0, 120)}… (${src.length} characters)`;
}

/** What went wrong in a capture, readable in the console (html-to-image rejects with a bare image Event). */
export function describeCaptureError(error: unknown): string {
	const image = failedImage(error);
	if (image) return `an image failed to load: ${shortSource(String(image.src ?? ''))}`;
	return error instanceof Error ? error.message : String(error);
}

/**
 * html-to-image gives up on the whole picture when one image on the page
 * cannot be drawn. That image is blanked instead, and named in the console.
 */
export function skipBrokenImage(event: Event | string): string {
	const image = failedImage(event);
	const src = String(image?.src ?? '');
	console.warn(`page picture: an image could not be drawn and is left blank: ${shortSource(src)} (MID-20261217-50)`);
	if (image) image.src = BLANK_IMAGE;
	return src;
}

// Characters XML does not allow, such as the escape that starts a terminal colour
// code. html-to-image draws the page as an SVG image, and one of these anywhere in
// the copy (even in a collapsed tool result) makes the browser refuse the image.
// eslint-disable-next-line no-control-regex -- matching these characters is the point
const NOT_XML = /[\u0000-\u0008\u000B\u000C\u000E-\u001F\uFFFE\uFFFF]/g;

/** Text with the characters XML does not allow taken out. */
export function withoutControlCharacters(text: string): string {
	return text.replace(NOT_XML, '');
}

/** Takes those characters out of the text under node until the returned function puts them back. */
function holdControlCharacters(node: Node): () => void {
	const doc = node.ownerDocument ?? (node as Document);
	const walker = doc.createTreeWalker(node, NodeFilter.SHOW_TEXT);
	const undo: (() => void)[] = [];
	for (let text = walker.nextNode() as Text | null; text; text = walker.nextNode() as Text | null) {
		const before = text.data;
		NOT_XML.lastIndex = 0;
		if (!NOT_XML.test(before)) continue;
		const node = text;
		node.data = withoutControlCharacters(before);
		undo.push(() => (node.data = before));
	}
	return () => undo.forEach((step) => step());
}

/** Draws a node and what it contains onto a canvas. */
export async function captureNode(node: HTMLElement, options: CaptureOptions = {}): Promise<HTMLCanvasElement> {
	const release = holdControlCharacters(node);
	try {
		return await toCanvas(node, { cacheBust: true, pixelRatio: 1, onImageErrorHandler: skipBrokenImage, ...options });
	} finally {
		release();
	}
}

/** Keeps the chat and anything marked data-no-capture out of a page picture. */
export function keepPageNode(node: Node): boolean {
	return !(node instanceof Element) || !node.matches(NOT_PAGE);
}

type Box = { top: number; left: number; bottom: number; right: number };

/** Is a box at least partly inside a window of the given size? */
export function inView(box: Box, width: number, height: number): boolean {
	return box.bottom > 0 && box.right > 0 && box.top < height && box.left < width;
}

/**
 * What a picture of the visible part of a document copies. html-to-image copies
 * every element with its full style, and a page with long scrolled lists made a
 * picture of 150 MB that the browser would not load. So this leaves out:
 * - iframes: html-to-image copies their whole page, and they are drawn on their
 *   own afterwards (compositeSameOriginIframes);
 * - what a scrolled panel holds out of view: items outside the window inside a
 *   parent that clips its content cannot be seen.
 */
function keepVisibleNode(win: Window, keepFrames: boolean) {
	return (node: Node): boolean => {
		if (!keepPageNode(node)) return false;
		if (!(node instanceof win.Element)) return true;
		if (!keepFrames && node instanceof win.HTMLIFrameElement) return false;
		const parent = node.parentElement;
		if (!parent || inView(node.getBoundingClientRect(), win.innerWidth, win.innerHeight)) return true;
		const style = win.getComputedStyle(parent);
		return style.overflowX === 'visible' && style.overflowY === 'visible';
	};
}

/**
 * html-to-image draws scrolled panels from their top. Until the picture is done,
 * each scrolled panel shows its top and its content moves up by the same
 * amount, so the page looks unchanged and the copy matches it. The returned
 * function puts everything back.
 */
export function holdScrollPositions(doc: Document): () => void {
	const undo: (() => void)[] = [];
	for (const panel of doc.body.querySelectorAll<HTMLElement>('*')) {
		const top = panel.scrollTop;
		const left = panel.scrollLeft;
		if (!top && !left) continue;
		if (panel.closest(NOT_PAGE)) continue;
		const children = [...panel.children] as HTMLElement[];
		const before = children.map((child) => child.style.translate);
		panel.scrollTop = 0;
		panel.scrollLeft = 0;
		children.forEach((child) => (child.style.translate = `${-left}px ${-top}px`));
		undo.push(() => {
			children.forEach((child, i) => (child.style.translate = before[i]));
			panel.scrollTop = top;
			panel.scrollLeft = left;
		});
	}
	return () => undo.reverse().forEach((step) => step());
}

/** The size a picture is scaled to so that its longer side is at most max. */
export function fitWithin(width: number, height: number, max = MAX_PICTURE_SIDE): { width: number; height: number } {
	const scale = Math.min(1, max / Math.max(width, height, 1));
	return { width: Math.max(1, Math.round(width * scale)), height: Math.max(1, Math.round(height * scale)) };
}

export type PagePicture = { mediaType: 'image/jpeg'; data: string; width: number; height: number; bytes: number };

function resolvedBackground(doc: Document, win: Window): string {
	const bg = win.getComputedStyle(doc.body).backgroundColor;
	if (bg && bg !== 'transparent' && bg !== 'rgba(0, 0, 0, 0)') return bg;
	const htmlBg = win.getComputedStyle(doc.documentElement).backgroundColor;
	if (htmlBg && htmlBg !== 'transparent' && htmlBg !== 'rgba(0, 0, 0, 0)') return htmlBg;
	return '#ffffff';
}

function effectiveZIndex(element: Element, win: Window): number {
	for (let cur: Element | null = element; cur && cur !== element.ownerDocument.body; cur = cur.parentElement) {
		const z = Number.parseInt(win.getComputedStyle(cur).zIndex, 10);
		if (!Number.isNaN(z)) return z;
	}
	return 0;
}

/**
 * html-to-image uses SVG foreignObject, which leaves <iframe> elements blank.
 * For visible same-origin iframes (such as /open-page dialogs), capture each
 * iframe's document and composite it onto the page canvas in z-index order.
 */
async function compositeSameOriginIframes(doc: Document, target: HTMLCanvasElement): Promise<void> {
	const win = doc.defaultView;
	const ctx = target.getContext('2d');
	if (!win || !ctx) return;

	const frames: { iframe: HTMLIFrameElement; rect: DOMRect; z: number }[] = [];
	for (const iframe of doc.querySelectorAll('iframe')) {
		if (iframe.closest(NOT_PAGE)) continue;
		const style = win.getComputedStyle(iframe);
		if (style.display === 'none' || style.visibility === 'hidden' || style.opacity === '0') continue;
		const rect = iframe.getBoundingClientRect();
		if (rect.width <= 0 || rect.height <= 0) continue;
		if (rect.bottom <= 0 || rect.right <= 0 || rect.top >= win.innerHeight || rect.left >= win.innerWidth) {
			continue;
		}
		frames.push({ iframe, rect, z: effectiveZIndex(iframe, win) });
	}
	frames.sort((a, b) => a.z - b.z);

	for (const { iframe, rect } of frames) {
		let iframeDoc: Document | null = null;
		let iframeWin: Window | null = null;
		try {
			iframeDoc = iframe.contentDocument;
			iframeWin = iframe.contentWindow;
			if (!iframeDoc?.body || !iframeWin) continue;
		} catch {
			// Cross-origin iframe: cannot access contentDocument.
			continue;
		}
		const releaseFrame = holdScrollPositions(iframeDoc);
		try {
			const width = Math.max(1, Math.round(rect.width));
			const height = Math.max(1, Math.round(rect.height));
			const frameCanvas = await captureNode(iframeDoc.body, {
				filter: keepVisibleNode(iframeWin, true),
				backgroundColor: resolvedBackground(iframeDoc, iframeWin),
				width,
				height,
				style: {
					transform: `translate(${-iframeWin.scrollX}px, ${-iframeWin.scrollY}px)`,
					margin: '0'
				}
			});
			ctx.drawImage(frameCanvas, Math.round(rect.left), Math.round(rect.top), width, height);
		} catch {
			// Leave frame region as-is if capture fails.
		} finally {
			releaseFrame();
		}
	}
}

/**
 * A JPEG of the visible part of the page, without the chat. A picture over
 * MAX_PICTURE_BYTES is made smaller (lower quality, then fewer pixels).
 */
export async function capturePage(doc: Document = document): Promise<PagePicture> {
	const win = doc.defaultView!;
	const release = holdScrollPositions(doc);
	let canvas: HTMLCanvasElement;
	try {
		canvas = await captureNode(doc.body, {
			filter: keepVisibleNode(win, false),
			backgroundColor: resolvedBackground(doc, win),
			width: win.innerWidth,
			height: win.innerHeight,
			// The visible part only: the window's own scroll is moved into the picture.
			style: { transform: `translate(${-win.scrollX}px, ${-win.scrollY}px)`, margin: '0' }
		});
	} finally {
		release();
	}
	await compositeSameOriginIframes(doc, canvas);
	let size = fitWithin(canvas.width, canvas.height);
	for (const quality of [0.85, 0.7, 0.55, 0.55, 0.55]) {
		const scaled = doc.createElement('canvas');
		scaled.width = size.width;
		scaled.height = size.height;
		scaled.getContext('2d')!.drawImage(canvas, 0, 0, size.width, size.height);
		const url = scaled.toDataURL('image/jpeg', quality);
		const data = url.slice(url.indexOf(',') + 1);
		const bytes = Math.floor((data.length * 3) / 4);
		if (bytes <= MAX_PICTURE_BYTES) return { mediaType: 'image/jpeg', data, width: size.width, height: size.height, bytes };
		if (quality === 0.55) size = fitWithin(size.width, size.height, Math.round(Math.max(size.width, size.height) * 0.75));
	}
	throw new Error('the page picture stays larger than 2 MB (MID-20261216-99)');
}

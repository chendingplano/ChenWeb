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

/** Draws a node and what it contains onto a canvas. */
export async function captureNode(node: HTMLElement, options: CaptureOptions = {}): Promise<HTMLCanvasElement> {
	return toCanvas(node, { cacheBust: true, pixelRatio: 1, ...options });
}

/** Keeps the chat and anything marked data-no-capture out of a page picture. */
export function keepPageNode(node: Node): boolean {
	return !(node instanceof Element) || !node.matches(NOT_PAGE);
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
			filter: keepPageNode,
			backgroundColor: win.getComputedStyle(doc.body).backgroundColor || '#ffffff',
			width: win.innerWidth,
			height: win.innerHeight,
			// The visible part only: the window's own scroll is moved into the picture.
			style: { transform: `translate(${-win.scrollX}px, ${-win.scrollY}px)`, margin: '0' }
		});
	} finally {
		release();
	}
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

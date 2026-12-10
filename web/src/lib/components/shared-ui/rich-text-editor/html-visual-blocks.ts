import { toPng } from 'html-to-image';

// The editor schema has no <div>, <svg> or CSS layout, so an HTML diagram (boxes and arrows laid
// out with CSS) would collapse into one run of text. Such blocks are drawn as the browser shows
// them and kept as images, with their text as the alt text.

const TEXT_BLOCKS = 'p,h1,h2,h3,h4,h5,h6,ul,ol,li,pre,blockquote,table,hr';
const RENDER_WIDTH_PX = 900;

function hasDecoration(el: Element, win: Window): boolean {
	const style = win.getComputedStyle(el);
	const background = style.backgroundColor;
	const hasBackground = background !== 'rgba(0, 0, 0, 0)' && background !== 'transparent';
	const hasBorder = ['Top', 'Right', 'Bottom', 'Left'].some(
		(side) => parseFloat(style.getPropertyValue(`border-${side.toLowerCase()}-width`)) > 0 &&
			style.getPropertyValue(`border-${side.toLowerCase()}-style`) !== 'none'
	);
	return hasBackground || hasBorder;
}

/** A div is a visual block when it holds no running text blocks but is drawn (box, border, fill). */
export function isVisualBlock(el: Element, win: Window): boolean {
	if (el.localName === 'svg') return true;
	if (el.localName !== 'div') return false;
	if (el.querySelector(TEXT_BLOCKS)) return false;
	if (!el.querySelector('*') || !(el.textContent ?? '').trim() && !el.querySelector('svg,img')) return false;
	return hasDecoration(el, win) || Array.from(el.querySelectorAll('*')).some((child) => hasDecoration(child, win));
}

function waitForLoad(frame: HTMLIFrameElement): Promise<void> {
	return new Promise((resolve, reject) => {
		frame.onload = () => resolve();
		frame.onerror = () => reject(new Error('iframe failed to load'));
	});
}

/**
 * Replace each visual block of an HTML document with a PNG image of it and return the body HTML.
 * The document is laid out in a hidden sandboxed frame (no scripts run). Blocks that fail to
 * render are left as they are.
 */
export async function renderVisualBlocks(html: string): Promise<string> {
	const frame = document.createElement('iframe');
	frame.setAttribute('sandbox', 'allow-same-origin');
	frame.setAttribute('aria-hidden', 'true');
	frame.style.cssText = `position:fixed;left:-10000px;top:0;width:${RENDER_WIDTH_PX}px;height:800px;border:0;visibility:hidden`;
	const loaded = waitForLoad(frame);
	frame.srcdoc = html;
	document.body.appendChild(frame);
	try {
		await loaded;
		const doc = frame.contentDocument;
		const win = frame.contentWindow;
		if (!doc || !win) return html;
		const blocks = Array.from(doc.body.querySelectorAll('div,svg')).filter(
			(el, _i, all) => isVisualBlock(el, win) && !all.some((other) => other !== el && other.contains(el) && isVisualBlock(other, win))
		);
		for (const block of blocks) {
			try {
				const width = Math.round(block.getBoundingClientRect().width);
				const src = await toPng(block as HTMLElement, { pixelRatio: 2, backgroundColor: '#ffffff' });
				const img = doc.createElement('img');
				img.src = src;
				img.alt = (block.textContent ?? '').replace(/\s+/g, ' ').trim().slice(0, 300);
				if (width > 0) img.setAttribute('width', String(width));
				block.replaceWith(img);
			} catch {
				// leave the block; the schema keeps its text
			}
		}
		return doc.body.innerHTML;
	} finally {
		frame.remove();
	}
}

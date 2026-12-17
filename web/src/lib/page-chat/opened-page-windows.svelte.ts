// Opened page windows (/open-page): web pages (especially SemOS / ChenWeb pages)
// opened in movable, resizable desktop dialogs for vibe coding.
import type { ResolvedOpenPage } from './open-page-command';

export interface OpenedPageEntry {
	id: string;
	/** Initial URL assigned to the iframe src. */
	url: string;
	/** Live URL as the user navigates inside a same-origin iframe. */
	currentUrl: string;
	/** Live document title (or display URL fallback). */
	title: string;
	sameOrigin: boolean;
	z: number;
	offset: number;
}

class OpenedPageWindows {
	list = $state<OpenedPageEntry[]>([]);
	#iframes = new Map<string, HTMLIFrameElement>();
	#seq = 0;
	#top = 0;
	#opened = 0;

	/** Opens a page dialog for the resolved URL, or brings an existing one to the front. */
	open(resolved: ResolvedOpenPage): OpenedPageEntry {
		const existing = this.list.find(
			(w: { url: string; currentUrl: string; }) => w.url === resolved.url || w.currentUrl === resolved.url
		);
		if (existing) {
			this.front(existing.id);
			return existing;
		}
		const entry: OpenedPageEntry = {
			id: `open-page-${++this.#seq}`,
			url: resolved.url,
			currentUrl: resolved.displayUrl,
			title: resolved.displayUrl,
			sameOrigin: resolved.sameOrigin,
			z: ++this.#top,
			offset: this.#opened++ % 6
		};
		this.list = [...this.list, entry];
		return entry;
	}

	front(id: string) {
		const existing = this.list.find((w: { id: string; }) => w.id === id);
		if (!existing) return;
		this.list = this.list.map((w: { id: string; }) => (w.id === id ? { ...w, z: ++this.#top } : w));
	}

	close(id: string) {
		this.#iframes.delete(id);
		this.list = this.list.filter((w: { id: string; }) => w.id !== id);
	}

	/** Stores iframe DOM refs outside reactive $state to avoid proxying DOM nodes or $effect loops. */
	setIframe(id: string, iframeEl: HTMLIFrameElement | null) {
		if (iframeEl) {
			this.#iframes.set(id, iframeEl);
		} else {
			this.#iframes.delete(id);
		}
	}

	getIframe(id: string): HTMLIFrameElement | null {
		return this.#iframes.get(id) ?? null;
	}

	updateMeta(id: string, patch: { currentUrl?: string; title?: string }) {
		const existing = this.list.find((w: { id: string; }) => w.id === id);
		if (!existing) return;
		const nextUrl = patch.currentUrl ?? existing.currentUrl;
		const nextTitle = patch.title ?? existing.title;
		if (nextUrl === existing.currentUrl && nextTitle === existing.title) return;
		this.list = this.list.map((w: { id: string; }) =>
			w.id === id ? { ...w, currentUrl: nextUrl, title: nextTitle } : w
		);
	}

	/** Returns the frontmost open page window, if any. */
	topWindow(): OpenedPageEntry | null {
		let top: OpenedPageEntry | null = null;
		for (const entry of this.list) {
			if (!top || entry.z > top.z) top = entry;
		}
		return top;
	}

	/** Returns the iframe element of the frontmost open page window, if any. */
	topIframe(): HTMLIFrameElement | null {
		const top = this.topWindow();
		return top ? this.getIframe(top.id) : null;
	}
}

export const openedPageWindows = new OpenedPageWindows();

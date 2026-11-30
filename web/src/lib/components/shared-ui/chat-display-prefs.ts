// The Chat page's display settings, kept per user in the browser's localStorage so
// the page looks the same the next time it is opened: the default view and card
// size, and the size each session's card was last given in the grid.

export type ChatView = 'tabs' | 'grid';
export type CardSize = { w?: number; h?: number };

export type ChatDisplayPrefs = {
	defaultView: ChatView;
	defaultCardWidth: number;
	defaultCardHeight: number;
	/** Card sizes by harness session ID (or tab ID before the harness names the session). */
	cardSizes: Record<string, CardSize>;
};

export const CARD_WIDTH_RANGE = { min: 280, max: 3000 } as const;
export const CARD_HEIGHT_RANGE = { min: 160, max: 3000 } as const;
export const DEFAULT_PREFS: ChatDisplayPrefs = {
	defaultView: 'tabs',
	defaultCardWidth: 704,
	defaultCardHeight: 712,
	cardSizes: {}
};

const KEY = 'chenweb.chat.display.v1:';
// Old sessions are forgotten once this many sizes are kept.
const MAX_SIZES = 200;

type StorageLike = Pick<Storage, 'getItem' | 'setItem'>;

function localStore(): StorageLike | undefined {
	try {
		return globalThis.localStorage;
	} catch {
		return undefined;
	}
}

const clamp = (value: unknown, range: { min: number; max: number }, fallback: number) =>
	typeof value === 'number' && Number.isFinite(value)
		? Math.round(Math.min(range.max, Math.max(range.min, value)))
		: fallback;

export function loadDisplayPrefs(userId: string, storage = localStore()): ChatDisplayPrefs {
	try {
		const raw = JSON.parse(storage?.getItem(KEY + userId) ?? 'null');
		if (!raw || typeof raw !== 'object') return { ...DEFAULT_PREFS, cardSizes: {} };
		const cardSizes: Record<string, CardSize> = {};
		if (raw.cardSizes && typeof raw.cardSizes === 'object' && !Array.isArray(raw.cardSizes)) {
			for (const [id, size] of Object.entries(raw.cardSizes as Record<string, CardSize>)) {
				const w = clamp(size?.w, CARD_WIDTH_RANGE, NaN);
				const h = clamp(size?.h, CARD_HEIGHT_RANGE, NaN);
				if (Number.isFinite(w) || Number.isFinite(h)) {
					cardSizes[id] = { ...(Number.isFinite(w) ? { w } : {}), ...(Number.isFinite(h) ? { h } : {}) };
				}
			}
		}
		return {
			defaultView: raw.defaultView === 'grid' ? 'grid' : 'tabs',
			defaultCardWidth: clamp(raw.defaultCardWidth, CARD_WIDTH_RANGE, DEFAULT_PREFS.defaultCardWidth),
			defaultCardHeight: clamp(raw.defaultCardHeight, CARD_HEIGHT_RANGE, DEFAULT_PREFS.defaultCardHeight),
			cardSizes
		};
	} catch {
		return { ...DEFAULT_PREFS, cardSizes: {} };
	}
}

export function saveDisplayPrefs(userId: string, prefs: ChatDisplayPrefs, storage = localStore()): void {
	try {
		const keys = Object.keys(prefs.cardSizes);
		const kept = keys.slice(Math.max(0, keys.length - MAX_SIZES));
		const cardSizes = Object.fromEntries(kept.map((id) => [id, prefs.cardSizes[id]]));
		storage?.setItem(KEY + userId, JSON.stringify({ ...prefs, cardSizes }));
	} catch {
		// The page stays usable when storage is blocked or full.
	}
}

export const clampCardWidth = (value: number) => clamp(value, CARD_WIDTH_RANGE, DEFAULT_PREFS.defaultCardWidth);
export const clampCardHeight = (value: number) => clamp(value, CARD_HEIGHT_RANGE, DEFAULT_PREFS.defaultCardHeight);

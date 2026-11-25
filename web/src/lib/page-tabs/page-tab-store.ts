// Keeps the Chat page's page tabs across a browser reload, in the browser
// tab's sessionStorage. Without storage (private windows, blocked site data)
// the tabs simply do not come back.

export type SavedPageTab = {
	id: string;
	title: string;
	harness: string;
	harnessSessionId?: string;
	/** The address the page was showing when last saved. */
	address: string;
	showIds: boolean;
};

export const PAGE_TABS_KEY = 'chenweb.chat.pageTabs.v1';

type StorageLike = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>;

function sessionStore(): StorageLike | undefined {
	try {
		return globalThis.sessionStorage;
	} catch {
		return undefined;
	}
}

export function savePageTabs(tabs: SavedPageTab[], storage: StorageLike | undefined = sessionStore()): void {
	try {
		if (!tabs.length) storage?.removeItem(PAGE_TABS_KEY);
		else storage?.setItem(PAGE_TABS_KEY, JSON.stringify(tabs));
	} catch {
		// Storage full or blocked: tabs are not kept.
	}
}

export function loadPageTabs(storage: StorageLike | undefined = sessionStore()): SavedPageTab[] {
	let raw: string | null | undefined;
	try {
		raw = storage?.getItem(PAGE_TABS_KEY);
	} catch {
		return [];
	}
	if (!raw) return [];
	try {
		const parsed: unknown = JSON.parse(raw);
		return Array.isArray(parsed) ? parsed.flatMap(toTab) : [];
	} catch {
		return [];
	}
}

function toTab(value: unknown): SavedPageTab[] {
	if (!value || typeof value !== 'object') return [];
	const v = value as Record<string, unknown>;
	const strings = ['id', 'title', 'harness', 'address'].every((key) => typeof v[key] === 'string' && v[key]);
	if (!strings || !String(v.address).startsWith('/')) return [];
	return [
		{
			id: String(v.id),
			title: String(v.title),
			harness: String(v.harness),
			harnessSessionId: typeof v.harnessSessionId === 'string' && v.harnessSessionId ? v.harnessSessionId : undefined,
			address: String(v.address),
			showIds: v.showIds === true
		}
	];
}

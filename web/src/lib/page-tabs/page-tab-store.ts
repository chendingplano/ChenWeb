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

/** Tab references only: conversation history remains owned by its harness. */
export type SavedChatSession = {
	provider?: string;
	id: string;
	title: string;
	harness?: string;
	harnessSessionId?: string;
	page?: { address: string; showIds: boolean };
};

export type SavedChatState = {
	sessions: SavedChatSession[];
	activeSessionId: string;
	agent: string;
	model: string;
	draft: string;
	result: string;
	skill: string;
	infoOpen: boolean;
	infoTab: 'dialog' | 'context' | 'settings';
	infoWidth: number;
	scrollPositions: Record<string, number>;
	sessionView?: 'tabs' | 'grid';
	cardSizes?: Record<string, { w?: number; h?: number }>;
};

// sessionStorage survives reloads and server restarts while keeping browser tabs independent.
const CHAT_STATE_KEY = 'chenweb.chat.view.v1:';

export function saveChatState(userId: string, state: SavedChatState, storage = sessionStore()): void {
	try {
		storage?.setItem(CHAT_STATE_KEY + userId, JSON.stringify(state));
	} catch {
		// Chat remains usable when storage is blocked or full.
	}
}

export function loadChatState(userId: string, storage = sessionStore()): SavedChatState | null {
	try {
		const state = JSON.parse(storage?.getItem(CHAT_STATE_KEY + userId) ?? 'null');
		if (!state || !Array.isArray(state.sessions)) return null;
		if (!['activeSessionId', 'agent', 'model', 'draft', 'result', 'skill'].every((key) => typeof state[key] === 'string')) return null;
		if (typeof state.infoOpen !== 'boolean' || !['dialog', 'context', 'settings'].includes(state.infoTab)) return null;
		if (!Number.isFinite(state.infoWidth) || state.infoWidth < 280 || state.infoWidth > 560) return null;
		if (!state.scrollPositions || typeof state.scrollPositions !== 'object' || Array.isArray(state.scrollPositions)
			|| !Object.values(state.scrollPositions).every((v) => typeof v === 'number' && Number.isFinite(v) && v >= 0)) return null;
		if (!state.sessions.every((s: SavedChatSession) => s && typeof s.id === 'string' && s.id && typeof s.title === 'string'
			&& (s.harness === undefined || typeof s.harness === 'string')
			&& (s.provider === undefined || typeof s.provider === 'string')
			&& (s.harnessSessionId === undefined || typeof s.harnessSessionId === 'string')
			&& (!s.page || (s.harness && typeof s.page.address === 'string' && s.page.address.startsWith('/')
				&& !s.page.address.startsWith('//') && typeof s.page.showIds === 'boolean')))) return null;
		return state as SavedChatState;
	} catch {
		return null;
	}
}

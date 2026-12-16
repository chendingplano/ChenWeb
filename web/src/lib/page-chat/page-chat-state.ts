// What the page chat keeps across pages and reloads (openspec send-page-and-page-actions).
// sessionStorage holds this browser tab's conversations; localStorage holds the last
// active conversation, which a new tab offers to continue. Transcripts are not
// stored: they are read again from the agent's own session.

export type SavedTab = {
	id: string;
	title: string;
	harness: string;
	harnessSessionId?: string;
	provider?: string;
	workspaceId?: number;
};

export type SavedChat = {
	tabs: SavedTab[];
	activeSessionId: string;
	/** A turn that was still running when the page was left, and the last event seen. */
	running?: { tabId: string; after: number } | null;
	/** Page actions already answered, so a replayed event is not run twice. */
	handled: string[];
};

const HANDLED_LIMIT = 200;
const chatKey = (user: string) => `chenweb.page-chat.v1:${user}`;
const lastKey = (user: string) => `chenweb.page-chat.last.v1:${user}`;

function isTab(value: unknown): value is SavedTab {
	const tab = value as SavedTab;
	return Boolean(tab) && typeof tab.id === 'string' && typeof tab.harness === 'string' && typeof tab.title === 'string';
}

/** Reads a saved chat; anything malformed counts as none. */
export function parseChat(raw: string | null): SavedChat | null {
	if (!raw) return null;
	try {
		const value = JSON.parse(raw) as SavedChat;
		if (!Array.isArray(value?.tabs) || typeof value.activeSessionId !== 'string') return null;
		const running = value.running && typeof value.running.tabId === 'string' && Number.isInteger(value.running.after) ? value.running : null;
		return {
			tabs: value.tabs.filter(isTab),
			activeSessionId: value.activeSessionId,
			running,
			handled: Array.isArray(value.handled) ? value.handled.filter((id) => typeof id === 'string') : []
		};
	} catch {
		return null;
	}
}

export function loadChat(user: string, storage: Storage = sessionStorage): SavedChat | null {
	try {
		return parseChat(storage.getItem(chatKey(user)));
	} catch {
		return null;
	}
}

export function saveChat(user: string, chat: SavedChat, storage: Storage = sessionStorage): void {
	try {
		storage.setItem(chatKey(user), JSON.stringify({ ...chat, handled: chat.handled.slice(-HANDLED_LIMIT) }));
	} catch {
		// Storage full or unavailable: the chat still works, it just does not come back.
	}
}

export function loadLast(user: string, storage: Storage = localStorage): SavedTab | null {
	try {
		const value = JSON.parse(storage.getItem(lastKey(user)) ?? 'null');
		return isTab(value) && value.harnessSessionId ? value : null;
	} catch {
		return null;
	}
}

export function saveLast(user: string, tab: SavedTab, storage: Storage = localStorage): void {
	try {
		storage.setItem(lastKey(user), JSON.stringify(tab));
	} catch {
		// As above.
	}
}

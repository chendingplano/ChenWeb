// Page actions (openspec send-page-and-page-actions): what the chat does when the
// agent calls one of ChenWeb's page tools. The list is fixed here; anything else is
// refused. Every message goes back to the agent, so it is English and ends with a MID.
import { displayCid, findTypedIds, parseSourceCid } from '$lib/page-tabs/component-ids';
import { NOT_PAGE } from '$lib/page-tabs/page-dom';

export type PageActionResult = {
	ok: boolean;
	message: string;
	/** Runs after the agent has the answer: navigation leaves the page, so it comes last. */
	after?: () => void;
};

export type PageActionDeps = {
	openAgentDoc: (documentId: string) => Promise<{ ok: boolean; message: string }>;
	goTo: (path: string) => void;
	reload: () => void;
	highlight: (componentId: string) => { ok: boolean; message: string };
	runAppAction?: (app: string, action: string, args: Record<string, unknown>) => Promise<{ ok: boolean; message: string }>;
	origin: string;
};

export const PAGE_ACTIONS = ['open_agent_doc', 'open_page', 'highlight', 'reload_page', 'run_app_action'] as const;

/** A same-site path starting with a single "/", or null. */
export function samePath(path: string, origin: string): string | null {
	if (typeof path !== 'string' || !path.startsWith('/') || path.startsWith('//') || /[\\\s]/.test(path)) return null;
	try {
		const url = new URL(path, origin);
		if (url.origin !== origin) return null;
		return url.pathname + url.search + url.hash;
	} catch {
		return null;
	}
}

export async function runPageAction(action: string, args: Record<string, unknown>, deps: PageActionDeps): Promise<PageActionResult> {
	switch (action) {
		case 'open_agent_doc':
			return deps.openAgentDoc(String(args.document_id ?? ''));
		case 'open_page': {
			const path = samePath(String(args.path ?? ''), deps.origin);
			if (!path) return { ok: false, message: `Only ChenWeb paths starting with / can be opened, not "${String(args.path ?? '')}" (MID-20261216-42)` };
			return { ok: true, message: `Opening ${path} in the user's tab; the chat comes back there (MID-20261216-43)`, after: () => deps.goTo(path) };
		}
		case 'highlight':
			return deps.highlight(String(args.component_id ?? ''));
		case 'reload_page':
			return { ok: true, message: 'Reloading the page; the chat comes back with the same conversation (MID-20261216-48)', after: deps.reload };
		case 'run_app_action': {
			if (!deps.runAppAction) {
				return { ok: false, message: 'App actions are not available on this page (MID-20261217-52)' };
			}
			const app = String(args.app ?? '');
			const actionName = String(args.action ?? '');
			const actionArgs =
				args.args && typeof args.args === 'object' && !Array.isArray(args.args)
					? (args.args as Record<string, unknown>)
					: {};
			return deps.runAppAction(app, actionName, actionArgs);
		}
		default:
			return { ok: false, message: `Unknown page action "${action}"; the page knows ${PAGE_ACTIONS.join(', ')} (MID-20261216-50)` };
	}
}

/**
 * Scrolls to the part with a component ID and outlines it for a few seconds.
 * `p-1-12`, `p-12` and `p-1-14#2` (the second visible copy) are accepted.
 */
export function highlightComponent(componentId: string, doc: Document = document): { ok: boolean; message: string } {
	const raw = componentId.trim();
	const typed = findTypedIds(raw);
	if (typed.length !== 1 || !/^[pr]-[1-9][0-9]*(-[1-9][0-9]*)?(#[1-9][0-9]*)?$/.test(raw)) {
		return { ok: false, message: `"${raw}" is not a component ID such as p-1-12 (MID-20261216-62)` };
	}
	const id = typed[0];
	const cid = `${id.kind}-${id.n}`;
	const found = [...doc.querySelectorAll(`[data-cid="${cid}"]`)].filter((element) => {
		if (element.closest(NOT_PAGE)) return false;
		const box = element.getBoundingClientRect();
		return box.width > 0 && box.height > 0;
	});
	const element = found[(id.copy ?? 1) - 1];
	if (!element || !parseSourceCid(cid)) return { ok: false, message: `${raw} is not on this page (MID-20261216-72)` };
	element.scrollIntoView({ block: 'center', behavior: 'smooth' });
	const target = element as HTMLElement;
	const before = { outline: target.style.outline, offset: target.style.outlineOffset };
	target.style.outline = '3px solid #f59e0b';
	target.style.outlineOffset = '2px';
	setTimeout(() => {
		target.style.outline = before.outline;
		target.style.outlineOffset = before.offset;
	}, 4000);
	return { ok: true, message: `Highlighted ${displayCid(cid)}${id.copy ? `#${id.copy}` : ''} for 4 seconds (MID-20261216-82)` };
}

// The chat command `/open-page <path> [tab-name]`, handled by the Chat page
// itself and never sent to a harness. Opens a page of this site in a chat tab.

export const OPEN_PAGE_COMMAND = '/open-page';

export type OpenPageCommand =
	| { kind: 'open'; address: string; title: string }
	| { kind: 'error'; error: 'usage' | 'other-site' };

/**
 * Parses the command, or returns null when the input is not `/open-page`.
 * `origin` is the site's own origin (`location.origin`): only its pages open.
 * The path is a bare name (`development`), a site-relative address or a full
 * address on the same site; everything after it is the tab name.
 */
export function parseOpenPage(input: string, origin: string): OpenPageCommand | null {
	const match = /^\/open-page(?:\s+(\S+)(?:\s+(.*))?)?\s*$/s.exec(input.trim());
	if (!match) return null;
	const path = match[1];
	if (!path) return { kind: 'error', error: 'usage' };
	const title = match[2]?.trim() || path;

	if (path.startsWith('//')) return { kind: 'error', error: 'other-site' };
	const relative = /^[a-z][a-z0-9+.-]*:/i.test(path) || path.startsWith('/') ? path : `/${path}`;
	let url: URL;
	try {
		url = new URL(relative, origin);
	} catch {
		return { kind: 'error', error: 'usage' };
	}
	if (url.origin !== new URL(origin).origin) return { kind: 'error', error: 'other-site' };
	return { kind: 'open', address: url.pathname + url.search + url.hash, title };
}

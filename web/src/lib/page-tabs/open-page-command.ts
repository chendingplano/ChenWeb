// The chat command `/open-page <path> [tab-name]`, handled by the Chat page
// itself and never sent to a harness. Opens a page of this site in a chat tab.

export const OPEN_PAGE_COMMAND = '/open-page';

export type OpenPageCommand =
	| { kind: 'open'; address: string; title: string }
	| { kind: 'error'; error: 'usage' | 'other-site' };

/**
 * Parses the command, or returns null when the input is not `/open-page`.
 * `origin` is the site's own origin (`location.origin`): only its pages open.
 * Accepts an optional leading `open` verb, an optional `ChenWeb/` prefix, a
 * bare name (`development`), a site-relative address or a full address on the
 * same site; everything after it is the tab name.
 */
export function parseOpenPage(input: string, origin: string): OpenPageCommand | null {
	const match = /^\/open-page(?:\s+([\s\S]*))?$/.exec(input.trim());
	if (!match) return null;
	let rest = (match[1] ?? '').trim();
	if (/^open(?:\s+|$)/i.test(rest)) {
		rest = rest.replace(/^open\s*/i, '').trim();
	}
	if (!rest) return { kind: 'error', error: 'usage' };

	const tokenMatch = /^(?:"([^"]+)"|'([^']+)'|(\S+))(?:\s+([\s\S]*))?$/.exec(rest);
	if (!tokenMatch) return { kind: 'error', error: 'usage' };
	const path = (tokenMatch[1] ?? tokenMatch[2] ?? tokenMatch[3] ?? '').trim();
	if (!path) return { kind: 'error', error: 'usage' };
	const title = tokenMatch[4]?.trim() || path;

	if (path.startsWith('//')) return { kind: 'error', error: 'other-site' };
	let normalized = path;
	const chenwebPrefix = /^\/?chenweb(?:([/?#][\s\S]*)|$)/i.exec(normalized);
	if (chenwebPrefix) {
		const suffix = chenwebPrefix[1] ?? '';
		normalized = !suffix ? '/' : suffix.startsWith('/') ? suffix : `/${suffix}`;
	}
	const relative =
		/^[a-z][a-z0-9+.-]*:/i.test(normalized) || normalized.startsWith('/') ? normalized : `/${normalized}`;
	let url: URL;
	try {
		url = new URL(relative, origin);
	} catch {
		return { kind: 'error', error: 'usage' };
	}
	if (url.origin !== new URL(origin).origin) return { kind: 'error', error: 'other-site' };
	return { kind: 'open', address: url.pathname + url.search + url.hash, title };
}

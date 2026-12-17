export const OPEN_PAGE_COMMAND = '/open-page';

export interface ParsedOpenPageCommand {
	rawTarget: string;
}

export interface ResolvedOpenPage {
	url: string;
	displayUrl: string;
	sameOrigin: boolean;
}

export type ResolveOpenPageResult =
	| ({ ok: true } & ResolvedOpenPage)
	| { ok: false; reason: 'missing_url' | 'invalid_url' };

/**
 * Parses `/open-page [open] <url>` at the start of a chat message.
 * Examples:
 * - `/open-page open ChenWeb/development`
 * - `/open-page ChenWeb/development`
 * - `/open-page /development?view=admin&child=system-monitor`
 * - `/open-page https://example.com`
 */
export function parseOpenPageCommand(input: string): ParsedOpenPageCommand | null {
	const match = /^\/open-page(?:\s+([\s\S]*))?$/.exec(input.trim());
	if (!match) return null;
	let rest = (match[1] ?? '').trim();
	// Allow optional leading verb `open`, e.g. `/open-page open ChenWeb/development`.
	if (/^open(?:\s+|$)/i.test(rest)) {
		rest = rest.replace(/^open\s*/i, '').trim();
	}
	return { rawTarget: rest };
}

function stripQuotes(value: string): string {
	const trimmed = value.trim();
	if (
		(trimmed.startsWith('"') && trimmed.endsWith('"') && trimmed.length >= 2) ||
		(trimmed.startsWith("'") && trimmed.endsWith("'") && trimmed.length >= 2)
	) {
		return trimmed.slice(1, -1).trim();
	}
	return trimmed;
}

function looksLikeHostPrefix(segment: string): boolean {
	if (!segment) return false;
	if (/^localhost(?::\d+)?$/i.test(segment)) return true;
	if (/^(\d{1,3}\.){3}\d{1,3}(?::\d+)?$/.test(segment)) return true;
	return /^[a-z0-9-]+(?:\.[a-z0-9-]+)+(?::\d+)?$/i.test(segment);
}

/**
 * Resolves a user-supplied `/open-page` target into a safe iframe URL.
 * Supports `ChenWeb/<path>`, `/<path>`, bare relative paths (`development`),
 * host-prefixed URLs (`localhost:8080/development`), and `http(s)://...` URLs.
 */
export function resolveOpenPageUrl(
	rawTarget: string,
	currentOrigin = typeof window !== 'undefined' ? window.location.origin : 'http://localhost'
): ResolveOpenPageResult {
	const target = stripQuotes(rawTarget);
	if (!target) {
		return { ok: false, reason: 'missing_url' };
	}

	// Reject explicit non-http(s) schemes such as javascript:, data:, file:, vbscript:.
	const schemeMatch = /^([a-z][a-z0-9+.-]*):/i.exec(target);
	if (schemeMatch) {
		const scheme = schemeMatch[1].toLowerCase();
		const isHostWithPort =
			!target.startsWith(`${schemeMatch[1]}://`) &&
			/^[^/]+:\d+(?:[/?#]|$)/.test(target);
		if (scheme !== 'http' && scheme !== 'https' && !isHostWithPort) {
			return { ok: false, reason: 'invalid_url' };
		}
	}

	let originUrl: URL;
	try {
		originUrl = new URL(currentOrigin);
	} catch {
		originUrl = new URL('http://localhost');
	}

	// Full http(s) URL
	if (/^https?:\/\//i.test(target)) {
		try {
			const parsed = new URL(target);
			const sameOrigin = parsed.origin === originUrl.origin;
			const relative = parsed.pathname + parsed.search + parsed.hash;
			return {
				ok: true,
				url: sameOrigin ? relative : parsed.href,
				displayUrl: sameOrigin ? relative : parsed.href,
				sameOrigin
			};
		} catch {
			return { ok: false, reason: 'invalid_url' };
		}
	}

	// ChenWeb/<path> shorthand -> same-origin /<path>
	if (/^chenweb(?:[/?#]|$)/i.test(target)) {
		const rest = target.slice('chenweb'.length);
		const path = !rest ? '/' : rest.startsWith('/') ? rest : `/${rest}`;
		try {
			const parsed = new URL(path, originUrl);
			const relative = parsed.pathname + parsed.search + parsed.hash;
			return { ok: true, url: relative, displayUrl: relative, sameOrigin: true };
		} catch {
			return { ok: false, reason: 'invalid_url' };
		}
	}

	// Same-origin root-relative path
	if (target.startsWith('/')) {
		if (target.startsWith('//')) {
			try {
				const parsed = new URL(`${originUrl.protocol}${target}`);
				const sameOrigin = parsed.origin === originUrl.origin;
				const relative = parsed.pathname + parsed.search + parsed.hash;
				return {
					ok: true,
					url: sameOrigin ? relative : parsed.href,
					displayUrl: sameOrigin ? relative : parsed.href,
					sameOrigin
				};
			} catch {
				return { ok: false, reason: 'invalid_url' };
			}
		}
		try {
			const parsed = new URL(target, originUrl);
			const relative = parsed.pathname + parsed.search + parsed.hash;
			return { ok: true, url: relative, displayUrl: relative, sameOrigin: true };
		} catch {
			return { ok: false, reason: 'invalid_url' };
		}
	}

	// Bare host (e.g. localhost:8080/development or macmini.deepdocs.me:8080/development)
	const firstSegment = target.split(/[/?#]/, 1)[0] ?? '';
	if (looksLikeHostPrefix(firstSegment)) {
		try {
			const parsed = new URL(`${originUrl.protocol}//${target}`);
			const sameOrigin = parsed.origin === originUrl.origin;
			const relative = parsed.pathname + parsed.search + parsed.hash;
			return {
				ok: true,
				url: sameOrigin ? relative : parsed.href,
				displayUrl: sameOrigin ? relative : parsed.href,
				sameOrigin
			};
		} catch {
			return { ok: false, reason: 'invalid_url' };
		}
	}

	// Bare relative path (e.g. development or semos/workspace)
	try {
		const parsed = new URL(`/${target}`, originUrl);
		const relative = parsed.pathname + parsed.search + parsed.hash;
		return { ok: true, url: relative, displayUrl: relative, sameOrigin: true };
	} catch {
		return { ok: false, reason: 'invalid_url' };
	}
}

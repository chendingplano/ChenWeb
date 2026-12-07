// Bringing a person back to the page that sent them to the login page (openspec
// cloud-file-driver, file-sync-devices: "Not signed in yet"). The login page remembers a
// same-site `return_to` path; whichever page the sign-in ends on (email, phone code, Google,
// after 2FA) takes it and goes there. Only same-site paths are kept, so the login page cannot
// be used to send people to another site.

const KEY = 'semos_return_to';
const MAX_AGE_MS = 15 * 60 * 1000;

/** Pages that are part of signing in: the remembered address waits until the person is past them. */
const SIGN_IN_PAGES = ['/login', '/verify-2fa', '/verification', '/reset-password', '/oauth'];

/** safeReturn returns the path if it is a same-site path, else ''. */
export function safeReturn(value: string | null | undefined): string {
	if (!value || !value.startsWith('/') || value.startsWith('//') || value.includes('\\')) return '';
	try {
		const u = new URL(value, 'http://same.site');
		if (u.host !== 'same.site') return '';
		return u.pathname + u.search;
	} catch {
		return '';
	}
}

/** loginAddress is the login page's address that returns to `here` afterwards. */
export function loginAddress(here: string): string {
	const p = safeReturn(here);
	return p ? `/login?return_to=${encodeURIComponent(p)}` : '/login';
}

/** rememberReturn keeps a `return_to` given to the login page, if it is a same-site path. */
export function rememberReturn(value: string | null): void {
	const p = safeReturn(value);
	if (!p) return;
	try {
		sessionStorage.setItem(KEY, JSON.stringify({ p, at: Date.now() }));
	} catch {
		// Storage can be off (private windows); the person then starts again by hand.
	}
}

/** takeReturn returns the remembered path once the person is past the sign-in pages, and forgets it. */
export function takeReturn(pathname: string): string {
	if (SIGN_IN_PAGES.some((s) => pathname === s || pathname.startsWith(s + '/'))) return '';
	try {
		const raw = sessionStorage.getItem(KEY);
		if (!raw) return '';
		sessionStorage.removeItem(KEY);
		const { p, at } = JSON.parse(raw) as { p: string; at: number };
		if (Date.now() - at > MAX_AGE_MS) return '';
		const safe = safeReturn(p);
		return safe === pathname ? '' : safe;
	} catch {
		return '';
	}
}

/**
 * A random ID that works on every page. crypto.randomUUID exists only on secure pages (HTTPS or
 * localhost); SemOS is also opened over plain http on a LAN address, where it is undefined and
 * calling it throws. getRandomValues works everywhere.
 */
export function randomId(): string {
	if (typeof crypto.randomUUID === 'function') return crypto.randomUUID();
	const bytes = crypto.getRandomValues(new Uint8Array(16));
	return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
}

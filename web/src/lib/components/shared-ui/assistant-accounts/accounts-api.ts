// Client for /api/v1/harness-accounts (a user's own account settings) and for the usage of the
// account in use, /api/v1/harness-frontend/<harness>/usage (openspec assistant-accounts).
const ACCOUNTS = '/api/v1/harness-accounts';
const FRONTEND = '/api/v1/harness-frontend';

export type CredentialView = { last_four: string; updated_at: string };
export type AccountView = {
	assistant: string;
	mode: 'system' | 'own';
	subscription?: CredentialView;
	api_key?: CredentialView;
};
export type AccountSettings = { accounts: AccountView[]; can_store: boolean };
export type UsageWindow = { name: string; usedPercent: number; resetsAt?: string };
export type Usage = { available: boolean; windows: UsageWindow[]; readAt?: string; plan?: string; reason?: string };
export type CredentialKind = 'subscription' | 'api_key';

/** A refusal from the server; the message already ends with its message ID. */
export class AccountApiError extends Error {
	constructor(message: string, readonly status?: number) { super(message); }
}

async function call<T>(path: string, init?: RequestInit): Promise<T> {
	const res = await fetch(path, {
		credentials: 'same-origin',
		...init,
		headers: { 'Content-Type': 'application/json', ...(init?.headers ?? {}) }
	});
	if (res.status === 204) return undefined as T;
	const body = await res.json().catch(() => ({}));
	if (!res.ok) throw new AccountApiError(typeof body?.error === 'string' ? body.error : res.statusText, res.status);
	return body as T;
}

export const getAccounts = () => call<AccountSettings>(ACCOUNTS);
export const setMode = (assistant: string, mode: 'system' | 'own') =>
	call<{ mode: string }>(`${ACCOUNTS}/${encodeURIComponent(assistant)}/mode`, { method: 'PUT', body: JSON.stringify({ mode }) });
export const setCredential = (assistant: string, kind: CredentialKind, value: string) =>
	call<void>(`${ACCOUNTS}/${encodeURIComponent(assistant)}/credentials/${kind}`, { method: 'PUT', body: JSON.stringify({ value }) });
export const removeCredential = (assistant: string, kind: CredentialKind) =>
	call<void>(`${ACCOUNTS}/${encodeURIComponent(assistant)}/credentials/${kind}`, { method: 'DELETE' });
/** The address and one-time code for signing in to an assistant's own subscription (Codex: a one-time code to enter there; Claude Code: a code to paste back). */
export type SignInStart = { verificationUrl: string; userCode: string; needsCode?: boolean };
export type SignInState = { signedIn: boolean; pending: boolean; email?: string; plan?: string };
export const startSignIn = (harness: string) => call<SignInStart>(`${FRONTEND}/${encodeURIComponent(harness)}/account/login`, { method: 'POST' });
export const submitSignInCode = (harness: string, code: string) =>
	call<SignInState>(`${FRONTEND}/${encodeURIComponent(harness)}/account/login/code`, { method: 'POST', body: JSON.stringify({ code }) });
export const signInState = (harness: string) => call<SignInState>(`${FRONTEND}/${encodeURIComponent(harness)}/account/login`);

export const getUsage = (harness: string) => call<Usage>(`${FRONTEND}/${encodeURIComponent(harness)}/usage`);

/** The text of a usage reading for the meter: "5h 25% · wk 83%", or '' when there is nothing to show. */
export function meterParts(usage: Usage | null): { five: number; week: number } | null {
	if (!usage?.available) return null;
	const five = usage.windows.find((w) => w.name === 'five_hour');
	const week = usage.windows.find((w) => w.name === 'weekly');
	if (!five && !week) return null;
	return { five: Math.round(five?.usedPercent ?? 0), week: Math.round(week?.usedPercent ?? 0) };
}

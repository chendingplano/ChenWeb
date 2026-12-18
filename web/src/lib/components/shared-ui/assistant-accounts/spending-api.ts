// Client for a user's spending and limits, /api/v1/harness-accounts/spending, and for the
// administrator's page, /api/v1/system-admin/assistant-spending (openspec assistant-spending-limits).
const MINE = '/api/v1/harness-accounts/spending';
const ADMIN = '/api/v1/system-admin/assistant-spending';

export type Limit = { five_hour_usd: number | null; weekly_usd: number | null };
export type WindowView = { used_usd: number; limit_usd: number | null; resume_at?: string };
export type ScopeSpending = { five_hour: WindowView; weekly: WindowView; editable: boolean };
export type AssistantSpending = { assistant: string; five_hour: WindowView; weekly: WindowView; editable: boolean };
export type Spending = { shared: ScopeSpending; own_accounts: AssistantSpending[]; unpriced_turns: number };
export type AdminUser = {
	user_id: string;
	name?: string;
	email?: string;
	shared_five_hour_usd: number;
	shared_weekly_usd: number;
	own_five_hour_usd: number;
	own_weekly_usd: number;
	unpriced_turns: number;
	shared_override: Limit | null;
	shared_effective: Limit;
	own_limits?: Record<string, Limit>;
};
export type AdminView = { default: Limit | null; users: AdminUser[] };

/** A refusal from the server; the message already ends with its message ID. */
export class SpendingApiError extends Error {}

async function call<T>(path: string, init?: RequestInit): Promise<T> {
	const res = await fetch(path, {
		credentials: 'same-origin',
		cache: 'no-store',
		...init,
		headers: { 'Content-Type': 'application/json', ...(init?.headers ?? {}) }
	});
	const body = await res.json().catch(() => ({}));
	if (!res.ok) throw new SpendingApiError(typeof body?.error === 'string' ? body.error : res.statusText);
	return body as T;
}

export const getSpending = () => call<Spending>(MINE);
export const setOwnLimits = (assistant: string, limit: Limit) =>
	call<Spending>(`${MINE}/own-limits`, { method: 'PUT', body: JSON.stringify({ assistant, ...limit }) });
export const getAdminView = () => call<AdminView>(ADMIN);
export const setDefaultLimits = (limit: Limit) => call<AdminView>(`${ADMIN}/default`, { method: 'PUT', body: JSON.stringify(limit) });
export const setOverride = (userId: string, limit: Limit) =>
	call<AdminView>(`${ADMIN}/users/${encodeURIComponent(userId)}`, { method: 'PUT', body: JSON.stringify(limit) });

/** Dollars as text, always with two decimals: "$1.25". */
export function formatUsd(value: number): string {
	return `$${value.toFixed(2)}`;
}

/**
 * A limit box's text as a limit: empty is no limit (null), a number from 0 up is that many dollars,
 * anything else is invalid (undefined).
 */
export function parseLimit(text: string): number | null | undefined {
	const t = text.trim().replace(/^\$/, '');
	if (t === '') return null;
	if (!/^\d+(\.\d{1,2})?$/.test(t)) return undefined;
	const n = Number(t);
	return n <= 10_000_000 ? n : undefined;
}

/** A limit as the text of its box. */
export const limitText = (value: number | null | undefined): string => (value == null ? '' : String(value));

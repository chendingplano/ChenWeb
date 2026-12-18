import type { HarnessModel } from '$lib/services/harnessFrontendService';

export type PriceType = 'service' | 'llm';

export type PriceItem = {
	id?: number;
	item_name: string;
	item_type: 'input' | 'output';
	cache: '' | 'hit' | 'miss' | 'write';
	time_span: '' | 'peak' | 'off-peak';
	unit: string;
	currency: string;
	// Decimal string, so prices keep their exact precision.
	value: string;
};

// The Chat assistants whose model prices can be defined (spending limits use them).
export type PriceAssistant = '' | 'claude-code' | 'codex' | 'gemini';
export const ASSISTANT_NAMES: Record<Exclude<PriceAssistant, ''>, string> = { 'claude-code': 'Claude Code', codex: 'Codex', gemini: 'Gemini' };

export type PriceDefInput = {
	price_def_name: string;
	price_type: PriceType;
	description: string;
	// Set both to make this the price of one model of a Chat assistant, in USD per million-tokens.
	assistant: PriceAssistant;
	model: string;
	items: PriceItem[];
};

export type PriceDef = PriceDefInput & { id: number };

type Envelope = { status: boolean; results?: PriceDef[]; error_msg?: string };

async function request(url: string, init?: RequestInit): Promise<Envelope> {
	const response = await fetch(url, { credentials: 'same-origin', ...init });
	const body = await response.text();
	let parsed: Envelope | null = null;
	try {
		parsed = body ? (JSON.parse(body) as Envelope) : null;
	} catch {
		/* use HTTP status below */
	}
	if (!response.ok) throw new Error(parsed?.error_msg || `Request failed (${response.status})`);
	return parsed ?? { status: true };
}

export async function listPrices(): Promise<PriceDef[]> {
	return (await request('/api/v1/prices')).results ?? [];
}

export function createPrice(input: PriceDefInput): Promise<Envelope> {
	return request('/api/v1/prices', {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(input)
	});
}

export function updatePrice(id: number, input: PriceDefInput): Promise<Envelope> {
	return request(`/api/v1/prices/${id}`, {
		method: 'PUT',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(input)
	});
}

export function deletePrice(id: number): Promise<Envelope> {
	return request(`/api/v1/prices/${id}`, { method: 'DELETE' });
}

/** The items of a new assistant price: input, cached input, cache write and output, in USD per million-tokens. */
export function assistantItems(): PriceItem[] {
	const base = { unit: 'million-tokens', currency: 'USD', time_span: '' as const, value: '' };
	return [
		{ ...base, item_name: 'input', item_type: 'input', cache: 'miss' },
		{ ...base, item_name: 'input-cache-hit', item_type: 'input', cache: 'hit' },
		{ ...base, item_name: 'input-cache-write', item_type: 'input', cache: 'write' },
		{ ...base, item_name: 'output', item_type: 'output', cache: '' }
	];
}

/** True when the items are only the blank starter row, so that picking an assistant may replace them. */
export function itemsAreBlank(items: PriceItem[]): boolean {
	return items.every((i) => !i.item_name.trim() && !String(i.value).trim());
}

export type ModelChoice = { value: string; label: string };

/**
 * The models to choose from for an assistant price, from the model list Chat shows: the name a turn
 * reports (the resolved model, else the value) with its display name. Third-party provider models are
 * left out: they are not billed on the assistant's own account. A model that is already chosen but is
 * no longer listed stays selectable, so that editing a price never loses it.
 */
export function modelChoices(models: HarnessModel[], current = ''): ModelChoice[] {
	const seen = new Set<string>();
	const out: ModelChoice[] = [];
	for (const m of models) {
		if (m.provider) continue;
		const value = (m.resolvedModel || m.value || '').trim();
		if (!value || seen.has(value.toLowerCase())) continue;
		seen.add(value.toLowerCase());
		out.push({ value, label: m.displayName && m.displayName !== value ? `${m.displayName} (${value})` : value });
	}
	const chosen = current.trim();
	if (chosen && !seen.has(chosen.toLowerCase())) out.push({ value: chosen, label: chosen });
	return out;
}

/**
 * The cache value that suits an item of an assistant price: an input item is a miss, a hit or a write
 * (a blank becomes a miss, the plain input price), an output item has none.
 */
export function assistantCache(itemType: PriceItem['item_type'], cache: PriceItem['cache']): PriceItem['cache'] {
	if (itemType === 'output') return '';
	return cache === '' ? 'miss' : cache;
}

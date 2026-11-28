export const harnesses = ['claude-code', 'codex', 'deepseek-harness', 'pi'] as const;
export type Harness = (typeof harnesses)[number];
export type ProviderPlan = {
	id: string;
	label: string;
	billing: 'subscription' | 'pay-as-you-go';
	baseUrl: string;
	priority?: number;
	env: Record<string, string>;
	models?: string[];
	keySet?: boolean;
	keySetAt?: string;
	active?: boolean;
};
export type ProviderModel = {
	alias: string;
	displayName: string;
	modelId: string;
	description?: string;
	tiers?: Record<string, string>;
	contextWindow?: number;
	reasoningLevels?: string[];
};
export type ProviderCheck = {
	passed: boolean;
	date: string;
	modelIds: string[];
	endpoint: string;
	limits?: unknown;
	error?: string;
};
export type HarnessProvider = {
	id: string;
	name: string;
	enabled: boolean;
	api: string;
	plans: ProviderPlan[];
	models: ProviderModel[];
	lastCheck?: ProviderCheck;
	readOnly?: boolean;
	unsupportedReason?: string;
};
export type ProviderState = {
 checkAvailable?: boolean;
	providers: HarnessProvider[];
	api: string;
	available: boolean;
	readOnly?: boolean;
	error?: string;
	sync?: { status: string; error?: string };
	source: 'database' | 'harness';
};
export async function providerRequest<T>(
	harness: Harness,
	path = '',
	method = 'GET',
	body?: unknown,
	fetchFn: typeof fetch = fetch
): Promise<T> {
	const response = await fetchFn(`/api/v1/harness-providers/${harness}${path}`, {
		method,
		credentials: 'same-origin',
		cache: 'no-store',
		...(body === undefined
			? {}
			: { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
	});
	const result = await response.json().catch(() => ({}));
	if (!response.ok) throw new Error(result.error || result.error_msg || `HTTP ${response.status}`);
	return result as T;
}
// Session drafts contain definitions only. Server extensions and credential-like environment entries are excluded.
export function definitionDraft(providers: HarnessProvider[]): HarnessProvider[] {
	return providers.map((p) => ({
		id: p.id,
		name: p.name,
		api: p.api,
		enabled: p.enabled,
		readOnly: p.readOnly,
		unsupportedReason: p.unsupportedReason,
		plans: p.plans.map((v) => ({
			id: v.id,
			label: v.label,
			billing: v.billing,
			baseUrl: v.baseUrl,
			priority: v.priority,
			models: v.models,
			env: Object.fromEntries(
				Object.entries(v.env || {}).filter(
					([key]) => !/SECRET|PASSWORD|KEY|TOKEN|CREDENTIAL|AUTHORIZATION/i.test(key)
				)
			),
			keySet: v.keySet,
			keySetAt: v.keySetAt,
			active: v.active
		})),
		models: p.models.map((v) => ({
			alias: v.alias,
			displayName: v.displayName,
			modelId: v.modelId,
			description: v.description,
			tiers: v.tiers,
			contextWindow: v.contextWindow,
			reasoningLevels: v.reasoningLevels
		}))
	}));
}

// SemOS Frontend Controller (openspec semos-browser-use): per-tab registry where
// mounted SemOS pages and desktop apps register WebMCP-style structured controls
// so any harness agent can inspect and drive the live UI safely.

export type AppControlSafety = 'read_only' | 'mutating';

export type AppControlResult = {
	ok: boolean;
	message: string;
};

export interface AppControl {
	/** Logical app key, e.g. 'agent_docs' or 'desktop'. */
	app: string;
	/** Control/action name, e.g. 'set_filters'. */
	name: string;
	/** Plain-English description shown to the agent. */
	description: string;
	/** JSON Schema describing accepted arguments. */
	inputSchema: Record<string, unknown>;
	/** 'read_only' runs immediately; 'mutating' is refused without explicit approval. */
	safety: AppControlSafety;
	/** Runs directly against the mounted component's state. */
	execute: (args: Record<string, unknown>) => Promise<AppControlResult> | AppControlResult;
}

export type AppControlSpec = Omit<AppControl, 'execute'>;

interface RegisteredApp {
	app: string;
	controls: Map<string, AppControl>;
	getState?: () => Record<string, unknown>;
}

const registry = new Map<string, RegisteredApp>();

/**
 * Registers structured controls for a mounted SemOS app or page.
 * Returns an unregister function that removes the app's controls on unmount.
 */
export function registerAppControls(
	app: string,
	controls: AppControl[],
	getState?: () => Record<string, unknown>
): () => void {
	const key = app.trim();
	const controlMap = new Map<string, AppControl>();
	for (const control of controls) {
		controlMap.set(control.name, { ...control, app: key });
	}
	const entry: RegisteredApp = { app: key, controls: controlMap, getState };
	registry.set(key, entry);

	return () => {
		if (registry.get(key) === entry) {
			registry.delete(key);
		}
	};
}

/** Lists currently registered app keys. */
export function getRegisteredApps(): string[] {
	return [...registry.keys()];
}

/** Returns public control specs (without execute handlers) for one app. */
export function getAppControls(app: string): AppControlSpec[] {
	const entry = registry.get(app.trim());
	if (!entry) return [];
	return [...entry.controls.values()].map(({ execute: _execute, ...spec }) => spec);
}

/** Returns the read-only state snapshot of a registered app, if provided. */
export function getAppState(app: string): Record<string, unknown> | null {
	const entry = registry.get(app.trim());
	if (!entry?.getState) return null;
	try {
		return entry.getState();
	} catch {
		return null;
	}
}

/** Formats one control's parameter summary concisely for the page context block. */
export function formatControlSummary(spec: AppControlSpec): string {
	const props = (spec.inputSchema?.properties ?? {}) as Record<string, { type?: string; enum?: unknown[] }>;
	const required = new Set(Array.isArray(spec.inputSchema?.required) ? (spec.inputSchema.required as string[]) : []);
	const params = Object.entries(props).map(([name, schema]) => {
		const opt = required.has(name) ? '' : '?';
		const type = Array.isArray(schema?.enum)
			? schema.enum.map((v) => JSON.stringify(v)).join('|')
			: schema?.type ?? 'any';
		return `${name}${opt}: ${type}`;
	});
	const safetyTag = spec.safety === 'mutating' ? ' [mutating, requires approval]' : '';
	return `${spec.app}.${spec.name}({ ${params.join(', ')} })${safetyTag} — ${spec.description}`;
}

/**
 * Executes a registered app control on behalf of an agent's `run_app_action` call.
 * Read-only controls run immediately; mutating controls are refused unless approved.
 */
export async function executeAppAction(
	app: string,
	action: string,
	args: Record<string, unknown> = {},
	options: { approved?: boolean } = {}
): Promise<AppControlResult> {
	const appKey = app.trim();
	const actionName = action.trim();
	if (!appKey || !actionName) {
		return {
			ok: false,
			message: 'run_app_action requires both app and action names (MID-20261217-12)'
		};
	}

	const entry = registry.get(appKey);
	if (!entry) {
		const open = getRegisteredApps();
		const hint = open.length ? ` Open apps with controls: ${open.join(', ')}.` : ' No apps with controls are currently open.';
		return {
			ok: false,
			message: `App "${appKey}" is not open or has no registered controls.${hint} (MID-20261217-22)`
		};
	}

	const control = entry.controls.get(actionName);
	if (!control) {
		const known = [...entry.controls.keys()];
		return {
			ok: false,
			message: `App "${appKey}" has no control "${actionName}"; available controls: ${known.join(', ')} (MID-20261217-31)`
		};
	}

	if (control.safety === 'mutating' && !options.approved) {
		return {
			ok: false,
			message: `Control "${appKey}.${actionName}" is mutating and requires user approval before running (MID-20261217-38)`
		};
	}

	try {
		return await control.execute(args ?? {});
	} catch (error) {
		const detail = error instanceof Error ? error.message : String(error);
		return {
			ok: false,
			message: `Control "${appKey}.${actionName}" failed: ${detail} (MID-20261217-48)`
		};
	}
}

/** Clears all registered controls. Intended for unit tests. */
export function resetFrontendController(): void {
	registry.clear();
}

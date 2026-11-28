import { existsSync, mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { KeyFile, keyName } from "../common/keyfile.ts";

// Third-party providers that speak Anthropic's Messages API. ChenWeb owns the
// definitions and pushes them here; this file validates them, keeps the last
// valid copy, picks a plan, and builds a provider session's settings. The
// table never holds a key.

export type Billing = "subscription" | "pay-as-you-go";
export interface Plan { id: string; label: string; billing: Billing; baseUrl: string; priority?: number; env: Record<string, string>; models?: string[] }
export interface Tiers { opus?: string; sonnet?: string; haiku?: string; subagent?: string }
export interface ProviderModel { alias: string; displayName: string; modelId: string; description?: string; tiers?: Tiers }
export interface Provider { id: string; name: string; enabled: boolean; api: "anthropic-messages"; plans: Plan[]; models: ProviderModel[]; lastCheck?: Record<string, unknown> }
export interface Table { providers: Provider[] }

/** A rejected table; `entry` says which provider, plan or model is at fault. */
export class TableError extends Error { constructor(readonly entry: string, reason: string) { super(`${entry}: ${reason}`); } }
/** A turn that names a model the gateway cannot serve. */
export class ProviderUnavailableError extends Error { constructor(readonly providerId: string, message: string) { super(message); } }

const ID = /^[a-z0-9][a-z0-9-]{0,39}$/;
const ALIAS = /^[A-Za-z0-9._\[\]-]{1,64}$/;
const UPSTREAM_ID = /^[A-Za-z0-9._:\/\[\]@-]{1,128}$/;
const ENV_NAME = /^[A-Z][A-Z0-9_]{0,80}$/;
const SECRET_LIKE = /SECRET|PASSWORD|API_KEY|TOKEN|CREDENTIAL|_KEY$/i;
// Variables the gateway sets itself; a plan may not override them.
const RESERVED = /^(ANTHROPIC_|CLAUDE_CODE_SUBAGENT_MODEL$|CLAUDE_CODE_USE_)/;
const text = (value: unknown, max: number) => typeof value === "string" && value.length > 0 && value.length <= max && !/[\u0000-\u001f\u007f]/.test(value);

const record = (value: unknown, entry: string): Record<string, unknown> => {
  if (!value || typeof value !== "object" || Array.isArray(value)) throw new TableError(entry, "must be an object");
  return value as Record<string, unknown>;
};

function validatePlan(raw: unknown, entry: string): Plan {
  const p = record(raw, entry);
  if (typeof p.id !== "string" || !ID.test(p.id)) throw new TableError(entry, "plan id must be lowercase letters, digits and hyphens");
  const at = `${entry} plan ${p.id}`;
  if (!text(p.label, 80)) throw new TableError(at, "label is required");
  if (p.billing !== "subscription" && p.billing !== "pay-as-you-go") throw new TableError(at, "billing must be subscription or pay-as-you-go");
  let url: URL;
  try { url = new URL(String(p.baseUrl)); } catch { throw new TableError(at, "baseUrl is not a URL"); }
  if (url.protocol !== "https:") throw new TableError(at, "baseUrl must use https");
  if (url.username || url.password || url.search || url.hash) throw new TableError(at, "baseUrl must not carry credentials, a query or a fragment");
  if (p.priority !== undefined && (typeof p.priority !== "number" || !Number.isFinite(p.priority))) throw new TableError(at, "priority must be a number");
  const env: Record<string, string> = {};
  for (const [name, value] of Object.entries(p.env === undefined ? {} : record(p.env, `${at} env`))) {
    if (!ENV_NAME.test(name)) throw new TableError(at, `env name ${name} is not valid`);
    if (RESERVED.test(name)) throw new TableError(at, `env ${name} is set by the gateway`);
    if (SECRET_LIKE.test(name)) throw new TableError(at, `env ${name} looks like a secret; keys go in the key file, not the table`);
    if (typeof value !== "string" || /[\u0000-\u001f\u007f]/.test(value) || value.length > 1000) throw new TableError(at, `env ${name} must be a short string`);
    env[name] = value;
  }
  let models: string[] | undefined;
  if (p.models !== undefined) {
    if (!Array.isArray(p.models) || p.models.some((m) => typeof m !== "string")) throw new TableError(at, "models must be a list of aliases");
    models = p.models as string[];
  }
  return { id: p.id, label: p.label as string, billing: p.billing, baseUrl: url.toString().replace(/\/$/, ""), ...(p.priority !== undefined ? { priority: p.priority as number } : {}), env, ...(models ? { models } : {}) };
}

function validateModel(raw: unknown, entry: string): ProviderModel {
  const m = record(raw, entry);
  if (typeof m.alias !== "string" || !ALIAS.test(m.alias)) throw new TableError(entry, "model alias must be 1-64 letters, digits or . _ [ ] -");
  const at = `${entry} model ${m.alias}`;
  if (!text(m.displayName, 120)) throw new TableError(at, "displayName is required");
  if (typeof m.modelId !== "string" || !UPSTREAM_ID.test(m.modelId)) throw new TableError(at, "modelId is required (the provider's own model ID)");
  if (m.description !== undefined && !text(m.description, 400)) throw new TableError(at, "description must be short text");
  const tiers: Tiers = {};
  if (m.tiers !== undefined) {
    for (const [tier, id] of Object.entries(record(m.tiers, `${at} tiers`))) {
      if (!["opus", "sonnet", "haiku", "subagent"].includes(tier)) throw new TableError(at, `unknown tier ${tier}`);
      if (typeof id !== "string" || !UPSTREAM_ID.test(id)) throw new TableError(at, `tier ${tier} needs a model ID`);
      tiers[tier as keyof Tiers] = id;
    }
  }
  return { alias: m.alias, displayName: m.displayName as string, modelId: m.modelId, ...(m.description ? { description: m.description as string } : {}), ...(Object.keys(tiers).length ? { tiers } : {}) };
}

/** Checks a received table and returns the cleaned copy; throws TableError naming the entry. */
export function validateTable(input: unknown): Table {
  const root = record(input, "table");
  if (!Array.isArray(root.providers)) throw new TableError("table", "providers must be a list");
  const seen = new Set<string>();
  const providers = root.providers.map((raw): Provider => {
    const p = record(raw, "provider");
    if (typeof p.id !== "string" || !ID.test(p.id)) throw new TableError("provider", "id must be lowercase letters, digits and hyphens");
    const entry = `provider ${p.id}`;
    if (seen.has(p.id)) throw new TableError(entry, "duplicate provider id");
    seen.add(p.id);
    if (!text(p.name, 80)) throw new TableError(entry, "name is required");
    if (typeof p.enabled !== "boolean") throw new TableError(entry, "enabled must be true or false");
    if (p.api !== undefined && p.api !== "anthropic-messages") throw new TableError(entry, "Claude Code speaks only the anthropic-messages wire");
    if (!Array.isArray(p.plans) || p.plans.length === 0) throw new TableError(entry, "at least one plan is required");
    if (!Array.isArray(p.models) || p.models.length === 0) throw new TableError(entry, "at least one model is required");
    const plans = p.plans.map((plan) => validatePlan(plan, entry));
    const models = p.models.map((model) => validateModel(model, entry));
    for (const [what, ids] of [["plan", plans.map((x) => x.id)], ["model alias", models.map((x) => x.alias)]] as const) {
      if (new Set(ids).size !== ids.length) throw new TableError(entry, `duplicate ${what}`);
    }
    for (const plan of plans) for (const alias of plan.models ?? []) if (!models.some((m) => m.alias === alias)) throw new TableError(`${entry} plan ${plan.id}`, `lists unknown model ${alias}`);
    let lastCheck: Record<string, unknown> | undefined;
    if (p.lastCheck !== undefined) lastCheck = record(p.lastCheck, `${entry} lastCheck`);
    return { id: p.id, name: p.name as string, enabled: p.enabled, api: "anthropic-messages", plans, models, ...(lastCheck ? { lastCheck } : {}) };
  });
  return { providers };
}

/** Plans in the order they are tried: subscription before pay-as-you-go unless a priority says otherwise. */
export function planOrder(provider: Provider): Plan[] {
  const rank = (plan: Plan) => plan.priority ?? (plan.billing === "subscription" ? 0 : 100);
  return provider.plans.map((plan, index) => ({ plan, index })).sort((a, b) => rank(a.plan) - rank(b.plan) || a.index - b.index).map((x) => x.plan);
}

/** The plan that serves a provider now: the first in order that has a key. */
export function activePlan(provider: Provider, keys: KeyFile): Plan | undefined {
  return planOrder(provider).find((plan) => keys.has(keyName(provider.id, plan.id)));
}

export interface Resolved { provider: Provider; plan: Plan; model: ProviderModel; key: string }

/** The provider prefix of a model value, or undefined for an Anthropic model. */
export function providerPrefix(value: string | undefined): string | undefined {
  const colon = value?.indexOf(":") ?? -1;
  return value && colon > 0 ? value.slice(0, colon) : undefined;
}

/** Finds who serves a model value. Undefined means Anthropic; a bad provider prefix is an error, never a fallback. */
export function resolveModel(table: Table | undefined, keys: KeyFile | undefined, value: string | undefined): Resolved | undefined {
  const prefix = providerPrefix(value);
  if (!prefix) return undefined;
  const provider = table?.providers.find((p) => p.id === prefix);
  if (!provider) throw new ProviderUnavailableError(prefix, `Unknown provider "${prefix}" in model ${value}.`);
  if (!provider.enabled) throw new ProviderUnavailableError(provider.id, `Provider ${provider.name} is not enabled.`);
  const alias = value!.slice(prefix.length + 1);
  const model = provider.models.find((m) => m.alias === alias);
  if (!model) throw new ProviderUnavailableError(provider.id, `Provider ${provider.name} has no model "${alias}".`);
  const plan = keys ? activePlan(provider, keys) : undefined;
  if (!keys || !plan) throw new ProviderUnavailableError(provider.id, `Provider ${provider.name} has no key set.`);
  if (plan.models && !plan.models.includes(alias)) throw new ProviderUnavailableError(provider.id, `Plan ${plan.label} of ${provider.name} does not cover model ${alias}.`);
  return { provider, plan, model, key: keys.get(keyName(provider.id, plan.id))! };
}

/** The flag-settings `env` block for a provider session. Tiers default to the chosen model so Claude Code never asks the provider for a claude-* name. */
export function providerSettingsEnv(r: Resolved): Record<string, string> {
  const t = r.model.tiers ?? {};
  return {
    ...r.plan.env,
    ANTHROPIC_BASE_URL: r.plan.baseUrl,
    ANTHROPIC_AUTH_TOKEN: r.key,
    ANTHROPIC_MODEL: r.model.modelId,
    ANTHROPIC_DEFAULT_OPUS_MODEL: t.opus ?? r.model.modelId,
    ANTHROPIC_DEFAULT_SONNET_MODEL: t.sonnet ?? r.model.modelId,
    ANTHROPIC_DEFAULT_HAIKU_MODEL: t.haiku ?? r.model.modelId,
    CLAUDE_CODE_SUBAGENT_MODEL: t.subagent ?? r.model.modelId,
  };
}

/** Keeps the last valid table on disk, so the gateway works while ChenWeb is down. */
export class ProviderStore {
  #table?: Table;
  constructor(readonly path: string) {
    if (!existsSync(path)) return;
    try { this.#table = validateTable(JSON.parse(readFileSync(path, "utf8"))); } catch { /* a damaged copy counts as no table */ }
  }
  get table(): Table | undefined { return this.#table; }
  replace(input: unknown): Table {
    const table = validateTable(input);
    mkdirSync(dirname(this.path), { recursive: true, mode: 0o700 });
    const temp = join(dirname(this.path), `.providers-${Math.random().toString(36).slice(2)}.tmp`);
    writeFileSync(temp, JSON.stringify(table), { mode: 0o600 });
    renameSync(temp, this.path);
    this.#table = table;
    return table;
  }
}

/** Which provider each session started with, so a resumed session restarts the same way. A missing entry means Anthropic. */
export class Bindings {
  #map = new Map<string, { provider: string; model: string }>();
  constructor(readonly path: string) {
    if (!existsSync(path)) return;
    try {
      for (const [id, value] of Object.entries(JSON.parse(readFileSync(path, "utf8")) as Record<string, { provider?: unknown; model?: unknown }>)) {
        if (typeof value?.provider === "string" && typeof value.model === "string") this.#map.set(id, { provider: value.provider, model: value.model });
      }
    } catch { /* a damaged file means no bindings; sessions then resume as Anthropic */ }
  }
  get(sessionId: string) { return this.#map.get(sessionId); }
  set(sessionId: string, provider: string, model: string): void {
    const have = this.#map.get(sessionId);
    if (have?.provider === provider && have.model === model) return;
    this.#map.set(sessionId, { provider, model });
    mkdirSync(dirname(this.path), { recursive: true, mode: 0o700 });
    const temp = join(dirname(this.path), `.bindings-${Math.random().toString(36).slice(2)}.tmp`);
    writeFileSync(temp, JSON.stringify(Object.fromEntries(this.#map)), { mode: 0o600 });
    renameSync(temp, this.path);
  }
}

/**
 * Writes a provider session's flag settings to an owner-only file and returns
 * its path. A file, not inline JSON: inline settings would put the key on the
 * Claude Code command line, readable by any local user.
 */
export function writeSessionSettings(dir: string, env: Record<string, string>): string {
  mkdirSync(dir, { recursive: true, mode: 0o700 });
  const path = join(dir, `${crypto.randomUUID()}.json`);
  writeFileSync(path, JSON.stringify({ env }), { mode: 0o600 });
  return path;
}

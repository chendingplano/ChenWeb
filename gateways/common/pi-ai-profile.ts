import { existsSync, mkdirSync, readFileSync, renameSync, writeFileSync, copyFileSync, chmodSync } from "node:fs";
import { dirname, join } from "node:path";
import { homedir } from "node:os";
import { validateTable, planOrder, TableError, type Provider } from "./providers.ts";
import type { CheckResult } from "./provider-check.ts";

const json = (status: number, value: unknown) => new Response(JSON.stringify(value), { status, headers: { "content-type": "application/json" } });
type Doc = Record<string, any>;
const read = (path: string): Doc => { const value = existsSync(path) ? JSON.parse(readFileSync(path, "utf8")) : {}; if (!value || Array.isArray(value) || typeof value !== "object") throw new Error("invalid config"); return value; };
/** Owner-only atomic replacement; retain one timestamped previous copy. */
function save(path: string, doc: Doc) {
  mkdirSync(dirname(path), { recursive: true, mode: 0o700 });
  const temp = join(dirname(path), `.chenweb-${crypto.randomUUID()}.tmp`);
  writeFileSync(temp, JSON.stringify(doc, null, 2) + "\n", { mode: 0o600 });
  if (existsSync(path)) { const backup = `${path}.chenweb-${Date.now()}.bak`; copyFileSync(path, backup); chmodSync(backup, 0o600); }
  renameSync(temp, path);
}
const physical = (provider: string, plan: string) => `chenweb-${provider}--${plan}`;
const wire = (api: string) => api === "responses" ? "openai-responses" : api;
const cleanDefinition = (p: Provider) => JSON.stringify({ ...p, enabled: undefined, lastCheck: undefined });

/** Pi owns the file: unmanaged providers are never editable and their credentials never leave disk. */
export class PiProfiles {
  constructor(readonly agentDir = process.env.PI_CODING_AGENT_DIR ?? join(homedir(), ".pi", "agent"), readonly check?: (provider: Provider, planId: string, key: string) => Promise<boolean>) {}
  get modelsPath() { return join(this.agentDir, "models.json"); }
  get authPath() { return join(this.agentDir, "auth.json"); }
  #active(p: Provider, auth: Doc) { return planOrder(p).find((plan) => auth[physical(p.id, plan.id)]?.type === "api_key" && auth[physical(p.id, plan.id)]?.key); }
  #binding(p: Provider, auth: Doc) { const plan = this.#active(p, auth); return new Bun.CryptoHasher("sha256").update(cleanDefinition(p) + "\n" + (plan ? plan.id + "\n" + auth[physical(p.id, plan.id)].key : "")).digest("hex"); }
  #managed(doc: Doc): Provider[] {
    const providers: Provider[] = structuredClone(Array.isArray(doc.chenweb?.providers) ? doc.chenweb.providers : []);
    for (const p of providers) {
      const before = cleanDefinition(p);
      for (const plan of p.plans) {
        const raw = doc.providers?.[physical(p.id, plan.id)];
        if (!raw) continue;
        if (typeof raw.baseUrl === "string") plan.baseUrl = raw.baseUrl;
        if (typeof raw.api === "string") p.api = raw.api;
        if (typeof raw.name === "string") p.name = raw.name;
        // Runtime model fields take precedence over saved form metadata after a hand edit.
        if (p.enabled && Array.isArray(raw.models) && raw.models.length) p.models = raw.models.map((m: Doc, i: number) => {
          const old = p.models.find((v) => v.modelId === m.id) ?? p.models[i];
          return { ...old, alias: old?.alias ?? String(m.id).replace(/[^A-Za-z0-9._-]/g, "-").slice(0, 64), modelId: m.id, displayName: m.name ?? m.id, ...(m.contextWindow ? { contextWindow: m.contextWindow } : {}) };
        });
      }
      if (cleanDefinition(p) !== before) p.lastCheck = undefined;
    }
    return providers;
  }
  #write(doc: Doc, managed: Provider[], auth: Doc) {
    doc.providers ??= {};
    const old = this.#managed(doc);
    for (const p of old) for (const plan of p.plans) if (!managed.some((v) => v.id === p.id && v.plans.some((x) => x.id === plan.id))) delete doc.providers[physical(p.id, plan.id)];
    for (const p of managed) {
      const active = this.#active(p, auth);
      for (const plan of p.plans) {
        const id = physical(p.id, plan.id);
        if (doc.providers[id] && !old.some((v) => v.id === p.id && v.plans.some((x) => x.id === plan.id))) throw new Error("managed provider name collides with an existing entry");
        const previous = doc.providers[id] ?? {};
        doc.chenweb ??= {}; doc.chenweb.templates ??= {};
        const templates = previous.models?.length ? previous.models : doc.chenweb.templates[id] ?? [];
        doc.chenweb.templates[id] = templates;
        doc.providers[id] = { ...previous, name: p.name, api: wire(p.api), baseUrl: plan.baseUrl, authHeader: true, models: p.enabled && active?.id === plan.id ? p.models.filter((m) => !plan.models || plan.models.includes(m.alias)).map((m) => ({ ...(templates.find((v: Doc) => v.id === m.modelId) ?? {}), id: m.modelId, name: m.displayName, ...(m.contextWindow ? { contextWindow: m.contextWindow } : {}) })) : [] };
      }
    }
    doc.chenweb = { ...(doc.chenweb ?? {}), providers: managed };
    save(this.modelsPath, doc);
  }
  async route(request: Request, path: string): Promise<Response> {
    try {
      const doc = read(this.modelsPath), auth = read(this.authPath), managed = this.#managed(doc);
      let invalidated = false;
      for (const p of managed) if (p.lastCheck?.binding && p.lastCheck.binding !== this.#binding(p, auth)) { p.lastCheck = undefined; p.enabled = false; invalidated = true; }
      const customized = managed.some((p) => p.plans.some((plan) => {
        const raw = doc.providers?.[physical(p.id, plan.id)];
        return raw && (raw.apiKey || raw.headers || raw.compat || raw.modelOverrides || raw.models?.some((m: Doc) => m.api || m.baseUrl || m.headers || m.compat));
      }));
      if (invalidated && !customized) this.#write(doc, managed, auth);
      const reason = "A managed Pi profile has custom authentication or wire overrides. Manage that profile in Pi until those overrides are removed.";
      if (customized && request.method !== "GET") return json(409, { readOnly: true, error: reason });
      if (request.method === "GET" && path === "/v1/providers") {
        const unmanaged = Object.entries(doc.providers ?? {}).filter(([id]) => !managed.some((p) => p.plans.some((plan) => physical(p.id, plan.id) === id))).map(([id, raw]) => {
          const p = raw as Doc;
          // Explicit projection: never serialize raw profile fields (apiKey/headers may be secrets).
          return { id, name: p.name ?? id, enabled: true, api: p.api ?? "openai-completions", readOnly: true, unsupportedReason: "Existing Pi profile is managed outside ChenWeb.", plans: [{ id: "existing", label: "Existing profile", billing: "pay-as-you-go", baseUrl: p.baseUrl ?? "", env: {}, keySet: !!auth[id] || (typeof p.apiKey === "string" && !p.apiKey.startsWith("!") && (/^[A-Z][A-Z0-9_]*$/.test(p.apiKey) ? !!process.env[p.apiKey] : !!p.apiKey)), active: true }], models: (p.models ?? []).map((m: Doc) => ({ alias: m.id, modelId: m.id, displayName: m.name ?? m.id, ...(m.contextWindow ? { contextWindow: m.contextWindow } : {}) })) };
        });
        return json(200, { providers: [...managed.map((p) => { const active = this.#active(p, auth); return { ...p, ...(p.lastCheck ? { lastCheck: Object.fromEntries(Object.entries(p.lastCheck).filter(([k]) => k !== "binding")) } : {}), plans: p.plans.map((plan) => ({ ...plan, keySet: !!auth[physical(p.id, plan.id)], keySetAt: auth[physical(p.id, plan.id)]?.chenwebSetAt, active: active?.id === plan.id })) }; }), ...unmanaged], api: "openai-completions", checkAvailable: !!this.check, readOnly: customized, ...(customized ? { error: reason } : {}) });
      }
      if (request.method === "PUT" && path === "/v1/providers") {
        const text = await request.text(); if (text.length > 256 * 1024) return json(400, { error: "request too large" });
        const input = JSON.parse(text); if (!Array.isArray(input.providers)) throw new Error("providers must be a list");
        const next: Provider[] = input.providers.filter((p: Doc) => !p.readOnly).map((p: Doc) => {
          const api = wire(p.api ?? "openai-completions");
          if (!["anthropic-messages", "openai-responses", "openai-completions"].includes(api)) throw new TableError("provider", "Pi supports anthropic-messages, openai-responses and openai-completions wires");
          const v = validateTable({ providers: [{ ...p, api }] }, api as Provider["api"]).providers[0]!;
          if (v.plans.some((plan) => Object.keys(plan.env).length)) throw new TableError(`provider ${v.id}`, "Pi profiles do not support per-plan environment variables");
          const old = managed.find((x) => x.id === v.id);
          if (old && cleanDefinition(old) !== cleanDefinition(v)) v.enabled = false;
          v.lastCheck = old && cleanDefinition(old) === cleanDefinition(v) ? old.lastCheck : undefined;
          if (v.lastCheck?.binding !== this.#binding(v, auth)) v.lastCheck = undefined;
          if (v.enabled && !(v.lastCheck?.passed === true)) throw new TableError(`provider ${v.id}`, "a passed live check is required before enabling");
          return v;
        });
        if (new Set(next.map((p) => p.id)).size !== next.length) throw new TableError("provider", "duplicate provider id");
        const entries = next.flatMap((p) => p.plans.map((plan) => physical(p.id, plan.id)));
        if (new Set(entries).size !== entries.length) throw new TableError("provider", "provider and plan IDs collide in the Pi profile namespace");
        this.#write(doc, next, auth);
        return json(200, { status: "ok", providers: next.length });
      }
      const keyRoute = path.match(/^\/v1\/providers\/([^/]+)\/plans\/([^/]+)\/key$/);
      const checkRoute = path.match(/^\/v1\/providers\/([^/]+)\/check$/);
      const id = decodeURIComponent(keyRoute?.[1] ?? checkRoute?.[1] ?? "");
      const p = managed.find((v) => v.id === id);
      if (!p) return json(404, { error: "no such managed provider" });
      if (keyRoute && ["PUT", "DELETE"].includes(request.method)) {
        const plan = p.plans.find((v) => v.id === decodeURIComponent(keyRoute[2]!));
        if (!plan) return json(404, { error: "no such plan" });
        const name = physical(p.id, plan.id);
        if (request.method === "DELETE") delete auth[name];
        else {
          const text = await request.text(); if (text.length > 16 * 1024) throw new Error("invalid key");
          const { key } = JSON.parse(text);
          if (typeof key !== "string" || !key || key.length > 4096 || /[\s\u0000-\u001f\u007f]/.test(key)) throw new Error("invalid key");
          auth[name] = { type: "api_key", key, chenwebSetAt: new Date().toISOString() };
        }
        p.enabled = false; p.lastCheck = undefined;
        // Disable the runtime entry before changing credentials, including on partial failures.
        this.#write(doc, managed, auth); save(this.authPath, auth);
        return json(200, { keySet: !!auth[name], ...(auth[name]?.chenwebSetAt ? { keySetAt: auth[name].chenwebSetAt } : {}) });
      }
      if (checkRoute && request.method === "POST") {
        if (!this.check) return json(501, { readOnly: true, error: "Pi live checks are unavailable" });
        const plan = this.#active(p, auth), before = this.#binding(p, auth);
        let passed = false;
        try { passed = !!plan && await this.check(structuredClone(p), plan.id, auth[physical(p.id, plan.id)].key); } catch { /* no subprocess error text */ }
        const latest = read(this.modelsPath), latestAuth = read(this.authPath), providers = this.#managed(latest), current = providers.find((v) => v.id === p.id);
        if (!current || this.#binding(current, latestAuth) !== before) return json(409, { error: "provider changed during check; check again" });
        const result: CheckResult = { passed, date: new Date().toISOString(), modelIds: p.models.filter((m) => !plan?.models || plan.models.includes(m.alias)).slice(0, 1).map((m) => m.modelId), endpoint: plan?.baseUrl ?? null, ...(!passed ? { error: plan ? "Pi live check failed or timed out." : "Set a plan key before checking." } : {}) };
        current.lastCheck = { ...result, binding: before }; if (!passed) current.enabled = false;
        this.#write(latest, providers, latestAuth);
        return json(200, result);
      }
      return json(404, { error: "not found" });
    } catch (error) { if (error instanceof TableError) return json(400, { error: error.message, entry: error.entry }); return json(400, { error: "Pi provider configuration could not be read or updated. Verify the profile and its permissions.", readOnly: true }); }
  }
}

export async function readOnlyProfiles(request: Request, models: () => Promise<{ value: string; displayName: string }[]>): Promise<Response> {
  const reason = "The installed harness does not expose a verified provider settings write adapter. Manage providers with the harness configuration tools.";
  if (request.method !== "GET") return json(501, { readOnly: true, error: reason });
  try {
    const groups = new Map<string, any>();
    for (const model of await models()) {
      const colon = model.value.indexOf(":");
      const id = colon > 0 ? model.value.slice(0, colon) : "harness";
      const upstream = colon > 0 ? model.value.slice(colon + 1) : model.value;
      if (!groups.has(id)) groups.set(id, { id, name: id, enabled: true, api: "harness-managed", plans: [], models: [], readOnly: true, unsupportedReason: reason });
      groups.get(id).models.push({ alias: upstream, modelId: upstream, displayName: model.displayName });
    }
    return json(200, { providers: [...groups.values()], readOnly: true, error: reason });
  }
  catch { return json(503, { providers: [], readOnly: true, error: "Harness provider configuration is unavailable." }); }
}

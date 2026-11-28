import { KeyFile, KeyFileError, keyName } from "./keyfile.ts";
import { ProviderStore, TableError, activePlan, validateTable, providerCheckBinding, type Provider } from "./providers.ts";

import type { CheckResult } from "./provider-check.ts";

const definition = (p: Provider) => JSON.stringify({ ...p, enabled: undefined, lastCheck: undefined });
const binding = providerCheckBinding;
const json = (status: number, value: unknown) => new Response(JSON.stringify(value), { status, headers: { "content-type": "application/json" } });
async function readJSON(request: Request, max: number): Promise<unknown> { const text = await request.text(); if (new TextEncoder().encode(text).byteLength > max) throw new Error("request too large"); return JSON.parse(text); }

/** What the admin page sees of one provider: plans with key status, never a key. */
function providerView(provider: Provider, keys: KeyFile) {
  const active = activePlan(provider, keys);
  return {
    id: provider.id, name: provider.name, enabled: provider.enabled, api: provider.api, models: provider.models,
    ...(provider.lastCheck ? { lastCheck: Object.fromEntries(Object.entries(provider.lastCheck).filter(([name]) => name !== "binding")) } : {}),
    plans: provider.plans.map((plan) => {
      const name = keyName(provider.id, plan.id);
      return { ...plan, keySet: keys.has(name), ...(keys.setAt(name) ? { keySetAt: keys.setAt(name) } : {}), active: active?.id === plan.id };
    }),
  };
}

export async function providerRoutes(request: Request, path: string, support: { store: ProviderStore; keys: KeyFile; check?: (provider: Provider) => Promise<boolean> }): Promise<Response> {
    if (request.method === "GET" && path === "/v1/providers") {
      let changed = false;
      for (const provider of support.store.table?.providers ?? []) {
        if (provider.lastCheck?.binding && provider.lastCheck.binding !== binding(provider, support.keys)) { provider.lastCheck = undefined; provider.enabled = false; changed = true; }
      }
      if (changed) support.store.replace(support.store.table);
      return new Response(support.keys.redact(JSON.stringify({ providers: (support.store.table?.providers ?? []).map((p) => providerView(p, support.keys)), api: support.store.api, checkAvailable: !!support.check })), { headers: { "content-type": "application/json" } });
    }
    if (request.method === "PUT" && path === "/v1/providers") {
      let body; try { body = await readJSON(request, 256 * 1024); } catch { return json(400, { error: "invalid request" }); }
      try {
        const candidate = validateTable(body, support.store.api);
        for (const p of candidate.providers) {
          const old = support.store.table?.providers.find((v) => v.id === p.id);
          // Check results are server-owned. A pushed JSON result is never authority to enable.
          p.lastCheck = old && definition(old) === definition(p) ? old.lastCheck : undefined;
          if (p.lastCheck?.binding && p.lastCheck.binding !== binding(p, support.keys)) p.lastCheck = undefined;
          if (p.enabled && !(old?.enabled && !old.lastCheck?.binding && definition(old) === definition(p)) && !(p.lastCheck?.passed === true && p.lastCheck.binding === binding(p, support.keys))) throw new TableError(`provider ${p.id}`, "a passed live check is required before enabling");
          if (old && definition(old) !== definition(p)) p.enabled = false;
        }
        const table = support.store.replace(candidate);
        return json(200, { status: "ok", providers: table.providers.length });
      } catch (error) {
        if (error instanceof TableError) return json(400, { error: error.message, entry: error.entry });
        throw error;
      }
    }
    const check = path.match(/^\/v1\/providers\/([^/]+)\/check$/);
    if (check && request.method === "POST") {
      const provider = support.store.table?.providers.find((p) => p.id === decodeURIComponent(check[1]!));
      if (!provider) return json(404, { error: "no such provider" });
      if (!support.check) return json(501, { error: "live checks are unavailable", readOnly: true });
      const before = binding(provider, support.keys);
      const plan = activePlan(provider, support.keys);
      let passed = false;
      try { passed = !!plan && await support.check(structuredClone(provider)); } catch { /* runner output is never exposed */ }
      const current = support.store.table?.providers.find((p) => p.id === provider.id);
      if (!current || before !== binding(current, support.keys)) return json(409, { error: "provider changed during check; check again" });
      const result: CheckResult = { passed, date: new Date().toISOString(), modelIds: provider.models.filter((m) => !plan?.models || plan.models.includes(m.alias)).slice(0, 1).map((m) => m.modelId), endpoint: plan?.baseUrl ?? null, limits: ["One configured model checked with the harness's tool-using probe."], ...(!passed ? { error: plan ? "Harness live check failed or timed out." : "Set a plan key before checking." } : {}) };
      current.lastCheck = { ...result, binding: before };
      if (!passed) current.enabled = false;
      support.store.replace(support.store.table);
      return json(200, result);
    }
    const key = path.match(/^\/v1\/providers\/([^/]+)\/plans\/([^/]+)\/key$/);
    if (key && (request.method === "PUT" || request.method === "DELETE")) {
      const providerId = decodeURIComponent(key[1]!), planId = decodeURIComponent(key[2]!);
      const provider = support.store.table?.providers.find((p) => p.id === providerId);
      if (!provider?.plans.some((plan) => plan.id === planId)) return json(404, { error: "no such provider plan" });
      const name = keyName(providerId, planId);
      try {
        const invalidate = () => { provider.lastCheck = undefined; provider.enabled = false; support.store.replace(support.store.table); };
        if (request.method === "DELETE") { support.keys.remove(name); invalidate(); return json(200, { keySet: false }); }
        let body; try { body = (await readJSON(request, 16 * 1024)) as { key?: unknown }; } catch { return json(400, { error: "invalid request" }); }
        if (typeof body?.key !== "string") return json(400, { error: "key is required" });
        support.keys.set(name, body.key);
        invalidate();
        return json(200, { keySet: true, keySetAt: support.keys.setAt(name) });
      } catch (error) {
        // The message never includes the key.
        if (error instanceof KeyFileError) return json(400, { error: error.message });
        throw error;
      }
    }
    return json(404, { error: "not found" });
  }

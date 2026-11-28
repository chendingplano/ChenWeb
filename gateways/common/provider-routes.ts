import { KeyFile, KeyFileError, keyName } from "./keyfile.ts";
import { ProviderStore, TableError, activePlan, type Provider } from "./providers.ts";

const json = (status: number, value: unknown) => new Response(JSON.stringify(value), { status, headers: { "content-type": "application/json" } });
async function readJSON(request: Request, max: number): Promise<unknown> { const text = await request.text(); if (new TextEncoder().encode(text).byteLength > max) throw new Error("request too large"); return JSON.parse(text); }

/** What the admin page sees of one provider: plans with key status, never a key. */
function providerView(provider: Provider, keys: KeyFile) {
  const active = activePlan(provider, keys);
  return {
    id: provider.id, name: provider.name, enabled: provider.enabled, api: provider.api, models: provider.models,
    ...(provider.lastCheck ? { lastCheck: provider.lastCheck } : {}),
    plans: provider.plans.map((plan) => {
      const name = keyName(provider.id, plan.id);
      return { ...plan, keySet: keys.has(name), ...(keys.setAt(name) ? { keySetAt: keys.setAt(name) } : {}), active: active?.id === plan.id };
    }),
  };
}

export async function providerRoutes(request: Request, path: string, support: { store: ProviderStore; keys: KeyFile }): Promise<Response> {
    if (request.method === "GET" && path === "/v1/providers") {
      return json(200, { providers: (support.store.table?.providers ?? []).map((p) => providerView(p, support.keys)), api: support.store.api });
    }
    if (request.method === "PUT" && path === "/v1/providers") {
      let body; try { body = await readJSON(request, 256 * 1024); } catch { return json(400, { error: "invalid request" }); }
      try {
        const table = support.store.replace(body);
        return json(200, { status: "ok", providers: table.providers.length });
      } catch (error) {
        if (error instanceof TableError) return json(400, { error: error.message, entry: error.entry });
        throw error;
      }
    }
    const key = path.match(/^\/v1\/providers\/([^/]+)\/plans\/([^/]+)\/key$/);
    if (key && (request.method === "PUT" || request.method === "DELETE")) {
      const providerId = decodeURIComponent(key[1]!), planId = decodeURIComponent(key[2]!);
      const provider = support.store.table?.providers.find((p) => p.id === providerId);
      if (!provider?.plans.some((plan) => plan.id === planId)) return json(404, { error: "no such provider plan" });
      const name = keyName(providerId, planId);
      try {
        if (request.method === "DELETE") { support.keys.remove(name); return json(200, { keySet: false }); }
        let body; try { body = (await readJSON(request, 16 * 1024)) as { key?: unknown }; } catch { return json(400, { error: "invalid request" }); }
        if (typeof body?.key !== "string") return json(400, { error: "key is required" });
        support.keys.set(name, body.key);
        return json(200, { keySet: true, keySetAt: support.keys.setAt(name) });
      } catch (error) {
        // The message never includes the key.
        if (error instanceof KeyFileError) return json(400, { error: error.message });
        throw error;
      }
    }
    return json(404, { error: "not found" });
  }

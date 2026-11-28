import { afterEach, expect, test } from "bun:test";
import { mkdtempSync, readFileSync, writeFileSync, rmSync, statSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { KeyFile } from "../common/keyfile.ts";
import { ProviderStore } from "../common/providers.ts";
import type { Connect, RpcHandlers } from "./appserver.ts";
import { CodexHarness } from "./harness.ts";
import { createGatewayHandler, codexEnv } from "./server.ts";
import { providerProcess, scrub, type ProviderSupport } from "./providers.ts";

const folders: string[] = [];
const harnesses: CodexHarness[] = [];
afterEach(() => { harnesses.splice(0).forEach((h) => h.close()); folders.splice(0).forEach((d) => rmSync(d, { recursive: true, force: true })); });
const provider = (id = "acme") => ({ id, name: id, enabled: true, api: "responses", plans: [
  { id: "payg", label: "Pay as you go", billing: "pay-as-you-go", baseUrl: "https://example.invalid/v1" },
  { id: "sub", label: "Subscription", billing: "subscription", baseUrl: "https://subscription.invalid/v1" },
], models: [{ alias: "fast", displayName: "Fast", modelId: "upstream-fast", contextWindow: 64000 }, { alias: "big", displayName: "Big", modelId: "upstream-big", contextWindow: 128000 }] });

function setup(options: { failList?: boolean; failTurn?: boolean; holdProvider?: string; idleMs?: number } = {}) {
  const stateDir = mkdtempSync(join(tmpdir(), "codex-routing-")); folders.push(stateDir);
  const catalogSource = join(stateDir, "source-catalog.json");
  writeFileSync(catalogSource, JSON.stringify({ models: [{ base_instructions: "Synthetic test instructions" }] }));
  const support: ProviderSupport = { stateDir, store: new ProviderStore(join(stateDir, "providers.json"), "responses"), keys: new KeyFile(join(stateDir, "keys.env")) };
  support.store.replace({ providers: [provider(), provider("other")] });
  support.keys.set("PROVIDER_ACME_PAYG_KEY", "private-acme-key");
  support.keys.set("PROVIDER_OTHER_PAYG_KEY", "private-other-key");
  const records = new Map<string, any>();
  const processes: { provider: string; handlers: RpcHandlers; requests: { method: string; params: any }[]; process?: ReturnType<typeof providerProcess> }[] = [];
  const connect = (provider: string, process?: ReturnType<typeof providerProcess>): Connect => async (handlers) => {
    const instance = { provider, handlers, requests: [] as { method: string; params: any }[], process }; processes.push(instance);
    return { close() { handlers.closed(); }, async request(method, params: any): Promise<any> {
      instance.requests.push({ method, params });
      if (method === "model/list") { if (options.failList) throw new Error("offline"); return { data: [{ model: "native-default", displayName: "Default", description: "", isDefault: true }], nextCursor: null }; }
      if (method === "thread/read") { if (!records.has(params.threadId)) throw new Error("missing"); return { thread: records.get(params.threadId) }; }
      if (method === "thread/start") {
        // Simulate a machine default pointing at another provider. Explicit values must win.
        const id = `019a0000-2222-7333-8444-${String(records.size + 1).padStart(12, "0")}`;
        const thread = { id, cwd: "/work", modelProvider: params.modelProvider ?? "wrong-default", model: params.model, turns: [] };
        records.set(id, thread); return { thread, model: params.model };
      }
      if (method === "thread/resume") return { thread: records.get(params.threadId), model: params.model ?? records.get(params.threadId).model };
      if (method === "turn/start") {
        if (params.model) records.get(params.threadId).model = params.model;
        if (options.holdProvider === provider) return { turn: { id: "turn" } };
        setTimeout(() => handlers.notification("turn/completed", { threadId: params.threadId, turn: { id: "turn", status: options.failTurn ? "failed" : "completed", error: options.failTurn ? { message: "401 rejected private-acme-key Authorization: Bearer other-secret" } : null } }), 0);
        return { turn: { id: "turn" } };
      }
      return {};
    } };
  };
  const make = () => {
    const harness = new CodexHarness({ cwd: "/work", idleMs: options.idleMs ?? 60_000, providers: support, connect: connect("openai"), connectProvider: (r) => connect(r.provider.id, providerProcess(r, stateDir, codexEnv({ PATH: "/bin", PROVIDER_OTHER_PAYG_KEY: "inherited-other", OPENAI_API_KEY: "inherited" }), catalogSource)) });
    harnesses.push(harness);
    const handler = createGatewayHandler({ secret: "s", harness, providers: support });
    const call = (method: string, path: string, body?: unknown, secret = "s") => handler(new Request(`http://test${path}`, { method, headers: { authorization: `Bearer ${secret}` }, body: body === undefined ? undefined : JSON.stringify(body) }));
    const turn = async (model?: string, sessionId?: string) => {
      const response = await call("POST", "/v1/turns", { message: "hello", model, sessionId });
      const text = await response.text();
      return { status: response.status, text, events: response.status === 200 ? text.trim().split("\n").map((s) => JSON.parse(s)) : [] };
    };
    return { harness, call, turn };
  };
  return { support, processes, records, make, ...make() };
}

test("separate provider processes receive only their own key; native thread explicitly selects OpenAI", async () => {
  const s = setup();
  await s.turn("acme:fast"); await s.turn("other:fast"); await s.turn();
  expect(s.processes.map((p) => p.provider).sort()).toEqual(["acme", "openai", "other"]);
  const a = s.processes.find((p) => p.provider === "acme")!;
  expect(a.process!.env).toEqual({ PATH: "/bin", PROVIDER_ACME_PAYG_KEY: "private-acme-key" });
  expect(JSON.stringify(a.process!.config)).not.toContain("private-acme-key");
  expect(a.requests.find((r) => r.method === "thread/start")!.params).toMatchObject({ modelProvider: "acme", model: "upstream-fast" });
  expect([...s.records.values()].at(-1).modelProvider).toBe("openai");
  const catalog = JSON.parse(readFileSync(join(s.support.stateDir, "catalog-acme.json"), "utf8"));
  expect(catalog.models[0].context_window).toBe(64000);
  expect(catalog.models[0].supported_reasoning_levels).toEqual([]);
  expect(statSync(join(s.support.stateDir, "catalog-acme.json")).mode & 0o777).toBe(0o600);
});

test("provider conflict is HTTP 409 and sends no turn; model change within the provider works", async () => {
  const s = setup(); const first = await s.turn("acme:fast"); const id = first.events[0].sessionId;
  expect(first.events[0]).toMatchObject({ provider: "acme", model: "acme:fast" });
  const before = s.processes.flatMap((p) => p.requests).length;
  expect((await s.turn("native", id)).status).toBe(409);
  expect(s.processes.flatMap((p) => p.requests).length).toBe(before);
  expect((await s.turn("acme:big", id)).events[0].model).toBe("acme:big");
  expect(s.processes.find((p) => p.provider === "acme")!.requests.filter((r) => r.method === "turn/start").at(-1)!.params.model).toBe("upstream-big");
});

test("thread record routes resume after gateway restart without a sidecar", async () => {
  const s = setup(); const first = await s.turn("acme:big"); const id = first.events[0].sessionId;
  s.harness.close(); await Bun.sleep(1);
  const next = s.make();
  const resumed = await next.turn(undefined, id);
  expect(resumed.status).toBe(200); expect(resumed.events[0].provider).toBe("acme");
  const rpc = s.processes.filter((p) => p.provider === "acme").at(-1)!;
  expect(rpc.requests.find((r) => r.method === "thread/resume")!.params).toEqual({ threadId: id, modelProvider: "acme" });
  expect([...s.records.values()][0].model).toBe("upstream-big");
  expect((await next.turn(undefined, id)).events[0].model).toBe("acme:big");
});

test("provider crash ends only its turn, restarts on next turn and scrubs failures", async () => {
  const s = setup({ failTurn: true });
  const result = await s.turn("acme:fast");
  expect(result.text).not.toContain("private-acme-key"); expect(result.text).not.toContain("other-secret");
  expect(result.events.find((e) => e.type === "error")).toMatchObject({ provider: "acme" });
  const id = result.events[0].sessionId;
  s.processes.find((p) => p.provider === "acme")!.handlers.closed();
  expect((await s.turn("acme:fast", id)).status).toBe(200);
  expect(s.processes.filter((p) => p.provider === "acme")).toHaveLength(2);
});

test("provider models survive native listing failure and key changes bypass the native cache", async () => {
  const s = setup({ failList: true });
  const listed = await (await s.call("GET", "/v1/models")).json();
  expect(listed.openai).toBe("unavailable"); expect(listed.models[0]).toMatchObject({ value: "acme:fast", provider: "acme", plan: "Pay as you go" });
  s.support.keys.remove("PROVIDER_ACME_PAYG_KEY");
  expect((await (await s.call("GET", "/v1/models")).json()).models.every((m: any) => m.provider === "other")).toBe(true);
});

test("provider routes validate wire, retain good table, and expose only key status", async () => {
  const s = setup();
  expect((await s.call("GET", "/v1/providers", undefined, "bad")).status).toBe(401);
  const invalid = provider(); invalid.api = "anthropic-messages";
  expect((await s.call("PUT", "/v1/providers", { providers: [invalid] })).status).toBe(400);
  expect(new ProviderStore(s.support.store.path, "responses").table!.providers).toHaveLength(2);
  expect((await s.call("PUT", "/v1/providers/acme/plans/sub/key", { key: "new-subscription-key" })).status).toBe(200);
  const view = await (await s.call("GET", "/v1/providers")).text();
  expect(view).not.toContain("private-acme-key"); expect(view).not.toContain("new-subscription-key");
  expect(JSON.parse(view).providers[0].plans[1]).toMatchObject({ keySet: true, active: true });
  await s.turn("acme:fast");
  expect(s.processes.find((p) => p.provider === "acme")!.process!.env.PROVIDER_ACME_SUB_KEY).toBe("new-subscription-key");
  await s.call("DELETE", "/v1/providers/acme/plans/sub/key");
});

test("unknown providers, missing keys and uncovered models are refused before process startup", async () => {
  const s = setup();
  expect((await s.turn("missing:fast")).status).toBe(422);
  s.support.keys.remove("PROVIDER_ACME_PAYG_KEY"); expect((await s.turn("acme:fast")).status).toBe(422);
  s.support.keys.set("PROVIDER_ACME_PAYG_KEY", "private-acme-key");
  const p = provider(); Object.assign(p.plans[0]!, { models: ["fast"] }); s.support.store.replace({ providers: [p] });
  expect((await s.turn("acme:big")).status).toBe(422); expect(s.processes).toHaveLength(0);
});


test("a crash during a provider turn preserves native threads and restarts the provider", async () => {
  const options = { holdProvider: "acme" as string | undefined };
  const s = setup(options);
  const native = await s.turn();
  const response = await s.call("POST", "/v1/turns", { message: "held", model: "acme:fast" });
  await Bun.sleep(5);
  const acme = s.processes.find((p) => p.provider === "acme")!;
  acme.handlers.closed();
  const text = await response.text();
  expect(text).toContain('"provider":"acme"'); expect(text).toContain("stopped unexpectedly");
  expect(s.harness.isLive(native.events[0].sessionId)).toBe(true);
  options.holdProvider = undefined;
  const id = JSON.parse(text.split("\n")[0]!).sessionId;
  expect((await s.turn(undefined, id)).events.at(-1).status).toBe("completed");
  expect(s.processes.filter((p) => p.provider === "acme")).toHaveLength(2);
});

test("an idle provider process reloads a changed key for the next thread", async () => {
  const s = setup({ idleMs: 5 }); await s.turn("acme:fast"); await Bun.sleep(15);
  s.support.keys.set("PROVIDER_ACME_PAYG_KEY", "replacement-key");
  await s.turn("acme:fast");
  const children = s.processes.filter((p) => p.provider === "acme");
  expect(children).toHaveLength(2);
  expect(children[1]!.process!.env.PROVIDER_ACME_PAYG_KEY).toBe("replacement-key");
});

test("new threads use changed plans while existing threads retain their original configuration", async () => {
  const s = setup(); const first = await s.turn("acme:fast"); const id = first.events[0].sessionId;
  s.support.keys.set("PROVIDER_ACME_SUB_KEY", "subscription-key");
  await s.turn("acme:fast");
  const children = s.processes.filter((p) => p.provider === "acme");
  expect(children).toHaveLength(2);
  expect(children[1]!.process!.env.PROVIDER_ACME_SUB_KEY).toBe("subscription-key");
  expect((await s.turn(undefined, id)).events.at(-1).status).toBe("completed");
  expect(children[0]!.requests.filter((r) => r.method === "turn/start")).toHaveLength(2);
  s.support.store.replace({ providers: [] });
  s.support.keys.remove("PROVIDER_ACME_PAYG_KEY");
  expect((await s.turn(undefined, id)).status).toBe(200);
});

test("saved history redacts provider keys and authorization headers after a restart", async () => {
  const s = setup(); const first = await s.turn("acme:fast"); const id = first.events[0].sessionId;
  s.records.get(id).turns = [{ items: [{ id: "saved", type: "agentMessage", text: "private-acme-key Authorization: Bearer saved-header-secret" }] }];
  s.harness.close(); await Bun.sleep(1);
  const next = s.make();
  const response = await next.call("GET", `/v1/sessions/${id}/messages`);
  expect(response.status).toBe(200);
  const text = await response.text();
  expect(text).not.toContain("private-acme-key"); expect(text).not.toContain("saved-header-secret");
});


test("authorization headers are scrubbed in plain text and JSON error details", () => {
  expect(scrub('Authorization: Bearer secret-value')).not.toContain("secret-value");
  expect(scrub('{"Authorization":"Bearer json-secret"}')).not.toContain("json-secret");
});

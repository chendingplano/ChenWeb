import { afterAll, describe, expect, test } from "bun:test";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readlinkSync, realpathSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { AccountError, accountId, type Account } from "../common/accounts.ts";
import { KeyFile } from "../common/keyfile.ts";
import { KeyProxy } from "../common/keyproxy.ts";
import { ProviderStore } from "../common/providers.ts";
import { Walls, type Runner, type WalledSettings } from "../common/walled.ts";
import { providerConnect, walledHarness } from "./walled.ts";

// A stand-in app-server: answers initialize and thread/list, and nothing else.
const fakeDir = mkdtempSync(join(tmpdir(), "codex-fake-"));
const fakeServer = join(fakeDir, "fake-app-server.ts");
writeFileSync(fakeServer, `
for await (const line of console) {
  const m = JSON.parse(line);
  if (m.method === "initialize") console.log(JSON.stringify({ id: m.id, result: {} }));
  else if (m.method === "thread/list") console.log(JSON.stringify({ id: m.id, result: { data: [], nextCursor: null } }));
}
`);
const catalog = join(fakeDir, "models_cache.json");
writeFileSync(catalog, JSON.stringify({ models: [{ slug: "gpt", base_instructions: "You are Codex." }] }));
const oldCatalog = process.env.CODEX_PROVIDER_CATALOG_SOURCE;
process.env.CODEX_PROVIDER_CATALOG_SOURCE = catalog;
afterAll(() => { if (oldCatalog === undefined) delete process.env.CODEX_PROVIDER_CATALOG_SOURCE; else process.env.CODEX_PROVIDER_CATALOG_SOURCE = oldCatalog; });

function setup() {
  const root = realpathSync(mkdtempSync(join(tmpdir(), "codex-walled-")));
  const workspaces = join(root, "workspaces");
  const ws = join(workspaces, "u-1", "ws-7");
  const state = join(root, "state");
  const home = join(state, "homes", "u-1");
  mkdirSync(ws, { recursive: true });
  mkdirSync(home, { recursive: true, mode: 0o700 });
  const runs: string[][] = [];
  const run: Runner = async (args) => { runs.push(args); return { code: 0, stdout: "", stderr: "" }; };
  const spawned: { argv: string[]; env: Record<string, string> }[] = [];
  const settings: WalledSettings = { runtime: "docker", image: "semos-session:t", network: "semos-sessions", proxyAddr: "172.30.0.1:4419", idleMs: 60_000, workspaceRoots: [workspaces], reachClosed: [], reachOpen: "x:443" };
  const walls = new Walls({ settings, harness: "codex", proxy: new KeyProxy({ log: () => {} }), run, uid: 1, gid: 1, log: () => {},
    spawnBun: ((argv: string[], opts: { env: Record<string, string> }) => { spawned.push({ argv, env: opts.env }); return Bun.spawn(["bun", fakeServer], { stdin: "pipe", stdout: "pipe", stderr: "pipe" }); }) as unknown as typeof Bun.spawn });
  const keysPath = join(state, "keys.env");
  const keys = new KeyFile(keysPath);
  const providers = { store: new ProviderStore(join(state, "providers.json"), "responses"), keys, stateDir: state };
  return { root, ws, state, home, walls, runs, spawned, providers, keys };
}

const options = (t: ReturnType<typeof setup>) => ({ folder: t.ws, walled: { user: "u-1", home: t.home, walls: t.walls }, docs: { project_doc_fallback_filenames: ["CLAUDE.md"] }, stateDir: t.state, systemApiKey: "sk-SYSTEM", providers: t.providers, idleMs: 60_000 });
const wall = (t: ReturnType<typeof setup>) => t.walls.update(t.ws, { user: "u-1", workspace: 7, mounts: [{ path: t.ws, rw: true }] }, t.home);

describe("walled Codex", () => {
  test("the system account's app-server runs in the container with the token in the user's own home", async () => {
    const t = setup();
    await wall(t);
    const harness = walledHarness(options(t), { mode: "system", kind: "api_key" });
    expect(await harness.listSessions(10, 0)).toEqual([]);
    const { argv, env } = t.spawned[0]!;
    const codexHome = join(t.home, ".codex");
    expect(argv.slice(0, 5)).toEqual(["docker", "exec", "-i", "-w", t.ws]);
    expect(argv).toContain(`HOME=${t.home}`);
    expect(argv).toContain(`CODEX_HOME=${codexHome}`);
    expect(argv.slice(argv.indexOf("semos-codex-ws7"), argv.indexOf("semos-codex-ws7") + 3)).toEqual(["semos-codex-ws7", "codex", "app-server"]);
    expect(argv).toContain('openai_base_url="http://172.30.0.1:4419/u/openai"');
    const auth = JSON.parse(readFileSync(join(codexHome, "auth.json"), "utf8"));
    expect(auth.OPENAI_API_KEY).toMatch(/^semos-/);
    expect(JSON.stringify([argv, env])).not.toContain("sk-SYSTEM");
    harness.close();
  });

  test("an own subscription mounts its account home, with its history in the user's home; without a sign-in it is refused", async () => {
    const t = setup();
    await wall(t);
    const account: Account = { mode: "own", kind: "subscription", secret: "0123456789abcdef0123456789abcdef" };
    expect(() => walledHarness(options(t), account)).toThrow(AccountError);
    const own = join(t.state, "accounts", accountId(account).replace(/[^A-Za-z0-9_-]/g, "-"));
    mkdirSync(own, { recursive: true });
    writeFileSync(join(own, "auth.json"), "{}");
    const harness = walledHarness(options(t), account);
    await harness.listSessions(10, 0);
    expect(readlinkSync(join(own, "sessions"))).toBe(join(t.home, ".codex", "sessions"));
    expect(t.spawned[0]!.argv).toContain(`CODEX_HOME=${own}`);
    expect(t.spawned[0]!.argv.join(" ")).not.toContain("openai_base_url");
    expect(t.runs.find((r) => r[0] === "run")!.join(" ")).toContain(`src=${own},dst=${own}`);
    expect(existsSync(join(own, "config.toml"))).toBe(false);
    harness.close();
    expect(() => walledHarness(options(t), undefined)).toThrow(/needs the account/);
    expect(() => walledHarness({ ...options(t), systemApiKey: undefined }, { mode: "system", kind: "api_key" })).toThrow(AccountError);
  });

  test("a provider's app-server reaches it through the proxy; its catalogue is in the user's home", async () => {
    const t = setup();
    await wall(t);
    t.providers.store.replace({ providers: [{ id: "qwen", name: "Qwen", enabled: true, api: "responses", plans: [{ id: "payg", label: "Pay", billing: "pay-as-you-go", baseUrl: "https://dashscope.example/v1", env: {} }], models: [{ alias: "plus", displayName: "Plus", modelId: "qwen-plus" }] }] });
    const p = t.providers.store.table!.providers[0]!;
    const conn = await providerConnect(options(t), { provider: p, plan: p.plans[0]!, model: p.models[0]!, key: "qw-REAL" })({ notification: () => {}, request: async () => ({}), closed: () => {} });
    conn.close();
    const { argv, env } = t.spawned[0]!;
    expect(argv).toContain('model_providers.qwen.base_url="http://172.30.0.1:4419/u/p-qwen"');
    expect(argv).toContain("PROVIDER_QWEN_PAYG_KEY");
    expect(env.PROVIDER_QWEN_PAYG_KEY).toMatch(/^semos-/);
    expect(argv).toContain(`model_catalog_json=${JSON.stringify(join(t.home, ".codex", "catalog-qwen.json"))}`);
    expect(existsSync(join(t.home, ".codex", "catalog-qwen.json"))).toBe(true);
    expect(JSON.stringify([argv, env])).not.toContain("qw-REAL");
  });
});

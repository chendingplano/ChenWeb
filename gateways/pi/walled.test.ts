import { describe, expect, test } from "bun:test";
import { mkdirSync, mkdtempSync, readFileSync, realpathSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { KeyProxy } from "../common/keyproxy.ts";
import { Walls, type Runner, type WalledSettings } from "../common/walled.ts";
import { piUpstreams, upstreamId, userAgentDir, walledPiProcess, writeUserModels } from "./walled.ts";

function gatewayAgentDir() {
  const dir = mkdtempSync(join(tmpdir(), "pi-gw-"));
  writeFileSync(join(dir, "auth.json"), JSON.stringify({ deepseek: { type: "api_key", key: "ds-REAL" }, "openai-codex": { type: "oauth", access: "OWNER-OAUTH" }, qwen: { type: "api_key", key: "qw-REAL" }, nomodels: { type: "api_key", key: "x" } }));
  writeFileSync(join(dir, "models.json"), JSON.stringify({ providers: { qwen: { baseUrl: "https://dashscope.example/v1", api: "openai-completions", apiKey: "$QWEN_KEY", headers: { "x-extra": "secret" }, models: [{ id: "qwen-plus", baseUrl: "https://elsewhere.example", name: "Plus" }] } } }));
  writeFileSync(join(dir, "settings.json"), JSON.stringify({ defaultProvider: "deepseek" }));
  return dir;
}

describe("walled Pi", () => {
  test("only providers with an API key are served, at the endpoints Pi reports; OAuth sign-ins are not", async () => {
    const dir = gatewayAgentDir();
    const list = await piUpstreams(dir, async () => [
      { provider: "deepseek", baseUrl: "https://api.deepseek.com" }, { provider: "deepseek", baseUrl: "https://other" },
      { provider: "openai-codex", baseUrl: "https://chatgpt.com/backend-api" }, { provider: "qwen", baseUrl: "https://dashscope.example/v1" },
    ]);
    expect(list).toEqual([{ provider: "deepseek", baseUrl: "https://api.deepseek.com", key: "ds-REAL" }, { provider: "qwen", baseUrl: "https://dashscope.example/v1", key: "qw-REAL" }]);
    expect(upstreamId("Chenweb-Qwen--payg")).toBe("pi-chenweb-qwen--payg");
  });

  test("the user's models.json points each provider at the proxy with the token, and holds no key, header or endpoint of its own", () => {
    const gw = gatewayAgentDir();
    const home = mkdtempSync(join(tmpdir(), "pi-home-"));
    const agentDir = userAgentDir(home, gw);
    expect(JSON.parse(readFileSync(join(agentDir, "settings.json"), "utf8"))).toEqual({ defaultProvider: "deepseek" });
    writeUserModels(agentDir, gw, [{ provider: "deepseek", baseUrl: "https://api.deepseek.com", key: "ds-REAL" }, { provider: "qwen", baseUrl: "https://dashscope.example/v1", key: "qw-REAL" }], "http://172.30.0.1:4421", "semos-TOKEN");
    const text = readFileSync(join(agentDir, "models.json"), "utf8");
    expect(statSync(join(agentDir, "models.json")).mode & 0o777).toBe(0o600);
    expect(text).not.toContain("REAL");
    expect(text).not.toContain("x-extra");
    expect(text).not.toContain("elsewhere");
    const providers = JSON.parse(text).providers;
    expect(providers.deepseek).toEqual({ baseUrl: "http://172.30.0.1:4421/u/pi-deepseek", apiKey: "semos-TOKEN" });
    expect(providers.qwen).toEqual({ baseUrl: "http://172.30.0.1:4421/u/pi-qwen", api: "openai-completions", apiKey: "semos-TOKEN", models: [{ id: "qwen-plus", name: "Plus" }] });
  });

  test("Pi starts in the container with the user's Pi folder, and the proxy holds the keys", async () => {
    const root = realpathSync(mkdtempSync(join(tmpdir(), "pi-walled-")));
    const ws = join(root, "workspaces", "u-1", "ws-7");
    const home = join(root, "state", "homes", "u-1");
    mkdirSync(ws, { recursive: true });
    mkdirSync(home, { recursive: true });
    const runs: string[][] = [];
    const run: Runner = async (args) => { runs.push(args); return { code: 0, stdout: "", stderr: "" }; };
    const spawned: { argv: string[]; env: Record<string, string> }[] = [];
    const proxy = new KeyProxy({ log: () => {} });
    const settings: WalledSettings = { runtime: "docker", image: "img", network: "semos-sessions", proxyAddr: "172.30.0.1:4421", idleMs: 60_000, workspaceRoots: [join(root, "workspaces")], reachClosed: [], reachOpen: "x:443" };
    const walls = new Walls({ settings, harness: "pi", proxy, run, uid: 1, gid: 1, log: () => {},
      spawnBun: ((argv: string[], opts: { env: Record<string, string> }) => { spawned.push({ argv, env: opts.env }); return Bun.spawn(["cat"], { stdin: "pipe", stdout: "pipe", stderr: "inherit" }); }) as unknown as typeof Bun.spawn });
    await walls.update(ws, { user: "u-1", workspace: 7, mounts: [{ path: ws, rw: true }] }, home);
    const gw = gatewayAgentDir();
    const spawn = walledPiProcess({ folder: ws, walled: { user: "u-1", home, walls }, gatewayAgentDir: gw, upstreams: async () => [{ provider: "deepseek", baseUrl: "https://api.deepseek.com", key: "ds-REAL" }] });
    const conn = await spawn(["--no-session"], { event() {}, uiRequest() {}, closed() {} });
    conn.close();
    const { argv, env } = spawned[0]!;
    const agentDir = join(home, ".pi", "agent");
    expect(argv.slice(0, 5)).toEqual(["docker", "exec", "-i", "-w", ws]);
    expect(argv).toContain(`PI_CODING_AGENT_DIR=${agentDir}`);
    expect(argv.slice(-4)).toEqual(["pi", "--mode", "rpc", "--no-session"]);
    expect(JSON.stringify([argv, env])).not.toContain("ds-REAL");
    const models = JSON.parse(readFileSync(join(agentDir, "models.json"), "utf8"));
    expect(models.providers.deepseek.apiKey).toMatch(/^semos-/);
  });
});

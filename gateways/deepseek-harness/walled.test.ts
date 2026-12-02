import { describe, expect, test } from "bun:test";
import { existsSync, mkdirSync, mkdtempSync, realpathSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { KeyProxy } from "../common/keyproxy.ts";
import { Walls, type Runner, type WalledSettings } from "../common/walled.ts";
import { userDshHome, walledAcp } from "./walled.ts";

const fake = join(mkdtempSync(join(tmpdir(), "dsh-fake-")), "fake-acp.ts");
writeFileSync(fake, `for await (const line of console) { const m = JSON.parse(line); if (m.method === "initialize") console.log(JSON.stringify({ jsonrpc: "2.0", id: m.id, result: { protocolVersion: 1 } })); }`);

function gatewayDsh() {
  const dir = mkdtempSync(join(tmpdir(), "dsh-gw-"));
  mkdirSync(join(dir, "profiles", "acp"), { recursive: true });
  writeFileSync(join(dir, "profiles", "acp", "cordis.yml"), "[]\n");
  writeFileSync(join(dir, "profiles", "acp", ".env"), "DEEPSEEK_API_KEY=ds-REAL\n");
  writeFileSync(join(dir, ".credentials.yaml"), "refs: {}\n");
  return dir;
}

describe("walled DeepSeek Harness", () => {
  test("the user's dsh home gets the ACP profile, never a stored key", () => {
    const home = mkdtempSync(join(tmpdir(), "dsh-home-"));
    const dsh = userDshHome(home, gatewayDsh());
    expect(existsSync(join(dsh, "profiles", "acp", "cordis.yml"))).toBe(true);
    expect(existsSync(join(dsh, "profiles", "acp", ".env"))).toBe(false);
    expect(existsSync(join(dsh, ".credentials.yaml"))).toBe(false);
    expect(existsSync(join(dsh, "sessions"))).toBe(true);
  });

  test("dsh starts in the container with the proxy as its DeepSeek endpoint and the token as its key", async () => {
    const root = realpathSync(mkdtempSync(join(tmpdir(), "dsh-walled-")));
    const ws = join(root, "workspaces", "u-1", "ws-7");
    const home = join(root, "state", "homes", "u-1");
    mkdirSync(ws, { recursive: true });
    mkdirSync(home, { recursive: true });
    const run: Runner = async () => ({ code: 0, stdout: "", stderr: "" });
    const spawned: { argv: string[]; env: Record<string, string> }[] = [];
    const settings: WalledSettings = { runtime: "docker", image: "img", network: "semos-sessions", proxyAddr: "172.30.0.1:4420", idleMs: 60_000, workspaceRoots: [join(root, "workspaces")], reachClosed: [], reachOpen: "x:443" };
    const walls = new Walls({ settings, harness: "deepseek-harness", proxy: new KeyProxy({ log: () => {} }), run, uid: 1, gid: 1, log: () => {},
      spawnBun: ((argv: string[], opts: { env: Record<string, string> }) => { spawned.push({ argv, env: opts.env }); return Bun.spawn(["bun", fake], { stdin: "pipe", stdout: "pipe", stderr: "inherit" }); }) as unknown as typeof Bun.spawn });
    await walls.update(ws, { user: "u-1", workspace: 7, mounts: [{ path: ws, rw: true }] }, home);
    const conn = await walledAcp({ folder: ws, walled: { user: "u-1", home, walls }, gatewayDshHome: gatewayDsh(), apiKey: "ds-REAL" })({ notification() {}, request: async () => ({}), closed() {} });
    conn.close();
    const { argv, env } = spawned[0]!;
    expect(argv.slice(0, 5)).toEqual(["docker", "exec", "-i", "-w", ws]);
    expect(argv).toContain(`DSH_HOME=${join(home, ".dsh")}`);
    expect(argv).toContain("DEEPSEEK_BASE_URL=http://172.30.0.1:4420/u/deepseek/anthropic");
    expect(argv).toContain("DEEPSEEK_API_KEY");
    expect(env.DEEPSEEK_API_KEY).toMatch(/^semos-/);
    expect(argv.slice(-3)).toEqual(["dsh", "--profile", "acp"]);
    expect(JSON.stringify([argv, env])).not.toContain("ds-REAL");
  });
});

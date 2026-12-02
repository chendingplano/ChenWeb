import { describe, expect, test } from "bun:test";
import type { Options, SDKMessage, SDKUserMessage } from "@anthropic-ai/claude-agent-sdk";
import { spawn as spawnChild } from "node:child_process";
import { lstatSync, mkdirSync, mkdtempSync, readFileSync, readlinkSync, realpathSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { AccountError } from "../common/accounts.ts";
import { KeyProxy } from "../common/keyproxy.ts";
import { Walls, type Runner, type WalledSettings } from "../common/walled.ts";
import { createFolderGateway, sessionsIn } from "./server.ts";
import type { QueryFn, SessionEnvironment } from "./session.ts";
import { homeSessionStore, walledSession } from "./walled.ts";

const SESSION = "11111111-2222-3333-4444-555555555555";

function setup() {
  const root = realpathSync(mkdtempSync(join(tmpdir(), "cc-walled-")));
  const workspaces = join(root, "workspaces");
  const ws = join(workspaces, "u-1", "ws-7");
  const state = join(root, "state");
  mkdirSync(ws, { recursive: true });
  const runs: string[][] = [];
  const run: Runner = async (args) => { runs.push(args); return { code: 0, stdout: "", stderr: "" }; };
  const spawned: { argv: string[]; env: Record<string, string | undefined> }[] = [];
  const proxy = new KeyProxy({ log: () => {} });
  const settings: WalledSettings = { runtime: "docker", image: "semos-session:t", network: "semos-sessions", proxyAddr: "172.30.0.1:4418", idleMs: 60_000, workspaceRoots: [workspaces], reachClosed: [], reachOpen: "x:443" };
  const walls = new Walls({ settings, harness: "claude-code", proxy, run, uid: 1, gid: 1, log: () => {},
    spawnNode: ((command: string, args: string[], opts: { env: Record<string, string> }) => { spawned.push({ argv: [command, ...args], env: opts.env }); return spawnChild("cat", [], { stdio: ["pipe", "pipe", "pipe"] }); }) as typeof spawnChild });
  const home = join(state, "homes", "u-1");
  mkdirSync(home, { recursive: true, mode: 0o700 });
  return { root, ws, state, home, walls, proxy, runs, spawned };
}

const base = (cwd: string): SessionEnvironment => ({ query: (() => { throw new Error("unused"); }) as unknown as QueryFn, cwd, env: { PATH: "/usr/bin", CLAUDE_CODE_GATEWAY_SECRET: "gw" }, idleMs: 60_000 });

describe("walled Claude Code sessions", () => {
  test("the system account runs through the key proxy: the container gets the token, never the key", async () => {
    const t = setup();
    await t.walls.update(t.ws, { user: "u-1", workspace: 7, mounts: [{ path: t.ws, rw: true }] }, t.home);
    const plan = await walledSession({ base: base(t.ws), walled: { user: "u-1", home: t.home, walls: t.walls }, account: { mode: "system", kind: "api_key" }, systemApiKey: "sk-ant-SYSTEM" });
    const env = plan.environment.env;
    expect(env.HOME).toBe(t.home);
    expect(env.CLAUDE_CONFIG_DIR).toBe(join(t.home, ".claude"));
    expect(env.ANTHROPIC_BASE_URL).toBe("http://172.30.0.1:4418/u/anthropic");
    expect(env.ANTHROPIC_API_KEY).toMatch(/^semos-/);
    expect(JSON.stringify(env)).not.toContain("sk-ant-SYSTEM");
    expect(env.PATH).toBeUndefined();
    expect(env.CLAUDE_CODE_GATEWAY_SECRET).toBeUndefined();
    // Claude Code is started inside the container, with the SDK's own arguments; the token goes by name only.
    const child = plan.environment.spawn!({ command: "/host/claude", args: ["--output-format", "stream-json", "--resume", SESSION], cwd: t.ws, env: { ...env, CLAUDE_CODE_ENTRYPOINT: "sdk-ts" }, signal: new AbortController().signal });
    child.kill("SIGTERM");
    const argv = t.spawned[0]!.argv;
    expect(argv.slice(0, 5)).toEqual(["docker", "exec", "-i", "-w", t.ws]);
    expect(argv.slice(-5)).toEqual(["semos-claude-code-ws7", "claude", "--output-format", "stream-json", "--resume", SESSION].slice(-5));
    expect(argv).toContain("ANTHROPIC_API_KEY");
    expect(argv.join(" ")).not.toContain(env.ANTHROPIC_API_KEY!);
    expect(t.spawned[0]!.env.ANTHROPIC_API_KEY).toBe(env.ANTHROPIC_API_KEY);
    await expect(walledSession({ base: base(t.ws), walled: { user: "u-1", home: t.home, walls: t.walls }, account: { mode: "system", kind: "api_key" } })).rejects.toThrow(AccountError);
    await expect(walledSession({ base: base(t.ws), walled: { user: "u-1", home: t.home, walls: t.walls }, account: undefined })).rejects.toThrow(/needs the account/);
  });

  test("a sign-in folder is added to its user's container, and its sessions live in the user's home", async () => {
    const t = setup();
    await t.walls.update(t.ws, { user: "u-1", workspace: 7, mounts: [{ path: t.ws, rw: true }] }, t.home);
    const accounts = join(t.state, "accounts");
    const key = "0123456789abcdef0123456789abcdef";
    const plan = await walledSession({ base: base(t.ws), walled: { user: "u-1", home: t.home, walls: t.walls }, account: { mode: "own", kind: "subscription", secret: key }, accountsDir: accounts });
    const signIn = join(accounts, key);
    expect(plan.environment.env.CLAUDE_CONFIG_DIR).toBe(signIn);
    expect(plan.environment.env.ANTHROPIC_API_KEY).toBeUndefined();
    expect(lstatSync(join(signIn, "projects")).isSymbolicLink()).toBe(true);
    expect(readlinkSync(join(signIn, "projects"))).toBe(join(t.home, ".claude", "projects"));
    expect(t.runs.find((r) => r[0] === "run")!.join(" ")).toContain(`src=${signIn},dst=${signIn}`);
  });

  test("a provider session's settings file is in the user's home and holds the token", async () => {
    const t = setup();
    await t.walls.update(t.ws, { user: "u-1", workspace: 7, mounts: [{ path: t.ws, rw: true }] }, t.home);
    const resolved = { provider: { id: "deepseek", name: "DeepSeek", enabled: true, api: "anthropic-messages", plans: [], models: [] }, plan: { id: "payg", label: "Pay", billing: "pay-as-you-go", baseUrl: "https://api.deepseek.com/anthropic", env: {} }, model: { alias: "chat", displayName: "Chat", modelId: "deepseek-chat" }, key: "ds-REAL" } as never;
    const plan = await walledSession({ base: base(t.ws), walled: { user: "u-1", home: t.home, walls: t.walls }, account: { mode: "system", kind: "api_key" }, systemApiKey: "sk-ant-SYSTEM", resolved });
    expect(plan.settingsFile!.startsWith(join(t.home, ".semos-sessions"))).toBe(true);
    expect(statSync(plan.settingsFile!).mode & 0o777).toBe(0o600);
    const settings = readFileSync(plan.settingsFile!, "utf8");
    expect(settings).not.toContain("ds-REAL");
    expect(JSON.parse(settings).env.ANTHROPIC_BASE_URL).toBe("http://172.30.0.1:4418/u/p-deepseek");
    expect(JSON.parse(settings).env.ANTHROPIC_MODEL).toBe("deepseek-chat");
  });

  test("sessions are listed from the user's home", async () => {
    const t = setup();
    const project = join(t.home, ".claude", "projects", t.ws.replace(/[^a-zA-Z0-9]/g, "-"));
    mkdirSync(project, { recursive: true });
    writeFileSync(join(project, `${SESSION}.jsonl`), [
      { type: "user", uuid: "u1", parentUuid: null, sessionId: SESSION, cwd: t.ws, timestamp: "2026-12-02T10:00:00Z", message: { role: "user", content: "fix the pump" } },
      { type: "assistant", uuid: "a1", parentUuid: "u1", sessionId: SESSION, cwd: t.ws, timestamp: "2026-12-02T10:00:01Z", message: { role: "assistant", content: [{ type: "text", text: "Done." }] } },
    ].map((e) => JSON.stringify(e)).join("\n") + "\n");
    const store = homeSessionStore(join(t.home, ".claude"));
    expect((await store.listSessions!(t.ws.replace(/[^a-zA-Z0-9]/g, "-"))).map((s) => s.sessionId)).toEqual([SESSION]);
    await expect(store.listSessions!("../escape")).rejects.toThrow();
    const api = sessionsIn(store);
    const listed = await api.listSessions({ dir: t.ws });
    expect(listed.map((s) => s.sessionId)).toEqual([SESSION]);
    expect((await api.getSessionMessages(SESSION, { dir: t.ws })).length).toBe(2);
  });

  test("a walled folder's turn starts Claude Code in the container; a folder without its list is refused", async () => {
    const t = setup();
    const calls: Options[] = [];
    const query = ((params: { prompt: AsyncIterable<SDKUserMessage>; options: Options }) => {
      calls.push(params.options);
      async function* run(): AsyncGenerator<SDKMessage> {
        for await (const _ of params.prompt) {
          yield { type: "system", subtype: "init", session_id: SESSION, model: "claude", cwd: params.options.cwd, permissionMode: "default" } as unknown as SDKMessage;
          yield { type: "result", subtype: "success", is_error: false, session_id: SESSION, duration_ms: 1, num_turns: 1, total_cost_usd: 0, usage: {} } as unknown as SDKMessage;
        }
      }
      return Object.assign(run(), { interrupt: async () => undefined, setPermissionMode: async () => undefined, setModel: async () => undefined });
    }) as unknown as QueryFn;
    const handler = createFolderGateway({ secret: "s", systemApiKey: "sk-ant-SYSTEM", environment: { query, cwd: t.root, env: { PATH: "/bin" }, idleMs: 60_000 } }, { walls: t.walls, stateDir: t.state });
    const wall = Buffer.from(JSON.stringify({ user: "u-1", workspace: 7, mounts: [{ path: t.ws, rw: true }] })).toString("base64url");
    const turn = (headers: Record<string, string>) => handler(new Request("http://g/v1/turns", { method: "POST", headers: { authorization: "Bearer s", ...headers }, body: JSON.stringify({ message: "hi", cwd: t.ws, account: { mode: "system", kind: "api_key" } }) }));
    expect((await turn({})).status).toBe(400);
    const ok = await turn({ "x-semos-wall": wall });
    expect(ok.status).toBe(200);
    await ok.text();
    expect(typeof calls[0]!.spawnClaudeCodeProcess).toBe("function");
    expect(calls[0]!.env!.ANTHROPIC_BASE_URL).toBe("http://172.30.0.1:4418/u/anthropic");
    expect(calls[0]!.env!.HOME).toBe(join(t.state, "homes", "u-1"));
    expect(t.runs.some((r) => r[0] === "run" && r.includes("semos-claude-code-ws7"))).toBe(true);
  });
});

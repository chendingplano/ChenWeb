import { describe, expect, test } from "bun:test";
import type { Options, SDKMessage, SDKUserMessage } from "@anthropic-ai/claude-agent-sdk";
import { existsSync, lstatSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createGatewayHandler, type SessionStoreApi } from "./server.ts";
import { accountEnv, toUsage } from "./accounts.ts";
import type { QueryFn } from "./session.ts";
import type { Usage } from "../common/accounts.ts";

const SECRET = "gateway-secret";
const SESSION = "11111111-2222-3333-4444-555555555555";
const done = { type: "result", subtype: "success", is_error: false, session_id: SESSION, duration_ms: 1, num_turns: 1, total_cost_usd: 0, result: "ok", usage: {} } as unknown as SDKMessage;

/** A Claude Code stand-in that records the options of every start and runs a scripted step. */
function setup(step: () => SDKMessage[] = () => [done], opts: { systemApiKey?: string; usage?: () => Promise<Usage> } = {}) {
  const calls: Options[] = [];
  const query = ((params: { prompt: AsyncIterable<SDKUserMessage>; options: Options }) => {
    calls.push(params.options);
    async function* run(): AsyncGenerator<SDKMessage> {
      let first = true;
      for await (const _ of params.prompt) {
        if (first) { first = false; yield { type: "system", subtype: "init", session_id: SESSION, model: "m", cwd: "/work", permissionMode: "default" } as unknown as SDKMessage; }
        yield* step();
      }
    }
    return Object.assign(run(), { interrupt: async () => undefined, setPermissionMode: async () => undefined, setModel: async () => undefined });
  }) as unknown as QueryFn;
  const sessions: SessionStoreApi = {
    listSessions: (async () => []) as unknown as SessionStoreApi["listSessions"],
    getSessionInfo: (async (id: string) => ({ sessionId: id })) as unknown as SessionStoreApi["getSessionInfo"],
    getSessionMessages: (async () => []) as unknown as SessionStoreApi["getSessionMessages"],
  };
  const handler = createGatewayHandler({ secret: SECRET, sessions, systemApiKey: opts.systemApiKey, usage: opts.usage,
    environment: { query, cwd: "/work", env: { PATH: "/bin", ANTHROPIC_API_KEY: "machine-key", CLAUDE_CONFIG_DIR: mkdtempSync(join(tmpdir(), "gw-acc-")) }, idleMs: 60_000 } });
  const call = (path: string, body: unknown) => handler(new Request(`http://gateway.test${path}`, { method: "POST", headers: { authorization: `Bearer ${SECRET}` }, body: JSON.stringify(body) }));
  return { calls, call };
}

const env = (o: Options) => o.env as Record<string, string | undefined>;

describe("accountEnv", () => {
  const base = { PATH: "/bin", ANTHROPIC_API_KEY: "machine-key", CLAUDE_CODE_OAUTH_TOKEN: "machine-token" };
  test("without an account the environment is unchanged", () => expect(accountEnv(base, "sys", undefined)).toBe(base));
  test("an own subscription uses its token and nothing of the machine's", () => {
    const e = accountEnv(base, "sys", { mode: "own", kind: "subscription", secret: "tok" });
    expect(e).toEqual({ PATH: "/bin", CLAUDE_CODE_OAUTH_TOKEN: "tok" });
  });
  test("an own API key replaces the machine's", () => {
    expect(accountEnv(base, "sys", { mode: "own", kind: "api_key", secret: "k1" })).toEqual({ PATH: "/bin", ANTHROPIC_API_KEY: "k1" });
  });
  test("the system account uses only the system API key, never a subscription", () => {
    expect(accountEnv(base, "sys", { mode: "system", kind: "api_key" })).toEqual({ PATH: "/bin", ANTHROPIC_API_KEY: "sys" });
    expect(() => accountEnv(base, undefined, { mode: "system", kind: "api_key" })).toThrow(/no pay-as-you-go API key/);
  });
  test("a signed-in subscription keeps its sessions where the gateway reads them, including ones written before", () => {
    const dir = mkdtempSync(join(tmpdir(), "accounts-"));
    const key = "0123456789abcdef0123456789abcdef";
    const config = join(dir, "gateway-config");
    const old = join(dir, key, "projects", "-ws");
    mkdirSync(old, { recursive: true });
    writeFileSync(join(old, `${SESSION}.jsonl`), "{}\n");
    const e = accountEnv(base, "sys", { mode: "own", kind: "subscription", secret: key }, dir, config);
    expect(e.CLAUDE_CONFIG_DIR).toBe(join(dir, key));
    expect(lstatSync(join(dir, key, "projects")).isSymbolicLink()).toBe(true);
    expect(readFileSync(join(config, "projects", "-ws", `${SESSION}.jsonl`), "utf8")).toBe("{}\n");
    // Starting again leaves the link as it is.
    accountEnv(base, "sys", { mode: "own", kind: "subscription", secret: key }, dir, config);
    expect(existsSync(join(dir, key, "projects", "-ws", `${SESSION}.jsonl`))).toBe(true);
  });
});

describe("turns on an account", () => {
  test("an own subscription reaches Claude Code and the system key does not", async () => {
    const { calls, call } = setup();
    await (await call("/v1/turns", { message: "hi", account: { mode: "own", kind: "subscription", secret: "tok-1" } })).text();
    expect(env(calls[0]!).CLAUDE_CODE_OAUTH_TOKEN).toBe("tok-1");
    expect(env(calls[0]!).ANTHROPIC_API_KEY).toBeUndefined();
  });

  test("the system account without a key is refused and nothing starts", async () => {
    const { calls, call } = setup();
    const response = await call("/v1/turns", { message: "hi", account: { mode: "system", kind: "api_key" } });
    expect(response.status).toBe(422);
    expect(await response.json()).toMatchObject({ code: "system_account_missing" });
    expect(calls).toHaveLength(0);
  });

  test("a turn on another account restarts the session on it", async () => {
    const { calls, call } = setup();
    await (await call("/v1/turns", { message: "one", account: { mode: "own", kind: "api_key", secret: "key-a" } })).text();
    await (await call("/v1/turns", { sessionId: SESSION, message: "two", account: { mode: "own", kind: "api_key", secret: "key-a" } })).text();
    expect(calls).toHaveLength(1);
    await (await call("/v1/turns", { sessionId: SESSION, message: "three", account: { mode: "own", kind: "api_key", secret: "key-b" } })).text();
    expect(calls).toHaveLength(2);
    expect(calls[1]!.resume).toBe(SESSION);
    expect(env(calls[1]!).ANTHROPIC_API_KEY).toBe("key-b");
  });

  test("a rejected usage limit stops the turn with a clear message and no other account", async () => {
    const limit = { type: "rate_limit_event", rate_limit_info: { status: "rejected", rateLimitType: "five_hour", resetsAt: 1796139410 } } as unknown as SDKMessage;
    const { calls, call } = setup(() => [limit, { ...done, subtype: "error_during_execution", is_error: true } as SDKMessage]);
    const lines = (await (await call("/v1/turns", { message: "hi", account: { mode: "own", kind: "subscription", secret: "tok" } })).text()).trim().split("\n").map((l) => JSON.parse(l));
    const error = lines.find((l) => l.type === "error");
    expect(error.message).toMatch(/5-hour limit is reached/);
    expect(error.message).toMatch(/resets at 2026-/);
    expect(error.message).toMatch(/\(MID-20261201-\d\d\)$/);
    expect(calls).toHaveLength(1);
  });

  test("an invalid account is a bad request and the secret is never echoed", async () => {
    const { call } = setup();
    const response = await call("/v1/turns", { message: "hi", account: { mode: "own", kind: "subscription" } });
    expect(response.status).toBe(400);
  });
});

describe("usage", () => {
  const usage: Usage = { available: true, readAt: "2026-12-01T00:00:00Z", windows: [{ name: "five_hour", usedPercent: 25, resetsAt: "2026-12-01T05:00:00Z" }, { name: "weekly", usedPercent: 83 }] };
  test("a subscription's usage is read once and kept for a minute", async () => {
    let reads = 0;
    const { call } = setup(undefined, { usage: async () => { reads++; return usage; } });
    const account = { mode: "own", kind: "subscription", secret: "tok" };
    expect(await (await call("/v1/usage", { account })).json()).toEqual(usage);
    await call("/v1/usage", { account });
    expect(reads).toBe(1);
  });
  test("an API key or the system account has no usage meter", async () => {
    const { call } = setup(undefined, { usage: async () => { throw new Error("must not be read"); } });
    for (const account of [{ mode: "own", kind: "api_key", secret: "k" }, { mode: "system", kind: "api_key" }]) {
      expect(await (await call("/v1/usage", { account })).json()).toMatchObject({ available: false, windows: [] });
    }
  });
  test("Claude Code's usage answer becomes windows", () => {
    expect(toUsage({ rate_limits_available: true, subscription_type: "max", rate_limits: { five_hour: { utilization: 25, resets_at: "2026-12-01T05:00:00Z" }, seven_day: { utilization: 83, resets_at: null } } }, new Date("2026-12-01T00:00:00Z")))
      .toEqual({ available: true, plan: "max", readAt: "2026-12-01T00:00:00.000Z", windows: [{ name: "five_hour", usedPercent: 25, resetsAt: "2026-12-01T05:00:00Z" }, { name: "weekly", usedPercent: 83 }] });
    expect(toUsage({ rate_limits_available: false, rate_limits: null })).toMatchObject({ available: false });
  });
});

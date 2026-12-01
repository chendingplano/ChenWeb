import { describe, expect, test } from "bun:test";
import { lstatSync, mkdirSync, mkdtempSync, readFileSync, readlinkSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { AccountError, type Account } from "../common/accounts.ts";
import { accountHome } from "./accounts.ts";
import { LoginManager, reachedLimit, toUsage } from "./subscription.ts";
import type { Connect } from "./appserver.ts";
import type { CodexHarness } from "./harness.ts";
import { createGatewayHandler } from "./server.ts";

const tmp = () => mkdtempSync(join(tmpdir(), "codex-acc-"));
const SESSION = "019a0000-2222-7333-8444-555555555555";
const SECRET = "gateway-secret";

describe("accountHome", () => {
  const shared = tmp();
  mkdirSync(join(shared, "sessions"));
  writeFileSync(join(shared, "config.toml"), "model = \"x\"\n");
  writeFileSync(join(shared, "auth.json"), "{\"tokens\":\"machine-signin\"}");

  test("no account keeps the shared home", () => {
    expect(accountHome({ stateDir: tmp(), sharedHome: shared, account: undefined })).toBeUndefined();
  });

  test("an own API key gets a home of its own with the shared history linked, never the machine's sign-in", () => {
    const account: Account = { mode: "own", kind: "api_key", secret: "sk-own-1234" };
    const home = accountHome({ stateDir: tmp(), sharedHome: shared, account })!;
    expect(JSON.parse(readFileSync(join(home, "auth.json"), "utf8"))).toEqual({ OPENAI_API_KEY: "sk-own-1234" });
    expect(statSync(join(home, "auth.json")).mode & 0o777).toBe(0o600);
    expect(statSync(home).mode & 0o777).toBe(0o700);
    expect(lstatSync(join(home, "sessions")).isSymbolicLink()).toBe(true);
    expect(readlinkSync(join(home, "sessions"))).toBe(join(shared, "sessions"));
    expect(readFileSync(join(home, "auth.json"), "utf8")).not.toContain("machine-signin");
  });

  test("two accounts get two homes, and a changed key changes the home", () => {
    const state = tmp();
    const a = accountHome({ stateDir: state, sharedHome: shared, account: { mode: "own", kind: "api_key", secret: "key-a" } });
    const b = accountHome({ stateDir: state, sharedHome: shared, account: { mode: "own", kind: "api_key", secret: "key-b" } });
    expect(a).not.toBe(b);
  });

  test("the system account uses only the system key", () => {
    const home = accountHome({ stateDir: tmp(), sharedHome: shared, systemApiKey: "sk-system", account: { mode: "system", kind: "api_key" } })!;
    expect(JSON.parse(readFileSync(join(home, "auth.json"), "utf8"))).toEqual({ OPENAI_API_KEY: "sk-system" });
    expect(() => accountHome({ stateDir: tmp(), sharedHome: shared, account: { mode: "system", kind: "api_key" } })).toThrow(/CODEX_SYSTEM_API_KEY/);
  });

  test("an own subscription needs its sign-in first, and its sign-in file is never written by SemOS", () => {
    const state = tmp();
    const account: Account = { mode: "own", kind: "subscription", secret: "home-key-1" };
    try { accountHome({ stateDir: state, sharedHome: shared, account }); throw new Error("not refused"); }
    catch (error) { expect(error).toBeInstanceOf(AccountError); expect((error as AccountError).code).toBe("codex_not_signed_in"); expect((error as Error).message).toMatch(/\(MID-20261201-\d\d\)$/); }
    // The sign-in itself may start in the empty home.
    const home = accountHome({ stateDir: state, sharedHome: shared, account, forLogin: true })!;
    expect(lstatSync(join(home, "sessions")).isSymbolicLink()).toBe(true);
    writeFileSync(join(home, "auth.json"), "{\"tokens\":\"codex-made\"}");
    expect(accountHome({ stateDir: state, sharedHome: shared, account })).toBe(home);
    expect(readFileSync(join(home, "auth.json"), "utf8")).toContain("codex-made");
  });
});

/** A harness stand-in that records what the gateway asks of it. */
function stub(name: string, log: string[], live: string[] = []) {
  return {
    isBusy: () => false, isLive: (id: string) => live.includes(id),
    release: (id: string) => { log.push(`${name}.release`); live.splice(live.indexOf(id), 1); return true; },
    known: async () => true, prepare: async () => ({}),
    runTurn: async (_turn: unknown, emit: (e: object) => void) => { log.push(`${name}.run`); emit({ type: "result", status: "completed", sessionId: SESSION }); },
    cwd: "/work",
  } as unknown as CodexHarness;
}

describe("turns on an account", () => {
  const post = (handler: (r: Request) => Promise<Response>, body: unknown) =>
    handler(new Request("http://gateway.test/v1/turns", { method: "POST", headers: { authorization: `Bearer ${SECRET}` }, body: JSON.stringify(body) }));

  test("a turn runs on the harness of its account", async () => {
    const log: string[] = [];
    const base = stub("base", log), mine = stub("mine", log);
    const handler = createGatewayHandler({ secret: SECRET, harness: base, harnessFor: (a) => (a ? mine : base), allHarnesses: () => [base, mine] });
    await (await post(handler, { message: "hi", account: { mode: "own", kind: "api_key", secret: "k" } })).text();
    expect(log).toEqual(["mine.run"]);
  });

  test("a refused account stops the turn before any harness runs", async () => {
    const log: string[] = [];
    const base = stub("base", log);
    const handler = createGatewayHandler({ secret: SECRET, harness: base, harnessFor: () => { throw new AccountError("system_account_missing", "no key (MID-20261201-00)"); } });
    const response = await post(handler, { message: "hi", account: { mode: "system", kind: "api_key" } });
    expect(response.status).toBe(422);
    expect(await response.json()).toMatchObject({ code: "system_account_missing" });
    expect(log).toEqual([]);
  });

  test("a session started on another account is released there and resumed on the new one", async () => {
    const log: string[] = [];
    const base = stub("base", log), mine = stub("mine", log, [SESSION]);
    const handler = createGatewayHandler({ secret: SECRET, harness: base, harnessFor: () => base, allHarnesses: () => [base, mine] });
    await (await post(handler, { sessionId: SESSION, message: "hi", account: { mode: "system", kind: "api_key" } })).text();
    expect(log).toEqual(["mine.release", "base.run"]);
  });

  test("usage for Codex has no meter", async () => {
    const handler = createGatewayHandler({ secret: SECRET, harness: stub("base", []) });
    const response = await handler(new Request("http://gateway.test/v1/usage", { method: "POST", headers: { authorization: `Bearer ${SECRET}` }, body: JSON.stringify({ account: { mode: "own", kind: "api_key", secret: "k" } }) }));
    expect(await response.json()).toMatchObject({ available: false, windows: [] });
  });
});

describe("Codex subscription", () => {
  const rateLimits = { rateLimits: { primary: { usedPercent: 25, windowDurationMins: 300, resetsAt: 1796139410 }, secondary: { usedPercent: 91, windowDurationMins: 10080, resetsAt: 1796223273 }, planType: "plus" } };

  test("rate limits become the 5-hour and weekly windows", () => {
    const usage = toUsage(rateLimits, new Date("2026-12-01T00:00:00Z"));
    expect(usage.windows.map((w) => [w.name, w.usedPercent])).toEqual([["five_hour", 25], ["weekly", 91]]);
    expect(usage.plan).toBe("plus");
    expect(usage.windows[0]!.resetsAt).toBe("2026-12-01T15:36:50.000Z");
    expect(reachedLimit(usage)).toBeUndefined();
    expect(reachedLimit(toUsage({ rateLimits: { primary: { usedPercent: 100, windowDurationMins: 300, resetsAt: 1796139410 } } }))?.name).toBe("five_hour");
    expect(toUsage({})).toMatchObject({ available: false });
  });

  /** An app-server stand-in: records requests and can finish the sign-in. */
  function fakeConnect(log: string[], onStart?: (h: any) => void): (home: string) => Connect {
    return (home) => async (handlers) => {
      onStart?.(handlers);
      return {
        request: (async (method: string) => {
          log.push(`${method}@${home.split("/").pop()}`);
          if (method === "account/login/start") return { type: "chatgptDeviceCode", loginId: "L1", verificationUrl: "https://auth.example/device", userCode: "ABCD-EFGH" };
          if (method === "account/read") return { account: { type: "chatgpt", email: "me@example.com", planType: "plus" } };
          return {};
        }) as any,
        close: () => { log.push("close"); },
      };
    };
  }

  test("sign-in starts in the account's home and keeps its app-server until Codex reports the end", async () => {
    const log: string[] = [];
    let handlers: any;
    const home = tmp();
    const manager = new LoginManager(fakeConnect(log, (h) => { handlers = h; }));
    expect(await manager.start(home)).toEqual({ verificationUrl: "https://auth.example/device", userCode: "ABCD-EFGH" });
    expect(log).toEqual([`account/login/start@${home.split("/").pop()}`]);
    expect(await manager.state(home)).toEqual({ signedIn: false, pending: true });
    writeFileSync(join(home, "auth.json"), "{}");
    handlers.notification("account/login/completed", { loginId: "L1", success: true, error: null });
    expect(await manager.state(home)).toMatchObject({ signedIn: true, email: "me@example.com", plan: "plus" });
  });

  test("the gateway answers sign-in, usage and a reached limit", async () => {
    const state = tmp(), shared = tmp();
    const account: Account = { mode: "own", kind: "subscription", secret: "home-key-2" };
    const log: string[] = [];
    let used = 25;
    const connect = (home: string): Connect => async () => ({
      request: (async (method: string) => method === "account/rateLimits/read" ? { rateLimits: { primary: { usedPercent: used, windowDurationMins: 300, resetsAt: 1796139410 } } }
        : method === "account/login/start" ? { verificationUrl: "https://auth.example/device", userCode: "ABCD-EFGH" } : { account: { type: "chatgpt" } }) as any,
      close: () => { log.push(`close ${home}`); },
    });
    const base = stub("base", []);
    const mine = stub("mine", []);
    const handler = createGatewayHandler({ secret: SECRET, harness: base, allHarnesses: () => [base, mine],
      // As in the real gateway, choosing the harness for a turn also finds the account's home, which must hold a sign-in.
      harnessFor: (a) => { accountHome({ stateDir: state, sharedHome: shared, account: a }); return mine; },
      subscription: { home: (a, forLogin) => accountHome({ stateDir: state, sharedHome: shared, account: a, forLogin })!, connect } });
    const call = (path: string, body: unknown) => handler(new Request(`http://gateway.test${path}`, { method: "POST", headers: { authorization: `Bearer ${SECRET}` }, body: JSON.stringify(body) }));

    expect(await (await call("/v1/login/start", { account })).json()).toEqual({ verificationUrl: "https://auth.example/device", userCode: "ABCD-EFGH" });
    // Not signed in yet: usage and turns are refused with a clear message.
    expect((await call("/v1/usage", { account })).status).toBe(409);
    expect((await call("/v1/turns", { message: "hi", account })).status).toBe(409);
    // Once Codex has saved its sign-in file, usage reads and the turn runs.
    const home = accountHome({ stateDir: state, sharedHome: shared, account, forLogin: true })!;
    writeFileSync(join(home, "auth.json"), "{}");
    expect(await (await call("/v1/usage", { account })).json()).toMatchObject({ available: true, windows: [{ name: "five_hour", usedPercent: 25 }] });
    expect((await call("/v1/turns", { message: "hi", account })).status).toBe(200);
    // A used-up window stops the turn with the limit message, and nothing runs on another account.
    used = 100;
    const other = { ...account, secret: "home-key-3" };
    const home3 = accountHome({ stateDir: state, sharedHome: shared, account: other, forLogin: true })!;
    writeFileSync(join(home3, "auth.json"), "{}");
    const limited = await call("/v1/turns", { message: "hi", account: other });
    expect(limited.status).toBe(429);
    const body = await limited.json();
    expect(body.code).toBe("usage_limit");
    expect(body.error).toMatch(/5-hour limit is reached/);
    expect(body.error).toMatch(/\(MID-20261201-\d\d\)$/);
  });
});

import { describe, expect, test } from "bun:test";
import { lstatSync, mkdirSync, mkdtempSync, readFileSync, readlinkSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { AccountError, type Account } from "../common/accounts.ts";
import { accountHome } from "./accounts.ts";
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

  test("an own subscription is refused for now, with a message that ends in a message ID", () => {
    try { accountHome({ stateDir: tmp(), sharedHome: shared, account: { mode: "own", kind: "subscription", secret: "tok" } }); throw new Error("not refused"); }
    catch (error) { expect(error).toBeInstanceOf(AccountError); expect((error as Error).message).toMatch(/\(MID-20261201-\d\d\)$/); }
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

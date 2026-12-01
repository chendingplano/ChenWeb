import { describe, expect, test } from "bun:test";
import { chmodSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { ClaudeLoginManager, findAddress } from "./login.ts";
import { accountEnv, signInHome } from "./accounts.ts";
import type { Account } from "../common/accounts.ts";

const KEY = "0123456789abcdef0123456789abcdef";
const own = (secret: string): Account => ({ mode: "own", kind: "subscription", secret });

/** A claude stand-in: `auth login` prints an address (wrapped in a terminal link) and waits for the code "good". */
function fakeClaude() {
  const dir = mkdtempSync(join(tmpdir(), "fake-claude-"));
  const path = join(dir, "claude");
  writeFileSync(path, `#!/bin/sh
if [ "$1" = auth ] && [ "$2" = login ]; then
  printf 'Opening browser to sign in\\n'
  printf 'visit: \\033]8;;https://claude.test/authorize?code=true\\033\\\\https://claude.test/authorize?code=true\\033]8;;\\033\\\\\\n'
  printf 'Paste code here if prompted > '
  read code
  if [ "$code" = good ]; then touch "$CLAUDE_CONFIG_DIR/signed-in"; exit 0; fi
  exit 1
fi
if [ "$1" = auth ] && [ "$2" = status ]; then
  if [ -f "$CLAUDE_CONFIG_DIR/signed-in" ]; then echo '{"loggedIn":true,"authMethod":"claude.ai","email":"a@b.test","subscriptionType":"max"}'; else echo '{"loggedIn":true,"authMethod":"api_key"}'; fi
  exit 0
fi
`);
  chmodSync(path, 0o755);
  return path;
}

describe("Claude sign-in", () => {
  test("finds the address inside terminal escapes", () => {
    expect(findAddress("x \u001b]8;;https://a.test/p?q=1\u001b\\https://a.test/p?q=1\u001b]8;;\u001b\\\n")).toBe("https://a.test/p?q=1");
    expect(findAddress("nothing yet")).toBeUndefined();
  });

  test("start returns the address, a wrong code is refused, a good code signs in", async () => {
    const home = mkdtempSync(join(tmpdir(), "claude-home-"));
    const login = new ClaudeLoginManager(fakeClaude(), () => ({ PATH: process.env.PATH }));
    expect((await login.state(home)).signedIn).toBe(false); // a key in the environment is not a subscription
    const started = await login.start(home);
    expect(started.verificationUrl).toBe("https://claude.test/authorize?code=true");
    expect(started.needsCode).toBe(true);
    expect((await login.state(home)).pending).toBe(true);
    expect(await login.submit(home, "bad")).toBe(false);
    await login.start(home);
    expect(await login.submit(home, "good")).toBe(true);
    expect(await login.state(home)).toEqual({ signedIn: true, pending: false, email: "a@b.test", plan: "max" });
  });

  test("a code with nothing waiting is an error", async () => {
    const login = new ClaudeLoginManager(fakeClaude(), () => ({}));
    await expect(login.submit("/nowhere", "good")).rejects.toThrow("no sign-in is waiting");
  });

  test("a signed-in subscription runs on its config folder; an old pasted token still runs as a token", () => {
    const dir = mkdtempSync(join(tmpdir(), "accounts-"));
    const env = accountEnv({ ANTHROPIC_API_KEY: "k", CLAUDE_CODE_OAUTH_TOKEN: "t" }, undefined, own(KEY), dir);
    expect(env.CLAUDE_CONFIG_DIR).toBe(signInHome(dir, own(KEY)));
    expect(env.CLAUDE_CODE_OAUTH_TOKEN).toBeUndefined();
    expect(env.ANTHROPIC_API_KEY).toBeUndefined();
    const legacy = accountEnv({}, undefined, own("sk-ant-oat01-abc"), dir);
    expect(legacy.CLAUDE_CODE_OAUTH_TOKEN).toBe("sk-ant-oat01-abc");
    expect(legacy.CLAUDE_CONFIG_DIR).toBeUndefined();
  });
});

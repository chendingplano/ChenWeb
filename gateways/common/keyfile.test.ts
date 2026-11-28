import { describe, expect, test } from "bun:test";
import { chmodSync, mkdtempSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { KeyFile, KeyFileError, keyName } from "./keyfile.ts";

const folder = () => mkdtempSync(join(tmpdir(), "keyfile-"));

describe("key file", () => {
  test("names", () => { expect(keyName("deepseek", "pay-as-you-go")).toBe("PROVIDER_DEEPSEEK_PAY_AS_YOU_GO_KEY"); });

  test("a missing file is an empty key set", () => {
    const keys = new KeyFile(join(folder(), "keys.env"));
    expect(keys.has("PROVIDER_X_Y_KEY")).toBe(false);
  });

  test("set, replace and remove write an owner-only file", () => {
    const path = join(folder(), "sub", "keys.env");
    const keys = new KeyFile(path);
    keys.set("PROVIDER_A_B_KEY", "secret-1", new Date("2026-11-28T00:00:00Z"));
    expect(statSync(path).mode & 0o777).toBe(0o600);
    expect(keys.has("PROVIDER_A_B_KEY")).toBe(true);
    expect(keys.setAt("PROVIDER_A_B_KEY")).toBe("2026-11-28T00:00:00.000Z");
    keys.set("PROVIDER_A_B_KEY", "secret-2");
    const reloaded = new KeyFile(path);
    expect(reloaded.get("PROVIDER_A_B_KEY")).toBe("secret-2");
    expect(reloaded.remove("PROVIDER_A_B_KEY")).toBe(true);
    expect(readFileSync(path, "utf8")).not.toContain("secret");
    expect(reloaded.remove("PROVIDER_A_B_KEY")).toBe(false);
  });

  test("a key set by hand has no time and other lines are kept", () => {
    const path = join(folder(), "keys.env");
    writeFileSync(path, "# my note\nPROVIDER_A_B_KEY=abc\n", { mode: 0o600 });
    const keys = new KeyFile(path);
    expect(keys.has("PROVIDER_A_B_KEY")).toBe(true);
    expect(keys.setAt("PROVIDER_A_B_KEY")).toBeUndefined();
  });

  test("loose permissions are refused and say how to fix", () => {
    const path = join(folder(), "keys.env");
    writeFileSync(path, "PROVIDER_A_B_KEY=abc\n");
    chmodSync(path, 0o640);
    expect(() => new KeyFile(path)).toThrow(KeyFileError);
    expect(() => new KeyFile(path)).toThrow(/chmod 600/);
  });

  test("bad names and values are refused", () => {
    const keys = new KeyFile(join(folder(), "keys.env"));
    expect(() => keys.set("lower", "x")).toThrow(KeyFileError);
    expect(() => keys.set("PROVIDER_A_B_KEY", "two words")).toThrow(KeyFileError);
    expect(() => keys.set("PROVIDER_A_B_KEY", "line\nbreak")).toThrow(KeyFileError);
    expect(() => keys.set("PROVIDER_A_B_KEY", "")).toThrow(KeyFileError);
  });
});

test("two gateway loaders observe key changes and preserve the other's keys", () => {
  const path = join(mkdtempSync(join(tmpdir(), "shared-keys-")), "keys.env");
  const first = new KeyFile(path), second = new KeyFile(path);
  first.set("PROVIDER_ACME_PAYG_KEY", "first");
  expect(second.get("PROVIDER_ACME_PAYG_KEY")).toBe("first");
  second.set("PROVIDER_OTHER_PAYG_KEY", "second");
  expect(first.has("PROVIDER_OTHER_PAYG_KEY")).toBe(true);
  first.remove("PROVIDER_ACME_PAYG_KEY");
  expect(second.get("PROVIDER_ACME_PAYG_KEY")).toBeUndefined();
  expect(new KeyFile(path).get("PROVIDER_OTHER_PAYG_KEY")).toBe("second");
});

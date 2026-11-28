import { describe, expect, test } from "bun:test";
import { existsSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { KeyFile } from "../common/keyfile.ts";
import { ProviderStore, ProviderUnavailableError, TableError, activePlan, providerSettingsEnv, resolveModel, validateTable } from "./providers.ts";

const folder = () => mkdtempSync(join(tmpdir(), "providers-"));
const keys = () => new KeyFile(join(folder(), "keys.env"));

const provider = (over: Record<string, unknown> = {}) => ({
  id: "acme", name: "Acme", enabled: true,
  plans: [
    { id: "payg", label: "Pay as you go", billing: "pay-as-you-go", baseUrl: "https://api.acme.example/anthropic", env: { API_TIMEOUT_MS: "3000000" } },
    { id: "sub", label: "Subscription", billing: "subscription", baseUrl: "https://code.acme.example/anthropic" },
  ],
  models: [{ alias: "fast", displayName: "Acme Fast", modelId: "acme-fast-1" }, { alias: "big", displayName: "Acme Big", modelId: "acme/big[1m]", tiers: { opus: "acme-big-opus", subagent: "acme-fast-1" } }],
  ...over,
});
const table = (...providers: unknown[]) => validateTable({ providers });

describe("table validation", () => {
  test("a valid table is accepted and cleaned", () => {
    const t = table(provider());
    expect(t.providers[0]!.plans[0]!.baseUrl).toBe("https://api.acme.example/anthropic");
    expect(t.providers[0]!.api).toBe("anthropic-messages");
  });

  const bad: [string, unknown, RegExp][] = [
    ["http base URL", provider({ plans: [{ id: "p", label: "P", billing: "pay-as-you-go", baseUrl: "http://x.example" }] }), /acme plan p: baseUrl must use https/],
    ["credentials in URL", provider({ plans: [{ id: "p", label: "P", billing: "pay-as-you-go", baseUrl: "https://u:p@x.example" }] }), /credentials/],
    ["secret in env", provider({ plans: [{ id: "p", label: "P", billing: "pay-as-you-go", baseUrl: "https://x.example", env: { MY_API_KEY: "k" } }] }), /looks like a secret/],
    ["reserved env", provider({ plans: [{ id: "p", label: "P", billing: "pay-as-you-go", baseUrl: "https://x.example", env: { ANTHROPIC_BASE_URL: "https://y.example" } }] }), /set by the gateway/],
    ["duplicate alias", provider({ models: [{ alias: "a", displayName: "A", modelId: "m" }, { alias: "a", displayName: "B", modelId: "n" }] }), /duplicate model alias/],
    ["alias with colon", provider({ models: [{ alias: "a:b", displayName: "A", modelId: "m" }] }), /alias/],
    ["no plans", provider({ plans: [] }), /at least one plan/],
    ["plan lists unknown model", provider({ plans: [{ id: "p", label: "P", billing: "pay-as-you-go", baseUrl: "https://x.example", models: ["nope"] }] }), /unknown model nope/],
    ["bad billing", provider({ plans: [{ id: "p", label: "P", billing: "free", baseUrl: "https://x.example" }] }), /billing/],
    ["other wire", provider({ api: "openai-responses" }), /anthropic-messages/],
  ];
  for (const [name, entry, message] of bad) test(`rejects ${name}`, () => { expect(() => table(entry)).toThrow(message); });

  test("duplicate provider ids are rejected and the error names the entry", () => {
    try { table(provider(), provider()); throw new Error("expected rejection"); } catch (error) {
      expect(error).toBeInstanceOf(TableError);
      expect((error as TableError).entry).toBe("provider acme");
    }
  });
});

describe("plan choice", () => {
  test("subscription key wins over pay-as-you-go; pay-as-you-go otherwise; none means none", () => {
    const p = table(provider()).providers[0]!;
    const k = keys();
    expect(activePlan(p, k)).toBeUndefined();
    k.set("PROVIDER_ACME_PAYG_KEY", "payg-key");
    expect(activePlan(p, k)!.id).toBe("payg");
    k.set("PROVIDER_ACME_SUB_KEY", "sub-key");
    expect(activePlan(p, k)!.id).toBe("sub");
  });

  test("an explicit priority overrides the billing order", () => {
    const entry = provider();
    (entry.plans[0] as Record<string, unknown>).priority = -1;
    const p = table(entry).providers[0]!;
    const k = keys();
    k.set("PROVIDER_ACME_PAYG_KEY", "a");
    k.set("PROVIDER_ACME_SUB_KEY", "b");
    expect(activePlan(p, k)!.id).toBe("payg");
  });
});

describe("resolving a model value", () => {
  const withKey = (name = "PROVIDER_ACME_PAYG_KEY") => { const k = keys(); k.set(name, "the-key"); return k; };

  test("an Anthropic model or none is not a provider's", () => {
    expect(resolveModel(table(provider()), withKey(), "claude-opus-5-5")).toBeUndefined();
    expect(resolveModel(table(provider()), withKey(), undefined)).toBeUndefined();
    expect(resolveModel(undefined, keys(), "default")).toBeUndefined();
  });

  test("a provider model resolves with plan, upstream ID and key", () => {
    const r = resolveModel(table(provider()), withKey(), "acme:big")!;
    expect(r.plan.id).toBe("payg");
    expect(r.model.modelId).toBe("acme/big[1m]");
    expect(providerSettingsEnv(r)).toEqual({
      API_TIMEOUT_MS: "3000000",
      ANTHROPIC_BASE_URL: "https://api.acme.example/anthropic", ANTHROPIC_AUTH_TOKEN: "the-key", ANTHROPIC_MODEL: "acme/big[1m]",
      ANTHROPIC_DEFAULT_OPUS_MODEL: "acme-big-opus", ANTHROPIC_DEFAULT_SONNET_MODEL: "acme/big[1m]", ANTHROPIC_DEFAULT_HAIKU_MODEL: "acme/big[1m]",
      CLAUDE_CODE_SUBAGENT_MODEL: "acme-fast-1",
    });
  });

  test("unknown provider, disabled provider, unknown alias and missing key are errors, never a fallback", () => {
    const t = table(provider());
    expect(() => resolveModel(t, withKey(), "other:x")).toThrow(ProviderUnavailableError);
    expect(() => resolveModel(table(provider({ enabled: false })), withKey(), "acme:fast")).toThrow(/not enabled/);
    expect(() => resolveModel(t, withKey(), "acme:nope")).toThrow(/no model "nope"/);
    expect(() => resolveModel(t, keys(), "acme:fast")).toThrow(/no key set/);
    expect(() => resolveModel(undefined, keys(), "acme:fast")).toThrow(/Unknown provider/);
  });

  test("a model outside the active plan is refused naming the plan", () => {
    const entry = provider();
    (entry.plans[0] as Record<string, unknown>).models = ["fast"];
    expect(() => resolveModel(table(entry), withKey(), "acme:big")).toThrow(/Plan Pay as you go of Acme does not cover model big/);
    expect(resolveModel(table(entry), withKey(), "acme:fast")).toBeDefined();
  });
});

describe("stored table", () => {
  test("the last valid table survives a restart; an invalid one changes nothing", () => {
    const path = join(folder(), "state", "providers.json");
    const store = new ProviderStore(path);
    expect(store.table).toBeUndefined();
    store.replace({ providers: [provider()] });
    expect(() => store.replace({ providers: [provider({ plans: [] })] })).toThrow(TableError);
    expect(new ProviderStore(path).table!.providers[0]!.id).toBe("acme");
    expect(store.table!.providers).toHaveLength(1);
  });

  test("a damaged stored copy counts as no table, and no key is ever written to it", () => {
    const path = join(folder(), "providers.json");
    writeFileSync(path, "{ broken");
    expect(new ProviderStore(path).table).toBeUndefined();
    const store = new ProviderStore(join(folder(), "p.json"));
    store.replace({ providers: [provider()] });
    expect(existsSync(store.path)).toBe(true);
    expect(readFileSync(store.path, "utf8")).not.toContain("the-key");
  });
});

test("shared validator accepts Responses metadata only for the Codex wire", () => {
  const input = { providers: [{ id: "acme", name: "Acme", enabled: true, api: "responses", plans: [{ id: "payg", label: "Pay as you go", billing: "pay-as-you-go", baseUrl: "https://example.invalid/v1" }], models: [{ alias: "fast", displayName: "Fast", modelId: "acme-fast", contextWindow: 64000 }] }] };
  expect(validateTable(input, "responses").providers[0]!.models[0]!.contextWindow).toBe(64000);
  expect(() => validateTable(input)).toThrow();
});

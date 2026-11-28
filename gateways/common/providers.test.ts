import { expect, test } from "bun:test";
import { validateTable } from "./providers.ts";
const candidate = () => ({ providers: [{ id: "acme", name: "Acme", enabled: false, api: "responses", plans: [{ id: "payg", label: "Usage", billing: "pay-as-you-go", baseUrl: "https://example.invalid/v1" }], models: [{ alias: "fast", displayName: "Fast", modelId: "upstream", contextWindow: 64000 }] }] });
test("Responses table rejects reserved native provider IDs and invalid model metadata", () => {
  const p = candidate(); p.providers[0]!.id = "openai";
  expect(() => validateTable(p, "responses")).toThrow(/reserved/);
  const m = candidate(); m.providers[0]!.models[0]!.contextWindow = -1;
  expect(() => validateTable(m, "responses")).toThrow(/contextWindow/);
});
test("secret fields cannot be smuggled into stored check results", () => {
  const p = candidate(); Object.assign(p.providers[0]!, { lastCheck: { api_key: "private-value" } });
  expect(() => validateTable(p, "responses")).toThrow(/secret/);
});
test("provider and plan IDs cannot produce the same key variable", () => {
  const first = candidate().providers[0]!; first.id = "acme-us";
  const second = candidate().providers[0]!; second.plans[0]!.id = "us-payg";
  expect(() => validateTable({ providers: [first, second] }, "responses")).toThrow(/key name/);
});

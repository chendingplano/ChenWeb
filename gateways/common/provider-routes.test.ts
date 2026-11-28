import { afterEach, expect, test } from "bun:test";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { KeyFile } from "./keyfile.ts";
import { ProviderStore } from "./providers.ts";
import { providerRoutes } from "./provider-routes.ts";
const dirs: string[] = [];
afterEach(() => { for (const dir of dirs.splice(0)) rmSync(dir, { recursive: true, force: true }); });
function fixture() {
  const dir = mkdtempSync(join(tmpdir(), "provider-routes-test-")); dirs.push(dir);
  const support = { store: new ProviderStore(join(dir, "providers.json")), keys: new KeyFile(join(dir, "keys.env")), check: async () => true };
  const p = { id: "sample", name: "Sample", enabled: false, api: "anthropic-messages", plans: [{ id: "payg", label: "Usage", billing: "pay-as-you-go", baseUrl: "https://example.invalid" }], models: [{ alias: "fast", displayName: "Fast", modelId: "test-model" }] };
  const call = (method: string, path: string, body?: unknown) => providerRoutes(new Request(`http://local${path}`, { method, body: body ? JSON.stringify(body) : undefined }), path, support);
  return { support, p, call };
}
test("check a disabled candidate; server result gates enabling and persists across restart", async () => {
  const { support, p, call } = fixture();
  expect((await call("PUT", "/v1/providers", { providers: [{ ...p, enabled: true, lastCheck: { passed: true } }] })).status).toBe(400);
  expect((await call("PUT", "/v1/providers", { providers: [p] })).status).toBe(200);
  await call("PUT", "/v1/providers/sample/plans/payg/key", { key: "write-only-secret" });
  // Backend pushes disabled definitions, calls check, stores only the public result, then enables.
  await call("PUT", "/v1/providers", { providers: [{ ...p, enabled: false }] });
  const publicResult = await (await call("POST", "/v1/providers/sample/check")).json();
  expect(publicResult).toMatchObject({ passed: true, modelIds: ["test-model"], endpoint: "https://example.invalid" });
  expect((await call("PUT", "/v1/providers", { providers: [{ ...p, enabled: true, lastCheck: publicResult }] })).status).toBe(200);
  support.store = new ProviderStore(support.store.path);
  expect((await call("PUT", "/v1/providers", { providers: [{ ...p, enabled: true }] })).status).toBe(200);
  const view = await (await call("GET", "/v1/providers")).text();
  expect(view).not.toContain("write-only-secret"); expect(view).not.toContain("binding");
  await call("PUT", "/v1/providers/sample/plans/payg/key", { key: "changed-secret" });
  expect(support.store.table!.providers[0]!.enabled).toBe(false);
  expect((await call("PUT", "/v1/providers", { providers: [{ ...p, enabled: true }] })).status).toBe(400);
});
test("changed definitions invalidate a pass and failed checks disable without disclosing errors", async () => {
  const { support, p, call } = fixture();
  await call("PUT", "/v1/providers", { providers: [p] });
  await call("PUT", "/v1/providers/sample/plans/payg/key", { key: "private-value" });
  await call("POST", "/v1/providers/sample/check");
  await call("PUT", "/v1/providers", { providers: [{ ...p, name: "Edited" }] });
  expect(support.store.table!.providers[0]!.lastCheck).toBeUndefined();
  support.check = async () => { throw new Error("private-value"); };
  const response = await call("POST", "/v1/providers/sample/check");
  expect(await response.text()).not.toContain("private-value");
  expect(support.store.table!.providers[0]!.lastCheck?.passed).toBe(false);
});
test("an active key changed through the shared key file cannot reuse a stored pass", async () => {
  const { support, p, call } = fixture();
  await call("PUT", "/v1/providers", { providers: [p] });
  await call("PUT", "/v1/providers/sample/plans/payg/key", { key: "first-value" });
  await call("POST", "/v1/providers/sample/check");
  await call("PUT", "/v1/providers", { providers: [{ ...p, enabled: true }] });
  support.keys.set("PROVIDER_SAMPLE_PAYG_KEY", "second-value");
  expect((await call("PUT", "/v1/providers", { providers: [{ ...p, enabled: true }] })).status).toBe(400);
});

import { afterEach, expect, test } from "bun:test";
import { mkdtempSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { PiProfiles, readOnlyProfiles } from "./pi-ai-profile.ts";
const dirs: string[] = [];
afterEach(() => { for (const d of dirs.splice(0)) rmSync(d, { recursive: true, force: true }); });
function fixture() {
 const dir = mkdtempSync(join(tmpdir(), "pi-profiles-test-")); dirs.push(dir);
 const existing = { baseUrl: "https://existing.invalid", api: "openai-completions", apiKey: "private-inline", headers: { Authorization: "private-header" }, compat: { supportsStore: false }, models: [{ id: "existing-model", name: "Existing" }] };
 writeFileSync(join(dir, "models.json"), JSON.stringify({ customRoot: { untouched: true }, providers: { existing } }));
 writeFileSync(join(dir, "auth.json"), JSON.stringify({ existing: { type: "oauth", access: "private-oauth", refresh: "private-refresh" } }));
 const profiles = new PiProfiles(dir, async () => true);
 const call = (method: string, path = "/v1/providers", body?: unknown) => profiles.route(new Request(`http://local${path}`, { method, body: body ? JSON.stringify(body) : undefined }), path);
 const p = { id: "sample", name: "Sample", enabled: false, api: "openai-completions", plans: [{ id: "payg", label: "Usage", billing: "pay-as-you-go", baseUrl: "https://example.invalid", env: {} }], models: [{ alias: "fast", modelId: "test-model", displayName: "Fast" }] };
 return { dir, existing, p, call };
}
test("Pi preserves unmanaged entries and unknown fields; credentials are always write-only", async () => {
 const { dir, existing, p, call } = fixture();
 expect((await call("PUT", undefined, { providers: [p] })).status).toBe(200);
 const stored = JSON.parse(readFileSync(join(dir, "models.json"), "utf8"));
 expect(stored.providers.existing).toEqual(existing); expect(stored.customRoot).toEqual({ untouched: true });
 expect(readdirSync(dir).some((name) => name.startsWith("models.json.chenweb-") && name.endsWith(".bak"))).toBe(true);
 expect((await call("PUT", "/v1/providers/sample/plans/payg/key", { key: "managed-private" })).status).toBe(200);
 const view = await (await call("GET")).text();
 for (const secret of ["managed-private", "private-inline", "private-header", "private-oauth"]) expect(view).not.toContain(secret);
 expect(JSON.parse(view).providers.find((v: any) => v.id === "existing").readOnly).toBe(true);
 expect(JSON.parse(readFileSync(join(dir, "auth.json"), "utf8")).existing.access).toBe("private-oauth");
 expect(statSync(join(dir, "auth.json")).mode & 0o777).toBe(0o600);
});
test("Pi check gates runtime models; deleting a key disables and retains definitions", async () => {
 const { dir, p, call } = fixture();
 expect((await call("PUT", undefined, { providers: [{ ...p, enabled: true, lastCheck: { passed: true } }] })).status).toBe(400);
 await call("PUT", undefined, { providers: [p] });
 await call("PUT", "/v1/providers/sample/plans/payg/key", { key: "managed-private" });
 expect((await (await call("POST", "/v1/providers/sample/check")).json()).passed).toBe(true);
 expect((await call("PUT", undefined, { providers: [{ ...p, enabled: true }] })).status).toBe(200);
 expect(JSON.parse(readFileSync(join(dir, "models.json"), "utf8")).providers["chenweb-sample--payg"].models).toHaveLength(1);
 const external = JSON.parse(readFileSync(join(dir, "models.json"), "utf8"));
 external.providers["chenweb-sample--payg"].models[0].name = "Manual name";
 external.providers["chenweb-sample--payg"].models[0].maxTokens = 1234;
 writeFileSync(join(dir, "models.json"), JSON.stringify(external));
 expect(await (await call("GET")).text()).toContain("Manual name");
 await call("DELETE", "/v1/providers/sample/plans/payg/key");
 const doc = JSON.parse(readFileSync(join(dir, "models.json"), "utf8"));
 expect(doc.providers["chenweb-sample--payg"].models).toEqual([]);
 expect(doc.chenweb.providers[0].models).toHaveLength(1);
 expect(doc.chenweb.providers[0].enabled).toBe(false);
 expect(doc.chenweb.templates["chenweb-sample--payg"][0].maxTokens).toBe(1234);
});
test("Pi reflects external unmanaged edits on next load; dsh refuses unverified writes", async () => {
 const { dir, call } = fixture();
 const doc = JSON.parse(readFileSync(join(dir, "models.json"), "utf8")); doc.providers.existing.models[0].name = "Edited by operator";
 writeFileSync(join(dir, "models.json"), JSON.stringify(doc));
 expect(await (await call("GET")).text()).toContain("Edited by operator");
 const response = await readOnlyProfiles(new Request("http://local/v1/providers", { method: "PUT" }), async () => []);
 expect(response.status).toBe(501); expect((await response.json()).readOnly).toBe(true);
});

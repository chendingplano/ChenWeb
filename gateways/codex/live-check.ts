// Real provider check. Uses synthetic files, verifies read, shell key isolation,
// and a write with approval. A failed check always leaves the provider disabled.
// CODEX_WORKSPACE=... bun run live-check.ts --provider <id> [--model <alias>] [--enable]
import { existsSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { KeyFile, keyName } from "../common/keyfile.ts";
import { ProviderStore, activePlan } from "../common/providers.ts";
import { appServer } from "./appserver.ts";
import { CodexHarness } from "./harness.ts";
import { providerProcess, scrub } from "./providers.ts";
import { codexEnv, createGatewayHandler } from "./server.ts";

const argument = (name: string) => { const at = process.argv.indexOf(name); return at > 0 ? process.argv[at + 1] : undefined; };
const providerId = argument("--provider");
const cwd = realpathSync(process.env.CODEX_WORKSPACE ?? process.cwd());
const stateDir = process.env.CODEX_GATEWAY_STATE_DIR ?? join(homedir(), ".config", "chenweb", "codex-gateway");
const providers = { store: new ProviderStore(join(stateDir, "providers.json"), "responses"), keys: new KeyFile(process.env.CODEX_PROVIDER_KEYS_FILE ?? join(homedir(), ".config", "chenweb", "provider-keys.env")), stateDir };
const provider = providers.store.table?.providers.find((p) => p.id === providerId);
if (providerId && !provider) throw new Error(`Provider ${providerId} is not in ${providers.store.path}`);
const wasEnabled = provider?.enabled ?? false;
// Check disabled candidates without offering them to the normal gateway yet.
if (provider) provider.enabled = true;
const plan = provider ? activePlan(provider, providers.keys) : undefined;
const bin = process.env.CODEX_BIN || "codex";
const env = codexEnv(process.env);
const harness = new CodexHarness({ cwd, idleMs: 60_000, providers,
  connect: appServer({ bin, cwd, env, config: { approval_policy: "on-request" } }),
  connectProvider: (r) => { const process = providerProcess(r, stateDir, env); return appServer({ bin, cwd, ...process, config: { ...process.config, approval_policy: "on-request" }, scrub: (text) => scrub(text, r.key) }); },
});
const handler = createGatewayHandler({ secret: "live-check", harness, providers });
const call = (method: string, path: string, body?: unknown) => handler(new Request(`http://gateway.local${path}`, { method, headers: { authorization: "Bearer live-check" }, body: body === undefined ? undefined : JSON.stringify(body) }));
const fixtureDir = mkdtempSync(join(cwd, ".codex-provider-check-"));
const input = join(fixtureDir, "input.txt");
const output = join(homedir(), `.codex-provider-check-${crypto.randomUUID()}.txt`);
const marker = `CHECK-${crypto.randomUUID()}`;
writeFileSync(input, marker);
const render = (path: string, file: string) => readFileSync(path, "utf8").replaceAll("{file}", file).replaceAll("{marker}", marker).replaceAll("{keyName}", provider && plan ? keyName(provider.id, plan.id) : "PROVIDER_UNUSED_KEY");
const readPrompt = process.env.CODEX_LIVE_READ_PROMPT_FILE ?? join(import.meta.dir, "../../prompts/prompt-codex-provider-live-read-v1.md");
const writePrompt = process.env.CODEX_LIVE_WRITE_PROMPT_FILE ?? join(import.meta.dir, "../../prompts/prompt-codex-provider-live-write-v1.md");
const abort = new AbortController();
const timeout = setTimeout(() => abort.abort(), Number(process.env.CODEX_LIVE_CHECK_TIMEOUT_MS ?? 180_000));
async function turn(message: string, model?: string, sessionId?: string) {
  const response = await handler(new Request("http://gateway.local/v1/turns", { method: "POST", headers: { authorization: "Bearer live-check" }, body: JSON.stringify({ message, model, sessionId, permissionMode: "plan" }) }));
  if (response.status !== 200) throw new Error(`Turn refused (${response.status}): ${await response.text()}`);
  const reader = response.body!.pipeThrough(new TextDecoderStream()).getReader();
  const cancel = () => void reader.cancel();
  abort.signal.addEventListener("abort", cancel, { once: true });
  const events: any[] = [];
  let buffer = "", currentSession = sessionId;
  try {
    while (true) {
      if (abort.signal.aborted) throw new Error("Live check timed out");
      const { done, value } = await reader.read();
      if (done) break;
      buffer += value;
      let end: number;
      while ((end = buffer.indexOf("\n")) >= 0) {
        const e = JSON.parse(buffer.slice(0, end)); buffer = buffer.slice(end + 1); events.push(e);
        if (e.type === "session") currentSession = e.sessionId;
        if (e.type === "permission_request") {
          const input = JSON.stringify(e.input);
          // Approve only the disposable output write. Deny unrelated requests.
          const behavior = input.includes(output) && (e.toolName === "Shell" || e.toolName === "Edit") ? "allow" : "deny";
          await call("POST", `/v1/sessions/${currentSession}/permissions/${e.requestId}`, { behavior });
        }
        if (["session", "tool_use", "permission_request", "error", "result"].includes(e.type)) console.log(JSON.stringify(e).slice(0, 400));
      }
    }
    if (abort.signal.aborted) throw new Error("Live check timed out");
    return events;
  } finally { abort.signal.removeEventListener("abort", cancel); }
}
let passed = false;
let model: string | undefined;
let failure = "";
try {
  if (provider && !plan) throw new Error(`Provider ${provider.id} has no key`);
  const response = await call("GET", "/v1/models");
  const listed = await response.json() as { models?: { value: string }[] };
  model = provider ? `${provider.id}:${argument("--model") ?? provider.models[0]!.alias}` : listed.models?.[0]?.value;
  if (!model || !listed.models?.some((m) => m.value === model)) throw new Error("Selected model was not listed");
  console.log(`Checking ${model}`);
  const read = await turn(render(readPrompt, input), model);
  const readText = read.filter((e) => e.type === "text" || e.type === "tool_result").map((e) => e.text).join("\n");
  if (!read.some((e) => e.type === "tool_use") || read.at(-1)?.status !== "completed" || !readText.includes(marker) || !readText.includes("SHELL_KEY_ABSENT") || readText.includes("SHELL_KEY_PRESENT")) throw new Error("Read or shell-key-isolation check failed");
  const sessionId = read.find((e) => e.type === "session")?.sessionId;
  if (!process.argv.includes("--admin-read-only")) {
    const write = await turn(render(writePrompt, output), model, sessionId);
    if (!write.some((e) => e.type === "permission_request") || write.at(-1)?.status !== "completed" || !existsSync(output) || readFileSync(output, "utf8").trim() !== marker) throw new Error("Approved write check failed");
  }
  passed = true;
} catch (error) {
  failure = error instanceof Error ? error.message : "Live check failed";
  console.error(failure);
} finally {
  clearTimeout(timeout); harness.close();
  rmSync(fixtureDir, { recursive: true, force: true }); rmSync(output, { force: true });
  if (provider) {
    provider.enabled = passed && (wasEnabled || process.argv.includes("--enable"));
    provider.lastCheck = { date: new Date().toISOString(), passed, modelIds: [provider.models.find((m) => `${provider.id}:${m.alias}` === model)?.modelId].filter(Boolean), endpoint: plan?.baseUrl ?? null, limits: passed ? [process.argv.includes("--admin-read-only") ? "Checked one read and shell key isolation turn only." : "Checked read, shell key isolation and approved write only."] : [failure] };
    providers.store.replace(providers.store.table);
  }
}
console.log(passed ? "PASS" : "FAIL");
process.exit(passed ? 0 : 1);

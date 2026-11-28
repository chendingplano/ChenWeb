import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { activePlan, type Provider } from "./providers.ts";
import { KeyFile } from "./keyfile.ts";

const stop = (child: ReturnType<typeof Bun.spawn>) => {
  try { if (process.platform !== "win32") process.kill(-child.pid, "SIGKILL"); else child.kill("SIGKILL"); } catch { child.kill("SIGKILL"); }
};

export interface CheckResult { passed: boolean; date: string; modelIds: string[]; endpoint: string | null; limits?: string[]; error?: string }

/** Run the existing harness check in disposable state; it can never rewrite the live table. */
export async function runProviderCheck(kind: "claude-code" | "codex", provider: Provider, keys: KeyFile): Promise<boolean> {
  const plan = activePlan(provider, keys);
  const model = provider.models.find((m) => !plan?.models || plan.models.includes(m.alias));
  if (!plan || !model) return false;
  const scratch = mkdtempSync(join(tmpdir(), "chenweb-provider-check-"));
  const state = join(scratch, "state");
  mkdirSync(state);
  // The runner needs to list/resolve a disabled candidate. Only this disposable copy is enabled.
  writeFileSync(join(state, "providers.json"), JSON.stringify({ providers: [{ ...provider, enabled: true }] }), { mode: 0o600 });
  writeFileSync(join(scratch, "go.mod"), "module synthetic.invalid/provider-check\n");
  const env = { ...process.env, ...(kind === "codex" ? { CODEX_WORKSPACE: scratch, CODEX_GATEWAY_STATE_DIR: state, CODEX_PROVIDER_KEYS_FILE: keys.path } : { CLAUDE_CODE_WORKSPACE: scratch, CLAUDE_CODE_STATE_DIR: state, CLAUDE_CODE_PROVIDER_KEYS_FILE: keys.path }) };
  const child = Bun.spawn([process.execPath, "run", join(import.meta.dir, `../${kind}/live-check.ts`), "--provider", provider.id, "--model", model.alias, "--admin-read-only"], { cwd: scratch, env, stdout: "ignore", stderr: "ignore", detached: true });
  // Never forward subprocess output: SDK errors may contain credentials or request content.
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; stop(child); }, 180_000);
  try { return await child.exited === 0 && !timedOut; }
  finally { clearTimeout(timer); stop(child); rmSync(scratch, { recursive: true, force: true }); }
}

/** Pi gets an isolated agent directory, read-only tool allowlist and no discovered extensions. */
export async function runPiProviderCheck(provider: Provider, planId: string, key: string): Promise<boolean> {
  const { readFileSync } = await import("node:fs");
  const plan = provider.plans.find((p) => p.id === planId)!;
  const model = provider.models.find((m) => !plan.models || plan.models.includes(m.alias));
  if (!model) return false;
  const scratch = mkdtempSync(join(tmpdir(), "chenweb-pi-provider-check-"));
  const marker = `CHECK-${crypto.randomUUID()}`;
  const file = join(scratch, "input.txt");
  try {
    writeFileSync(file, marker);
    writeFileSync(join(scratch, "models.json"), JSON.stringify({ providers: { "chenweb-probe": { api: provider.api === "responses" ? "openai-responses" : provider.api, baseUrl: plan.baseUrl, authHeader: true, models: [{ id: model.modelId, name: model.displayName }] } } }), { mode: 0o600 });
    writeFileSync(join(scratch, "auth.json"), JSON.stringify({ "chenweb-probe": { type: "api_key", key } }), { mode: 0o600 });
    const prompt = readFileSync(join(import.meta.dir, "../../prompts/prompt-provider-live-read-v1.md"), "utf8").replaceAll("{file}", file).replaceAll("{marker}", marker);
    // Do not give the probe the gateway/server environment or operator's Pi configuration.
    const env = { PATH: process.env.PATH, HOME: process.env.HOME, PI_CODING_AGENT_DIR: scratch };
    const child = Bun.spawn([process.env.PI_HARNESS_BIN ?? "pi", "--mode", "json", "--no-session", "--no-extensions", "--no-skills", "--tools", "read", "--provider", "chenweb-probe", "--model", model.modelId, "-p", prompt], { cwd: scratch, env, stdout: "pipe", stderr: "ignore", detached: true });
    let timedOut = false;
    const timer = setTimeout(() => { timedOut = true; stop(child); }, 120_000);
    try {
      const [output, code] = await Promise.all([new Response(child.stdout).text(), child.exited]);
      // A tool invocation and its successful response must be present, alongside the random fixture.
      const events = output.split("\n").filter(Boolean).flatMap((line) => { try { return [JSON.parse(line)]; } catch { return []; } });
      const read = events.some((event) => event.type === "tool_execution_end" && event.toolName === "read" && !event.isError && JSON.stringify(event.result).includes(marker));
      const reply = events.some((event) => event.type === "message_end" && event.message?.role === "assistant" && !["error", "aborted"].includes(event.message.stopReason) && JSON.stringify(event.message.content).includes(marker));
      return code === 0 && !timedOut && read && reply;
    } finally { clearTimeout(timer); stop(child); }
  } finally { rmSync(scratch, { recursive: true, force: true }); }
}

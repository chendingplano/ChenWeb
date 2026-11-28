// Live check (not part of `bun test`) through the gateway on the real Claude
// Code harness.
//
//   CLAUDE_CODE_WORKSPACE=/path/to/folder bun run live-check.ts
//       two turns with the machine's Claude Code login (Anthropic)
//
//   CLAUDE_CODE_WORKSPACE=/path/to/folder bun run live-check.ts --provider <id> [--model <alias>]
//       a third-party provider: one model listing and one tool-using turn
//       (read a file, answer from it). The provider table and key come from the
//       gateway's own state folder and key file (CLAUDE_CODE_STATE_DIR,
//       CLAUDE_CODE_PROVIDER_KEYS_FILE), as set up through ChenWeb's admin
//       page. Exit code 0 only when both steps passed.
import { query } from "@anthropic-ai/claude-agent-sdk";
import { readFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { KeyFile } from "../common/keyfile.ts";
import { Bindings, ProviderStore } from "./providers.ts";
import { claudeCodeEnv, createGatewayHandler } from "./server.ts";

const argument = (name: string) => { const at = process.argv.indexOf(name); return at > 0 ? process.argv[at + 1] : undefined; };
const providerId = argument("--provider");
const cwd = process.env.CLAUDE_CODE_WORKSPACE ?? process.cwd();

const stateDir = process.env.CLAUDE_CODE_STATE_DIR ?? join(homedir(), ".config", "chenweb", "claude-code-gateway");
const keysPath = process.env.CLAUDE_CODE_PROVIDER_KEYS_FILE ?? join(homedir(), ".config", "chenweb", "provider-keys.env");
const providers = { store: new ProviderStore(join(stateDir, "providers.json")), keys: new KeyFile(keysPath), bindings: new Bindings(join(stateDir, "bindings.json")), settingsDir: join(stateDir, "sessions") };
const handler = createGatewayHandler({ secret: "live-check", providers, environment: { query, cwd, env: claudeCodeEnv(process.env, false), idleMs: 60_000 } });
const call = (method: string, path: string, body?: unknown) =>
  handler(new Request(`http://gateway.local${path}`, { method, headers: { authorization: "Bearer live-check" }, body: body === undefined ? undefined : JSON.stringify(body) }));
async function turn(body: unknown) {
  const response = await call("POST", "/v1/turns", body);
  if (response.status !== 200) { console.log("   refused:", response.status, await response.text()); return []; }
  const lines = (await response.text()).trim().split("\n").map((l) => JSON.parse(l));
  const answer = lines.filter((e) => e.type === "text").map((e) => e.text).join("");
  for (const e of lines) if (e.type !== "text") console.log("  ", JSON.stringify(e).slice(0, 220));
  console.log("   answer:", JSON.stringify(answer));
  return lines;
}

if (providerId) {
  const table = providers.store.table?.providers.find((p) => p.id === providerId);
  if (!table) { console.error(`provider ${providerId} is not in the gateway's table (${join(stateDir, "providers.json")})`); process.exit(1); }
  const alias = argument("--model") ?? table.models[0]!.alias;
  const value = `${providerId}:${alias}`;
  let ok = true;

  console.log(`models: provider ${table.name}`);
  const listed = (await (await call("GET", "/v1/models")).json()) as { models: { value: string; plan?: string }[] };
  const mine = listed.models.filter((m) => m.value.startsWith(`${providerId}:`));
  console.log("  ", mine.map((m) => `${m.value} (${m.plan})`).join(", ") || "none");
  if (!mine.some((m) => m.value === value)) { console.log("  FAIL: the model is not offered (enabled? key set? plan covers it?)"); ok = false; }

  console.log(`tool turn on ${value}`);
  const lines = await turn({ model: value, message: "Use your Read tool to read the first line of go.mod in the workspace, then reply with only the module path." });
  const used = lines.some((e) => e.type === "tool_use");
  const result = lines.find((e) => e.type === "result");
  const answer = lines.filter((e) => e.type === "text").map((e) => e.text).join("");
  console.log(`  tool used: ${used}; result: ${result?.status}; answer ${answer.trim() ? "present" : "empty"}`);
  if (!used || result?.status !== "completed" || !answer.includes(readFileSync(join(cwd, "go.mod"), "utf8").split("\n")[0]!.replace(/^module\s+/, "").trim())) { console.log("  FAIL"); ok = false; }
  console.log(ok ? "PASS" : "FAIL");
  process.exit(ok ? 0 : 1);
}

console.log("turn 1");
const first = await turn({ message: "Remember the codeword PELICAN-42. Also tell me the first line of ChenWeb/go.mod. Keep the reply to one line." });
const sessionId = first.find((e) => e.type === "session")?.sessionId;
console.log("turn 2 (same session)");
await turn({ sessionId, message: "What was the codeword I gave you? Reply with the codeword only." });
const history = await (await call("GET", `/v1/sessions/${sessionId}/messages`)).json();
console.log("history messages from Claude Code:", history.messages.length);
const listed = await (await call("GET", "/v1/sessions?limit=3")).json();
console.log("session listed:", listed.sessions.some((s: { sessionId: string }) => s.sessionId === sessionId));
process.exit(0);

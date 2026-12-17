import { expect, test } from "bun:test";
import { mkdtempSync, writeFileSync, rmSync } from "node:fs";
import { join } from "node:path";
import { tmpdir } from "node:os";
import { accountId, type Account } from "../common/accounts.ts";
import { geminiGateway } from "./server.ts";
import { apiModel } from "./models.ts";

test("only Google chat models can run on the key path", () => {
  expect(apiModel("google:gemini-test")).toBe(true);
  for (const name of ["other:gemini-test", "google:gemini-test-tts", "google:gemini-test-image", "agy:test", ""]) expect(apiModel(name)).toBe(false);
});

test("Google login, subscription turns, isolation, and no fallback to keys", async () => {
  const root = mkdtempSync(join(tmpdir(), "google-test-"));
  try {
    const bin = join(root, "agy");
    writeFileSync(bin, `#!/bin/sh
set -eu
test -z "\${GEMINI_API_KEY:-}\${GEMINI_SYSTEM_API_KEY:-}"
test "$AGY_CLI_FORCE_FILE_TOKEN_STORAGE" = true
if [ "$1" = login ]; then
  if [ "$2" = --status ]; then test -f "$HOME/signed"; echo signed; exit; fi
  echo 'https://accounts.google.com/example'
  read -r code
  test "$code" = valid
  touch "$HOME/signed"
  echo "Finished signing in"
elif [ "$1" = models ]; then
  echo '  gemini-test'
  echo '  Other model'
else
  read -r line
  echo '{"event":"step_update","step_update":{"step_type":"agent_response","text_delta":"answer"}}'
  echo '{"event":"result","result":{"status":"SUCCESS","conversation_id":"example","response":"answer"}}'
fi
`, { mode: 0o700 });
    const handle = geminiGateway({ secret: "test", cwd: root, root, agy: bin });
    const account: Account = { mode: "own", kind: "subscription", secret: "test" };
    const invoke = (path: string, extra = {}, user = "a") => handle(new Request("http://local/" + user.repeat(64) +
      (path.startsWith("login/") ? "" : "/" + accountId(account)) + "/v1/" + path,
      { method: "POST", headers: { authorization: "Bearer test" }, body: JSON.stringify({ account, ...extra }) }));
    expect((await (await invoke("login/start")).json() as any).needsCode).toBe(true);
    expect((await (await invoke("login/code", { code: "valid" })).json() as any).signedIn).toBe(true);
    const models = (await (await invoke("models")).json() as any).models;
    expect(models).toHaveLength(1);
    expect((await (await invoke("models", {}, "b")).json() as any).models).toEqual([]);
    const turn = { message: "test", model: models[0].value };
    const events = (await (await invoke("turns", turn)).text()).trim().split("\n").map(s => JSON.parse(s));
    expect(events[1].text).toBe("answer");
    expect(events[2].status).toBe("completed");
    expect((await invoke("turns", { ...turn, model: "google:gemini-test" })).status).toBe(409);
    expect((await invoke("turns", turn, "b")).status).toBe(409);
  } finally { rmSync(root, { recursive: true, force: true }); }
});

test("dedicated gateway authenticates health checks and isolates system and personal Gemini CLI sessions", async () => {
  const root = mkdtempSync(join(tmpdir(), "gemini-test-"));
  try {
    const bin = join(root, "gemini");
    writeFileSync(bin, `#!/bin/sh
set -eu
test "$1" = --output-format && test "$2" = stream-json
test "$3" = --model && test "$4" = gemini-test
case "$HOME" in
  */system) test "$GEMINI_API_KEY" = system-fixture ;;
  */api_key-*) test "$GEMINI_API_KEY" = own-fixture ;;
  *) exit 1 ;;
esac
test -z "\${GEMINI_GATEWAY_SECRET:-}\${GEMINI_SYSTEM_API_KEY:-}"
if [ "$#" -gt 4 ]; then test "$5" = --resume && test "$6" = example; fi
read -r line
test "$line" = question
echo '{"type":"init","session_id":"example"}'
echo '{"type":"message","role":"assistant","content":"reply"}'
echo '{"type":"result","status":"success","stats":{"input_tokens":3,"output_tokens":1}}'
`, { mode: 0o700 });
    const handle = geminiGateway({
      secret: "test", cwd: root, root, gemini: bin, systemKey: "system-fixture",
      fetchModels: (async () => Response.json({ models: [
        { name: "models/gemini-test", supportedGenerationMethods: ["generateContent"] },
        { name: "models/gemini-other", supportedGenerationMethods: ["embedContent"] }
      ] }))
    });
    const headers = { authorization: "Bearer test" };
    expect((await handle(new Request("http://local/health"))).status).toBe(403);
    expect(await (await handle(new Request("http://local/health", { headers }))).json()).toEqual({ status: "ok", harness: "gemini" });
    const system: Account = { mode: "system", kind: "api_key" };
    const own: Account = { mode: "own", kind: "api_key", secret: "own-fixture" };
    const turn = (account: Account, sessionId?: string, scope = accountId(account)) =>
      handle(new Request("http://local/" + "a".repeat(64) + "/" + scope + "/v1/turns", {
        method: "POST", headers, body: JSON.stringify({ account, sessionId, message: "question", model: "google:gemini-test" })
      }));
    const events = async (account: Account, sessionId?: string) =>
      (await (await turn(account, sessionId)).text()).trim().split("\n").map(line => JSON.parse(line));
    const first = await events(system);
    expect(first[1].text).toBe("reply");
    expect(first[2].usage.inputTokens).toBe(3);
    const id = first[0].sessionId;
    expect((await events(system, id))[2].status).toBe("completed");
    expect((await turn(own, id)).status).toBe(409);
    expect((await turn(own, undefined, "system")).status).toBe(422);
    expect((await events(own))[1].text).toBe("reply");
  } finally { rmSync(root, { recursive: true, force: true }); }
});

test("Google subscription turns accept an image, clean up the temp file, and reject invalid images", async () => {
  const root = mkdtempSync(join(tmpdir(), "google-image-test-"));
  try {
    const bin = join(root, "agy");
    writeFileSync(bin, `#!/bin/sh
set -eu
if [ "$1" = login ]; then
  if [ "$2" = --status ]; then echo signed; exit; fi
  exit 1
elif [ "$1" = models ]; then
  echo '  gemini-test'
else
  read -r line
  printf '%s' "$line" | grep -q 'Attached screenshot file:'
  echo '{"event":"step_update","step_update":{"step_type":"agent_response","text_delta":"saw it"}}'
  echo '{"event":"result","result":{"status":"SUCCESS","conversation_id":"conv-img","response":"saw it"}}'
fi
`, { mode: 0o700 });
    const handle = geminiGateway({ secret: "test", cwd: root, root, agy: bin });
    const account: Account = { mode: "own", kind: "subscription", secret: "test" };
    const invoke = (path: string, extra = {}) => handle(new Request("http://local/" + "a".repeat(64) +
      "/" + accountId(account) + "/v1/" + path,
      { method: "POST", headers: { authorization: "Bearer test" }, body: JSON.stringify({ account, ...extra }) }));
    const models = (await (await invoke("models")).json() as any).models;
    const events = (await (await invoke("turns", {
      message: "check page", model: models[0].value, image: { mediaType: "image/jpeg", data: "QUJD" }
    })).text()).trim().split("\n").map(s => JSON.parse(s));
    expect(events[1].text).toBe("saw it");
    expect(events[2].status).toBe("completed");
    const bad = await invoke("turns", {
      message: "check page", model: models[0].value, image: { mediaType: "image/gif", data: "QUJD" }
    });
    expect(bad.status).toBe(400);
    expect((await bad.json() as any).error).toContain("invalid image");
  } finally { rmSync(root, { recursive: true, force: true }); }
});

test("Gemini gateway exposes chenweb-page MCP server and resolves page-action round-trips", async () => {
  const root = mkdtempSync(join(tmpdir(), "gemini-page-action-test-"));
  try {
    const bin = join(root, "agy");
    writeFileSync(bin, `#!/bin/sh
set -eu
if [ "$1" = login ]; then
  if [ "$2" = --status ]; then echo signed; exit; fi
  exit 1
elif [ "$1" = models ]; then
  echo '  gemini-test'
else
  read -r _line
  bun -e '
    const fs = require("node:fs");
    const cfg = JSON.parse(fs.readFileSync(process.env.HOME + "/.gemini/config/mcp_config.json", "utf8"));
    const srv = cfg.mcpServers["chenweb-page"];
    if (!srv || !srv.serverUrl || !srv.headers?.Authorization) process.exit(2);
    const res = await fetch(srv.serverUrl, {
      method: "POST",
      headers: { "content-type": "application/json", ...srv.headers },
      body: JSON.stringify({
        jsonrpc: "2.0",
        id: 1,
        method: "tools/call",
        params: { name: "run_app_action", arguments: { app: "doc_viewer", action: "open_record", args: { record_id: 416 } } }
      })
    });
    const body = await res.json();
    if (!body.result?.content?.[0]?.text?.includes("Opened record #416")) process.exit(3);
  '
  echo '{"event":"step_update","step_update":{"step_type":"agent_response","text_delta":"done"}}'
  echo '{"event":"result","result":{"status":"SUCCESS","conversation_id":"conv-pa","response":"done"}}'
fi
`, { mode: 0o700 });
    const handle = geminiGateway({ secret: "test", cwd: root, root, agy: bin });
    const account: Account = { mode: "own", kind: "subscription", secret: "test" };
    const scope = accountId(account);
    const base = "http://local/" + "a".repeat(64) + "/" + scope + "/v1/";
    const headers = { authorization: "Bearer test" };
    const models = (await (await handle(new Request(base + "models", { method: "POST", headers, body: JSON.stringify({ account }) }))).json() as any).models;

    const turnRes = await handle(new Request(base + "turns", {
      method: "POST",
      headers,
      body: JSON.stringify({ account, message: "open record 416", model: models[0].value }),
    }));
    const reader = turnRes.body!.getReader();
    const decoder = new TextDecoder();
    let buffer = "";
    const events: any[] = [];
    let sessionId = "";
    while (true) {
      const { done, value } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      const lines = buffer.split("\n");
      buffer = lines.pop() ?? "";
      for (const line of lines) {
        if (!line.trim()) continue;
        const ev = JSON.parse(line);
        events.push(ev);
        if (ev.type === "session") sessionId = ev.sessionId;
        if (ev.type === "page_action") {
          expect(ev.action).toBe("run_app_action");
          expect(ev.args).toEqual({ app: "doc_viewer", action: "open_record", args: { record_id: 416 } });
          const badAnswer = await handle(new Request(base + `sessions/${sessionId}/page-actions/${ev.requestId}`, {
            method: "POST", headers, body: JSON.stringify({ ok: "yes" }),
          }));
          expect(badAnswer.status).toBe(400);
          const okAnswer = await handle(new Request(base + `sessions/${sessionId}/page-actions/${ev.requestId}`, {
            method: "POST", headers, body: JSON.stringify({ ok: true, message: "Opened record #416" }),
          }));
          expect(okAnswer.status).toBe(200);
        }
      }
    }
    expect(events.some(e => e.type === "page_action")).toBe(true);
    expect(events.some(e => e.type === "result" && e.status === "completed")).toBe(true);
    const missing = await handle(new Request(base + `sessions/${sessionId}/page-actions/missing`, {
      method: "POST", headers, body: JSON.stringify({ ok: true, message: "x" }),
    }));
    expect(missing.status).toBe(404);
  } finally { rmSync(root, { recursive: true, force: true }); }
});

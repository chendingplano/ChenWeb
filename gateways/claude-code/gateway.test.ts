import { describe, expect, test } from "bun:test";
import type { CanUseTool, Options, SDKMessage, SDKUserMessage } from "@anthropic-ai/claude-agent-sdk";
import { existsSync, mkdtempSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { claudeCodeEnv, createFolderGateway, createGatewayHandler, type ProviderSupport, type SessionStoreApi } from "./server.ts";
import { KeyFile } from "../common/keyfile.ts";
import { Bindings, ProviderStore } from "./providers.ts";
import type { QueryFn } from "./session.ts";
import type { ModelOption } from "./protocol.ts";

const SECRET = "gateway-secret";
const SESSION = "11111111-2222-3333-4444-555555555555";
const OTHER = "99999999-2222-3333-4444-555555555555";

type Step = (ctx: { options: Options; text: string }) => AsyncGenerator<SDKMessage>;

/** Stands in for Claude Code: answers each pushed user message with a scripted step. */
function fakeClaude(step: Step) {
  const calls: Options[] = [];
  const settings: { env: Record<string, string> }[] = [];
  const received: string[] = [];
  const contents: unknown[] = [];
  const modes: string[] = [];
  const models: string[] = [];
  let interrupted = false;
  const query = ((params: { prompt: AsyncIterable<SDKUserMessage>; options: Options }) => {
    calls.push(params.options);
    if (typeof params.options.settings === "string") settings.push(JSON.parse(readFileSync(params.options.settings, "utf8")));
    const sessionId = params.options.resume ?? (calls.length === 1 ? SESSION : OTHER);
    async function* run(): AsyncGenerator<SDKMessage> {
      let first = true;
      for await (const input of params.prompt) {
        contents.push(input.message.content);
        const content = input.message.content;
        const text = Array.isArray(content) ? content.filter((b) => (b as { type: string }).type === "text").map((b) => (b as { text: string }).text).join("") : String(content);
        received.push(text);
        if (first) { first = false; yield { type: "system", subtype: "init", session_id: sessionId, model: "claude-opus-5-5", cwd: params.options.cwd, permissionMode: params.options.permissionMode } as unknown as SDKMessage; }
        interrupted = false;
        yield* step({ options: params.options, text });
      }
    }
    const iterator = run();
    return Object.assign(iterator, {
      interrupt: async () => { interrupted = true; return undefined; },
      setPermissionMode: async (mode: string) => { modes.push(mode); },
      setModel: async (model: string) => { models.push(model); },
    });
  }) as unknown as QueryFn;
  return { query, calls, settings, received, contents, modes, models, wasInterrupted: () => interrupted };
}

const result = (status = "success", extra: Record<string, unknown> = {}) => ({ type: "result", subtype: status, is_error: status !== "success", session_id: SESSION, duration_ms: 12, num_turns: 1, total_cost_usd: 0.01, result: "done", usage: { input_tokens: 10, output_tokens: 5, cache_read_input_tokens: 0, cache_creation_input_tokens: 0 }, ...extra }) as unknown as SDKMessage;
const text = (t: string) => ({ type: "stream_event", parent_tool_use_id: null, event: { type: "content_block_delta", index: 0, delta: { type: "text_delta", text: t } } }) as unknown as SDKMessage;

const store = (sessions: string[] = [SESSION]): SessionStoreApi => ({
  listSessions: (async () => sessions.map((id) => ({ sessionId: id, summary: "Fix the build", lastModified: 1, firstPrompt: "fix it" }))) as unknown as SessionStoreApi["listSessions"],
  getSessionInfo: (async (id: string) => (sessions.includes(id) ? { sessionId: id } : undefined)) as unknown as SessionStoreApi["getSessionInfo"],
  getSessionMessages: (async () => [
    { type: "user", uuid: "u1", session_id: SESSION, parent_tool_use_id: null, message: { role: "user", content: "fix it" } },
    { type: "assistant", uuid: "a1", session_id: SESSION, parent_tool_use_id: null, message: { content: [{ type: "thinking", thinking: "secret reasoning" }, { type: "text", text: "Done." }, { type: "tool_use", id: "t1", name: "Bash", input: { command: "make" } }] } },
    { type: "system", uuid: "s1", session_id: SESSION, parent_tool_use_id: null, message: {} },
  ]) as unknown as SessionStoreApi["getSessionMessages"],
});

// An empty config folder, so the tests never read the developer's own Claude Code settings.
const emptyConfigDir = () => mkdtempSync(join(tmpdir(), "gw-cfg-"));

function gateway(step: Step, options: { sessions?: string[]; idleMs?: number; detachMs?: number; pageActionTimeoutMs?: number; models?: () => Promise<ModelOption[]>; configDir?: string; providers?: ProviderSupport } = {}) {
  const claude = fakeClaude(step);
  const handler = createGatewayHandler({ secret: SECRET, sessions: store(options.sessions), models: options.models, providers: options.providers, environment: { query: claude.query, cwd: "/work", env: { PATH: "/bin", CLAUDE_CONFIG_DIR: options.configDir ?? emptyConfigDir() }, idleMs: options.idleMs ?? 60_000, detachMs: options.detachMs, pageActionTimeoutMs: options.pageActionTimeoutMs } });
  const call = (method: string, path: string, body?: unknown, secret = SECRET) =>
    handler(new Request(`http://gateway.test${path}`, { method, headers: { authorization: `Bearer ${secret}` }, body: body === undefined ? undefined : JSON.stringify(body) }));
  const events = async (response: Response) => (await response.text()).trim().split("\n").map((line) => JSON.parse(line));
  return { claude, call, events };
}

async function* answer({ text: message }: { text: string }) {
  yield text(`echo: ${message}`);
  yield { type: "assistant", parent_tool_use_id: null, message: { content: [{ type: "text", text: "ignored (already streamed)" }, { type: "tool_use", id: "toolu_1", name: "Read", input: { file_path: "a.go" } }] } } as unknown as SDKMessage;
  yield { type: "user", parent_tool_use_id: null, message: { role: "user", content: [{ type: "tool_result", tool_use_id: "toolu_1", content: "package main", is_error: false }] } } as unknown as SDKMessage;
  yield result();
}

describe("Claude Code environment", () => {
  test("uses the Claude Code login and keeps ChenWeb secrets out", () => {
    const env = claudeCodeEnv({ PATH: "/bin", HOME: "/Users/me", ANTHROPIC_API_KEY: "k", ANTHROPIC_AUTH_TOKEN: "t", CLAUDE_CODE_GATEWAY_SECRET: "s", PG_PASSWORD: "p", PI_RUN_CAPABILITY_SECRET: "c", OPENAI_API_KEY: "o",
      OPENMETADATA_ADMIN_TOKEN: "m", PROMPT_OPTIMIZER_ENCRYPTION_KEY: "e", TEST_DATABASE_URL: "postgres://u:p@h/db" }, false);
    expect(env).toEqual({ PATH: "/bin", HOME: "/Users/me", CLAUDE_AGENT_SDK_CLIENT_APP: "chenweb-harness-frontend/0.1.0" });
    expect(claudeCodeEnv({ ANTHROPIC_API_KEY: "k" }, true).ANTHROPIC_API_KEY).toBe("k");
  });
});

describe("turns", () => {
  test("runs the full Claude Code harness and streams its events", async () => {
    const { claude, call, events } = gateway(answer);
    const lines = await events(await call("POST", "/v1/turns", { message: "hello" }));
    expect(lines).toEqual([
      { type: "session", sessionId: SESSION, model: "claude-opus-5-5", cwd: "/work", permissionMode: "default" },
      { type: "text", text: "echo: hello" },
      { type: "tool_use", id: "toolu_1", name: "Read", input: { file_path: "a.go" }, parentToolUseId: null },
      { type: "tool_result", toolUseId: "toolu_1", isError: false, text: "package main" },
      { type: "result", status: "completed", sessionId: SESSION, durationMs: 12, numTurns: 1, costUsd: 0.01, usage: { inputTokens: 10, outputTokens: 5, cacheReadTokens: 0, cacheWriteTokens: 0 }, text: "done" },
    ]);
    const options = claude.calls[0]!;
    expect(options.systemPrompt).toEqual({ type: "preset", preset: "claude_code" });
    expect(options.tools).toEqual({ type: "preset", preset: "claude_code" });
    expect(options.settingSources).toEqual(["user", "project", "local"]);
    expect(options.cwd).toBe("/work");
    expect(options.persistSession).toBeUndefined();
  });

  test("a picture goes to Claude Code before the text, in one user message", async () => {
    const { claude, call, events } = gateway(answer);
    const lines = await events(await call("POST", "/v1/turns", { message: "what is wrong here?", image: { mediaType: "image/jpeg", data: "QUJD" } }));
    expect(lines.at(-1).status).toBe("completed");
    expect(claude.contents[0]).toEqual([
      { type: "image", source: { type: "base64", media_type: "image/jpeg", data: "QUJD" } },
      { type: "text", text: "what is wrong here?" },
    ]);
    expect(claude.received).toEqual(["what is wrong here?"]);
  });

  test("a turn without a picture still sends plain text", async () => {
    const { claude, call, events } = gateway(answer);
    await events(await call("POST", "/v1/turns", { message: "hi" }));
    expect(claude.contents[0]).toBe("hi");
  });

  test("pictures of other types, bad data or too large are refused", async () => {
    const { claude, call } = gateway(answer);
    for (const image of [
      { mediaType: "image/gif", data: "QUJD" },
      { mediaType: "image/png", data: "not base64!" },
      { mediaType: "image/png", data: "" },
      { mediaType: "image/png", data: "A".repeat(3 * 1024 * 1024 + 4) },
    ]) {
      const response = await call("POST", "/v1/turns", { message: "x", image });
      expect(response.status).toBe(400);
      expect((await response.json()).error).toContain("invalid image");
    }
    expect(claude.calls).toHaveLength(0);
  });

  test("a second turn goes to the same live session with only the new message", async () => {
    const { claude, call, events } = gateway(answer);
    await events(await call("POST", "/v1/turns", { message: "first" }));
    const lines = await events(await call("POST", "/v1/turns", { sessionId: SESSION, message: "second", permissionMode: "acceptEdits" }));
    expect(lines.at(-1).status).toBe("completed");
    expect(claude.calls).toHaveLength(1);
    expect(claude.received).toEqual(["first", "second"]);
    expect(claude.modes).toEqual(["acceptEdits"]);
  });

  test("a turn can switch the live session to auto mode", async () => {
    const { claude, call, events } = gateway(answer);
    await events(await call("POST", "/v1/turns", { message: "first" }));
    await events(await call("POST", "/v1/turns", { sessionId: SESSION, message: "second", permissionMode: "auto" }));
    expect(claude.modes).toEqual(["auto"]);
  });

  test("resumes a listed session and refuses others", async () => {
    const { claude, call, events } = gateway(answer, { sessions: [SESSION] });
    expect((await call("POST", "/v1/turns", { sessionId: OTHER, message: "hi" })).status).toBe(404);
    await events(await call("POST", "/v1/turns", { sessionId: SESSION, message: "hi" }));
    expect(claude.calls[0]!.resume).toBe(SESSION);
  });

  test("refuses a second turn while one is running, and bypassPermissions", async () => {
    let release!: () => void;
    const held = new Promise<void>((resolve) => { release = resolve; });
    const { call, events } = gateway(async function* () { await held; yield result(); });
    const first = call("POST", "/v1/turns", { message: "slow" });
    const firstResponse = await first;
    await Bun.sleep(5);
    expect((await call("POST", "/v1/turns", { sessionId: SESSION, message: "again" })).status).toBe(409);
    expect((await call("POST", "/v1/turns", { message: "x", permissionMode: "bypassPermissions" })).status).toBe(400);
    release();
    expect((await events(firstResponse)).at(-1).status).toBe("completed");
  });

  test("permission requests wait for the user's decision, including answers", async () => {
    let decided: unknown;
    const { call, events } = gateway(async function* ({ options }) {
      decided = await (options.canUseTool as CanUseTool)("AskUserQuestion", { questions: [{ question: "Which DB?" }] },
        { signal: new AbortController().signal, toolUseID: "toolu_q", title: "Claude has a question" } as Parameters<CanUseTool>[2]);
      yield result();
    });
    const response = await call("POST", "/v1/turns", { message: "set up the db" });
    await Bun.sleep(5);
    expect((await call("POST", `/v1/sessions/${SESSION}/permissions/toolu_q`, { behavior: "allow", updatedInput: { answers: { "Which DB?": "Postgres" } } })).status).toBe(200);
    const lines = await events(response);
    expect(lines[1]).toEqual({ type: "permission_request", requestId: "toolu_q", toolName: "AskUserQuestion", input: { questions: [{ question: "Which DB?" }] }, title: "Claude has a question" });
    expect(decided).toEqual({ behavior: "allow", updatedInput: { answers: { "Which DB?": "Postgres" } } });
  });

  test("interrupt marks the turn interrupted", async () => {
    let release!: () => void;
    const held = new Promise<void>((resolve) => { release = resolve; });
    const { claude, call, events } = gateway(async function* () { yield text("working"); await held; yield result("error_during_execution"); });
    const response = await call("POST", "/v1/turns", { message: "long task" });
    await Bun.sleep(5);
    expect((await call("POST", `/v1/sessions/${SESSION}/interrupt`)).status).toBe(202);
    expect(claude.wasInterrupted()).toBe(true);
    release();
    expect((await events(response)).at(-1).status).toBe("interrupted");
  });

  test("a client that disconnects does not stop the turn; attaching again replays and follows it", async () => {
    let release!: () => void;
    const held = new Promise<void>((resolve) => { release = resolve; });
    const { claude, call, events } = gateway(async function* () { yield text("working"); await held; yield text(" more"); yield result(); });
    const response = await call("POST", "/v1/turns", { message: "long task" });
    await Bun.sleep(5);
    await response.body!.cancel();
    await Bun.sleep(5);
    expect(claude.wasInterrupted()).toBe(false);
    const again = await call("GET", `/v1/sessions/${SESSION}/events?after=0`);
    expect(again.status).toBe(200);
    release();
    const lines = await events(again);
    expect(lines.map((line) => line.type)).toEqual(["text", "text", "result"]);
    expect(lines[0].text).toBe("working");
    expect(lines.at(-1).status).toBe("completed");
  });

  test("attaching to a finished turn replays what is left and ends", async () => {
    const { call, events } = gateway(answer);
    const all = await events(await call("POST", "/v1/turns", { message: "hi" }));
    const rest = await events(await call("GET", `/v1/sessions/${SESSION}/events?after=${all.length - 2}`));
    expect(rest).toEqual(all.slice(-1));
    expect(await events(await call("GET", `/v1/sessions/${SESSION}/events`))).toEqual(all);
  });

  test("attaching needs a session with a turn and a valid event number", async () => {
    const { call, events } = gateway(answer);
    const none = await call("GET", `/v1/sessions/${SESSION}/events`);
    expect(none.status).toBe(404);
    expect((await none.json()).error).toContain("(MID-20261128-07)");
    await events(await call("POST", "/v1/turns", { message: "hi" }));
    const bad = await call("GET", `/v1/sessions/${SESSION}/events?after=soon`);
    expect(bad.status).toBe(400);
    expect((await bad.json()).error).toContain("(MID-20261128-05)");
  });

  test("a turn that nobody follows any more is interrupted after detachMs", async () => {
    let release!: () => void;
    const held = new Promise<void>((resolve) => { release = resolve; });
    const { claude, call } = gateway(async function* () { yield text("working"); await held; yield result("error_during_execution"); }, { detachMs: 20 });
    const response = await call("POST", "/v1/turns", { message: "long task" });
    await Bun.sleep(5);
    await response.body!.cancel();
    expect(claude.wasInterrupted()).toBe(false);
    await Bun.sleep(60);
    expect(claude.wasInterrupted()).toBe(true);
    release();
  });

  test("an idle session closes and is resumed on the next turn", async () => {
    const { claude, call, events } = gateway(answer, { idleMs: 5 });
    await events(await call("POST", "/v1/turns", { message: "first" }));
    await Bun.sleep(20);
    await events(await call("POST", "/v1/turns", { sessionId: SESSION, message: "later" }));
    expect(claude.calls).toHaveLength(2);
    expect(claude.calls[1]!.resume).toBe(SESSION);
  });
});

describe("models", () => {
  test("lists Claude Code's own models and caches them", async () => {
    let asked = 0;
    const list: ModelOption[] = [{ value: "default", resolvedModel: "claude-opus-5-5", displayName: "Default (recommended)", description: "Opus 5.5" }, { value: "sonnet", resolvedModel: "claude-sonnet-5-5", displayName: "Sonnet 5.5", description: "Efficient" }];
    const { call } = gateway(answer, { models: async () => { asked += 1; return list; } });
    expect(await (await call("GET", "/v1/models")).json()).toEqual({ models: list });
    await call("GET", "/v1/models");
    expect(asked).toBe(1);
  });

  test("reports a failed model listing", async () => {
    const { call } = gateway(answer, { models: async () => { throw new Error("no login"); } });
    expect((await call("GET", "/v1/models")).status).toBe(502);
  });

  test("a turn starts on the chosen model and a later turn switches it like /model", async () => {
    const { claude, call, events } = gateway(answer);
    await events(await call("POST", "/v1/turns", { message: "first", model: "sonnet" }));
    expect(claude.calls[0]!.model).toBe("sonnet");
    await events(await call("POST", "/v1/turns", { sessionId: SESSION, message: "same model", model: "sonnet" }));
    expect(claude.models).toEqual([]);
    await events(await call("POST", "/v1/turns", { sessionId: SESSION, message: "switch", model: "claude-opus-4-8" }));
    expect(claude.models).toEqual(["claude-opus-4-8"]);
    expect((await call("POST", "/v1/turns", { message: "x", model: "bad model!" })).status).toBe(400);
  });
});

describe("sessions and history", () => {
  test("requires the gateway secret", async () => {
    const { call } = gateway(answer);
    expect((await call("GET", "/v1/sessions", undefined, "wrong")).status).toBe(401);
  });

  test("lists workspace sessions and returns history without thinking", async () => {
    const { call } = gateway(answer);
    expect(await (await call("GET", "/v1/sessions")).json()).toEqual({ sessions: [{ sessionId: SESSION, title: "Fix the build", firstPrompt: "fix it", lastModified: 1, live: false }] });
    const history = await (await call("GET", `/v1/sessions/${SESSION}/messages`)).json();
    expect(history.messages).toEqual([
      { uuid: "u1", role: "user", parentToolUseId: null, blocks: [{ type: "text", text: "fix it" }] },
      { uuid: "a1", role: "assistant", parentToolUseId: null, blocks: [{ type: "text", text: "Done." }, { type: "tool_use", id: "t1", name: "Bash", input: { command: "make" } }] },
    ]);
    expect((await call("GET", `/v1/sessions/${OTHER}/messages`)).status).toBe(404);
  });
});

describe("settings that would redirect a session", () => {
  test("a turn is refused, naming file and variable, and Claude Code is not started", async () => {
    const configDir = emptyConfigDir();
    writeFileSync(join(configDir, "settings.json"), JSON.stringify({ env: { ANTHROPIC_BASE_URL: "http://stale.invalid", ANTHROPIC_AUTH_TOKEN: "stale-key" } }));
    const { claude, call } = gateway(answer, { configDir });
    const response = await call("POST", "/v1/turns", { message: "hi" });
    expect(response.status).toBe(422);
    const body = JSON.stringify(await response.json());
    expect(body).toContain("settings.json");
    expect(body).toContain("ANTHROPIC_BASE_URL");
    expect(body).not.toContain("stale-key");
    expect(body).not.toContain("stale.invalid");
    expect(claude.calls).toHaveLength(0);
  });
});

// ---- third-party providers -------------------------------------------------

const acme = {
  id: "acme", name: "Acme", enabled: true,
  plans: [
    { id: "payg", label: "Pay as you go", billing: "pay-as-you-go", baseUrl: "https://api.acme.example/anthropic", env: { API_TIMEOUT_MS: "3000000" } },
    { id: "sub", label: "Subscription", billing: "subscription", baseUrl: "https://code.acme.example/anthropic" },
  ],
  models: [{ alias: "fast", displayName: "Acme Fast", modelId: "acme-fast-1" }, { alias: "big", displayName: "Acme Big", modelId: "acme-big-2" }],
};
const bolt = { id: "bolt", name: "Bolt", enabled: true, plans: [{ id: "payg", label: "Pay as you go", billing: "pay-as-you-go", baseUrl: "https://api.bolt.example/anthropic" }], models: [{ alias: "one", displayName: "Bolt One", modelId: "bolt-1" }] };

function support(table: unknown[] = [acme, bolt], keys: Record<string, string> = { PROVIDER_ACME_PAYG_KEY: "acme-payg-secret", PROVIDER_BOLT_PAYG_KEY: "bolt-secret" }): ProviderSupport & { dir: string } {
  const dir = mkdtempSync(join(tmpdir(), "gw-state-"));
  const store = new ProviderStore(join(dir, "providers.json"));
  if (table.length) store.replace({ providers: table });
  const keyFile = new KeyFile(join(dir, "keys.env"));
  for (const [name, value] of Object.entries(keys)) keyFile.set(name, value);
  return { dir, store, keys: keyFile, bindings: new Bindings(join(dir, "bindings.json")), settingsDir: join(dir, "sessions") };
}

describe("provider routes", () => {
  test("a table and keys can be set; keys are never returned", async () => {
    const providers = support([], {});
    const { call } = gateway(answer, { providers });
    expect(await (await call("GET", "/v1/providers")).json()).toEqual({ providers: [], api: "anthropic-messages", checkAvailable: true });
    expect((await call("PUT", "/v1/providers", { providers: [{ ...acme, enabled: false }] })).status).toBe(200);
    const put = await call("PUT", "/v1/providers/acme/plans/payg/key", { key: "super-secret-key" });
    expect(await put.json()).toMatchObject({ keySet: true });
    const view = JSON.stringify(await (await call("GET", "/v1/providers")).json());
    expect(view).not.toContain("super-secret-key");
    expect(view).toContain('"keySet":true');
    expect(view).toContain('"active":true');
    expect(statSync(providers.keys.path).mode & 0o777).toBe(0o600);
    expect(await (await call("DELETE", "/v1/providers/acme/plans/payg/key")).json()).toEqual({ keySet: false });
    expect(providers.keys.has("PROVIDER_ACME_PAYG_KEY")).toBe(false);
  });

  test("an invalid table names the entry and keeps the previous one", async () => {
    const providers = support();
    const { call } = gateway(answer, { providers });
    const bad = await call("PUT", "/v1/providers", { providers: [{ ...acme, plans: [{ id: "p", label: "P", billing: "pay-as-you-go", baseUrl: "http://insecure.example" }] }] });
    expect(bad.status).toBe(400);
    expect(await bad.json()).toMatchObject({ entry: "provider acme plan p" });
    expect(((await (await call("GET", "/v1/providers")).json()) as { providers: unknown[] }).providers).toHaveLength(2);
  });

  test("a key for an unknown plan, or a bad key, is refused without echoing the key", async () => {
    const { call } = gateway(answer, { providers: support() });
    expect((await call("PUT", "/v1/providers/acme/plans/nope/key", { key: "k" })).status).toBe(404);
    const response = await call("PUT", "/v1/providers/acme/plans/payg/key", { key: "two words" });
    expect(response.status).toBe(400);
    expect(await response.text()).not.toContain("two words");
  });

  test("routes need the gateway secret and exist only when providers are configured", async () => {
    const { call } = gateway(answer, { providers: support() });
    expect((await call("GET", "/v1/providers", undefined, "wrong")).status).toBe(401);
    expect((await gateway(answer).call("GET", "/v1/providers")).status).toBe(404);
  });
});

describe("provider sessions", () => {
  const turn = (call: ReturnType<typeof gateway>["call"], body: Record<string, unknown>) => call("POST", "/v1/turns", { message: "hi", ...body });

  test("an Anthropic turn has no provider variable even when providers are configured", async () => {
    const { claude, call } = gateway(answer, { providers: support() });
    expect((await turn(call, { model: "claude-opus-5-5" })).status).toBe(200);
    const options = claude.calls[0]!;
    expect(options.settings).toBeUndefined();
    expect(options.model).toBe("claude-opus-5-5");
    expect(options.env).toEqual({ PATH: "/bin", CLAUDE_CONFIG_DIR: options.env!.CLAUDE_CONFIG_DIR });
  });

  test("a provider turn starts Claude Code on that provider; the key is only in an owner-only settings file", async () => {
    const providers = support();
    const { claude, call, events } = gateway(answer, { providers });
    const response = await turn(call, { model: "acme:fast" });
    const stream = await events(response);
    expect(stream[0]).toMatchObject({ type: "session", model: "acme:fast", provider: "acme" });
    const options = claude.calls[0]!;
    expect(options.model).toBeUndefined();
    // The page-action tool server object is cyclic and holds no key; leave it out.
    expect(JSON.stringify({ ...options, mcpServers: undefined })).not.toContain("acme-payg-secret");
    expect(claude.settings[0]!.env).toEqual({
      API_TIMEOUT_MS: "3000000", ANTHROPIC_BASE_URL: "https://api.acme.example/anthropic", ANTHROPIC_AUTH_TOKEN: "acme-payg-secret", ANTHROPIC_MODEL: "acme-fast-1",
      ANTHROPIC_DEFAULT_OPUS_MODEL: "acme-fast-1", ANTHROPIC_DEFAULT_SONNET_MODEL: "acme-fast-1", ANTHROPIC_DEFAULT_HAIKU_MODEL: "acme-fast-1", CLAUDE_CODE_SUBAGENT_MODEL: "acme-fast-1",
    });
    const file = options.settings as string;
    expect(statSync(file).mode & 0o777).toBe(0o600);
  });

  test("a subscription key takes the subscription plan", async () => {
    const providers = support([acme], { PROVIDER_ACME_PAYG_KEY: "payg", PROVIDER_ACME_SUB_KEY: "sub-secret" });
    const { claude, call } = gateway(answer, { providers });
    await turn(call, { model: "acme:fast" });
    expect(claude.settings[0]!.env).toMatchObject({ ANTHROPIC_BASE_URL: "https://code.acme.example/anthropic", ANTHROPIC_AUTH_TOKEN: "sub-secret" });
  });

  test("the settings file is removed when the session closes", async () => {
    const { claude, call, events } = gateway(answer, { providers: support(), idleMs: 20 });
    await events(await turn(call, { model: "acme:fast" }));
    const file = claude.calls[0]!.settings as string;
    expect(existsSync(file)).toBe(true);
    await new Promise((resolve) => setTimeout(resolve, 120));
    expect(existsSync(file)).toBe(false);
  });

  test("an Anthropic session and a provider session stay separate", async () => {
    const providers = support();
    const { claude, call, events } = gateway(answer, { providers });
    await events(await turn(call, { model: "claude-opus-5-5" }));
    await events(await turn(call, { model: "bolt:one" }));
    expect(claude.calls[0]!.settings).toBeUndefined();
    expect(claude.settings).toHaveLength(1);
    expect(JSON.stringify(claude.settings[0])).toContain("bolt-secret");
    expect(JSON.stringify(claude.settings[0])).not.toContain("acme-payg-secret");
  });

  test("unknown provider, no key and a model outside the plan are refused before Claude Code starts", async () => {
    const limited = { ...acme, plans: [{ ...acme.plans[0]!, models: ["fast"] }] };
    const { claude, call } = gateway(answer, { providers: support([limited, bolt], { PROVIDER_ACME_PAYG_KEY: "k" }) });
    for (const [model, text] of [["nobody:x", /Unknown provider/], ["bolt:one", /no key/], ["acme:big", /does not cover/]] as const) {
      const response = await turn(call, { model });
      expect(response.status).toBe(422);
      expect(JSON.stringify(await response.json())).toMatch(text);
    }
    expect(claude.calls).toHaveLength(0);
    expect((await gateway(answer).call("POST", "/v1/turns", { message: "hi", model: "acme:fast" })).status).toBe(422);
  });

  test("a stale user settings block does not stop a provider session but stops an Anthropic one", async () => {
    const configDir = emptyConfigDir();
    writeFileSync(join(configDir, "settings.json"), JSON.stringify({ env: { ANTHROPIC_BASE_URL: "http://stale.invalid" } }));
    const { claude, call } = gateway(answer, { providers: support(), configDir });
    expect((await turn(call, { model: "acme:fast" })).status).toBe(200);
    expect(claude.calls).toHaveLength(1);
    expect((await turn(call, { model: "claude-opus-5-5" })).status).toBe(422);
    expect(claude.calls).toHaveLength(1);
  });
});

describe("session binding", () => {
  const turn = (call: ReturnType<typeof gateway>["call"], body: Record<string, unknown>) => call("POST", "/v1/turns", { message: "again", ...body });

  test("a model change inside the provider works; another provider's model is refused and nothing is sent", async () => {
    const { claude, call, events } = gateway(answer, { providers: support() });
    await events(await turn(call, { model: "acme:fast" }));
    const sent = claude.received.length;
    await events(await turn(call, { sessionId: SESSION, model: "acme:big" }));
    expect(claude.models).toEqual(["acme-big-2"]);
    for (const model of ["claude-opus-5-5", "bolt:one"]) {
      const refused = await turn(call, { sessionId: SESSION, model });
      expect(refused.status).toBe(409);
      expect(JSON.stringify(await refused.json())).toContain("Start a new session");
    }
    expect(claude.received.length).toBe(sent + 1);
    expect(claude.models).toEqual(["acme-big-2"]);
  });

  test("an Anthropic session refuses a provider model", async () => {
    const { call, events } = gateway(answer, { providers: support() });
    await events(await turn(call, { model: "claude-opus-5-5" }));
    expect((await turn(call, { sessionId: SESSION, model: "acme:fast" })).status).toBe(409);
  });

  test("after a restart the session resumes on its provider, with its last model", async () => {
    const providers = support();
    const first = gateway(answer, { providers });
    await first.events(await turn(first.call, { model: "acme:big" }));
    const second = gateway(answer, { providers: { ...providers, bindings: new Bindings(join(providers.dir, "bindings.json")) } });
    await second.events(await turn(second.call, { sessionId: SESSION }));
    expect(second.claude.calls[0]!.resume).toBe(SESSION);
    expect(second.claude.settings[0]!.env).toMatchObject({ ANTHROPIC_BASE_URL: "https://api.acme.example/anthropic", ANTHROPIC_MODEL: "acme-big-2" });
    expect((await turn(second.call, { sessionId: SESSION, model: "claude-opus-5-5" })).status).toBe(409);
  });

  test("a session with no binding resumes as Anthropic", async () => {
    const { claude, call, events } = gateway(answer, { providers: support() });
    await events(await turn(call, { sessionId: SESSION }));
    expect(claude.calls[0]!.settings).toBeUndefined();
  });
});

describe("combined model list", () => {
  const list: ModelOption[] = [{ value: "default", displayName: "Default", description: "" }];

  test("Anthropic models first, then provider models with provider and plan; providers without a key are left out", async () => {
    const { call } = gateway(answer, { models: async () => list, providers: support([acme, bolt], { PROVIDER_ACME_PAYG_KEY: "k" }) });
    const body = (await (await call("GET", "/v1/models")).json()) as { models: ModelOption[]; anthropic: string };
    expect(body.anthropic).toBe("ok");
    expect(body.models.map((m) => m.value)).toEqual(["default", "acme:fast", "acme:big"]);
    expect(body.models[1]).toMatchObject({ provider: "acme", plan: "Pay as you go", displayName: "Acme Fast" });
  });

  test("a disabled provider is not offered, and a failed Anthropic listing does not hide provider models", async () => {
    const { call } = gateway(answer, { models: async () => { throw new Error("no login"); }, providers: support([acme, { ...bolt, enabled: false }]) });
    const response = await call("GET", "/v1/models");
    expect(response.status).toBe(200);
    const body = (await response.json()) as { models: ModelOption[]; anthropic: string };
    expect(body.anthropic).toBe("unavailable");
    expect(body.models.map((m) => m.value)).toEqual(["acme:fast", "acme:big"]);
  });
});

describe("provider failures", () => {
  test("events name the provider and never carry its key; a rejected key is said so", async () => {
    async function* failing() {
      yield text("the key is acme-payg-secret, honest");
      yield { type: "result", subtype: "error_during_execution", is_error: true, result: "API Error: 401 invalid x-api-key acme-payg-secret", session_id: SESSION, duration_ms: 1, num_turns: 1, total_cost_usd: 0, usage: {} } as unknown as SDKMessage;
    }
    const { call, events } = gateway(failing, { providers: support() });
    const stream = await events(await call("POST", "/v1/turns", { message: "hi", model: "acme:fast" }));
    expect(JSON.stringify(stream)).not.toContain("acme-payg-secret");
    const error = stream.find((e) => e.type === "error");
    expect(error).toMatchObject({ provider: "acme" });
    expect(error.message).toContain("Acme");
    expect(error.message).toContain("rejected the key");
  });
});

describe("session folders", () => {
  test("each folder has its own sessions and the guidance is appended to the system prompt", async () => {
    const claude = fakeClaude(answer);
    const workspace = mkdtempSync(join(tmpdir(), "gw-ws-"));
    const listed: string[] = [];
    const sessions: SessionStoreApi = {
      ...store(),
      listSessions: (async (opts: { dir: string }) => { listed.push(opts.dir); return []; }) as unknown as SessionStoreApi["listSessions"],
    };
    const handler = createFolderGateway({ secret: SECRET, sessions, environment: { query: claude.query, cwd: "/work", env: { PATH: "/bin", CLAUDE_CONFIG_DIR: emptyConfigDir() }, idleMs: 60_000 } });
    const call = (method: string, path: string, body?: unknown) =>
      handler(new Request(`http://gateway.test${path}`, { method, headers: { authorization: `Bearer ${SECRET}` }, body: body === undefined ? undefined : JSON.stringify(body) }));
    const turn = await call("POST", "/v1/turns", { message: "hi", cwd: workspace, instructions: "SemOS guidance" });
    expect(turn.status).toBe(200);
    await turn.text();
    expect(claude.calls[0]!.cwd).toBe(workspace);
    expect(claude.calls[0]!.systemPrompt).toEqual({ type: "preset", preset: "claude_code", append: "SemOS guidance" });
    await call("GET", `/v1/sessions?cwd=${encodeURIComponent(workspace)}`);
    await call("GET", "/v1/sessions");
    expect(listed).toEqual([workspace, "/work"]);
    const bad = await call("GET", "/v1/sessions?cwd=relative/path");
    expect(bad.status).toBe(400);
    expect((await bad.json()).error).toContain("(MID-20261130-");
    const missing = await call("POST", "/v1/turns", { message: "hi", cwd: join(workspace, "nope") });
    expect(missing.status).toBe(400);
    const anonymous = await handler(new Request(`http://gateway.test/v1/sessions?cwd=${encodeURIComponent(workspace)}`));
    expect(anonymous.status).toBe(401);
  });

  test("a turn without guidance keeps Claude Code's own prompt", async () => {
    const { claude, call } = gateway(answer);
    await (await call("POST", "/v1/turns", { message: "hi" })).text();
    expect(claude.calls[0]!.systemPrompt).toEqual({ type: "preset", preset: "claude_code" });
  });
});


// Page actions (openspec send-page-and-page-actions).
type ToolCall = (args: Record<string, unknown>, extra: unknown) => Promise<{ content: { type: string; text: string }[]; isError?: boolean }>;
const pageTool = (options: Options, name: string) =>
  ((options.mcpServers as unknown as Record<string, { instance: { _registeredTools: Record<string, { handler: ToolCall }> } }>)["chenweb-page"]!.instance._registeredTools[name]!.handler);

/** Calls a page tool during the turn and reports what it returned. */
const callsPageTool = (name: string, args: Record<string, unknown>): Step => async function* ({ options }) {
  const answer = await pageTool(options, name)(args, {});
  yield text(`${answer.isError ? "failed" : "ok"}: ${answer.content[0]!.text}`);
  yield result();
};

/** Reads a turn's NDJSON stream line by line, calling onEvent for each event. */
async function readEvents(response: Response, onEvent: (event: Record<string, unknown>) => Promise<void> | void) {
  const reader = response.body!.pipeThrough(new TextDecoderStream()).getReader();
  const all: Record<string, unknown>[] = [];
  let buffer = "";
  while (true) {
    const { done, value } = await reader.read();
    if (done) break;
    buffer += value;
    let at: number;
    while ((at = buffer.indexOf("\n")) >= 0) {
      const event = JSON.parse(buffer.slice(0, at)); buffer = buffer.slice(at + 1);
      all.push(event); await onEvent(event);
    }
  }
  return all;
}

describe("page actions", () => {
  test("the tool texts come from the prompt file, which has every section", async () => {
    const { PAGE_ACTION_PROMPT_FILE, PAGE_ACTION_TOOLS, pageActionTexts } = await import("./page-actions.ts");
    const texts = pageActionTexts(await Bun.file(PAGE_ACTION_PROMPT_FILE).text());
    for (const name of ["instructions", ...PAGE_ACTION_TOOLS] as const) expect(texts[name].length).toBeGreaterThan(40);
    expect(texts.open_agent_doc).toContain("do not search for or read");
    expect(() => pageActionTexts("## instructions\nx\n## open_page\ny")).toThrow("open_agent_doc, highlight, reload_page");
  });

  test("each session gets the page tools, allowed without asking, next to Claude Code's own", async () => {
    const { claude, call, events } = gateway(answer);
    await events(await call("POST", "/v1/turns", { message: "hi" }));
    const options = claude.calls[0]!;
    expect(Object.keys(options.mcpServers ?? {})).toEqual(["chenweb-page"]);
    expect(options.allowedTools).toBeUndefined();
    const canUseTool = options.canUseTool as CanUseTool;
    for (const name of ["mcp__chenweb-page__open_agent_doc", "mcp__chenweb-page__open_page", "mcp__chenweb-page__highlight", "mcp__chenweb-page__reload_page", "mcp__chenweb-page__run_app_action"]) {
      const decision = await canUseTool(name, { a: 1 }, { signal: new AbortController().signal, toolUseID: `t-${name}`, requestId: `r-${name}` });
      expect(decision).toEqual({ behavior: "allow", updatedInput: { a: 1 } });
    }
    expect(options.tools).toEqual({ type: "preset", preset: "claude_code" });
    expect(options.settingSources).toEqual(["user", "project", "local"]);
  });

  test("a tool call becomes a page_action event and returns the page's answer", async () => {
    const { call } = gateway(callsPageTool("open_agent_doc", { document_id: "20261125-01-devdoc" }));
    const seen = await readEvents(await call("POST", "/v1/turns", { message: "open the agent doc 20261125-01-devdoc" }), async (event) => {
      if (event.type !== "page_action") return;
      expect(event).toMatchObject({ action: "open_agent_doc", args: { document_id: "20261125-01-devdoc" } });
      const answered = await call("POST", `/v1/sessions/${SESSION}/page-actions/${event.requestId}`, { ok: true, message: "Opened agent doc 20261125-01-devdoc" });
      expect(answered.status).toBe(200);
    });
    expect(seen.find((e) => e.type === "text")).toEqual({ type: "text", text: "ok: Opened agent doc 20261125-01-devdoc" });
  });

  test("a failed action is returned to Claude Code as an error", async () => {
    const { call } = gateway(callsPageTool("open_page", { path: "https://example.com" }));
    const seen = await readEvents(await call("POST", "/v1/turns", { message: "go" }), async (event) => {
      if (event.type === "page_action") await call("POST", `/v1/sessions/${SESSION}/page-actions/${event.requestId}`, { ok: false, message: "Only ChenWeb paths can be opened" });
    });
    expect(seen.find((e) => e.type === "text")).toEqual({ type: "text", text: "failed: Only ChenWeb paths can be opened" });
  });

  test("a page that does not answer times out", async () => {
    const { call } = gateway(callsPageTool("reload_page", {}), { pageActionTimeoutMs: 30 });
    const seen = await readEvents(await call("POST", "/v1/turns", { message: "reload" }), () => {});
    expect(String(seen.find((e) => e.type === "text")?.text)).toStartWith("failed: The page did not answer");
  });

  test("answers to unknown requests and malformed answers are refused", async () => {
    const { call, events } = gateway(answer);
    await events(await call("POST", "/v1/turns", { message: "hi" }));
    expect((await call("POST", `/v1/sessions/${SESSION}/page-actions/nope`, { ok: true, message: "x" })).status).toBe(404);
    expect((await call("POST", `/v1/sessions/${SESSION}/page-actions/nope`, { ok: "yes" })).status).toBe(400);
  });

  test("outside a turn there is no page to ask", async () => {
    let tools: Options | undefined;
    const { call, events } = gateway(async function* ({ options }) { tools = options; yield result(); });
    await events(await call("POST", "/v1/turns", { message: "hi" }));
    const answer = await pageTool(tools!, "highlight")({ component_id: "p-1-2" }, {});
    expect(answer.isError).toBe(true);
    expect(answer.content[0]!.text).toContain("No ChenWeb page is attached");
  });
});

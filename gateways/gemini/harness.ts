import { createHash } from "node:crypto";
import { existsSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { Readable } from "node:stream";
import { TurnRelay } from "../common/turnrelay.ts";
import { PAGE_ACTION_SERVER, PageActionBroker, type PageActionAnswer } from "../common/page-actions.ts";
import { startPageActionMcpServer, type PageActionMcpEndpoint } from "../common/page-actions-mcp.ts";
import { apiModels } from "./models.ts";

const isSessionId = (id: string) => /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i.test(id);
const MAX_IMAGE_BASE64 = 3 * 1024 * 1024;
const BASE64 = /^[A-Za-z0-9+/]+={0,2}$/;
export class BadRequestError extends Error {}
export interface TurnImage { mediaType: "image/jpeg" | "image/png"; data: string }
type HistoryBlock = { type: "text"; text: string } | { type: "image" };
type HistoryMessage = { uuid: string; role: "user" | "assistant"; parentToolUseId: null; blocks: HistoryBlock[] };
type Turn = { sessionId?: string; message: string; model: string; instructions?: string; image?: TurnImage; permissionMode?: string };
function validateImage(value: unknown): TurnImage | undefined {
  if (value === undefined) return undefined;
  const image = value as Partial<TurnImage>;
  if (!image || typeof image !== "object" || (image.mediaType !== "image/jpeg" && image.mediaType !== "image/png")) {
    throw new BadRequestError("invalid image: only image/jpeg and image/png");
  }
  if (typeof image.data !== "string" || !image.data || image.data.length > MAX_IMAGE_BASE64 || !BASE64.test(image.data)) {
    throw new BadRequestError("invalid image: data must be base64, at most 3 MB");
  }
  return { mediaType: image.mediaType, data: image.data };
}
function validateTurnRequest(value: unknown): Turn {
  const t = value as Turn;
  if (!t || typeof t.message !== "string" || !t.message.trim() || t.message.length > 100000 ||
      typeof t.model !== "string" || (t.permissionMode && t.permissionMode !== "default") ||
      (t.sessionId !== undefined && (typeof t.sessionId !== "string" || !isSessionId(t.sessionId))) ||
      (t.instructions !== undefined && (typeof t.instructions !== "string" || t.instructions.length > 64000))) {
    throw new BadRequestError("invalid turn request");
  }
  return { ...t, image: validateImage(t.image) };
}

const json = Response.json.bind(Response);
const digest = (s: string) => createHash("sha256").update(s).digest("hex");
type Session = { sessionId: string; conversation?: string; title: string; lastModified: number; messages: HistoryMessage[] };

// Keep Google credentials in the individual CLI home, away from the OS user's
// shared keyring, Cloud credentials and the gateway's API keys.
export class GeminiHarness {
  private pending?: Bun.Subprocess<"pipe", "pipe", "pipe">;
  private env: Record<string, string | undefined>;
  private relay = new TurnRelay();
  private running = new Map<string, AbortController>();
  private pageActions = new Map<string, PageActionBroker>();

  answerPageAction(sessionId: string, requestId: string, answer: PageActionAnswer): boolean {
    return this.pageActions.get(sessionId)?.answer(requestId, answer) ?? false;
  }

  constructor(private bin: string, private home: string, private subscription: boolean, private fetchModels: (url: URL, init: RequestInit) => Promise<Response> = fetch) {
    mkdirSync(home, { recursive: true, mode: 0o700 });
    this.env = { PATH: process.env.PATH, HOME: home, AGY_CLI_FORCE_FILE_TOKEN_STORAGE: "true", AGY_CLI_DISABLE_AUTO_UPDATE: "true", NO_COLOR: "1" };
  }

  private async command(...args: string[]) {
    const proc = Bun.spawn([this.bin, ...args], { cwd: this.home, env: this.env, stdin: "ignore", stdout: "pipe", stderr: "ignore", timeout: 20000 });
    const output = await new Response(proc.stdout).text();
    return (await proc.exited) === 0 ? output : undefined;
  }

  async login(path: string, code?: string) {
    if (path === "/v1/login/start") {
      this.pending?.kill();
      const proc = Bun.spawn([this.bin, "login", "--no-browser"], { cwd: this.home, env: this.env, stdin: "pipe", stdout: "pipe", stderr: "pipe", timeout: 600000 });
      this.pending = proc;
      const timer = setTimeout(() => proc.kill(), 20000);
      void proc.exited.then(() => { clearTimeout(timer); if (this.pending === proc) this.pending = undefined; });
      // Keep draining both pipes after the URL arrives. Returning early from
      // a stream iterator closes the pipe before agy prints its final status.
      const address = (stream: ReadableStream<Uint8Array>) => new Promise<string>((resolve, reject) => {
        let text = "";
        let found = false;
        void stream.pipeTo(new WritableStream<Uint8Array>({
          write(part) {
            if (found) return;
            text += Buffer.from(part).toString();
            const url = text.match(/https:\/\/accounts\.google\.com\/[^\s]+(?=\s)/)?.[0];
            if (url) {
              found = true;
              text = "";
              resolve(url);
            }
          }
        })).then(() => reject(new Error()), reject);
      });
      const verificationUrl = await Promise.any([address(proc.stdout), address(proc.stderr)]);
      clearTimeout(timer);
      return json({ verificationUrl, needsCode: true, userCode: "" });
    }
    if (path === "/v1/login/code") {
      const proc = this.pending;
      if (!proc || !code || /[\r\n]/.test(code)) throw new Error();
      proc.stdin.write(code.trim() + "\n");
      proc.stdin.end();
      if (await proc.exited !== 0) throw new Error();
    }
    const status = await this.command("login", "--status");
    if (path === "/v1/login/code" && status === undefined) throw new Error();
    return json({ signedIn: status !== undefined, pending: !!this.pending, email: status?.match(/[\w.+-]+@[\w.-]+/)?.[0], plan: "Google" });
  }

  private async models(key?: string) {
    if (!this.subscription) {
      if (!key) throw new Error();
      return apiModels(key, this.fetchModels);
    }
    if (await this.command("login", "--status") === undefined) return [];
    const list = await this.command("models");
    if (!list) return [];
    const names = new Set<string>();
    for (const line of list.split("\n")) {
      const name = line.match(/\bgemini-[a-z0-9._-]+/i)?.[0] ?? line.match(/\bGemini [\w. -]+(?:\([\w -]+\))?/i)?.[0]?.trim();
      if (name) names.add(name);
    }
    return [...names].map(displayName => ({ value: "agy:" + digest(displayName).slice(0, 24), displayName, description: "Google Antigravity" }));
  }

  async route(cwd: string, url: URL, body: unknown, key?: string): Promise<Response> {
    const path = url.pathname;
    const folder = join(this.home, "chat", digest(cwd));
    mkdirSync(folder, { recursive: true, mode: 0o700 });
    const file = (id: string) => join(folder, id + ".json");
    const read = (id: string): Session => JSON.parse(readFileSync(file(id), "utf8"));
    if (path === "/v1/models") return json({ models: await this.models(key) });
    if (path === "/v1/sessions") {
      const sessions = readdirSync(folder).filter(f => f.endsWith(".json")).map(f => read(f.slice(0,-5)))
        .map(({ sessionId, title, lastModified }) => ({ sessionId, title, lastModified, live: this.running.has(sessionId) }))
        .sort((a,b) => b.lastModified - a.lastModified);
      const offset = Number(url.searchParams.get("offset"));
      return json({ sessions: sessions.slice(offset, offset + Number(url.searchParams.get("limit") || 50)) });
    }
    const id = path.split("/")[3];
    if (id && isSessionId(id) && existsSync(file(id))) {
      if (path.endsWith("/messages")) return json({ sessionId: id, messages: read(id).messages });
      if (path.endsWith("/events")) return this.relay.attach(id, Number(url.searchParams.get("after") ?? -1)) ?? new Response(null, { status: 404 });
      if (path.endsWith("/interrupt")) {
        this.running.get(id)?.abort();
        return json({ status: "interrupt_requested" });
      }
    }
    if (path !== "/v1/turns") return new Response(null, { status: 404 });
    const turn = validateTurnRequest(body);
    const model = (await this.models(key)).find(m => m.value === turn.model);
    if (!model) return json({ error: "Select an available Gemini model for this account (MID-20261217-27)" }, { status: 409 });
    if (turn.sessionId && !existsSync(file(turn.sessionId))) return json({ error: "Start a new Gemini session for this account (MID-20261217-28)" }, { status: 409 });
    const session: Session = turn.sessionId ? read(turn.sessionId) : { sessionId: crypto.randomUUID(), title: turn.message.slice(0, 60), lastModified: Date.now(), messages: [] };
    const sid = session.sessionId;
    if (this.running.has(sid)) return new Response(null, { status: 409 });
    const stop = new AbortController();
    this.running.set(sid, stop);
    return this.relay.start(sid, async (emit, detached) => {
      const signal = AbortSignal.any([stop.signal, detached]);
      const started = Date.now();
      let imagePath: string | undefined;
      let mcpSettingsPath: string | undefined;
      let mcp: PageActionMcpEndpoint | undefined;
      const broker = new PageActionBroker();
      this.pageActions.set(sid, broker);
      const append = (role: HistoryMessage["role"], text: string, hasImage = false) => {
        const blocks: HistoryBlock[] = hasImage ? [{ type: "image" }, { type: "text", text }] : [{ type: "text", text }];
        session.messages.push({ uuid: crypto.randomUUID(), role, parentToolUseId: null, blocks });
        session.lastModified = Date.now();
        writeFileSync(file(sid), JSON.stringify(session), { mode: 0o600 });
      };
      try {
        mcp = startPageActionMcpServer((action, args) => broker.request(emit, action, args));
        if (this.subscription) {
          const configDir = join(this.home, ".gemini", "config");
          mkdirSync(configDir, { recursive: true, mode: 0o700 });
          const configPath = join(configDir, "mcp_config.json");
          let existing: { mcpServers?: Record<string, unknown> } = {};
          try {
            if (existsSync(configPath)) existing = JSON.parse(readFileSync(configPath, "utf8")) as { mcpServers?: Record<string, unknown> };
          } catch {
            existing = {};
          }
          const next = {
            ...existing,
            mcpServers: {
              ...(existing.mcpServers ?? {}),
              [PAGE_ACTION_SERVER]: { disabled: false, headers: mcp.headers, serverUrl: mcp.url },
            },
          };
          writeFileSync(configPath, JSON.stringify(next, null, 2), { mode: 0o600 });
        } else {
          const geminiDir = join(this.home, ".gemini");
          mkdirSync(geminiDir, { recursive: true, mode: 0o700 });
          mcpSettingsPath = join(geminiDir, `mcp-${sid}.json`);
          writeFileSync(
            mcpSettingsPath,
            JSON.stringify({ mcpServers: { [PAGE_ACTION_SERVER]: { httpUrl: mcp.url, headers: mcp.headers, trust: true } } }),
            { mode: 0o600 },
          );
        }
        if (turn.image) {
          const imagesDir = join(this.home, "images");
          mkdirSync(imagesDir, { recursive: true, mode: 0o700 });
          const ext = turn.image.mediaType === "image/png" ? "png" : "jpg";
          imagePath = join(imagesDir, `${sid}-${Date.now()}.${ext}`);
          writeFileSync(imagePath, Buffer.from(turn.image.data, "base64"), { mode: 0o600 });
        }
        append("user", turn.message, Boolean(imagePath));
        emit({ type: "session", sessionId: sid, model: model.value, provider: this.subscription ? "agy" : "google", cwd, permissionMode: "default" });
        const imageNote = imagePath
          ? (this.subscription
            ? `Attached screenshot file: ${imagePath}\nInspect this image file with your file-viewing tool to see the page.`
            : `@${imagePath}`)
          : undefined;
        const content = [turn.instructions, turn.message, imageNote].filter(Boolean).join("\n\n");
        const args = this.subscription
          ? ["--input-format", "stream-json", "--output-format", "stream-json", "--disable-slash-commands",
              "--dangerously-skip-permissions", "--model", model.displayName,
              ...(session.conversation ? ["--conversation", session.conversation] : [])]
          : ["--output-format", "stream-json", "--model", model.value.slice("google:".length),
              ...(session.conversation ? ["--resume", session.conversation] : [])];
        const env = this.subscription
          ? this.env
          : { HOME: this.home, PATH: process.env.PATH, GEMINI_API_KEY: key, NO_COLOR: "1", GEMINI_CLI_SYSTEM_SETTINGS_PATH: mcpSettingsPath };
        const proc = Bun.spawn([this.bin, ...args], { cwd, env, signal, stdin: "pipe", stdout: "pipe", stderr: "ignore" });
        proc.stdin.write((this.subscription ? JSON.stringify({ event: "user", message: { content } }) : content) + "\n");
        proc.stdin.end();
        let text = "";
        let conversation: string | undefined;
        let streamed = false;
        let result;
        for await (const line of createInterface({ input: Readable.from(proc.stdout) })) {
          if (!line.trim()) continue;
          const event = JSON.parse(line);
          if (!this.subscription) {
            if (event.type === "init") conversation = event.session_id;
            if (event.type === "message" && event.role === "assistant") {
              text += event.content;
              streamed = true;
              emit({ type: "text", text: event.content });
            }
            if (event.type === "tool_use") emit({ type: "tool_use", id: event.tool_id, name: event.tool_name, input: event.parameters, parentToolUseId: null });
            if (event.type === "tool_result") emit({ type: "tool_result", toolUseId: event.tool_id, isError: event.status === "error", text: event.output ?? "" });
            if (event.type === "result" && event.status === "success") {
              result = { status: "SUCCESS", conversation_id: conversation, response: text, usage: event.stats, num_turns: 1 };
            }
            continue;
          }
          const step = event.step_update;
          if (step?.step_type === "agent_response" && step.text_delta) {
            streamed = true;
            emit({ type: "text", text: step.text_delta });
          }
          if (event.event === "result") result = event.result;
        }
        if (await proc.exited !== 0 || result?.status !== "SUCCESS" || !result.conversation_id) throw new Error();
        session.conversation = result.conversation_id;
        append("assistant", result.response);
        if (!streamed) emit({ type: "text", text: result.response });
        const u = result.usage ?? {};
        emit({ type: "result", sessionId: sid, status: "completed", durationMs: Date.now() - started, numTurns: result.num_turns, costUsd: 0,
          usage: { inputTokens: u.input_tokens ?? 0, outputTokens: u.output_tokens ?? 0, cacheReadTokens: u.cache_read_tokens ?? 0, cacheWriteTokens: 0 } });
      } catch {
        if (signal.aborted) emit({ type: "result", sessionId: sid, status: "interrupted", durationMs: Date.now() - started, numTurns: 0, costUsd: 0, usage: {} });
        else if (!this.subscription) emit({ type: "error", message: "Gemini CLI failed. Check the API key, model access and quota (MID-20261217-92)" });
        else emit({ type: "error", message: "Gemini could not finish. Check Google sign-in and quota. No API key was used (MID-20261217-93)" });
      } finally {
        broker.failAll("The turn ended. (MID-20261217-70)");
        this.pageActions.delete(sid);
        mcp?.close();
        if (mcpSettingsPath) rmSync(mcpSettingsPath, { force: true });
        if (imagePath) rmSync(imagePath, { force: true });
        this.running.delete(sid);
      }
    });
  }
}

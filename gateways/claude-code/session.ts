import type { CanUseTool, PermissionResult, Query, SDKMessage, SDKUserMessage, SpawnOptions, SpawnedProcess, query } from "@anthropic-ai/claude-agent-sdk";
import { limitMessage } from "../common/accounts.ts";
import { toBlocks, type Decision, type FrontendPermissionMode, type HarnessEvent, type TurnImage } from "./protocol.ts";
import { PAGE_ACTION_SERVER, PAGE_ACTION_TIMEOUT_MS, PAGE_ACTION_TOOL_NAMES, pageActionServer, type PageActionAnswer } from "./page-actions.ts";

export type QueryFn = typeof query;
export type Emit = (event: HarnessEvent) => void;

/** Who serves a session when it is not Anthropic. */
export interface SessionProvider {
  id: string;
  name: string;
  /** The picker value, `<provider>:<alias>`. */
  value: string;
  /** The provider's own ID for the model, what Claude Code sends upstream. */
  modelId: string;
  /** The key, kept only to scrub it from anything relayed. */
  secret: string;
  /** Owner-only file holding the session's flag settings. */
  settingsFile: string;
}

export interface SessionEnvironment {
  query: QueryFn;
  /** The workspace folder Claude Code runs in. */
  cwd: string;
  /** Claude Code's process environment. */
  env: Record<string, string | undefined>;
  /** A session with no turn for this long is closed; it can be resumed later. */
  idleMs: number;
  /** A running turn that no client follows for this long is interrupted. Default 10 minutes. */
  detachMs?: number;
  /** Starts Claude Code somewhere else: in a walled session, inside the workspace's container (openspec walled-off-sessions). */
  spawn?: (options: SpawnOptions) => SpawnedProcess;
  /** How long a page action waits for the browser's answer. Default PAGE_ACTION_TIMEOUT_MS. */
  pageActionTimeoutMs?: number;
}

const DEFAULT_DETACH_MS = 10 * 60_000;

/** Claude Code's own options for a session, as a terminal or IDE would start it. */
export function claudeCodeOptions(env: SessionEnvironment, instructions?: string) {
  return {
    cwd: env.cwd,
    env: env.env,
    // SemOS's guidance (openspec chat-workspaces) is added after Claude Code's own prompt.
    systemPrompt: instructions ? { type: "preset", preset: "claude_code", append: instructions } as const : { type: "preset", preset: "claude_code" } as const,
    tools: { type: "preset", preset: "claude_code" } as const,
    settingSources: ["user", "project", "local"] as ("user" | "project" | "local")[],
    ...(env.spawn ? { spawnClaudeCodeProcess: env.spawn } : {}),
  };
}

export class SessionBusyError extends Error {}
const PAGE_ACTION_TOOL_SET: ReadonlySet<string> = new Set(PAGE_ACTION_TOOL_NAMES);

export class SessionClosedError extends Error {}

/** Feeds user messages to Claude Code as they arrive, like typing into a terminal. */
class InputQueue implements AsyncIterable<SDKUserMessage> {
  #items: SDKUserMessage[] = [];
  #wake?: () => void;
  #closed = false;
  push(text: string, image?: TurnImage) {
    // A picture goes first, then the text, as one user message.
    const content = image
      ? [{ type: "image" as const, source: { type: "base64" as const, media_type: image.mediaType, data: image.data } }, { type: "text" as const, text }]
      : text;
    this.#items.push({ type: "user", message: { role: "user", content }, parent_tool_use_id: null });
    this.#wake?.();
  }
  close() { this.#closed = true; this.#wake?.(); }
  async *[Symbol.asyncIterator](): AsyncGenerator<SDKUserMessage> {
    while (true) {
      const item = this.#items.shift();
      if (item) { yield item; continue; }
      if (this.#closed) return;
      await new Promise<void>((resolve) => { this.#wake = resolve; });
      this.#wake = undefined;
    }
  }
}

interface Turn { emit: Emit; finish: () => void; interrupted: boolean }

/**
 * One Claude Code session, kept running between turns. Claude Code owns the
 * system prompt, tools, settings, memory and transcript; this class only
 * passes messages in, events out, and permission decisions back.
 */
export class LiveSession {
  id?: string;
  #env: SessionEnvironment;
  #input = new InputQueue();
  #abort = new AbortController();
  #query: Query;
  #turn?: Turn;
  // The events of the current (or last) turn, so a client that lost its
  // connection can pick the turn up again. Index in this list is the event's number.
  #log: HarnessEvent[] = [];
  #subs = new Map<Emit, () => void>();
  #detached?: ReturnType<typeof setTimeout>;
  #pending = new Map<string, { input: Record<string, unknown>; resolve: (result: PermissionResult) => void }>();
  #pageActions = new Map<string, (answer: PageActionAnswer) => void>();
  #mode: FrontendPermissionMode;
  #model?: string;
  #idle?: ReturnType<typeof setTimeout>;
  #closed = false;
  #limitReported = false;
  #onId: (id: string) => void;
  #onClose: () => void;

  readonly provider?: SessionProvider;
  /** The account this session started on (see common/accounts.ts); a turn on another account restarts it. */
  readonly accountId: string;

  constructor(env: SessionEnvironment, options: { resume?: string; permissionMode: FrontendPermissionMode; model?: string; provider?: SessionProvider; instructions?: string; accountId?: string; onId: (id: string) => void; onClose: () => void }) {
    this.#env = env;
    this.provider = options.provider;
    this.accountId = options.accountId ?? "none";
    this.#mode = options.permissionMode;
    this.#model = options.provider ? options.provider.modelId : options.model;
    this.#onId = options.onId;
    this.#onClose = options.onClose;
    this.id = options.resume;
    this.#query = env.query({ prompt: this.#input, options: {
      // Claude Code as it runs in a terminal or IDE: its own prompt, tools and settings.
      ...claudeCodeOptions(env, options.instructions),
      abortController: this.#abort,
      permissionMode: options.permissionMode,
      // A provider session takes its model, endpoint and key from its flag
      // settings file, which outranks the user's own settings files.
      ...(options.provider ? { settings: options.provider.settingsFile } : options.model ? { model: options.model } : {}),
      canUseTool: this.#canUseTool,
      // ChenWeb's page actions, next to Claude Code's own tools and MCP servers; none changes data.
      // Auto-approved in #canUseTool (instead of bare allowedTools) to avoid SDK CLAUDE_SDK_CAN_USE_TOOL_SHADOWED warnings.
      mcpServers: { [PAGE_ACTION_SERVER]: pageActionServer((action, args) => this.requestPageAction(action, args)) },
      includePartialMessages: true,
      ...(options.resume ? { resume: options.resume } : {}),
    } });
    void this.#pump();
  }

  get busy(): boolean { return this.#turn !== undefined; }
  get closed(): boolean { return this.#closed; }

  /** Sends one message; resolves when Claude Code reports the turn's result. */
  async runTurn(message: string, permissionMode: FrontendPermissionMode | undefined, model: string | undefined, emit: Emit, image?: TurnImage): Promise<void> {
    if (this.#closed) throw new SessionClosedError("session is closed");
    if (this.#turn) throw new SessionBusyError("a turn is already running");
    clearTimeout(this.#idle);
    this.#log = [];
    this.#limitReported = false;
    this.#subs = new Map([[emit, () => {}]]);
    const fanOut: Emit = (event) => { this.#log.push(event); for (const follower of this.#subs.keys()) follower(event); };
    const done = new Promise<void>((resolve) => { this.#turn = { emit: this.#named(fanOut), finish: resolve, interrupted: false }; });
    if (permissionMode && permissionMode !== this.#mode) {
      this.#mode = permissionMode;
      await this.#query.setPermissionMode(permissionMode);
    }
    // Like /model in a terminal: the session continues on the chosen model.
    if (model && model !== this.#model) {
      this.#model = model;
      await this.#query.setModel(model);
    }
    this.#input.push(message, image);
    return done;
  }

  // A provider session's events name the provider and never carry its key.
  #named(emit: Emit): Emit {
    const p = this.provider;
    if (!p) return emit;
    const scrub = (value: string) => value.split(p.secret).join("[key]");
    return (event) => {
      if (event.type === "session") emit({ ...event, model: p.value, provider: p.id });
      else if (event.type === "text") emit({ ...event, text: scrub(event.text) });
      else if (event.type === "tool_result") emit({ ...event, text: scrub(event.text) });
      else if (event.type === "error") emit({ type: "error", message: `${p.name}: ${scrub(event.message)}`, provider: p.id });
      else if (event.type === "result") {
        if (event.status === "error") {
          const detail = scrub(event.text ?? "");
          const rejected = /\b401\b|invalid.{0,20}key|authenticat/i.test(detail) ? " The provider rejected the key." : "";
          emit({ type: "error", message: `${p.name}: the turn failed.${rejected}${detail ? ` ${detail.slice(0, 500)}` : ""}`, provider: p.id });
        }
        emit({ ...event, ...(event.text !== undefined ? { text: scrub(event.text) } : {}) });
      } else emit(event);
    };
  }

  /** True once a turn has run, so there is something to replay. */
  get replayable(): boolean { return this.#log.length > 0; }

  /**
   * Replays the events after number `after` (-1 for all) of the current or last
   * turn, then follows the turn live. `end` is called when the turn ends, or at
   * once when it already has.
   */
  attach(emit: Emit, after: number, end: () => void): void {
    for (const event of this.#log.slice(after + 1)) emit(event);
    if (!this.#turn) { end(); return; }
    clearTimeout(this.#detached);
    this.#detached = undefined;
    this.#subs.set(emit, end);
  }

  /**
   * A client that stops following does not stop the turn: ChenWeb may be
   * restarting, and the client attaches again. Only a turn nobody follows for
   * detachMs is interrupted, so none runs unattended for good.
   */
  detach(emit: Emit): void {
    if (!this.#subs.delete(emit) || !this.#turn || this.#subs.size > 0) return;
    clearTimeout(this.#detached);
    this.#detached = setTimeout(() => void this.interrupt(), this.#env.detachMs ?? DEFAULT_DETACH_MS);
  }

  async interrupt(): Promise<boolean> {
    if (!this.#turn) return false;
    this.#turn.interrupted = true;
    this.#denyPending("The user interrupted this turn.");
    await this.#query.interrupt();
    return true;
  }

  decide(requestId: string, decision: Decision): boolean {
    const pending = this.#pending.get(requestId);
    if (!pending) return false;
    this.#pending.delete(requestId);
    pending.resolve(decision.behavior === "allow"
      ? { behavior: "allow", updatedInput: decision.updatedInput ?? pending.input }
      : { behavior: "deny", message: decision.message ?? "The user denied this action." });
    return true;
  }

  /**
   * Asks the browser tab that sent the running turn to perform a page action, and
   * waits for its answer. Without a running turn there is no page to ask.
   */
  requestPageAction(action: string, args: Record<string, unknown>): Promise<PageActionAnswer> {
    const turn = this.#turn;
    if (!turn) return Promise.resolve({ ok: false, message: "No ChenWeb page is attached: page actions work only while answering a message sent from ChenWeb's page chat." });
    const requestId = crypto.randomUUID();
    const timeoutMs = this.#env.pageActionTimeoutMs ?? PAGE_ACTION_TIMEOUT_MS;
    return new Promise<PageActionAnswer>((resolve) => {
      const timer = setTimeout(() => {
        if (this.#pageActions.delete(requestId)) resolve({ ok: false, message: `The page did not answer within ${Math.round(timeoutMs / 1000)} seconds; it may have been closed.` });
      }, timeoutMs);
      this.#pageActions.set(requestId, (answer) => { clearTimeout(timer); resolve(answer); });
      turn.emit({ type: "page_action", requestId, action, args });
    });
  }

  /** The browser's answer to a page action; false when no such request is waiting. */
  answerPageAction(requestId: string, answer: PageActionAnswer): boolean {
    const pending = this.#pageActions.get(requestId);
    if (!pending) return false;
    this.#pageActions.delete(requestId);
    pending(answer);
    return true;
  }

  #failPageActions(message: string) {
    for (const [id, pending] of this.#pageActions) { this.#pageActions.delete(id); pending({ ok: false, message }); }
  }

  close(): void {
    if (this.#closed) return;
    this.#closed = true;
    clearTimeout(this.#idle);
    clearTimeout(this.#detached);
    this.#denyPending("The session was closed.");
    this.#failPageActions("The session was closed.");
    this.#input.close();
    this.#abort.abort();
    this.#onClose();
  }

  // Claude Code's permission rules run first; only calls it would prompt for
  // in a terminal arrive here, and the user answers them in ChenWeb.
  #canUseTool: CanUseTool = (toolName, input, options) => {
    if (PAGE_ACTION_TOOL_SET.has(toolName)) {
      return Promise.resolve({ behavior: "allow", updatedInput: input });
    }
    const turn = this.#turn;
    if (!turn) return Promise.resolve({ behavior: "deny", message: "No one is attending this session." });
    const requestId = options.toolUseID;
    return new Promise<PermissionResult>((resolve) => {
      this.#pending.set(requestId, { input, resolve });
      options.signal.addEventListener("abort", () => { if (this.#pending.delete(requestId)) resolve({ behavior: "deny", message: "The request was cancelled." }); });
      turn.emit({ type: "permission_request", requestId, toolName, input, title: options.title, description: options.description, reason: options.decisionReason });
    });
  };

  #denyPending(message: string) {
    for (const [id, pending] of this.#pending) { this.#pending.delete(id); pending.resolve({ behavior: "deny", message }); }
  }

  async #pump(): Promise<void> {
    try {
      for await (const message of this.#query) this.#handle(message);
    } catch {
      // Reported below as the end of the session.
    }
    if (this.#turn) {
      this.#turn.emit({ type: "error", message: this.#closed ? "The session was closed." : "Claude Code stopped unexpectedly." });
      this.#endTurn();
    }
    this.close();
  }

  #handle(message: SDKMessage) {
    const emit = this.#turn?.emit;
    if (message.type === "system" && message.subtype === "init") {
      if (!this.id || this.id !== message.session_id) { this.id = message.session_id; this.#onId(message.session_id); }
      emit?.({ type: "session", sessionId: message.session_id, model: message.model, cwd: message.cwd, permissionMode: message.permissionMode });
      return;
    }
    if (message.type === "rate_limit_event" && message.rate_limit_info.status === "rejected" && emit && !this.#limitReported) {
      // Warn and stop: SemOS never moves the message to another account.
      this.#limitReported = true;
      const info = message.rate_limit_info;
      emit({ type: "error", message: limitMessage(info.rateLimitType === "five_hour" ? "five_hour" : info.rateLimitType?.startsWith("seven_day") ? "weekly" : undefined, info.resetsAt ? new Date(info.resetsAt * 1000).toISOString() : undefined, "MID-20261201-72") });
      return;
    }
    if (!emit) return;
    if (message.type === "stream_event") {
      const event = message.event;
      if (message.parent_tool_use_id === null && event.type === "content_block_delta" && event.delta.type === "text_delta" && event.delta.text) emit({ type: "text", text: event.delta.text });
      return;
    }
    if (message.type === "assistant") {
      for (const block of toBlocks(message.message.content)) {
        if (block.type === "tool_use") emit({ type: "tool_use", id: block.id, name: block.name, input: block.input, parentToolUseId: message.parent_tool_use_id });
      }
      return;
    }
    if (message.type === "user") {
      for (const block of toBlocks(message.message.content)) {
        if (block.type === "tool_result") emit({ type: "tool_result", toolUseId: block.toolUseId, isError: block.isError, text: block.text });
      }
      return;
    }
    if (message.type === "system" && message.subtype === "api_retry") {
      emit({ type: "status", status: "retrying", attempt: Number(message.attempt) || 0 });
      return;
    }
    if (message.type === "result") {
      const u = message.usage;
      const status = this.#turn?.interrupted ? "interrupted" : message.subtype === "success" && !message.is_error ? "completed" : message.subtype === "error_max_turns" ? "max_turns" : "error";
      emit({ type: "result", status, sessionId: message.session_id, durationMs: message.duration_ms, numTurns: message.num_turns, costUsd: message.total_cost_usd,
        usage: { inputTokens: Number(u?.input_tokens) || 0, outputTokens: Number(u?.output_tokens) || 0, cacheReadTokens: Number(u?.cache_read_input_tokens) || 0, cacheWriteTokens: Number(u?.cache_creation_input_tokens) || 0 },
        ...("result" in message && typeof message.result === "string" ? { text: message.result } : {}) });
      this.#endTurn();
    }
  }

  #endTurn() {
    const turn = this.#turn;
    this.#turn = undefined;
    clearTimeout(this.#detached);
    this.#denyPending("The turn ended.");
    const followers = [...this.#subs.values()];
    this.#subs.clear();
    for (const end of followers) end();
    turn?.finish();
    if (!this.#closed) this.#idle = setTimeout(() => this.close(), this.#env.idleMs);
  }
}

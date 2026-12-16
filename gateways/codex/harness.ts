import { ProviderUnavailableError, activePlan, providerPrefix, resolveModel, type Resolved } from "../common/providers.ts";
import { PAGE_ACTION_SERVER, PageActionBroker, type PageActionAnswer } from "../common/page-actions.ts";
import { startPageActionMcpServer, type PageActionMcpEndpoint } from "../common/page-actions-mcp.ts";
import { scrub, type ProviderSupport } from "./providers.ts";
import type { Connect, RequestId, RpcConnection } from "./appserver.ts";
import { historyMessages, toolCall, toolResult, type CodexItem } from "./items.ts";
import type { Decision, FrontendPermissionMode, HarnessEvent, HistoryMessage, ModelOption, TurnRequest, Usage } from "./protocol.ts";

export type Emit = (event: HarnessEvent) => void;

export interface HarnessEnvironment {
  connect: Connect;
  providers?: ProviderSupport;
  connectProvider?: (resolved: Resolved) => Connect;
  /** The workspace folder Codex runs in. */
  cwd: string;
  /** A session with no turn for this long is unloaded from the app-server; it can be resumed later. */
  idleMs: number;
}

export class SessionBusyError extends Error {}
export class ProviderConflictError extends Error {}

export interface SessionSummary { sessionId: string; title: string; firstPrompt: string; lastModified: number; gitBranch?: string; live: boolean }

interface Turn {
  id?: string;
  emit: Emit;
  finish: () => void;
  interrupted: boolean;
  startedAt: number;
  items: Map<string, CodexItem>;
  /** The agent message whose text was streamed last, so separate messages get a paragraph break. */
  textItem?: string;
  lastWasText: boolean;
  finalText?: string;
  usage: Usage;
  retries: number;
  pending: Map<string, { rpcId: RequestId; resolve: (decision: Decision) => void }>;
}

interface ProviderConnection extends RpcConnection { instance: string; provider: string; resolved?: Resolved }

interface Thread {
  connection: ProviderConnection;
  provider: string;
  secret?: string;
  value?: string;
  id: string;
  model?: string;
  mode: FrontendPermissionMode;
  defaultPolicy?: unknown;
  turn?: Turn;
  idle?: ReturnType<typeof setTimeout>;
  pageActions: PageActionBroker;
  mcp: PageActionMcpEndpoint;
}

// Codex's sandbox for each front-end mode. "default" leaves Codex's own
// configuration (config.toml, project trust) in charge.
const SANDBOX_MODE: Record<FrontendPermissionMode, string | undefined> = { default: undefined, acceptEdits: "workspace-write", plan: "read-only" };
const SANDBOX_POLICY: Record<FrontendPermissionMode, unknown> = {
  default: undefined,
  acceptEdits: { type: "workspaceWrite", writableRoots: [], networkAccess: false, excludeTmpdirEnvVar: false, excludeSlashTmp: false },
  plan: { type: "readOnly", networkAccess: false },
};
// Sessions started in a terminal, VS Code or through an app-server client such as this gateway.
const SOURCE_KINDS = ["cli", "vscode", "appServer"];
const emptyUsage = (): Usage => ({ inputTokens: 0, outputTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0 });

/**
 * ChenWeb's view of Codex. Codex owns the instructions, tools, sandbox,
 * approval rules, memory and thread history; this class only passes messages
 * in, events out, and the user's approvals back.
 */
export class CodexHarness {
  #env: HarnessEnvironment;
  #connections = new Map<string, Promise<ProviderConnection>>();
  #allConnections = new Set<Promise<ProviderConnection>>();
  #uses = new Map<ProviderConnection, number>();
  #resolved = new Map<string, Resolved>();
  #threads = new Map<string, Thread>();
  #busy = new Set<string>();
  #requests = 0;

  constructor(env: HarnessEnvironment) { this.#env = env; }

  get cwd(): string { return this.#env.cwd; }
  isLive(id: string): boolean { return this.#threads.has(id); }
  isBusy(id: string): boolean { return this.#busy.has(id); }

  /** The models Codex offers this account, as its model picker lists them; its default first. */
  async models(): Promise<ModelOption[]> {
    return this.#withFreshConnection(async (conn) => {
      const models: { model: string; displayName: string; description: string; hidden: boolean; isDefault: boolean }[] = [];
      let cursor: string | null = null;
      do {
        const page: { data: typeof models; nextCursor: string | null } = await conn.request("model/list", { cursor, limit: 100 });
        models.push(...page.data);
        cursor = page.nextCursor;
      } while (cursor);
      return models.filter((m) => !m.hidden).sort((a, b) => Number(b.isDefault) - Number(a.isDefault))
        .map((m) => ({ value: m.model, resolvedModel: m.model, displayName: m.displayName, description: m.description }));
    });
  }

  /** Codex's threads in the workspace folder, most recently updated first. */
  async listSessions(limit: number, offset: number): Promise<SessionSummary[]> {
    return this.#withFreshConnection(async (conn) => {
      const threads: any[] = [];
      let cursor: string | null = null;
      do {
        const page: { data: any[]; nextCursor: string | null } = await conn.request("thread/list", { cursor, limit: Math.min(offset + limit, 100), sortKey: "updated_at", modelProviders: [], cwd: this.#env.cwd, sourceKinds: SOURCE_KINDS });
        threads.push(...page.data);
        cursor = page.nextCursor;
      } while (cursor && threads.length < offset + limit);
      return threads.slice(offset, offset + limit).map((t) => ({
        sessionId: t.id, title: t.name || t.preview, firstPrompt: t.preview, lastModified: t.updatedAt * 1000,
        ...(t.gitInfo?.branch ? { gitBranch: t.gitInfo.branch } : {}), live: this.#threads.has(t.id),
      }));
    });
  }

  /** Whether a thread belongs to the workspace folder, so it may be read or resumed. */
  async known(id: string): Promise<boolean> {
    if (this.#threads.has(id)) return true;
    const thread = await this.#read(id, false);
    return thread !== undefined && thread.cwd === this.#env.cwd;
  }

  async history(id: string, limit: number, offset: number): Promise<HistoryMessage[] | undefined> {
    const thread = await this.#read(id, true);
    if (!thread || thread.cwd !== this.#env.cwd) return undefined;
    const messages = historyMessages(thread.turns ?? []).slice(offset, offset + limit);
    const live = this.#threads.get(id);
    return JSON.parse(JSON.stringify(messages, (_key, value) => {
      if (typeof value !== "string") return value;
      return scrub(this.#env.providers?.keys.redact(value) ?? value, live?.secret);
    }));
  }

  async #read(id: string, includeTurns: boolean): Promise<any | undefined> {
    const conn = await this.#connect();
    try { return (await conn.request("thread/read", { threadId: id, includeTurns })).thread; } catch { return undefined; }
  }

  async prepare(request: TurnRequest): Promise<{ provider: string; resolved?: Resolved; model?: string }> {
    const live = request.sessionId ? this.#threads.get(request.sessionId) : undefined;
    const record = request.sessionId && !live ? await this.#read(request.sessionId, false) : undefined;
    const bound = live?.provider ?? record?.modelProvider ?? "openai";
    const wanted = providerPrefix(request.model) ?? "openai";
    if (request.sessionId && request.model && wanted !== bound) throw new ProviderConflictError(`This session runs on ${bound}; start a new session to use ${wanted}.`);
    const provider = request.sessionId ? bound : wanted;
    if (provider === "openai") return { provider, model: request.model };
    const pinned = live?.connection.resolved;
    if (pinned) {
      const value = request.model ?? live.value;
      const alias = value?.slice(provider.length + 1);
      const model = pinned.provider.models.find((m) => m.alias === alias);
      if (!model || (pinned.plan.models && !pinned.plan.models.includes(model.alias))) throw new ProviderUnavailableError(provider, `The model is not covered by this session's ${pinned.plan.label} plan.`);
      return { provider, resolved: { ...pinned, model }, model: request.model ? model.modelId : live.model };
    }
    const support = this.#env.providers;
    let value = request.model ?? live?.value;
    if (!value && record) {
      // Resume without a model override; Codex restores its saved model itself.
      const entry = support?.store.table?.providers.find((p) => p.id === provider);
      const plan = entry && support ? activePlan(entry, support.keys) : undefined;
      const first = entry?.models.find((m) => !plan?.models || plan.models.includes(m.alias));
      if (first) value = `${provider}:${first.alias}`;
    }
    const resolved = resolveModel(support?.store.table, support?.keys, value);
    if (!resolved || resolved.provider.id !== provider) throw new ProviderUnavailableError(provider, `Provider ${provider} is unavailable. Choose its model to resume.`);
    return { provider, resolved, model: request.model ? resolved.model.modelId : live?.model };
  }

  /**
   * Runs one turn: starts or resumes the thread, sends the message, and
   * resolves when Codex reports the turn completed. Aborting the signal
   * interrupts the turn.
   */
  async runTurn(request: TurnRequest, emit: Emit, signal: AbortSignal): Promise<void> {
    const mode = request.permissionMode ?? "default";
    let id = request.sessionId;
    let wrapped = false;
    let connection: ProviderConnection | undefined;
    if (id) {
      if (this.#busy.has(id)) throw new SessionBusyError("a turn is already running");
      this.#busy.add(id);
    }
    try {
      const route = await this.prepare(request);
      let thread = id ? this.#threads.get(id) : undefined;
      const conn = thread?.connection ?? await this.#connect(route.provider, route.resolved);
      connection = conn;
      this.#uses.set(conn, (this.#uses.get(conn) ?? 0) + 1);
      let model: string | undefined;
      let policy: unknown;
      if (!thread) {
        const sandbox = SANDBOX_MODE[mode];
        const chosen = route.model ?? (id ? undefined : (await this.models())[0]?.value);
        if (!id && !chosen) throw new Error("Codex did not offer a default model");
        const pageActions = new PageActionBroker();
        let activeThread: Thread | undefined;
        const mcp = startPageActionMcpServer((action, args) =>
          pageActions.request(activeThread?.turn?.emit, action, args),
        );
        const params = {
          modelProvider: route.provider,
          ...(chosen ? { model: chosen } : {}),
          ...(sandbox ? { sandbox } : {}),
          ...(request.instructions ? { developerInstructions: request.instructions } : {}),
          config: {
            mcp_servers: {
              [PAGE_ACTION_SERVER]: { url: mcp.url, http_headers: mcp.headers },
            },
          },
        };
        let started;
        try {
          started = id
            ? await conn.request("thread/resume", { threadId: id, ...params })
            : await conn.request("thread/start", { cwd: this.#env.cwd, ...params });
        } catch (error) {
          mcp.close();
          throw error;
        }
        id = started.thread.id as string;
        this.#busy.add(id);
        let value = request.model;
        if (route.resolved) {
          const selected = route.resolved.provider.models.find((m) => m.modelId === started.model);
          if (!selected) {
            mcp.close();
            throw new ProviderUnavailableError(route.provider, `The saved model is no longer configured for ${route.provider}. Choose a model to resume.`);
          }
          value = `${route.provider}:${selected.alias}`;
          resolveModel(this.#env.providers?.store.table, this.#env.providers?.keys, value);
        }
        thread = { id, connection: conn, provider: route.provider, secret: conn.resolved?.key, value, model: started.model, mode, defaultPolicy: mode === "default" ? started.sandbox : undefined, pageActions, mcp };
        activeThread = thread;
        this.#threads.set(id, thread);
      } else {
        // Like changing the model or sandbox in Codex's own UI: this turn and later ones use it.
        if (route.model && route.model !== thread.model) model = thread.model = route.model;
        if (request.model) thread.value = request.model;
        if (mode !== thread.mode) { policy = SANDBOX_POLICY[mode] ?? thread.defaultPolicy; thread.mode = mode; }
      }
      clearTimeout(thread.idle);
      wrapped = true;
      const upstreamEmit = emit;
      emit = (event) => {
        // Scrub every event, including tool output and permission cards.
        const safe = JSON.parse(JSON.stringify(event, (_key, value) => typeof value === "string" ? scrub(value, thread!.secret) : value));
        if (safe.type === "error" && thread!.provider !== "openai") { safe.message = `${thread!.provider}: ${/401|unauthori[sz]ed/i.test(safe.message) ? "Key rejected. " : ""}${safe.message}`; safe.provider = thread!.provider; }
        upstreamEmit(safe);
      };
      emit({ type: "session", sessionId: thread.id, model: thread.value ?? thread.model ?? "", cwd: this.#env.cwd, permissionMode: mode, ...(thread.provider !== "openai" ? { provider: thread.provider } : {}) });

      const done = new Promise<void>((resolve) => {
        thread.turn = { emit, finish: resolve, interrupted: false, startedAt: Date.now(), items: new Map(), lastWasText: false, usage: emptyUsage(), retries: 0, pending: new Map() };
      });
      const turn = thread.turn!;
      const onAbort = () => void this.#interrupt(thread, turn);
      signal.addEventListener("abort", onAbort);
      if (signal.aborted) onAbort();
      try {
        const started = await conn.request("turn/start", {
          threadId: id, input: [{ type: "text", text: request.message, text_elements: [] }],
          ...(model ? { model } : {}), ...(policy ? { sandboxPolicy: policy } : {}),
        });
        turn.id ??= started.turn.id;
        if (turn.interrupted) void conn.request("turn/interrupt", { threadId: id, turnId: turn.id }).catch(() => undefined);
      } catch (error) {
        signal.removeEventListener("abort", onAbort);
        if (thread.turn === turn) thread.turn = undefined;
        throw error;
      }
      await done;
      signal.removeEventListener("abort", onAbort);
    } catch (error) {
      if (error instanceof SessionBusyError || error instanceof ProviderConflictError) throw error;
      const thread = id ? this.#threads.get(id) : undefined;
      const provider = thread?.provider ?? providerPrefix(request.model) ?? "openai";
      const message = scrub(error instanceof Error ? error.message : "The turn could not start.", thread?.secret ?? this.#resolved.get(provider)?.key);
      emit({ type: "error", message: !wrapped && provider !== "openai" ? `${provider}: ${message}` : message, ...(provider !== "openai" ? { provider } : {}) });
    } finally {
      if (connection) {
        const uses = (this.#uses.get(connection) ?? 1) - 1;
        if (uses) this.#uses.set(connection, uses); else this.#uses.delete(connection);
        void this.#closeRetired(connection);
      }
      if (id) this.#busy.delete(id);
    }
  }

  async interrupt(id: string): Promise<boolean> {
    const thread = this.#threads.get(id);
    if (!thread?.turn) return false;
    await this.#interrupt(thread, thread.turn);
    return true;
  }

  async #interrupt(thread: Thread, turn: Turn) {
    if (turn.interrupted || thread.turn !== turn) return;
    turn.interrupted = true;
    this.#denyPending(turn, "The user interrupted this turn.");
    // Before turn/start answers, the turn has no ID yet; runTurn interrupts it then.
    if (turn.id) await thread.connection.request("turn/interrupt", { threadId: thread.id, turnId: turn.id }).catch(() => undefined);
  }

  decide(id: string, requestId: string, decision: Decision): boolean {
    const pending = this.#threads.get(id)?.turn?.pending.get(requestId);
    if (!pending) return false;
    this.#threads.get(id)!.turn!.pending.delete(requestId);
    pending.resolve(decision);
    return true;
  }

  answerPageAction(id: string, requestId: string, answer: PageActionAnswer): boolean {
    return this.#threads.get(id)?.pageActions.answer(requestId, answer) ?? false;
  }

  close(): void {
    for (const thread of this.#threads.values()) {
      clearTimeout(thread.idle);
      thread.pageActions.failAll("The session was closed. (MID-20261217-12)");
      thread.mcp.close();
    }
    this.#threads.clear();
    for (const connection of this.#allConnections) void connection.then((conn) => conn.close(), () => undefined);
  }

  #connect(provider = "openai", resolved?: Resolved): Promise<ProviderConnection> {
    let connection = this.#connections.get(provider);
    const configuration = (r?: Resolved) => r && JSON.stringify({ provider: r.provider, plan: r.plan, key: r.key });
    if (connection && resolved && configuration(resolved) !== configuration(this.#resolved.get(provider))) {
      // New threads use the new configuration. Existing threads drain on their
      // original connection, including when a plan/key has been removed.
      this.#connections.delete(provider);
      void connection.then((conn) => this.#closeRetired(conn), () => undefined);
      connection = undefined;
    }
    if (!connection) {
      const pinned = resolved ? structuredClone(resolved) : undefined;
      const connect = provider === "openai" ? this.#env.connect : pinned && this.#env.connectProvider?.(pinned);
      if (!connect) return Promise.reject(new ProviderUnavailableError(provider, `Provider ${provider} is unavailable.`));
      if (pinned) this.#resolved.set(provider, pinned);
      const instance = crypto.randomUUID();
      const handlers = {
        notification: (method: string, params: any) => {
          if (this.#threads.get(params?.threadId)?.connection.instance === instance) this.#notification(method, params);
        },
        request: (method: string, params: any, rpcId: RequestId) => {
          if (this.#threads.get(params?.threadId)?.connection.instance !== instance) return Promise.resolve({ decision: "decline" });
          return this.#serverRequest(method, params, rpcId);
        },
        closed: () => {
          if (this.#connections.get(provider) === pending) this.#connections.delete(provider);
          this.#allConnections.delete(pending);
          this.#lost(instance);
        },
      };
      const pending: Promise<ProviderConnection> = connect(handlers).then((conn) => Object.assign(conn, { instance, provider, resolved: pinned })).catch((error) => {
        if (this.#connections.get(provider) === pending) this.#connections.delete(provider);
        this.#allConnections.delete(pending);
        throw error;
      });
      connection = pending;
      this.#connections.set(provider, pending);
      this.#allConnections.add(pending);
    }
    return connection;
  }

  // Runs a read-only RPC sequence; if the cached app-server fails, evicts it and retries once on a fresh connection.
  async #withFreshConnection<T>(fn: (conn: ProviderConnection) => Promise<T>): Promise<T> {
    const conn = await this.#connect();
    try {
      return await fn(conn);
    } catch {
      await this.#invalidate(conn);
      const fresh = await this.#connect();
      try {
        return await fn(fresh);
      } catch (err) {
        await this.#invalidate(fresh);
        throw err;
      }
    }
  }

  async #invalidate(conn: ProviderConnection) {
    const current = await this.#connections.get(conn.provider)?.catch(() => undefined);
    if (current === conn) this.#connections.delete(conn.provider);
    this.#closeIfUnused(conn);
  }

  async #closeRetired(conn: ProviderConnection) {
    const current = await this.#connections.get(conn.provider)?.catch(() => undefined);
    if (current !== conn) this.#closeIfUnused(conn);
  }

  #closeIfUnused(conn: ProviderConnection) {
    if (!this.#uses.has(conn) && ![...this.#threads.values()].some((t) => t.connection === conn)) conn.close();
  }

  // Only threads belonging to the failed process are unloaded.
  #lost(instance: string) {
    for (const thread of this.#threads.values()) {
      if (thread.connection.instance !== instance) continue;
      clearTimeout(thread.idle);
      if (thread.turn) {
        thread.turn.emit({ type: "error", message: "Codex stopped unexpectedly." });
        this.#endTurn(thread, false);
      }
      this.#threads.delete(thread.id);
    }
  }

  #turnOf(params: any): { thread: Thread; turn: Turn } | undefined {
    const thread = this.#threads.get(params?.threadId);
    const turn = thread?.turn;
    if (!thread || !turn) return undefined;
    const turnId = params.turnId ?? params.turn?.id;
    if (turnId && turn.id && turnId !== turn.id) return undefined;
    return { thread, turn };
  }

  #notification(method: string, params: any) {
    if (method === "thread/closed") {
      const thread = this.#threads.get(params?.threadId);
      if (thread && !thread.turn) { clearTimeout(thread.idle); this.#threads.delete(thread.id); }
      return;
    }
    if (method === "serverRequest/resolved") {
      // Codex settled a request itself (for example when the turn ended); drop its card's pending state.
      const turn = this.#threads.get(params?.threadId)?.turn;
      for (const [id, pending] of turn?.pending ?? []) {
        if (pending.rpcId === params.requestId) { turn!.pending.delete(id); pending.resolve({ behavior: "deny" }); }
      }
      return;
    }
    const target = this.#turnOf(params);
    if (!target) return;
    const { thread, turn } = target;
    switch (method) {
      case "turn/started":
        turn.id ??= params.turn.id;
        return;
      case "item/agentMessage/delta":
        if (!params.delta) return;
        // Codex can send several agent messages in one turn; keep them apart.
        if (turn.lastWasText && turn.textItem !== params.itemId) turn.emit({ type: "text", text: "\n\n" });
        turn.textItem = params.itemId;
        turn.lastWasText = true;
        turn.emit({ type: "text", text: params.delta });
        return;
      case "item/started": {
        const item = params.item as CodexItem;
        turn.items.set(item.id, item);
        const call = toolCall(item);
        if (call) { turn.lastWasText = false; turn.emit({ type: "tool_use", ...call, parentToolUseId: null }); }
        return;
      }
      case "item/completed": {
        const item = params.item as CodexItem;
        turn.items.set(item.id, item);
        if (item.type === "agentMessage") {
          turn.finalText = item.text;
          if (turn.textItem !== item.id && item.text) {
            // Not streamed as deltas: send it whole.
            if (turn.lastWasText) turn.emit({ type: "text", text: "\n\n" });
            turn.textItem = item.id;
            turn.lastWasText = true;
            turn.emit({ type: "text", text: item.text });
          }
          return;
        }
        const result = toolResult(item);
        if (result) turn.emit({ type: "tool_result", toolUseId: item.id, ...result });
        return;
      }
      case "thread/tokenUsage/updated": {
        // `last` is one model request's usage; a turn is the sum of its requests.
        const last = params.tokenUsage?.last ?? {};
        turn.usage.inputTokens += Number(last.inputTokens) || 0;
        turn.usage.outputTokens += Number(last.outputTokens) || 0;
        turn.usage.cacheReadTokens += Number(last.cachedInputTokens) || 0;
        turn.usage.cacheWriteTokens += Number(last.cacheWriteInputTokens) || 0;
        return;
      }
      case "error":
        if (params.willRetry) turn.emit({ type: "status", status: "retrying", attempt: ++turn.retries });
        return;
      case "turn/completed": {
        const t = params.turn;
        const status = turn.interrupted || t.status === "interrupted" ? "interrupted" : t.status === "completed" ? "completed" : "error";
        if (status === "error" && t.error?.message) turn.emit({ type: "error", message: String(t.error.message) });
        turn.emit({ type: "result", status, sessionId: thread.id, durationMs: t.durationMs ?? Date.now() - turn.startedAt, numTurns: 1, costUsd: 0, usage: turn.usage,
          ...(status === "completed" && turn.finalText !== undefined ? { text: turn.finalText } : {}) });
        this.#endTurn(thread, true);
        return;
      }
    }
  }

  // Codex's approval rules run first; only what it would ask about in its own
  // UI arrives here, and the user answers in ChenWeb.
  async #serverRequest(method: string, params: any, rpcId: RequestId): Promise<unknown> {
    const target = this.#turnOf(params);
    const ask = (request: { toolName: string; input: unknown; title?: string; description?: string; reason?: string }): Promise<Decision> => {
      if (!target) return Promise.resolve({ behavior: "deny", message: "No one is attending this session." });
      const requestId = `codex-${++this.#requests}`;
      return new Promise((resolve) => {
        target.turn.pending.set(requestId, { rpcId, resolve });
        target.turn.emit({ type: "permission_request", requestId, ...request });
      });
    };
    const reason = params?.reason ?? undefined;
    switch (method) {
      case "item/commandExecution/requestApproval": {
        const decision = await ask({ toolName: "Shell", input: { command: params.command ?? target?.turn.items.get(params.itemId)?.command, cwd: params.cwd ?? undefined }, reason });
        return { decision: decision.behavior === "allow" ? "accept" : "decline" };
      }
      case "item/fileChange/requestApproval": {
        const item = target?.turn.items.get(params.itemId);
        const input = item ? toolCall(item)!.input : { path: params.grantRoot ?? "" };
        const decision = await ask({ toolName: "Edit", input, reason });
        return { decision: decision.behavior === "allow" ? "accept" : "decline" };
      }
      case "item/permissions/requestApproval": {
        const decision = await ask({ toolName: "Permissions", input: { cwd: params.cwd, permissions: params.permissions }, reason });
        const granted = decision.behavior === "allow" ? Object.fromEntries(Object.entries(params.permissions ?? {}).filter(([, v]) => v !== null)) : {};
        return { permissions: granted, scope: "turn" };
      }
      case "item/tool/requestUserInput": {
        // Shown like Claude Code's AskUserQuestion; ChenWeb answers by question text.
        const questions = (params.questions ?? []) as { id: string; header: string; question: string; options: { label: string; description: string }[] | null }[];
        const decision = await ask({ toolName: "AskUserQuestion", input: { questions: questions.map((q) => ({ question: q.question, header: q.header, multiSelect: false, options: q.options ?? [] })) } });
        const answers = (decision.behavior === "allow" ? decision.updatedInput?.answers : undefined) as Record<string, unknown> | undefined;
        return { answers: Object.fromEntries(questions.flatMap((q) => (typeof answers?.[q.question] === "string" && answers[q.question] ? [[q.id, { answers: [answers[q.question]] }]] : []))) };
      }
      case "mcpServer/elicitation/request":
        // MCP forms and links cannot be filled in from ChenWeb yet.
        return { action: "decline", content: null, _meta: null };
      default:
        throw new Error(`${method} is not supported by the ChenWeb gateway`);
    }
  }

  #denyPending(turn: Turn, message: string) {
    for (const [id, pending] of turn.pending) { turn.pending.delete(id); pending.resolve({ behavior: "deny", message }); }
  }

  #endTurn(thread: Thread, keep: boolean) {
    const turn = thread.turn;
    thread.turn = undefined;
    if (!turn) return;
    this.#denyPending(turn, "The turn ended.");
    turn.finish();
    if (keep) thread.idle = setTimeout(() => this.#unload(thread), this.#env.idleMs);
  }

  /** Lets go of a live session that is not running a turn, so another harness can resume it (a turn on another account). */
  release(id: string): boolean {
    const thread = this.#threads.get(id);
    if (!thread || thread.turn || this.#busy.has(id)) return false;
    clearTimeout(thread.idle);
    this.#unload(thread);
    return true;
  }

  #unload(thread: Thread) {
    if (thread.turn || this.#threads.get(thread.id) !== thread) return;
    this.#threads.delete(thread.id);
    void thread.connection.request("thread/unsubscribe", { threadId: thread.id }).catch(() => undefined).finally(() => this.#closeRetired(thread.connection));
  }
}

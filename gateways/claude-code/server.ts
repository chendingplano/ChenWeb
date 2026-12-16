import { runProviderCheck } from "../common/provider-check.ts";
import { providerRoutes } from "../common/provider-routes.ts";
import { getSessionInfo, getSessionMessages, listSessions, query } from "@anthropic-ai/claude-agent-sdk";
import type { SessionStore } from "@anthropic-ai/claude-agent-sdk";
import type { SDKUserMessage } from "@anthropic-ai/claude-agent-sdk";
import { toHistoryMessage, isSessionId, validateDecision, validateTurnRequest, type FrontendPermissionMode, type HarnessEvent, type ModelOption } from "./protocol.ts";
import { ManagedEnvError, checkAnthropicSettings } from "./settingscheck.ts";
import { texts as pageActionTexts, validatePageActionAnswer } from "./page-actions.ts";
import { LiveSession, SessionBusyError, claudeCodeOptions, type SessionEnvironment, type SessionProvider } from "./session.ts";
import { KeyFile, keyName } from "../common/keyfile.ts";
import { Bindings, ProviderStore, ProviderUnavailableError, activePlan, providerPrefix, providerSettingsEnv, resolveModel, writeSessionSettings } from "./providers.ts";
import { routeByFolder, type WalledFolder, type WalledRouting } from "../common/folders.ts";
import { KeyProxy } from "../common/keyproxy.ts";
import { WallError, Walls, startChecks, walledSettings } from "../common/walled.ts";
import { homeConfig, homeSessionStore, walledSession } from "./walled.ts";
import { AccountError, UsageCache, accountId, validateAccount, type Account, type Usage } from "../common/accounts.ts";
import { accountEnv, isSignInKey, linkSignInProjects, readUsage, signInHome } from "./accounts.ts";
import { ClaudeLoginManager, claudeExecutable } from "./login.ts";
import { existsSync, readdirSync, rmSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";

// Read the page-action tool texts now, so a missing or broken prompt file stops the start, not a turn.
pageActionTexts();

// Harness front-end protocol v1 for Claude Code. ChenWeb is the only client;
// every route requires the gateway secret.
export interface SessionStoreApi {
  listSessions: typeof listSessions;
  getSessionInfo: typeof getSessionInfo;
  getSessionMessages: typeof getSessionMessages;
}
/** Third-party providers: the table, the keys, the session bindings and where session settings files go. Without it the gateway serves Anthropic only. */
export interface ProviderSupport { store: ProviderStore; keys: KeyFile; bindings: Bindings; settingsDir: string }
/** systemApiKey is the pay-as-you-go key the system account uses; usage reads a subscription's usage (injected in tests). */
/** walled is set for a walled workspace folder's handler (openspec walled-off-sessions). */
export interface GatewayOptions { secret: string; environment: SessionEnvironment; sessions?: SessionStoreApi; models?: () => Promise<ModelOption[]>; providers?: ProviderSupport; systemApiKey?: string; accountsDir?: string; login?: ClaudeLoginManager; usage?: (env: SessionEnvironment) => Promise<Usage>; walled?: WalledFolder }

/** The SDK's session readers, reading a config folder's sessions instead of the gateway's own. */
export function sessionsIn(store: SessionStore): SessionStoreApi {
  return {
    listSessions: ((o) => listSessions({ ...o, sessionStore: store })) as typeof listSessions,
    getSessionInfo: ((id, o) => getSessionInfo(id, { ...o, sessionStore: store })) as typeof getSessionInfo,
    getSessionMessages: ((id, o) => getSessionMessages(id, { ...o, sessionStore: store })) as typeof getSessionMessages,
  };
}

/** Reads a subscription's usage by starting Claude Code on its environment and stopping it again. */
export async function claudeCodeUsage(env: SessionEnvironment): Promise<Usage> {
  const abort = new AbortController();
  async function* idle(): AsyncGenerator<SDKUserMessage> { await new Promise((resolve) => abort.signal.addEventListener("abort", resolve)); }
  const probe = env.query({ prompt: idle(), options: { ...claudeCodeOptions(env), abortController: abort } });
  try { return await readUsage(probe); } finally { abort.abort(); }
}

/**
 * The models Claude Code offers this account, as its /model picker lists them.
 * It starts Claude Code, asks, and stops it again; no message is sent.
 */
export async function claudeCodeModels(env: SessionEnvironment): Promise<ModelOption[]> {
  const abort = new AbortController();
  async function* idle(): AsyncGenerator<SDKUserMessage> { await new Promise((resolve) => abort.signal.addEventListener("abort", resolve)); }
  const probe = env.query({ prompt: idle(), options: { ...claudeCodeOptions(env), abortController: abort } });
  try {
    const models = await probe.supportedModels();
    return models.map((m) => ({ value: m.value, resolvedModel: m.resolvedModel, displayName: m.displayName, description: m.description }));
  } finally {
    abort.abort();
  }
}

/** Provider models that can be used now: enabled, with a key, and covered by the active plan. */
function providerModels(support: ProviderSupport | undefined): ModelOption[] {
  const out: ModelOption[] = [];
  for (const provider of support?.store.table?.providers ?? []) {
    if (!provider.enabled) continue;
    const plan = activePlan(provider, support!.keys);
    if (!plan) continue;
    for (const model of provider.models) {
      if (plan.models && !plan.models.includes(model.alias)) continue;
      out.push({ value: `${provider.id}:${model.alias}`, displayName: model.displayName, description: model.description ?? "", provider: provider.id, plan: plan.label });
    }
  }
  return out;
}

const MODELS_TTL_MS = 10 * 60_000;

const json = (status: number, value: unknown) => new Response(JSON.stringify(value), { status, headers: { "content-type": "application/json" } });
const intParam = (url: URL, name: string, fallback: number, max: number) => {
  const value = Number(url.searchParams.get(name) ?? fallback);
  return Number.isInteger(value) && value >= 0 ? Math.min(value, max) : fallback;
};

/**
 * The gateway: one handler per session folder (openspec chat-workspaces), the configured folder
 * when a request names none. Providers, keys and bindings are shared by all folders.
 */
export function createFolderGateway(options: GatewayOptions, walled?: WalledRouting): (request: Request) => Promise<Response> {
  return routeByFolder(options.secret, options.environment.cwd, (cwd, folder) => createGatewayHandler({ ...options, environment: { ...options.environment, cwd }, walled: folder }), walled);
}

export function createGatewayHandler(options: GatewayOptions): (request: Request) => Promise<Response> {
  const env = options.environment;
  // A walled folder's sessions are in its user's home (openspec walled-off-sessions).
  const store = options.sessions ?? (options.walled ? sessionsIn(homeSessionStore(homeConfig(options.walled.home))) : { listSessions, getSessionInfo, getSessionMessages });
  const live = new Map<string, LiveSession>();
  const listModels = options.models ?? (() => claudeCodeModels(env));
  let models: { list: ModelOption[]; expires: number } | undefined;

  // Only sessions Claude Code lists for the workspace folder can be read or resumed.
  const known = async (id: string) => isSessionId(id) && (live.has(id) || (await store.getSessionInfo(id, { dir: env.cwd })) !== undefined);

  const support = options.providers;
  const usageCache = new UsageCache();
  const openSession = (sessionEnv: SessionEnvironment, resume: string | undefined, permissionMode: FrontendPermissionMode, model: string | undefined, provider?: SessionProvider, instructions?: string, account?: Account) => {
    const session: LiveSession = new LiveSession(sessionEnv, {
      resume, permissionMode, model, provider, instructions, accountId: accountId(account),
      onId: (id) => { live.set(id, session); if (provider) support?.bindings.set(id, provider.id, provider.value); },
      onClose: () => {
        for (const [id, s] of live) if (s === session) live.delete(id);
        if (provider) rmSync(provider.settingsFile, { force: true });
      },
    });
    if (resume && provider) support?.bindings.set(resume, provider.id, provider.value);
    if (resume) live.set(resume, session);
    return session;
  };


  return async (request) => {
    if (!options.secret || request.headers.get("authorization") !== `Bearer ${options.secret}`) return json(401, { error: "unauthorized" });
    const url = new URL(request.url);
    const path = url.pathname;
    if (request.method === "GET" && path === "/health") return json(200, { status: "ok", harness: "claude-code", cwd: env.cwd });

    if (request.method === "GET" && path === "/v1/models") {
      const provided = providerModels(support);
      if (!models || models.expires < Date.now()) {
        try { models = { list: await listModels(), expires: Date.now() + MODELS_TTL_MS }; } catch {
          // One failure must not hide the other part of the list.
          if (!provided.length) return json(502, { error: "Claude Code did not list its models" });
          return json(200, { models: provided, anthropic: "unavailable" });
        }
      }
      return json(200, support ? { models: [...models.list, ...provided], anthropic: "ok" } : { models: models.list });
    }

    if (request.method === "POST" && (path === "/v1/login/start" || path === "/v1/login/state" || path === "/v1/login/code")) {
      let body: { account?: unknown; code?: unknown }; try { body = await readJSON(request, 64 * 1024) as typeof body; } catch { return json(400, { error: "invalid request (MID-20261201-46)" }); }
      let account: Account | undefined; try { account = validateAccount(body.account); } catch { return json(400, { error: "invalid account (MID-20261201-47)" }); }
      const home = account && options.accountsDir ? signInHome(options.accountsDir, account) : undefined;
      if (!options.login || !home) return json(400, { error: "Signing in applies to your own Claude subscription only (MID-20261201-49)" });
      try {
        if (path === "/v1/login/start") return json(200, await options.login.start(home));
        if (path === "/v1/login/state") return json(200, await options.login.state(home));
        const code = typeof body.code === "string" ? body.code.trim() : "";
        if (!code || code.length > 2048 || /[\s\u0000-\u001f]/.test(code)) return json(400, { error: "That code does not look right; copy it from the sign-in page exactly (MID-20261201-54)" });
        if (!await options.login.submit(home, code)) return json(422, { error: "Claude Code did not accept that code; start the sign-in again (MID-20261201-55)" });
        usageCache.forget(accountId(account));
        return json(200, await options.login.state(home));
      } catch (error) { console.error("Claude sign-in request failed MID-20261201-58:", error instanceof Error ? error.message : error); return json(502, { error: "Claude Code could not do that sign-in step (MID-20261201-58)" }); }
    }

    if (request.method === "POST" && path === "/v1/usage") {
      let account: Account | undefined; try { account = validateAccount((await readJSON(request, 64 * 1024) as { account?: unknown }).account); } catch { return json(400, { error: "invalid account (MID-20261201-62)" }); }
      // Only a subscription has plan limits; an API key is paid by use.
      if (!account || account.kind !== "subscription") return json(200, { available: false, windows: [], readAt: new Date().toISOString(), reason: "no_plan_limits" });
      try {
        const usage = await usageCache.get(accountId(account), () => (options.usage ?? claudeCodeUsage)({ ...env, env: accountEnv(env.env, options.systemApiKey, account, options.accountsDir) }));
        if (!usage.available || usage.windows.length === 0) console.warn(`usage for a subscription came back empty (reason ${usage.reason ?? "none"}, ${usage.windows.length} windows) MID-20261201-67`); return json(200, usage);
      } catch (e) { console.error("usage read failed MID-20261201-68:", e instanceof Error ? e.message : e); return json(502, { error: "Claude Code did not report usage (MID-20261201-68)" }); }
    }

    if (path === "/v1/providers" || path.startsWith("/v1/providers/")) {
      if (!support) return json(404, { error: "providers are not configured on this gateway" });
      return providerRoutes(request, path, { ...support, check: (provider) => runProviderCheck("claude-code", provider, support.keys) });
    }

    if (request.method === "GET" && path === "/v1/sessions") {
      const sessions = await store.listSessions({ dir: env.cwd, limit: intParam(url, "limit", 50, 200), offset: intParam(url, "offset", 0, 100_000) });
      return json(200, { sessions: sessions.map((s) => ({ sessionId: s.sessionId, title: s.customTitle || s.summary, firstPrompt: s.firstPrompt, lastModified: s.lastModified, gitBranch: s.gitBranch, live: live.has(s.sessionId) })) });
    }

    const messages = path.match(/^\/v1\/sessions\/([^/]+)\/messages$/);
    if (request.method === "GET" && messages) {
      const id = decodeURIComponent(messages[1]!);
      if (!(await known(id))) return json(404, { error: "session not found" });
      const entries = await store.getSessionMessages(id, { dir: env.cwd, limit: intParam(url, "limit", 200, 1000), offset: intParam(url, "offset", 0, 1_000_000) });
      return json(200, { sessionId: id, messages: entries.flatMap((entry) => toHistoryMessage(entry) ?? []) });
    }

    const interrupt = path.match(/^\/v1\/sessions\/([^/]+)\/interrupt$/);
    if (request.method === "POST" && interrupt) {
      const interrupted = await live.get(decodeURIComponent(interrupt[1]!))?.interrupt();
      return json(interrupted ? 202 : 404, { status: interrupted ? "interrupt_requested" : "not_running" });
    }

    const permission = path.match(/^\/v1\/sessions\/([^/]+)\/permissions\/([^/]+)$/);
    if (request.method === "POST" && permission) {
      let decision; try { decision = validateDecision(await readJSON(request, 64 * 1024)); } catch { return json(400, { error: "invalid decision" }); }
      const resolved = live.get(decodeURIComponent(permission[1]!))?.decide(decodeURIComponent(permission[2]!), decision) ?? false;
      return json(resolved ? 200 : 404, { status: resolved ? "resolved" : "not_found" });
    }

    const pageAction = path.match(/^\/v1\/sessions\/([^/]+)\/page-actions\/([^/]+)$/);
    if (request.method === "POST" && pageAction) {
      let answer; try { answer = validatePageActionAnswer(await readJSON(request, 16 * 1024)); } catch { return json(400, { error: "invalid page action answer: expected { ok: boolean, message: string } (MID-20261216-05)" }); }
      const resolved = live.get(decodeURIComponent(pageAction[1]!))?.answerPageAction(decodeURIComponent(pageAction[2]!), answer) ?? false;
      return json(resolved ? 200 : 404, { status: resolved ? "resolved" : "not_found" });
    }

    const followed = path.match(/^\/v1\/sessions\/([^/]+)\/events$/);
    if (request.method === "GET" && followed) {
      const after = Number(url.searchParams.get("after") ?? "-1");
      if (!Number.isInteger(after) || after < -1) return json(400, { error: "after must be an event number or -1 (MID-20261128-05)" });
      const attached = live.get(decodeURIComponent(followed[1]!));
      if (!attached?.replayable) return json(404, { error: "no running or finished turn to attach to (MID-20261128-07)" });
      const encoder = new TextEncoder();
      let controller!: ReadableStreamDefaultController<Uint8Array>;
      const send = (event: HarnessEvent) => { try { controller.enqueue(encoder.encode(`${JSON.stringify(event)}\n`)); } catch { /* disconnected client */ } };
      const stream = new ReadableStream<Uint8Array>({
        start(value) { controller = value; attached.attach(send, after, () => { try { controller.close(); } catch { /* already closed */ } }); },
        cancel() { attached.detach(send); },
      });
      return new Response(stream, { status: 200, headers: { "content-type": "application/x-ndjson; charset=utf-8", "cache-control": "no-store" } });
    }

    if (request.method !== "POST" || path !== "/v1/turns") return json(404, { error: "not found" });
    let turn; try { turn = validateTurnRequest(await readJSON(request, 4 * 1024 * 1024)); } catch (e) { console.error("turn request rejected MID-20261128-19:", e instanceof Error ? e.message : e); return json(400, { error: `invalid turn request: ${e instanceof Error ? e.message : "unreadable body"} (MID-20261128-19)` }); }
    let session = turn.sessionId ? live.get(turn.sessionId) : undefined;
    if (turn.sessionId && !session && !(await known(turn.sessionId))) return json(404, { error: "session not found" });
    // A session belongs to the account it started on; a turn on another account restarts it.
    if (session && turn.account && session.accountId !== accountId(turn.account)) {
      if (session.busy) return json(409, { error: "a turn is already running in this session" });
      session.close();
      session = undefined;
    }

    // Who serves this turn. An existing session keeps the provider it started with.
    const bound = turn.sessionId ? (session?.provider ? { provider: session.provider.id, model: session.provider.value } : support?.bindings.get(turn.sessionId)) : undefined;
    const wanted = providerPrefix(turn.model);
    if (turn.sessionId && turn.model && wanted !== bound?.provider) {
      return json(409, { error: `This session runs on ${bound?.provider ?? "Anthropic"}; a model of ${wanted ?? "Anthropic"} cannot be used in it. Start a new session to use that model.` });
    }
    let resolved;
    try { resolved = resolveModel(support?.store.table, support?.keys, turn.model ?? bound?.model); } catch (error) {
      if (error instanceof ProviderUnavailableError) return json(422, { error: error.message, provider: error.providerId });
      throw error;
    }
    if (!session) {
      if (!resolved) {
        // A stale settings `env` block would redirect an Anthropic session; refuse before starting one.
        try { checkAnthropicSettings({ cwd: env.cwd, env: env.env }); } catch (error) {
          if (error instanceof ManagedEnvError) return json(422, { error: error.message });
          throw error;
        }
      }
      // Whose account, and where Claude Code runs: in a walled folder inside its container, through the key proxy.
      let sessionEnv: SessionEnvironment;
      let settingsFile: string | undefined;
      try {
        if (options.walled) {
          ({ environment: sessionEnv, settingsFile } = await walledSession({ base: env, walled: options.walled, account: turn.account, systemApiKey: options.systemApiKey, accountsDir: options.accountsDir, resolved: resolved && support ? resolved : undefined }));
        } else {
          sessionEnv = { ...env, env: accountEnv(env.env, options.systemApiKey, turn.account, options.accountsDir, env.env.CLAUDE_CONFIG_DIR || join(homedir(), ".claude")) };
          if (resolved && support) settingsFile = writeSessionSettings(support.settingsDir, providerSettingsEnv(resolved));
        }
      } catch (error) {
        if (error instanceof AccountError) return json(error.status, { code: error.code, error: error.message });
        if (error instanceof WallError) { console.error("walled session not started MID-20261202-60:", error.message); return json(503, { error: error.message }); }
        throw error;
      }
      const provider: SessionProvider | undefined = resolved && support ? {
        id: resolved.provider.id, name: resolved.provider.name, value: `${resolved.provider.id}:${resolved.model.alias}`, modelId: resolved.model.modelId,
        secret: resolved.key, settingsFile: settingsFile!,
      } : undefined;
      session = openSession(sessionEnv, turn.sessionId, turn.permissionMode ?? "default", turn.model, provider, turn.instructions, turn.account);
    }
    // Inside a provider, a model change goes to Claude Code as the provider's own model ID.
    const sdkModel = session.provider && resolved ? resolved.model.modelId : turn.model;
    if (session.busy) return json(409, { error: "a turn is already running in this session" });

    const encoder = new TextEncoder();
    let controller!: ReadableStreamDefaultController<Uint8Array>;
    const activeSession = session;
    const stream = new ReadableStream<Uint8Array>({
      start(value) { controller = value; },
      // A disconnected client does not stop the turn; it can attach again. A turn
      // nobody follows for detachMs is interrupted (see LiveSession.detach).
      cancel() { activeSession.detach(emit); },
    });
    const emit = (event: HarnessEvent) => { try { controller.enqueue(encoder.encode(`${JSON.stringify(event)}\n`)); } catch { /* disconnected client */ } };
    activeSession.runTurn(turn.message, turn.permissionMode, sdkModel, emit, turn.image)
      .then(() => { if (session.provider && resolved && session.id) support?.bindings.set(session.id, session.provider.id, `${resolved.provider.id}:${resolved.model.alias}`); })
      .catch((error) => emit({ type: "error", message: error instanceof SessionBusyError ? "A turn is already running." : "The turn could not start." }))
      .finally(() => { try { controller.close(); } catch { /* already closed */ } });
    return new Response(stream, { status: 200, headers: { "content-type": "application/x-ndjson; charset=utf-8", "cache-control": "no-store" } });
  };
}

async function readJSON(request: Request, maximum: number): Promise<unknown> {
  const text = await request.text();
  if (new TextEncoder().encode(text).byteLength > maximum) throw new Error("request too large");
  return JSON.parse(text);
}

const SENSITIVE = /SECRET|PASSWORD|API_KEY|TOKEN|ENCRYPTION|CREDENTIAL|DATABASE_URL|_DSN$|_KEY$/i; // also removes CLAUDE_CODE_SYSTEM_API_KEY from Claude Code's environment

// Claude Code signs in the way it does in a terminal or IDE. Model API keys
// would take precedence over that login, and ChenWeb's own secrets (present
// when the gateway is started through mise) are none of the agent's business.
export function claudeCodeEnv(source: Record<string, string | undefined>, useApiKey: boolean): Record<string, string | undefined> {
  const env: Record<string, string | undefined> = {};
  for (const [name, value] of Object.entries(source)) {
    if (name === "CLAUDE_CODE_GATEWAY_SECRET" || name === "CLAUDE_CODE_GATEWAY_USE_API_KEY") continue;
    const modelKey = name === "ANTHROPIC_API_KEY" || name === "ANTHROPIC_AUTH_TOKEN";
    if (modelKey ? !useApiKey : SENSITIVE.test(name)) continue;
    env[name] = value;
  }
  env.CLAUDE_AGENT_SDK_CLIENT_APP = "chenweb-harness-frontend/0.1.0";
  return env;
}

if (import.meta.main) {
  const secret = process.env.CLAUDE_CODE_GATEWAY_SECRET ?? "";
  const cwd = process.env.CLAUDE_CODE_WORKSPACE ?? "";
  if (!secret) throw new Error("CLAUDE_CODE_GATEWAY_SECRET is required");
  if (!cwd) throw new Error("CLAUDE_CODE_WORKSPACE is required (the folder Claude Code works in)");
  const idleMinutes = Number(process.env.CLAUDE_CODE_SESSION_IDLE_MINUTES ?? "30");
  const detachMinutes = Number(process.env.CLAUDE_CODE_DETACH_MINUTES ?? "10");
  const stateDir = process.env.CLAUDE_CODE_STATE_DIR ?? join(homedir(), ".config", "chenweb", "claude-code-gateway");
  const keysPath = process.env.CLAUDE_CODE_PROVIDER_KEYS_FILE ?? join(homedir(), ".config", "chenweb", "provider-keys.env");
  // Session settings files hold keys; none survives a gateway restart.
  rmSync(join(stateDir, "sessions"), { recursive: true, force: true });
  const providers: ProviderSupport = { store: new ProviderStore(join(stateDir, "providers.json")), keys: new KeyFile(keysPath), bindings: new Bindings(join(stateDir, "bindings.json")), settingsDir: join(stateDir, "sessions") };
  const accountsDir = join(stateDir, "accounts");
  const login = new ClaudeLoginManager(claudeExecutable(), () => { const e = { ...claudeCodeEnv(process.env, false) }; for (const n of ["ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CONFIG_DIR"]) delete e[n]; return e; });
  // Walled sessions (openspec walled-off-sessions): Linux only, refused elsewhere.
  const walled = walledSettings(process.env);
  let walledRouting: WalledRouting | undefined;
  if (walled) {
    const proxy = new KeyProxy();
    proxy.listen(walled.proxyAddr);
    const walls = new Walls({ settings: walled, harness: "claude-code", proxy });
    await walls.removeLeftovers();
    await startChecks(walled, ["claude", "--version"]);
    walledRouting = { walls, stateDir };
    console.log(`Claude Code sessions in workspaces are walled off in containers (image ${walled.image}, key proxy ${walled.proxyAddr})`);
  } else if (existsSync(accountsDir)) {
    // Sessions that sign-ins wrote in their own folders become readable and resumable again.
    const configDir = process.env.CLAUDE_CONFIG_DIR || join(homedir(), ".claude");
    for (const key of readdirSync(accountsDir).filter(isSignInKey)) linkSignInProjects(join(accountsDir, key), configDir);
  }
  const handler = createFolderGateway({ secret, providers, accountsDir, login, systemApiKey: process.env.CLAUDE_CODE_SYSTEM_API_KEY || undefined, environment: {
    query, cwd, env: claudeCodeEnv(process.env, process.env.CLAUDE_CODE_GATEWAY_USE_API_KEY === "1"),
    idleMs: (Number.isFinite(idleMinutes) && idleMinutes > 0 ? idleMinutes : 30) * 60_000,
    detachMs: (Number.isFinite(detachMinutes) && detachMinutes > 0 ? detachMinutes : 10) * 60_000,
  } }, walledRouting);
  const hostname = process.env.CLAUDE_CODE_GATEWAY_HOST ?? "127.0.0.1";
  const port = Number(process.env.CLAUDE_CODE_GATEWAY_PORT ?? "4318");
  Bun.serve({ hostname, port, fetch: handler, idleTimeout: 0 });
  console.log(`Claude Code gateway listening on http://${hostname}:${port} (workspace ${cwd})`);
}

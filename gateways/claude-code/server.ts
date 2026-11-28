import { getSessionInfo, getSessionMessages, listSessions, query } from "@anthropic-ai/claude-agent-sdk";
import type { SDKUserMessage } from "@anthropic-ai/claude-agent-sdk";
import { toHistoryMessage, isSessionId, validateDecision, validateTurnRequest, type HarnessEvent, type ModelOption } from "./protocol.ts";
import { ManagedEnvError, checkAnthropicSettings } from "./settingscheck.ts";
import { LiveSession, SessionBusyError, claudeCodeOptions, type SessionEnvironment, type SessionProvider } from "./session.ts";
import { KeyFile, KeyFileError, keyName } from "../common/keyfile.ts";
import { Bindings, ProviderStore, ProviderUnavailableError, TableError, activePlan, providerPrefix, providerSettingsEnv, resolveModel, writeSessionSettings, type Provider } from "./providers.ts";
import { rmSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";

// Harness front-end protocol v1 for Claude Code. ChenWeb is the only client;
// every route requires the gateway secret.
export interface SessionStoreApi {
  listSessions: typeof listSessions;
  getSessionInfo: typeof getSessionInfo;
  getSessionMessages: typeof getSessionMessages;
}
/** Third-party providers: the table, the keys, the session bindings and where session settings files go. Without it the gateway serves Anthropic only. */
export interface ProviderSupport { store: ProviderStore; keys: KeyFile; bindings: Bindings; settingsDir: string }
export interface GatewayOptions { secret: string; environment: SessionEnvironment; sessions?: SessionStoreApi; models?: () => Promise<ModelOption[]>; providers?: ProviderSupport }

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

/** What the admin page sees of one provider: plans with key status, never a key. */
function providerView(provider: Provider, keys: KeyFile) {
  const active = activePlan(provider, keys);
  return {
    id: provider.id, name: provider.name, enabled: provider.enabled, api: provider.api, models: provider.models,
    ...(provider.lastCheck ? { lastCheck: provider.lastCheck } : {}),
    plans: provider.plans.map((plan) => {
      const name = keyName(provider.id, plan.id);
      return { id: plan.id, label: plan.label, billing: plan.billing, baseUrl: plan.baseUrl, models: plan.models, keySet: keys.has(name), ...(keys.setAt(name) ? { keySetAt: keys.setAt(name) } : {}), active: active?.id === plan.id };
    }),
  };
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

export function createGatewayHandler(options: GatewayOptions): (request: Request) => Promise<Response> {
  const env = options.environment;
  const store = options.sessions ?? { listSessions, getSessionInfo, getSessionMessages };
  const live = new Map<string, LiveSession>();
  const listModels = options.models ?? (() => claudeCodeModels(env));
  let models: { list: ModelOption[]; expires: number } | undefined;

  // Only sessions Claude Code lists for the workspace folder can be read or resumed.
  const known = async (id: string) => isSessionId(id) && (live.has(id) || (await store.getSessionInfo(id, { dir: env.cwd })) !== undefined);

  const support = options.providers;
  const openSession = (resume: string | undefined, permissionMode: "default" | "acceptEdits" | "plan", model: string | undefined, provider?: SessionProvider) => {
    const session: LiveSession = new LiveSession(env, {
      resume, permissionMode, model, provider,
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

  async function providerRoutes(request: Request, path: string, support: ProviderSupport): Promise<Response> {
    if (request.method === "GET" && path === "/v1/providers") {
      return json(200, { providers: (support.store.table?.providers ?? []).map((p) => providerView(p, support.keys)), api: "anthropic-messages" });
    }
    if (request.method === "PUT" && path === "/v1/providers") {
      let body; try { body = await readJSON(request, 256 * 1024); } catch { return json(400, { error: "invalid request" }); }
      try {
        const table = support.store.replace(body);
        return json(200, { status: "ok", providers: table.providers.length });
      } catch (error) {
        if (error instanceof TableError) return json(400, { error: error.message, entry: error.entry });
        throw error;
      }
    }
    const key = path.match(/^\/v1\/providers\/([^/]+)\/plans\/([^/]+)\/key$/);
    if (key && (request.method === "PUT" || request.method === "DELETE")) {
      const providerId = decodeURIComponent(key[1]!), planId = decodeURIComponent(key[2]!);
      const provider = support.store.table?.providers.find((p) => p.id === providerId);
      if (!provider?.plans.some((plan) => plan.id === planId)) return json(404, { error: "no such provider plan" });
      const name = keyName(providerId, planId);
      try {
        if (request.method === "DELETE") { support.keys.remove(name); return json(200, { keySet: false }); }
        let body; try { body = (await readJSON(request, 16 * 1024)) as { key?: unknown }; } catch { return json(400, { error: "invalid request" }); }
        if (typeof body?.key !== "string") return json(400, { error: "key is required" });
        support.keys.set(name, body.key);
        return json(200, { keySet: true, keySetAt: support.keys.setAt(name) });
      } catch (error) {
        // The message never includes the key.
        if (error instanceof KeyFileError) return json(400, { error: error.message });
        throw error;
      }
    }
    return json(404, { error: "not found" });
  }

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

    if (path === "/v1/providers" || path.startsWith("/v1/providers/")) {
      if (!support) return json(404, { error: "providers are not configured on this gateway" });
      return providerRoutes(request, path, support);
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

    if (request.method !== "POST" || path !== "/v1/turns") return json(404, { error: "not found" });
    let turn; try { turn = validateTurnRequest(await readJSON(request, 512 * 1024)); } catch { return json(400, { error: "invalid turn request" }); }
    let session = turn.sessionId ? live.get(turn.sessionId) : undefined;
    if (turn.sessionId && !session && !(await known(turn.sessionId))) return json(404, { error: "session not found" });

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
      const provider: SessionProvider | undefined = resolved && support ? {
        id: resolved.provider.id, name: resolved.provider.name, value: `${resolved.provider.id}:${resolved.model.alias}`, modelId: resolved.model.modelId,
        secret: resolved.key, settingsFile: writeSessionSettings(support.settingsDir, providerSettingsEnv(resolved)),
      } : undefined;
      session = openSession(turn.sessionId, turn.permissionMode ?? "default", turn.model, provider);
    }
    // Inside a provider, a model change goes to Claude Code as the provider's own model ID.
    const sdkModel = session.provider && resolved ? resolved.model.modelId : turn.model;
    if (session.busy) return json(409, { error: "a turn is already running in this session" });

    const encoder = new TextEncoder();
    let controller!: ReadableStreamDefaultController<Uint8Array>;
    const activeSession = session;
    const stream = new ReadableStream<Uint8Array>({
      start(value) { controller = value; },
      // No turn runs unattended: a disconnected client interrupts it.
      cancel() { void activeSession.interrupt(); },
    });
    const emit = (event: HarnessEvent) => { try { controller.enqueue(encoder.encode(`${JSON.stringify(event)}\n`)); } catch { /* disconnected client */ } };
    activeSession.runTurn(turn.message, turn.permissionMode, sdkModel, emit)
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

const SENSITIVE = /SECRET|PASSWORD|API_KEY|TOKEN|ENCRYPTION|CREDENTIAL|DATABASE_URL|_DSN$|_KEY$/i;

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
  const stateDir = process.env.CLAUDE_CODE_STATE_DIR ?? join(homedir(), ".config", "chenweb", "claude-code-gateway");
  const keysPath = process.env.CLAUDE_CODE_PROVIDER_KEYS_FILE ?? join(homedir(), ".config", "chenweb", "provider-keys.env");
  // Session settings files hold keys; none survives a gateway restart.
  rmSync(join(stateDir, "sessions"), { recursive: true, force: true });
  const providers: ProviderSupport = { store: new ProviderStore(join(stateDir, "providers.json")), keys: new KeyFile(keysPath), bindings: new Bindings(join(stateDir, "bindings.json")), settingsDir: join(stateDir, "sessions") };
  const handler = createGatewayHandler({ secret, providers, environment: {
    query, cwd, env: claudeCodeEnv(process.env, process.env.CLAUDE_CODE_GATEWAY_USE_API_KEY === "1"),
    idleMs: (Number.isFinite(idleMinutes) && idleMinutes > 0 ? idleMinutes : 30) * 60_000,
  } });
  const hostname = process.env.CLAUDE_CODE_GATEWAY_HOST ?? "127.0.0.1";
  const port = Number(process.env.CLAUDE_CODE_GATEWAY_PORT ?? "4318");
  Bun.serve({ hostname, port, fetch: handler, idleTimeout: 0 });
  console.log(`Claude Code gateway listening on http://${hostname}:${port} (workspace ${cwd})`);
}

import { TurnRelay } from "../common/turnrelay.ts";
import { validatePageActionAnswer } from "../common/page-actions.ts";
import { runProviderCheck } from "../common/provider-check.ts";
import { homedir } from "node:os";
import { KeyFile } from "../common/keyfile.ts";
import { ProviderStore, ProviderUnavailableError } from "../common/providers.ts";
import { providerRoutes } from "../common/provider-routes.ts";
import { providerModels, providerProcess, scrub, type ProviderSupport } from "./providers.ts";
import { realpathSync } from "node:fs";
import { readdir, access } from "node:fs/promises";
import { join } from "node:path";
import { appServer } from "./appserver.ts";
import { routeByFolder, type WalledRouting } from "../common/folders.ts";
import { KeyProxy } from "../common/keyproxy.ts";
import { Walls, startChecks, walledSettings } from "../common/walled.ts";
import { walledHarness } from "./walled.ts";
import { CodexHarness, SessionBusyError, ProviderConflictError } from "./harness.ts";
import { AccountError, UsageCache, accountId, limitMessage, validateAccount, type Account, type Usage } from "../common/accounts.ts";
import { LoginManager, readCodexUsage, reachedLimit } from "./subscription.ts";
import type { Connect } from "./appserver.ts";
import { accountHome } from "./accounts.ts";
import { isSessionId, validateDecision, validateTurnRequest, type HarnessEvent, type ModelOption } from "./protocol.ts";

// Harness front-end protocol v1 for Codex. ChenWeb is the only client; every
// route requires the gateway secret.
/** harnessFor gives the harness that runs a turn on an account, or throws AccountError; without it every turn uses harness. */
export interface GatewayOptions { secret: string; harness: CodexHarness; models?: () => Promise<ModelOption[]>; providers?: ProviderSupport; detachMs?: number; harnessFor?: (account: Account | undefined) => CodexHarness; allHarnesses?: () => CodexHarness[]; subscription?: SubscriptionSupport }

/** What the gateway needs to sign in and read usage for an own Codex subscription: the account's home, and an app-server in it. */
export interface SubscriptionSupport { home: (account: Account, forLogin: boolean) => string; connect: (home: string) => Connect }

const MODELS_TTL_MS = 10 * 60_000;

const json = (status: number, value: unknown) => new Response(JSON.stringify(value), { status, headers: { "content-type": "application/json" } });
const intParam = (url: URL, name: string, fallback: number, max: number) => {
  const value = Number(url.searchParams.get(name) ?? fallback);
  return Number.isInteger(value) && value >= 0 ? Math.min(value, max) : fallback;
};

export function createGatewayHandler(options: GatewayOptions): (request: Request) => Promise<Response> {
  const harness = options.harness;
  const relay = new TurnRelay(options.detachMs);
  const listModels = options.models ?? (() => harness.models());
  let models: { list: ModelOption[]; expires: number } | undefined;

  // Only threads Codex keeps for the workspace folder can be read or resumed.
  const known = async (id: string) => isSessionId(id) && (await harness.known(id));
  // The harness that holds a live session, whichever account started it.
  const sub = options.subscription;
  const login = sub ? new LoginManager(sub.connect) : undefined;
  const usageCache = new UsageCache(15_000);
  const isOwnSubscription = (a: Account | undefined): a is Account => !!a && a.mode === "own" && a.kind === "subscription";
  const usageOf = (account: Account): Promise<Usage> => usageCache.get(accountId(account), () => readCodexUsage(sub!.connect(sub!.home(account, false))));
  const holder = (id: string) => (options.allHarnesses?.() ?? [harness]).find((h) => h.isLive(id)) ?? harness;

  return async (request) => {
    if (!options.secret || request.headers.get("authorization") !== `Bearer ${options.secret}`) return json(401, { error: "unauthorized" });
    const url = new URL(request.url);
    const path = url.pathname;
    if (request.method === "GET" && path === "/health") return json(200, { status: "ok", harness: "codex", cwd: harness.cwd });

    if (path === "/v1/providers" || path.startsWith("/v1/providers/")) {
      if (!options.providers) return json(404, { error: "providers are not configured on this gateway" });
      return providerRoutes(request, path, { ...options.providers, check: (provider) => runProviderCheck("codex", provider, options.providers!.keys) });
    }

    if (request.method === "GET" && path === "/v1/skills") {
      try {
        const root = join(harness.cwd, ".agents", "skills");
        const entries = await readdir(root);
        const skills = await Promise.all(entries.filter((name) => /^[a-zA-Z0-9_-]+$/.test(name)).map(async (name) => {
          try { await access(join(root, name, "SKILL.md")); return name; } catch { return null; }
        }));
        return json(200, { skills: skills.filter((name) => name !== null).sort() });
      } catch (error) {
        console.error("Could not list workspace skills", error);
        return json(502, { error: "Could not list workspace skills" });
      }
    }

    if (request.method === "POST" && (path === "/v1/usage" || path === "/v1/login/start" || path === "/v1/login/state")) {
      let account: Account | undefined; try { account = validateAccount((await readJSON(request, 64 * 1024) as { account?: unknown }).account); } catch { return json(400, { error: "invalid account (MID-20261201-81)" }); }
      try {
        if (path === "/v1/usage") {
          // Only a subscription has plan limits; an API key is paid by use.
          if (!sub || !isOwnSubscription(account)) return json(200, { available: false, windows: [], readAt: new Date().toISOString(), reason: "no_plan_limits" });
          return json(200, await usageOf(account));
        }
        if (!sub || !login || !isOwnSubscription(account)) return json(400, { error: "Signing in applies to your own Codex subscription only (MID-20261201-88)" });
        const home = sub.home(account, true);
        return json(200, path === "/v1/login/start" ? await login.start(home) : await login.state(home));
      } catch (error) {
        if (error instanceof AccountError) return json(error.status, { code: error.code, error: error.message });
        console.error("Codex subscription request failed", error);
        return json(502, { error: "Codex did not answer for this subscription (MID-20261201-94)" });
      }
    }

    if (request.method === "GET" && path === "/v1/models") {
      const provided = providerModels(options.providers);
      let unavailable = false;
      if (!models || models.expires < Date.now()) {
        try { models = { list: await listModels(), expires: Date.now() + MODELS_TTL_MS }; } catch (error) {
          unavailable = true;
          console.error("Codex did not list its models:", error, "(MID-20261205-04)");
          if (!provided.length) return json(502, { error: "Codex did not list its models" });
        }
      }
      return json(200, { models: [...(unavailable ? [] : models?.list ?? []), ...provided], ...(options.providers ? { openai: unavailable ? "unavailable" : "ok" } : {}) });
    }

    if (request.method === "GET" && path === "/v1/sessions") {
      try {
        return json(200, { sessions: await harness.listSessions(intParam(url, "limit", 50, 200), intParam(url, "offset", 0, 100_000)) });
      } catch (error) {
        console.error("Codex did not list its sessions:", error, "(MID-20261205-15)");
        const raw = error instanceof Error ? error.message : String(error);
        const detail = options.providers?.keys.redact(raw) ?? raw;
        return json(502, { error: "Codex did not list its sessions", detail });
      }
    }

    const messages = path.match(/^\/v1\/sessions\/([^/]+)\/messages$/);
    if (request.method === "GET" && messages) {
      const id = decodeURIComponent(messages[1]!);
      const history = isSessionId(id) ? await harness.history(id, intParam(url, "limit", 200, 1000), intParam(url, "offset", 0, 1_000_000)) : undefined;
      if (!history) return json(404, { error: "session not found" });
      return json(200, { sessionId: id, messages: history });
    }

    const interrupt = path.match(/^\/v1\/sessions\/([^/]+)\/interrupt$/);
    if (request.method === "POST" && interrupt) {
      const interrupted = await holder(decodeURIComponent(interrupt[1]!)).interrupt(decodeURIComponent(interrupt[1]!));
      return json(interrupted ? 202 : 404, { status: interrupted ? "interrupt_requested" : "not_running" });
    }

    const permission = path.match(/^\/v1\/sessions\/([^/]+)\/permissions\/([^/]+)$/);
    if (request.method === "POST" && permission) {
      let decision; try { decision = validateDecision(await readJSON(request, 64 * 1024)); } catch { return json(400, { error: "invalid decision" }); }
      const resolved = holder(decodeURIComponent(permission[1]!)).decide(decodeURIComponent(permission[1]!), decodeURIComponent(permission[2]!), decision);
      return json(resolved ? 200 : 404, { status: resolved ? "resolved" : "not_found" });
    }

    const pageAction = path.match(/^\/v1\/sessions\/([^/]+)\/page-actions\/([^/]+)$/);
    if (request.method === "POST" && pageAction) {
      let answer;
      try { answer = validatePageActionAnswer(await readJSON(request, 16 * 1024)); } catch {
        return json(400, { error: "invalid page action answer: expected { ok: boolean, message: string } (MID-20261217-48)" });
      }
      const resolved = holder(decodeURIComponent(pageAction[1]!)).answerPageAction(decodeURIComponent(pageAction[1]!), decodeURIComponent(pageAction[2]!), answer);
      return json(resolved ? 200 : 404, { status: resolved ? "resolved" : "not_found" });
    }

    const followed = path.match(/^\/v1\/sessions\/([^/]+)\/events$/);
    if (request.method === "GET" && followed) {
      const after = Number(url.searchParams.get("after") ?? "-1");
      if (!Number.isInteger(after) || after < -1) return json(400, { error: "after must be an event number or -1 (MID-20261128-37)" });
      const attached = relay.attach(decodeURIComponent(followed[1]!), after);
      if (!attached) return json(404, { error: "no running or finished turn to attach to (MID-20261128-39)" });
      return attached;
    }

    if (request.method !== "POST" || path !== "/v1/turns") return json(404, { error: "not found" });
    let turn; try { turn = validateTurnRequest(await readJSON(request, 512 * 1024)); } catch (e) { console.error("turn request rejected MID-20261128-44:", e instanceof Error ? e.message : e); return json(400, { error: `invalid turn request: ${e instanceof Error ? e.message : "unreadable body"} (MID-20261128-44)` }); }
    // The harness for this turn's account. A session started on another account is released there
    // and resumed here, so a changed mode or key takes effect on the next turn.
    let run: CodexHarness;
    try { run = options.harnessFor ? options.harnessFor(turn.account) : harness; } catch (error) {
      if (error instanceof AccountError) return json(error.status, { code: error.code, error: error.message });
      throw error;
    }
    // Warn and stop at the subscription's limit; never move the message to another account.
    if (sub && isOwnSubscription(turn.account)) {
      let usage: Usage | undefined; try { usage = await usageOf(turn.account); } catch { /* an unreadable meter does not block the turn */ }
      const reached = usage && reachedLimit(usage);
      if (reached) return json(429, { code: "usage_limit", error: limitMessage(reached.name, reached.resetsAt, "MID-20261201-56") });
    }
    if (turn.sessionId) {
      const current = holder(turn.sessionId);
      if (current.isBusy(turn.sessionId)) return json(409, { error: "a turn is already running in this session" });
      if (current !== run && current.isLive(turn.sessionId)) current.release(turn.sessionId);
    }
    if (turn.sessionId && !run.isLive(turn.sessionId)) {
      let found; try { found = await known(turn.sessionId); } catch { return json(502, { error: "Codex is unavailable" }); }
      if (!found) return json(404, { error: "session not found" });
    }

    try { await run.prepare(turn); } catch (error) {
      if (error instanceof ProviderConflictError) return json(409, { error: error.message });
      if (error instanceof ProviderUnavailableError) return json(422, { error: error.message, provider: error.providerId });
      return json(502, { error: "Codex is unavailable" });
    }

    // A disconnected client does not stop the turn; it can attach again (see TurnRelay).
    return relay.start(turn.sessionId, (emit, signal) => run.runTurn(turn, emit, signal)
      .catch((error) => emit({ type: "error", message: error instanceof SessionBusyError ? "A turn is already running." : "The turn could not start." })));
  };
}

async function readJSON(request: Request, maximum: number): Promise<unknown> {
  const text = await request.text();
  if (new TextEncoder().encode(text).byteLength > maximum) throw new Error("request too large");
  return JSON.parse(text);
}

const SENSITIVE = /SECRET|PASSWORD|API_KEY|TOKEN|ENCRYPTION|CREDENTIAL|DATABASE_URL|_DSN$|_KEY$/i;

// Codex signs in the way it does in a terminal or IDE (~/.codex/auth.json).
// API keys would bypass that login, and ChenWeb's own secrets (present when
// the gateway is started through mise) are none of the agent's business.
export function codexEnv(source: Record<string, string | undefined>): Record<string, string | undefined> {
  const env: Record<string, string | undefined> = {};
  for (const [name, value] of Object.entries(source)) {
    if (name === "CODEX_GATEWAY_SECRET" || SENSITIVE.test(name)) continue;
    env[name] = value;
  }
  return env;
}

if (import.meta.main) {
  const secret = process.env.CODEX_GATEWAY_SECRET ?? "";
  if (!secret) throw new Error("CODEX_GATEWAY_SECRET is required");
  if (!process.env.CODEX_WORKSPACE) throw new Error("CODEX_WORKSPACE is required (the folder Codex works in)");
  // Codex records each thread's folder as a resolved path.
  const cwd = realpathSync(process.env.CODEX_WORKSPACE);
  const idleMinutes = Number(process.env.CODEX_SESSION_IDLE_MINUTES ?? "30");
  const detachMinutes = Number(process.env.CODEX_DETACH_MINUTES ?? "10");
  const stateDir = process.env.CODEX_GATEWAY_STATE_DIR ?? join(homedir(), ".config", "chenweb", "codex-gateway");
  const providers: ProviderSupport = { store: new ProviderStore(join(stateDir, "providers.json"), "responses"), keys: new KeyFile(process.env.CODEX_PROVIDER_KEYS_FILE ?? join(homedir(), ".config", "chenweb", "provider-keys.env")), stateDir };
  const bin = process.env.CODEX_BIN || "codex";
  const env = codexEnv(process.env);
  // Codex reads AGENTS.md; a workspace's guidance is in CLAUDE.md (openspec chat-workspaces).
  const docs = { project_doc_fallback_filenames: ["CLAUDE.md"] };
  const detachMs = (Number.isFinite(detachMinutes) && detachMinutes > 0 ? detachMinutes : 10) * 60_000;
  const harnesses: CodexHarness[] = [];
  const sharedHome = process.env.CODEX_HOME ?? join(homedir(), ".codex");
  const systemApiKey = process.env.CODEX_SYSTEM_API_KEY || undefined;
  // One harness per session folder and account; ChenWeb names the folder, the configured one is the default.
  const makeHarness = (folder: string, home?: string) => {
    const real = realpathSync(folder);
    const homeEnv = home ? { ...env, CODEX_HOME: home } : env;
    const harness = new CodexHarness({
      providers,
      connectProvider: (r) => {
        const started = providerProcess(r, stateDir, env);
        return appServer({ bin, cwd: real, ...started, config: { ...started.config, ...docs }, scrub: (text) => scrub(text, r.key) });
      },
      connect: appServer({ bin, cwd: real, env: homeEnv, config: docs }),
      cwd: real, idleMs: (Number.isFinite(idleMinutes) && idleMinutes > 0 ? idleMinutes : 30) * 60_000,
    });
    harnesses.push(harness);
    return harness;
  };
  // Walled sessions (openspec walled-off-sessions): Linux only, refused elsewhere.
  const walled = walledSettings(process.env);
  let walledRouting: WalledRouting | undefined;
  if (walled) {
    const proxy = new KeyProxy();
    proxy.listen(walled.proxyAddr);
    const walls = new Walls({ settings: walled, harness: "codex", proxy });
    await walls.removeLeftovers();
    await startChecks(walled, ["codex", "--version"]);
    walledRouting = { walls, stateDir };
    console.log(`Codex sessions in workspaces are walled off in containers (image ${walled.image}, key proxy ${walled.proxyAddr})`);
  }
  const idleMs = (Number.isFinite(idleMinutes) && idleMinutes > 0 ? idleMinutes : 30) * 60_000;
  const hostname = process.env.CODEX_GATEWAY_HOST ?? "127.0.0.1";
  const port = Number(process.env.CODEX_GATEWAY_PORT ?? "4319");
  Bun.serve({ hostname, port, fetch: routeByFolder(secret, cwd, (folder, walledFolder) => {
    if (walledFolder) {
      // A walled workspace: every app-server runs in its container (one harness per account, as unwalled).
      const options = { folder, walled: walledFolder, docs, stateDir, systemApiKey, providers, idleMs };
      const base = walledHarness(options, undefined, true);
      harnesses.push(base);
      const byAccount = new Map<string, CodexHarness>();
      return createGatewayHandler({ secret, harness: base, providers, detachMs,
        allHarnesses: () => [base, ...byAccount.values()],
        harnessFor: (account) => {
          const id = accountId(account);
          if (!byAccount.has(id)) { const made = walledHarness(options, account); harnesses.push(made); byAccount.set(id, made); }
          return byAccount.get(id)!;
        } });
    }
    const base = makeHarness(folder);
    const byAccount = new Map<string, CodexHarness>();
    return createGatewayHandler({ secret, harness: base, providers, detachMs,
      subscription: { home: (account, forLogin) => accountHome({ stateDir, sharedHome, systemApiKey, account, forLogin })!,
        connect: (home) => appServer({ bin, cwd: realpathSync(folder), env: { ...env, CODEX_HOME: home }, config: docs }) },
      allHarnesses: () => [base, ...byAccount.values()],
      harnessFor: (account) => {
        const home = accountHome({ stateDir, sharedHome, systemApiKey, account });
        if (!home) return base;
        const id = accountId(account);
        if (!byAccount.has(id)) byAccount.set(id, makeHarness(folder, home));
        return byAccount.get(id)!;
      } });
  }, walledRouting), idleTimeout: 0 });
  const closeAll = () => { for (const harness of harnesses) harness.close(); process.exit(0); };
  process.on("SIGINT", closeAll);
  process.on("SIGTERM", closeAll);
  console.log(`Codex gateway listening on http://${hostname}:${port} (workspace ${cwd})`);
}

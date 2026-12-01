import { TurnRelay } from "../common/turnrelay.ts";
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
import { routeByFolder } from "../common/folders.ts";
import { CodexHarness, SessionBusyError, ProviderConflictError } from "./harness.ts";
import { isSessionId, validateDecision, validateTurnRequest, type HarnessEvent, type ModelOption } from "./protocol.ts";

// Harness front-end protocol v1 for Codex. ChenWeb is the only client; every
// route requires the gateway secret.
export interface GatewayOptions { secret: string; harness: CodexHarness; models?: () => Promise<ModelOption[]>; providers?: ProviderSupport; detachMs?: number }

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

    if (request.method === "GET" && path === "/v1/models") {
      const provided = providerModels(options.providers);
      let unavailable = false;
      if (!models || models.expires < Date.now()) {
        try { models = { list: await listModels(), expires: Date.now() + MODELS_TTL_MS }; } catch { unavailable = true; if (!provided.length) return json(502, { error: "Codex did not list its models" }); }
      }
      return json(200, { models: [...(unavailable ? [] : models?.list ?? []), ...provided], ...(options.providers ? { openai: unavailable ? "unavailable" : "ok" } : {}) });
    }

    if (request.method === "GET" && path === "/v1/sessions") {
      try {
        return json(200, { sessions: await harness.listSessions(intParam(url, "limit", 50, 200), intParam(url, "offset", 0, 100_000)) });
      } catch { return json(502, { error: "Codex did not list its sessions" }); }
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
      const interrupted = await harness.interrupt(decodeURIComponent(interrupt[1]!));
      return json(interrupted ? 202 : 404, { status: interrupted ? "interrupt_requested" : "not_running" });
    }

    const permission = path.match(/^\/v1\/sessions\/([^/]+)\/permissions\/([^/]+)$/);
    if (request.method === "POST" && permission) {
      let decision; try { decision = validateDecision(await readJSON(request, 64 * 1024)); } catch { return json(400, { error: "invalid decision" }); }
      const resolved = harness.decide(decodeURIComponent(permission[1]!), decodeURIComponent(permission[2]!), decision);
      return json(resolved ? 200 : 404, { status: resolved ? "resolved" : "not_found" });
    }

    const followed = path.match(/^\/v1\/sessions\/([^/]+)\/events$/);
    if (request.method === "GET" && followed) {
      const after = Number(url.searchParams.get("after") ?? "-1");
      if (!Number.isInteger(after) || after < -1) return json(400, { error: "after must be an event number or -1 (MID-20261128-01)" });
      const attached = relay.attach(decodeURIComponent(followed[1]!), after);
      if (!attached) return json(404, { error: "no running or finished turn to attach to (MID-20261128-03)" });
      return attached;
    }

    if (request.method !== "POST" || path !== "/v1/turns") return json(404, { error: "not found" });
    let turn; try { turn = validateTurnRequest(await readJSON(request, 512 * 1024)); } catch (e) { console.error("turn request rejected MID-20261128-08:", e instanceof Error ? e.message : e); return json(400, { error: `invalid turn request: ${e instanceof Error ? e.message : "unreadable body"} (MID-20261128-08)` }); }
    if (turn.sessionId && harness.isBusy(turn.sessionId)) return json(409, { error: "a turn is already running in this session" });
    if (turn.sessionId && !harness.isLive(turn.sessionId)) {
      let found; try { found = await known(turn.sessionId); } catch { return json(502, { error: "Codex is unavailable" }); }
      if (!found) return json(404, { error: "session not found" });
    }

    try { await harness.prepare(turn); } catch (error) {
      if (error instanceof ProviderConflictError) return json(409, { error: error.message });
      if (error instanceof ProviderUnavailableError) return json(422, { error: error.message, provider: error.providerId });
      return json(502, { error: "Codex is unavailable" });
    }

    // A disconnected client does not stop the turn; it can attach again (see TurnRelay).
    return relay.start(turn.sessionId, (emit, signal) => harness.runTurn(turn, emit, signal)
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
  // One harness per session folder; ChenWeb names the folder, the configured one is the default.
  const makeHarness = (folder: string) => {
    const real = realpathSync(folder);
    const harness = new CodexHarness({
      providers,
      connectProvider: (r) => {
        const started = providerProcess(r, stateDir, env);
        return appServer({ bin, cwd: real, ...started, config: { ...started.config, ...docs }, scrub: (text) => scrub(text, r.key) });
      },
      connect: appServer({ bin, cwd: real, env, config: docs }),
      cwd: real, idleMs: (Number.isFinite(idleMinutes) && idleMinutes > 0 ? idleMinutes : 30) * 60_000,
    });
    harnesses.push(harness);
    return harness;
  };
  const hostname = process.env.CODEX_GATEWAY_HOST ?? "127.0.0.1";
  const port = Number(process.env.CODEX_GATEWAY_PORT ?? "4319");
  Bun.serve({ hostname, port, fetch: routeByFolder(secret, cwd, (folder) => createGatewayHandler({ secret, harness: makeHarness(folder), providers, detachMs })), idleTimeout: 0 });
  const closeAll = () => { for (const harness of harnesses) harness.close(); process.exit(0); };
  process.on("SIGINT", closeAll);
  process.on("SIGTERM", closeAll);
  console.log(`Codex gateway listening on http://${hostname}:${port} (workspace ${cwd})`);
}

import { TurnRelay } from "../common/turnrelay.ts";
import { readOnlyProfiles } from "../common/pi-ai-profile.ts";
import { routeByFolder, type WalledFolder, type WalledRouting } from "../common/folders.ts";
import { KeyProxy } from "../common/keyproxy.ts";
import { Walls, startChecks, walledSettings } from "../common/walled.ts";
import { walledAcp } from "./walled.ts";
import { realpathSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { acpServer } from "./acp.ts";
import { validatePageActionAnswer } from "../common/page-actions.ts";
import { DeepSeekHarness, SessionBusyError } from "./harness.ts";
import { isSessionId, validateDecision, validateTurnRequest, type HarnessEvent, type ModelOption } from "./protocol.ts";
import { UnsupportedLogError } from "./sessionlog.ts";

// Harness front-end protocol v1 for DeepSeek Harness. ChenWeb is the only
// client; every route requires the gateway secret.
export interface GatewayOptions { secret: string; harness: DeepSeekHarness; models?: () => Promise<ModelOption[]>; detachMs?: number }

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

  return async (request) => {
    if (!options.secret || request.headers.get("authorization") !== `Bearer ${options.secret}`) return json(401, { error: "unauthorized" });
    const url = new URL(request.url);
    const path = url.pathname;
    if (request.method === "GET" && path === "/health") return json(200, { status: "ok", harness: "deepseek-harness", cwd: harness.cwd });

    if (path === "/v1/providers" || path.startsWith("/v1/providers/")) return readOnlyProfiles(request, listModels);

    if (request.method === "GET" && path === "/v1/models") {
      if (!models || models.expires < Date.now()) {
        try { models = { list: await listModels(), expires: Date.now() + MODELS_TTL_MS }; } catch (error) {
          console.error("DeepSeek Harness did not list its models:", error, "(MID-20261205-44)");
          return json(502, { error: "DeepSeek Harness did not list its models" });
        }
      }
      return json(200, { models: models.list });
    }

    if (request.method === "GET" && path === "/v1/sessions") {
      try {
        return json(200, { sessions: await harness.listSessions(intParam(url, "limit", 50, 200), intParam(url, "offset", 0, 100_000)) });
      } catch (error) {
        console.error("DeepSeek Harness did not list its sessions:", error, "(MID-20261205-55)");
        return json(502, { error: "DeepSeek Harness did not list its sessions" });
      }
    }

    const messages = path.match(/^\/v1\/sessions\/([^/]+)\/messages$/);
    if (request.method === "GET" && messages) {
      const id = decodeURIComponent(messages[1]!);
      let history;
      try {
        history = isSessionId(id) ? harness.history(id, intParam(url, "limit", 200, 1000), intParam(url, "offset", 0, 1_000_000)) : undefined;
      } catch (error) {
        return json(502, { error: error instanceof UnsupportedLogError ? error.message : "DeepSeek Harness's session log could not be read" });
      }
      if (!history) return json(404, { error: "session not found" });
      return json(200, { sessionId: id, messages: history });
    }

    const interrupt = path.match(/^\/v1\/sessions\/([^/]+)\/interrupt$/);
    if (request.method === "POST" && interrupt) {
      const interrupted = harness.interrupt(decodeURIComponent(interrupt[1]!));
      return json(interrupted ? 202 : 404, { status: interrupted ? "interrupt_requested" : "not_running" });
    }

    const permission = path.match(/^\/v1\/sessions\/([^/]+)\/permissions\/([^/]+)$/);
    if (request.method === "POST" && permission) {
      let decision; try { decision = validateDecision(await readJSON(request, 64 * 1024)); } catch { return json(400, { error: "invalid decision" }); }
      const resolved = harness.decide(decodeURIComponent(permission[1]!), decodeURIComponent(permission[2]!), decision);
      return json(resolved ? 200 : 404, { status: resolved ? "resolved" : "not_found" });
    }

    const pageAction = path.match(/^\/v1\/sessions\/([^/]+)\/page-actions\/([^/]+)$/);
    if (request.method === "POST" && pageAction) {
      let answer;
      try { answer = validatePageActionAnswer(await readJSON(request, 16 * 1024)); } catch {
        return json(400, { error: "invalid page action answer: expected { ok: boolean, message: string } (MID-20261217-91)" });
      }
      const resolved = harness.answerPageAction(decodeURIComponent(pageAction[1]!), decodeURIComponent(pageAction[2]!), answer);
      return json(resolved ? 200 : 404, { status: resolved ? "resolved" : "not_found" });
    }

    const followed = path.match(/^\/v1\/sessions\/([^/]+)\/events$/);
    if (request.method === "GET" && followed) {
      const after = Number(url.searchParams.get("after") ?? "-1");
      if (!Number.isInteger(after) || after < -1) return json(400, { error: "after must be an event number or -1 (MID-20261128-83)" });
      const attached = relay.attach(decodeURIComponent(followed[1]!), after);
      if (!attached) return json(404, { error: "no running or finished turn to attach to (MID-20261128-85)" });
      return attached;
    }

    if (request.method !== "POST" || path !== "/v1/turns") return json(404, { error: "not found" });
    let turn; try { turn = validateTurnRequest(await readJSON(request, 512 * 1024)); } catch (e) { console.error("turn request rejected MID-20261128-90:", e instanceof Error ? e.message : e); return json(400, { error: `invalid turn request: ${e instanceof Error ? e.message : "unreadable body"} (MID-20261128-90)` }); }
    if (turn.sessionId && harness.isBusy(turn.sessionId)) return json(409, { error: "a turn is already running in this session" });
    // Only sessions dsh recorded for the workspace folder can be resumed.
    if (turn.sessionId && !harness.known(turn.sessionId)) return json(404, { error: "session not found" });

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

// dsh signs in with its own stored login (~/.dsh/.credentials.yaml, then
// ~/.dsh/.env). Keys in the environment would override that login, ChenWeb's
// own secrets (present when the gateway is started through mise) are none of
// the agent's business, and the gateway's settings are not dsh's.
export function dshEnv(source: Record<string, string | undefined>): Record<string, string | undefined> {
  const env: Record<string, string | undefined> = {};
  for (const [name, value] of Object.entries(source)) {
    if (name.startsWith("DEEPSEEK_HARNESS_") || SENSITIVE.test(name)) continue;
    env[name] = value;
  }
  return env;
}

/** dsh's session-log root, as its shipped profiles configure it. */
export const sessionsRoot = (env: Record<string, string | undefined>) => join(env.DSH_HOME || join(homedir(), ".dsh"), "sessions");

if (import.meta.main) {
  const secret = process.env.DEEPSEEK_HARNESS_GATEWAY_SECRET ?? "";
  if (!secret) throw new Error("DEEPSEEK_HARNESS_GATEWAY_SECRET is required");
  if (!process.env.DEEPSEEK_HARNESS_WORKSPACE) throw new Error("DEEPSEEK_HARNESS_WORKSPACE is required (the folder DeepSeek Harness works in)");
  // dsh records each session's folder as a resolved path.
  const cwd = realpathSync(process.env.DEEPSEEK_HARNESS_WORKSPACE);
  const idleMinutes = Number(process.env.DEEPSEEK_HARNESS_SESSION_IDLE_MINUTES ?? "30");
  const detachMinutes = Number(process.env.DEEPSEEK_HARNESS_DETACH_MINUTES ?? "10");
  const harnesses: DeepSeekHarness[] = [];
  // One harness per session folder (openspec chat-workspaces); the configured folder is the
  // default. dsh has no way to add instructions, so SemOS's guidance is not passed on.
  const makeHarness = (folder: string) => {
    const real = realpathSync(folder);
    const harness = new DeepSeekHarness({
      connect: acpServer({ bin: process.env.DEEPSEEK_HARNESS_BIN || "dsh", cwd: real, env: dshEnv(process.env) }),
      cwd: real, sessionsRoot: sessionsRoot(process.env), idleMs: (Number.isFinite(idleMinutes) && idleMinutes > 0 ? idleMinutes : 30) * 60_000,
    });
    harnesses.push(harness);
    return harness;
  };
  const detachMs = (Number.isFinite(detachMinutes) && detachMinutes > 0 ? detachMinutes : 10) * 60_000;
  // Walled sessions (openspec walled-off-sessions): Linux only, refused elsewhere.
  const walled = walledSettings(process.env);
  let walledRouting: WalledRouting | undefined;
  const walledKey = process.env.DEEPSEEK_HARNESS_SYSTEM_API_KEY || undefined;
  if (walled) {
    const proxy = new KeyProxy();
    proxy.listen(walled.proxyAddr);
    const walls = new Walls({ settings: walled, harness: "deepseek-harness", proxy });
    await walls.removeLeftovers();
    await startChecks(walled, ["dsh", "--version"]);
    walledRouting = { walls, stateDir: process.env.DEEPSEEK_HARNESS_STATE_DIR ?? join(homedir(), ".config", "chenweb", "deepseek-harness-gateway") };
    if (!walledKey) console.error("DEEPSEEK_HARNESS_SYSTEM_API_KEY is not set: walled DeepSeek Harness sessions will be refused (MID-20261202-57)");
    console.log(`DeepSeek Harness sessions in workspaces are walled off in containers (image ${walled.image}, key proxy ${walled.proxyAddr})`);
  }
  const makeWalledHandler = (folder: string, walledFolder: WalledFolder) => {
    if (!walledKey) return async () => Response.json({ error: "DeepSeek Harness has no API key for walled sessions; ask an administrator to set DEEPSEEK_HARNESS_SYSTEM_API_KEY (MID-20261202-61)" }, { status: 503 });
    const harness = new DeepSeekHarness({
      connect: walledAcp({ folder, walled: walledFolder, gatewayDshHome: process.env.DSH_HOME || join(homedir(), ".dsh"), apiKey: walledKey }),
      cwd: folder, sessionsRoot: join(walledFolder.home, ".dsh", "sessions"), idleMs: (Number.isFinite(idleMinutes) && idleMinutes > 0 ? idleMinutes : 30) * 60_000,
    });
    harnesses.push(harness);
    return createGatewayHandler({ secret, harness, detachMs });
  };
  const hostname = process.env.DEEPSEEK_HARNESS_GATEWAY_HOST ?? "127.0.0.1";
  const port = Number(process.env.DEEPSEEK_HARNESS_GATEWAY_PORT ?? "4320");
  Bun.serve({ hostname, port, fetch: routeByFolder(secret, cwd, (folder, walledFolder) => walledFolder ? makeWalledHandler(folder, walledFolder) : createGatewayHandler({ secret, harness: makeHarness(folder), detachMs }), walledRouting), idleTimeout: 0 });
  const closeAll = () => { for (const harness of harnesses) harness.close(); process.exit(0); };
  process.on("SIGINT", closeAll);
  process.on("SIGTERM", closeAll);
  console.log(`DeepSeek Harness gateway listening on http://${hostname}:${port} (workspace ${cwd})`);
}

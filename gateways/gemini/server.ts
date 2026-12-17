import { realpathSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { accountId, validateAccount } from "../common/accounts.ts";
import { checkFolder } from "../common/folders.ts";
import { validatePageActionAnswer } from "../common/page-actions.ts";
import { BadRequestError, GeminiHarness } from "./harness.ts";

export interface Options {
  secret: string;
  cwd: string;
  root?: string;
  agy?: string;
  gemini?: string;
  systemKey?: string;
  fetchModels?: (url: URL, init: RequestInit) => Promise<Response>;
}

// Only the authenticated Go relay chooses the user namespace and credential.
// A subscription uses an opaque login handle, never an API key.
export function geminiGateway(options: Options) {
  const homes = new Map<string, GeminiHarness>();
  const root = options.root || join(homedir(), ".config", "chenweb", "gemini");
  const agy = options.agy || Bun.which("agy") || join(homedir(), ".local/bin/agy");
  return async (request: Request): Promise<Response> => {
    if (!options.secret || request.headers.get("authorization") !== "Bearer " + options.secret || request.headers.has("X-SemOS-Wall")) return new Response(null, { status: 403 });
    const url = new URL(request.url);
    if (url.pathname === "/health") return Response.json({ status: "ok", harness: "gemini" });
    const match = url.pathname.match(/^\/([a-f0-9]{64})(?:\/(system|(?:subscription|api_key):[a-f0-9]{16}))?(\/v1\/.+)$/);
    if (!match) return new Response(null, { status: 404 });
    const [, user, fingerprint, path] = match;
    url.pathname = path!;
    const login = /^\/v1\/login\/(start|state|code)$/.test(url.pathname);
    try {
      const requiresAccount = login || path === "/v1/models" || path === "/v1/turns";
      if (requiresAccount && request.method !== "POST") return new Response(null, { status: 405 });
      const body = requiresAccount ? await request.json() as { account?: unknown; code?: string; cwd?: string } : undefined;
      const account = validateAccount(body?.account);
      const scope = login ? accountId(account) : fingerprint;
      if (!scope || (requiresAccount && (!account || accountId(account) !== scope))) throw new Error();
      const subscription = scope.startsWith("subscription:");
      if (login && !subscription) throw new Error();
      if (path === "/v1/usage") return Response.json({ available: false, windows: [] });
      if (path === "/v1/skills") return Response.json({ skills: [] });
      const key = subscription ? undefined : scope === "system" ? options.systemKey : account?.secret;
      if (requiresAccount && !subscription && !key) return Response.json({ error: "Configure GEMINI_SYSTEM_API_KEY or select your own Gemini account (MID-20261217-45)" }, { status: 422 });
      const home = join(root, user!, scope.replace(":", "-"));
      let cli = homes.get(home);
      if (!cli) {
        cli = new GeminiHarness(subscription ? agy : options.gemini || "gemini", home, subscription, options.fetchModels);
        homes.set(home, cli);
      }
      if (login) return await cli.login(path!, body?.code);
      const pageAction = path!.match(/^\/v1\/sessions\/([^/]+)\/page-actions\/([^/]+)$/);
      if (request.method === "POST" && pageAction) {
        let answer;
        try {
          answer = validatePageActionAnswer(await request.json());
        } catch {
          return Response.json(
            { error: "invalid page action answer: expected { ok: boolean, message: string } (MID-20261217-61)" },
            { status: 400 },
          );
        }
        const resolved = cli.answerPageAction(decodeURIComponent(pageAction[1]!), decodeURIComponent(pageAction[2]!), answer);
        return Response.json({ status: resolved ? "resolved" : "not_found" }, { status: resolved ? 200 : 404 });
      }
      const cwd = realpathSync(checkFolder(body?.cwd || url.searchParams.get("cwd") || options.cwd));
      return await cli.route(cwd, url, body, key);
    } catch (err) {
      if (err instanceof BadRequestError) {
        return Response.json({ error: `${err.message} (MID-20261217-57)` }, { status: 400 });
      }
      return Response.json({ error: login ? "Google sign-in failed. Check Antigravity CLI and restart sign-in (MID-20261217-59)" :
        "Gemini is unavailable. Check Settings → Accounts and the selected model (MID-20261217-60)" }, { status: 422 });
    }
  };
}

if (import.meta.main) {
  const secret = process.env.GEMINI_GATEWAY_SECRET;
  if (!secret) throw new Error("Set GEMINI_GATEWAY_SECRET (MID-20261217-64)");
  const cwd = realpathSync(checkFolder(process.env.GEMINI_WORKSPACE || ""));
  const handler = geminiGateway({ secret, cwd, root: process.env.GEMINI_STATE_DIR, agy: process.env.GEMINI_AGY_BIN,
    gemini: process.env.GEMINI_CLI_BIN, systemKey: process.env.GEMINI_SYSTEM_API_KEY });
  const server = Bun.serve({ hostname: "127.0.0.1", port: Number(process.env.GEMINI_GATEWAY_PORT || 4322),
    maxRequestBodySize: 512 * 1024, idleTimeout: 0, fetch: handler });
  console.log(`Google Gemini gateway listening on ${server.url} (MID-20261217-70)`);
}

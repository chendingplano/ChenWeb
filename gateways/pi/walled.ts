// Pi in walled sessions (openspec walled-off-sessions). Each Pi process of a walled workspace runs
// inside that workspace's container, with the user's own Pi folder (PI_CODING_AGENT_DIR in their
// home). API keys stay in the gateway: the user's models.json points every provider that has an API
// key at the key proxy, with the container's token as the key. OAuth sign-ins saved in the
// gateway's own Pi folder belong to the server's account and are not offered.
import { chmodSync, copyFileSync, existsSync, mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import type { WalledFolder } from "../common/folders.ts";
import type { Upstream } from "../common/keyproxy.ts";
import { piProcess, type Spawn } from "./rpc.ts";

/** A Pi provider the gateway can serve to walled sessions: its name, its real endpoint and its key. */
export interface PiUpstream { provider: string; baseUrl: string; key: string }

/** The upstream ID of a Pi provider in the key proxy. */
export const upstreamId = (provider: string) => `pi-${provider.toLowerCase().replace(/[^a-z0-9._-]+/g, "-")}`.slice(0, 64);

type Doc = Record<string, any>;
const readJson = (path: string): Doc => { try { const v = JSON.parse(readFileSync(path, "utf8")); return v && typeof v === "object" && !Array.isArray(v) ? v : {}; } catch { return {}; } };

/**
 * The providers with an API key in the gateway's Pi folder, with each one's endpoint as the
 * gateway's own Pi reports it (`get_available_models` gives each model's provider and baseUrl).
 */
export async function piUpstreams(agentDir: string, listModels: () => Promise<{ provider: string; baseUrl?: string }[]>): Promise<PiUpstream[]> {
  const auth = readJson(join(agentDir, "auth.json"));
  const keyed = Object.entries(auth).filter(([, v]) => v?.type === "api_key" && typeof v.key === "string" && v.key);
  if (!keyed.length) return [];
  const endpoints = new Map<string, string>();
  for (const m of await listModels()) if (m.baseUrl && !endpoints.has(m.provider)) endpoints.set(m.provider, m.baseUrl);
  return keyed.flatMap(([provider, v]) => endpoints.has(provider) ? [{ provider, baseUrl: endpoints.get(provider)!, key: v.key as string }] : []);
}

/**
 * Writes the user's models.json: each served provider's entry from the gateway's models.json (when it
 * has one) without its own key, headers or per-model endpoints, pointed at the key proxy with the
 * container's token. Owner-only, written atomically.
 */
export function writeUserModels(agentDir: string, gatewayAgentDir: string, upstreams: PiUpstream[], proxyBase: string, token: string): void {
  const source = readJson(join(gatewayAgentDir, "models.json")).providers ?? {};
  const providers: Doc = {};
  for (const u of upstreams) {
    const { apiKey: _key, headers: _headers, ...entry } = (source[u.provider] ?? {}) as Doc;
    if (Array.isArray(entry.models)) entry.models = entry.models.map(({ baseUrl: _url, headers: _h, ...m }: Doc) => m);
    providers[u.provider] = { ...entry, baseUrl: `${proxyBase}/u/${upstreamId(u.provider)}`, apiKey: token };
  }
  mkdirSync(agentDir, { recursive: true, mode: 0o700 });
  const target = join(agentDir, "models.json");
  const temp = join(agentDir, `.models-${crypto.randomUUID()}.tmp`);
  writeFileSync(temp, JSON.stringify({ providers }, null, 2), { mode: 0o600 });
  renameSync(temp, target);
  chmodSync(target, 0o600);
}

/** The user's Pi folder, with the gateway's settings (which hold no keys) copied in once. */
export function userAgentDir(home: string, gatewayAgentDir: string): string {
  const dir = join(home, ".pi", "agent");
  mkdirSync(join(dir, "sessions"), { recursive: true, mode: 0o700 });
  const settings = join(gatewayAgentDir, "settings.json");
  if (existsSync(settings) && !existsSync(join(dir, "settings.json"))) copyFileSync(settings, join(dir, "settings.json"));
  return dir;
}

/** Starts Pi in the walled folder's container with the user's Pi folder and models.json. */
export function walledPiProcess(options: { folder: string; walled: WalledFolder; gatewayAgentDir: string; upstreams: () => Promise<PiUpstream[]> }): Spawn {
  const { folder, walled } = options;
  const agentDir = userAgentDir(walled.home, options.gatewayAgentDir);
  return piProcess({
    bin: "pi", cwd: folder, env: {},
    spawn: async (argv, _env, cwd) => {
      const served = await options.upstreams();
      const upstreams: Upstream[] = served.map((u) => ({ id: upstreamId(u.provider), baseUrl: u.baseUrl, key: u.key }));
      const lease = await walled.walls.ensure(folder, { upstreams });
      writeUserModels(agentDir, options.gatewayAgentDir, served, lease.proxy, lease.token);
      return walled.walls.spawnBun(folder, cwd, { HOME: walled.home, PI_CODING_AGENT_DIR: agentDir }, ["pi", ...argv.slice(1)], { stderr: "inherit", upstreams });
    },
  });
}

// Codex in walled sessions (openspec walled-off-sessions). Each app-server of a walled workspace
// runs inside that workspace's container, with the user's own Codex home. API keys stay in the
// gateway: an API-key account's home holds the container's token, and `openai_base_url` points at
// the key proxy, which puts the real key back. An own ChatGPT subscription is the user's own; its
// account home is added to that user's container, with its session history in the user's home.
import { chmodSync, mkdirSync, renameSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { AccountError, type Account } from "../common/accounts.ts";
import type { WalledFolder } from "../common/folders.ts";
import { keyName } from "../common/keyfile.ts";
import type { Upstream } from "../common/keyproxy.ts";
import type { Resolved } from "../common/providers.ts";
import type { Mount } from "../common/walled.ts";
import { accountHome } from "./accounts.ts";
import { appServer, type Connect, type SpawnAppServer } from "./appserver.ts";
import { CodexHarness } from "./harness.ts";
import { providerProcess, scrub, type ProviderSupport } from "./providers.ts";

export const OPENAI_API = "https://api.openai.com/v1";

export interface WalledCodexOptions {
  folder: string;
  walled: WalledFolder;
  /** Settings Codex gets on every app-server, such as the guidance file names. */
  docs: Record<string, unknown>;
  stateDir: string;
  systemApiKey?: string;
  providers?: ProviderSupport;
  idleMs: number;
}

/** The user's own Codex home on this gateway. */
export function userCodexHome(home: string): string {
  const codexHome = join(home, ".codex");
  mkdirSync(join(codexHome, "sessions"), { recursive: true, mode: 0o700 });
  return codexHome;
}

function writeAuth(codexHome: string, token: string) {
  const temp = join(codexHome, `.auth-${crypto.randomUUID()}.tmp`);
  writeFileSync(temp, JSON.stringify({ OPENAI_API_KEY: token }), { mode: 0o600 });
  renameSync(temp, join(codexHome, "auth.json"));
  chmodSync(join(codexHome, "auth.json"), 0o600);
}

/** How an account runs in a walled session: which Codex home, which provider through the proxy, which folders added. */
interface Plan { codexHome: string; upstream?: Upstream; extras: Mount[] }

function plan(options: WalledCodexOptions, account: Account | undefined, listingOnly: boolean): Plan {
  const codexHome = userCodexHome(options.walled.home);
  if (listingOnly) return { codexHome, extras: [] };
  if (!account) throw new AccountError("account_required", "A walled session needs the account ChenWeb chose for it; update ChenWeb (MID-20261202-52)");
  if (account.mode === "system") {
    if (!options.systemApiKey) throw new AccountError("system_account_missing", "The system account has no pay-as-you-go API key for Codex; ask an administrator to set CODEX_SYSTEM_API_KEY, or use your own account (MID-20261202-54)");
    return { codexHome, upstream: { id: "openai", baseUrl: OPENAI_API, key: options.systemApiKey }, extras: [] };
  }
  if (account.kind === "api_key") return { codexHome, upstream: { id: "openai-own", baseUrl: OPENAI_API, key: account.secret! }, extras: [] };
  const own = accountHome({ stateDir: options.stateDir, sharedHome: codexHome, account, walledHistory: codexHome })!;
  return { codexHome: own, extras: [{ path: own, rw: true }] };
}

// The program inside the container is `codex`; the gateway's own path means nothing there.
function inContainer(options: WalledCodexOptions, prepare: (token: string) => Record<string, string | undefined>, upstream?: Upstream, extras: Mount[] = []): SpawnAppServer {
  const { folder, walled } = options;
  const upstreams = upstream ? [upstream] : [];
  return async (argv, _env, cwd) => {
    const lease = await walled.walls.ensure(folder, { extras, upstreams });
    return walled.walls.spawnBun(folder, cwd, { HOME: walled.home, ...prepare(lease.token) }, ["codex", ...argv.slice(1)], { stderr: "pipe", extras, upstreams });
  };
}

/** The app-server of a provider from the provider table, in the container: its key stays here, the model catalogue goes in the user's home. */
export function providerConnect(options: WalledCodexOptions, r: Resolved): Connect {
  const userHome = userCodexHome(options.walled.home);
  const started = providerProcess(r, userHome, {});
  const upstream: Upstream = { id: `p-${r.provider.id}`, baseUrl: r.plan.baseUrl, key: r.key };
  const envKey = keyName(r.provider.id, r.plan.id);
  return appServer({
    bin: "codex", cwd: options.folder, env: {}, scrub: (text) => scrub(text, r.key),
    config: { ...started.config, ...options.docs, [`model_providers.${r.provider.id}.base_url`]: `http://${options.walled.walls.settings.proxyAddr}/u/${upstream.id}` },
    spawn: inContainer(options, (token) => ({ ...r.plan.env, CODEX_HOME: userHome, [envKey]: token }), upstream),
  });
}

/**
 * A Codex harness for a walled workspace folder and one account (undefined with listingOnly: the
 * harness that only lists and reads the folder's threads). Throws AccountError for an account that
 * cannot serve turns.
 */
export function walledHarness(options: WalledCodexOptions, account: Account | undefined, listingOnly = false): CodexHarness {
  const p = plan(options, account, listingOnly);
  const connect = appServer({
    bin: "codex", cwd: options.folder, env: {},
    config: { ...options.docs, ...(p.upstream ? { openai_base_url: `http://${options.walled.walls.settings.proxyAddr}/u/${p.upstream.id}` } : {}) },
    spawn: inContainer(options, (token) => {
      if (p.upstream) writeAuth(p.codexHome, token);
      return { CODEX_HOME: p.codexHome };
    }, p.upstream, p.extras),
  });
  return new CodexHarness({ providers: options.providers, cwd: options.folder, idleMs: options.idleMs, connect, connectProvider: (r) => providerConnect(options, r) });
}

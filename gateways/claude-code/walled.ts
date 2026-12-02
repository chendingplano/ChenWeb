// Claude Code in walled sessions (openspec walled-off-sessions). Each session runs `claude` inside
// its workspace's container, with the user's own home as HOME and CLAUDE_CONFIG_DIR. API keys stay
// in the gateway: the session gets the key proxy's address and its container's token instead.
// A sign-in made from Settings is the user's own; its folder is added to that user's container.
import type { SessionStore, SessionStoreEntry, SpawnOptions, SpawnedProcess } from "@anthropic-ai/claude-agent-sdk";
import { existsSync, lstatSync, mkdirSync, readFileSync, readdirSync, statSync, symlinkSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { AccountError, type Account } from "../common/accounts.ts";
import type { WalledFolder } from "../common/folders.ts";
import type { Upstream } from "../common/keyproxy.ts";
import type { Resolved } from "../common/providers.ts";
import type { Mount } from "../common/walled.ts";
import { signInHome } from "./accounts.ts";
import { providerSettingsEnv } from "./providers.ts";
import type { SessionEnvironment } from "./session.ts";

export const ANTHROPIC_API = "https://api.anthropic.com";

const PROJECT_KEY = /^[A-Za-z0-9._-]{1,255}$/;
const SESSION_ID = /^[A-Za-z0-9-]{1,64}$/;

/**
 * Reads the sessions in a config folder (`<config>/projects/<project key>/<id>.jsonl`), so a walled
 * folder's sessions are listed and read from its user's home. It only reads; Claude Code itself
 * writes the files inside the container.
 */
export function homeSessionStore(configDir: string): SessionStore {
  const projectDir = (key: string) => {
    if (!PROJECT_KEY.test(key)) throw new Error("invalid project key");
    return join(configDir, "projects", key);
  };
  return {
    async append() { /* never called: this store is not given to a running session */ },
    async load(key) {
      if (!SESSION_ID.test(key.sessionId) || (key.subpath !== undefined && !/^[A-Za-z0-9._/-]{1,200}$/.test(key.subpath)) || key.subpath?.includes("..")) return null;
      const file = join(projectDir(key.projectKey), key.subpath ? `${key.sessionId}/${key.subpath}.jsonl` : `${key.sessionId}.jsonl`);
      if (!existsSync(file)) return null;
      const entries: SessionStoreEntry[] = [];
      for (const line of readFileSync(file, "utf8").split("\n")) {
        if (!line.trim()) continue;
        try { entries.push(JSON.parse(line)); } catch { /* a half-written last line */ }
      }
      return entries;
    },
    async listSessions(projectKey) {
      const dir = projectDir(projectKey);
      if (!existsSync(dir)) return [];
      return readdirSync(dir).filter((name) => name.endsWith(".jsonl")).map((name) => ({ sessionId: name.slice(0, -6), mtime: Math.floor(statSync(join(dir, name)).mtimeMs) }));
    },
  };
}

/** The config folder of the user's sessions in their home. */
export const homeConfig = (home: string) => join(home, ".claude");

/**
 * A sign-in folder keeps its credentials, but its sessions live in the user's home, so they are
 * listed with the user's other sessions: its `projects` is a link into the home. Both folders are
 * mounted at their own paths, so the link works inside the container too.
 */
export function linkSignInProjects(signIn: string, configDir: string): void {
  const target = join(configDir, "projects");
  mkdirSync(target, { recursive: true, mode: 0o700 });
  const link = join(signIn, "projects");
  let present = false;
  try { lstatSync(link); present = true; } catch { /* absent */ }
  if (!present) symlinkSync(target, link);
}

export interface WalledPlan { environment: SessionEnvironment; settingsFile?: string }

/**
 * The environment of a walled session: whose account it runs on, through the key proxy, in the
 * workspace's container. Throws AccountError for an account that cannot serve the turn.
 */
export async function walledSession(options: { base: SessionEnvironment; walled: WalledFolder; account: Account | undefined; systemApiKey?: string; accountsDir?: string; resolved?: Resolved }): Promise<WalledPlan> {
  const { walled, account } = options;
  const folder = options.base.cwd;
  const configDir = homeConfig(walled.home);
  mkdirSync(configDir, { recursive: true, mode: 0o700 });
  if (!account) throw new AccountError("account_required", "A walled session needs the account ChenWeb chose for it; update ChenWeb (MID-20261202-81)");
  const upstreams: Upstream[] = [];
  const extras: Mount[] = [];
  let configFolder = configDir;
  let keyed: string | undefined; // upstream ID for an API-key account
  let pastedToken: string | undefined;
  if (account.mode === "system") {
    if (!options.systemApiKey) throw new AccountError("system_account_missing", "The system account has no pay-as-you-go API key for Claude Code; ask an administrator to set CLAUDE_CODE_SYSTEM_API_KEY, or use your own account (MID-20261202-88)");
    upstreams.push({ id: keyed = "anthropic", baseUrl: ANTHROPIC_API, key: options.systemApiKey });
  } else if (account.kind === "api_key") {
    upstreams.push({ id: keyed = "anthropic-own", baseUrl: ANTHROPIC_API, key: account.secret! });
  } else {
    const signIn = options.accountsDir ? signInHome(options.accountsDir, account) : undefined;
    if (signIn) {
      mkdirSync(signIn, { recursive: true, mode: 0o700 });
      linkSignInProjects(signIn, configDir);
      extras.push({ path: signIn, rw: true });
      configFolder = signIn;
    } else pastedToken = account.secret;
  }
  const r = options.resolved;
  if (r) upstreams.push({ id: `p-${r.provider.id}`, baseUrl: r.plan.baseUrl, key: r.key });
  const lease = await walled.walls.ensure(folder, { extras, upstreams });
  const env: Record<string, string | undefined> = {
    HOME: walled.home, CLAUDE_CONFIG_DIR: configFolder, CLAUDE_AGENT_SDK_CLIENT_APP: "chenweb-harness-frontend/0.1.0",
    ...(keyed ? { ANTHROPIC_BASE_URL: `${lease.proxy}/u/${keyed}`, ANTHROPIC_API_KEY: lease.token } : {}),
    ...(pastedToken ? { CLAUDE_CODE_OAUTH_TOKEN: pastedToken } : {}),
  };
  let settingsFile: string | undefined;
  if (r) {
    // A provider session's settings file lives in the user's home, where the container sees it; it holds the token, not the key.
    const dir = join(walled.home, ".semos-sessions");
    mkdirSync(dir, { recursive: true, mode: 0o700 });
    settingsFile = join(dir, `${crypto.randomUUID()}.json`);
    writeFileSync(settingsFile, JSON.stringify({ env: { ...providerSettingsEnv(r), ANTHROPIC_BASE_URL: `${lease.proxy}/u/p-${r.provider.id}`, ANTHROPIC_AUTH_TOKEN: lease.token } }), { mode: 0o600 });
  }
  // Spawned with piped stdio, so stdin and stdout are always there.
  const spawn = (o: SpawnOptions) => walled.walls.spawnNode(folder, lease, o.cwd ?? folder, o.env, ["claude", ...o.args]) as unknown as SpawnedProcess;
  return { environment: { ...options.base, env, spawn }, ...(settingsFile ? { settingsFile } : {}) };
}

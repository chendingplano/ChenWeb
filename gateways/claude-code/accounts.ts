import type { Query } from "@anthropic-ai/claude-agent-sdk";
import { cpSync, existsSync, lstatSync, mkdirSync, readdirSync, renameSync, rmSync, symlinkSync } from "node:fs";
import { join } from "node:path";
import { AccountError, type Account, type Usage } from "../common/accounts.ts";

const ACCOUNT_VARIABLES = ["ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"];

/**
 * Claude Code's environment for a session on an account. The server machine's own sign-in is never
 * used for an account: the system account takes the gateway's pay-as-you-go API key, an own
 * account takes the user's subscription token or API key. Without an account (an old ChenWeb) the
 * environment stays as it was.
 */
export function accountEnv(base: Record<string, string | undefined>, systemApiKey: string | undefined, account: Account | undefined, accountsDir?: string, sessionsConfigDir?: string): Record<string, string | undefined> {
  if (!account) return base;
  const env = { ...base };
  for (const name of ACCOUNT_VARIABLES) delete env[name];
  if (account.mode === "system") {
    if (!systemApiKey) throw new AccountError("system_account_missing", "The system account has no pay-as-you-go API key for Claude Code; ask an administrator to set CLAUDE_CODE_SYSTEM_API_KEY, or use your own account (MID-20261201-17)");
    env.ANTHROPIC_API_KEY = systemApiKey;
  } else if (account.kind === "subscription") {
    // A sign-in made from Settings lives in a config folder of its own; an older pasted token is passed as it is.
    const home = accountsDir ? signInHome(accountsDir, account) : undefined;
    if (home) {
      mkdirSync(home, { recursive: true, mode: 0o700 });
      // Its sessions are kept where the gateway lists and resumes sessions, so they outlive a gateway restart.
      if (sessionsConfigDir) linkSignInProjects(home, sessionsConfigDir);
      env.CLAUDE_CONFIG_DIR = home;
    } else env.CLAUDE_CODE_OAUTH_TOKEN = account.secret;
  }
  else env.ANTHROPIC_API_KEY = account.secret;
  return env;
}

/**
 * Makes a sign-in folder's `projects` a link to configDir's `projects`, so its sessions are listed
 * with the other sessions there. Sessions a sign-in folder wrote before it had the link are moved
 * over; anything that would overwrite an existing file is set aside in `projects.unmerged-<time>`.
 */
export function linkSignInProjects(signIn: string, configDir: string): void {
  const target = join(configDir, "projects");
  mkdirSync(target, { recursive: true, mode: 0o700 });
  const link = join(signIn, "projects");
  let found;
  try { found = lstatSync(link); } catch { /* absent */ }
  if (found?.isSymbolicLink()) return;
  if (found?.isDirectory()) {
    let leftover = false;
    for (const project of readdirSync(link)) {
      const from = join(link, project), to = join(target, project);
      if (!existsSync(to)) { moveSync(from, to); continue; }
      if (!lstatSync(from).isDirectory() || !lstatSync(to).isDirectory()) { leftover = true; continue; }
      for (const entry of readdirSync(from)) {
        if (existsSync(join(to, entry))) leftover = true; else moveSync(join(from, entry), join(to, entry));
      }
    }
    if (leftover) {
      const aside = `${link}.unmerged-${Date.now()}`;
      renameSync(link, aside);
      console.warn(`sign-in sessions folder had entries that already exist in ${target}; kept them in ${aside} MID-20261216-60`);
    } else rmSync(link, { recursive: true });
  } else if (found) return; // something else is there; leave it
  symlinkSync(target, link);
}

/** rename, or copy and remove when the two folders are on different disks. */
function moveSync(from: string, to: string): void {
  try { renameSync(from, to); } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "EXDEV") throw error;
    cpSync(from, to, { recursive: true, preserveTimestamps: true });
    rmSync(from, { recursive: true });
  }
}

/** A sign-in's "credential" is the random name ChenWeb made for its config folder; a pasted token is not. */
export const isSignInKey = (secret: string | undefined) => !!secret && /^[0-9a-f]{32}$/.test(secret);

/** The config folder of an own subscription that was signed in from Settings. */
export function signInHome(accountsDir: string, account: Account): string | undefined {
  return account.mode === "own" && account.kind === "subscription" && isSignInKey(account.secret) ? join(accountsDir, account.secret!) : undefined;
}

interface RateLimits { five_hour?: { utilization: number | null; resets_at: string | null } | null; seven_day?: { utilization: number | null; resets_at: string | null } | null }

/** Claude Code's own account of a subscription's usage: the 5-hour and weekly windows. */
export function toUsage(response: { rate_limits_available: boolean; rate_limits: RateLimits | null; subscription_type?: string | null }, now = new Date()): Usage {
  const readAt = now.toISOString();
  if (!response.rate_limits_available || !response.rate_limits) return { available: false, windows: [], readAt, reason: "no_plan_limits" };
  const windows = [["five_hour", response.rate_limits.five_hour], ["weekly", response.rate_limits.seven_day]] as const;
  return {
    available: true, readAt, ...(response.subscription_type ? { plan: response.subscription_type } : {}),
    windows: windows.flatMap(([name, w]) => w && typeof w.utilization === "number" ? [{ name, usedPercent: w.utilization, ...(w.resets_at ? { resetsAt: w.resets_at } : {}) }] : []),
  };
}

/** Reads a subscription's usage by starting Claude Code on its token and asking, as /usage does. */
export async function readUsage(probe: Query): Promise<Usage> {
  const response = await probe.usage_EXPERIMENTAL_MAY_CHANGE_DO_NOT_RELY_ON_THIS_API_YET({ skipBehaviors: true });
  return toUsage(response as unknown as Parameters<typeof toUsage>[0]);
}

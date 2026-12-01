import type { Query } from "@anthropic-ai/claude-agent-sdk";
import { AccountError, type Account, type Usage } from "../common/accounts.ts";

const ACCOUNT_VARIABLES = ["ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"];

/**
 * Claude Code's environment for a session on an account. The server machine's own sign-in is never
 * used for an account: the system account takes the gateway's pay-as-you-go API key, an own
 * account takes the user's subscription token or API key. Without an account (an old ChenWeb) the
 * environment stays as it was.
 */
export function accountEnv(base: Record<string, string | undefined>, systemApiKey: string | undefined, account: Account | undefined): Record<string, string | undefined> {
  if (!account) return base;
  const env = { ...base };
  for (const name of ACCOUNT_VARIABLES) delete env[name];
  if (account.mode === "system") {
    if (!systemApiKey) throw new AccountError("system_account_missing", "The system account has no pay-as-you-go API key for Claude Code; ask an administrator to set CLAUDE_CODE_SYSTEM_API_KEY, or use your own account (MID-20261201-17)");
    env.ANTHROPIC_API_KEY = systemApiKey;
  } else if (account.kind === "subscription") env.CLAUDE_CODE_OAUTH_TOKEN = account.secret;
  else env.ANTHROPIC_API_KEY = account.secret;
  return env;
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

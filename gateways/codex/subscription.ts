import { existsSync } from "node:fs";
import { join } from "node:path";
import type { Connect, RpcConnection } from "./appserver.ts";
import type { Usage, UsageWindow } from "../common/accounts.ts";

// Codex subscriptions (openspec assistant-accounts). An own account with a subscription is a
// ChatGPT sign-in saved in a Codex home of its own. The user starts the sign-in from Settings
// (Codex's device-code flow: a web address and a one-time code), and Codex saves the tokens in the
// home itself. SemOS never sees them.

/** Codex's rate-limit read as the usage windows: the 5-hour and the weekly window. */
export function toUsage(response: any, now = new Date()): Usage {
  const readAt = now.toISOString();
  const snapshot = response?.rateLimits ?? Object.values(response?.rateLimitsByLimitId ?? {})[0];
  if (!snapshot) return { available: false, windows: [], readAt, reason: "no_plan_limits" };
  const windows: UsageWindow[] = [];
  for (const w of [snapshot.primary, snapshot.secondary]) {
    if (!w || typeof w.usedPercent !== "number") continue;
    const minutes = Number(w.windowDurationMins) || 0;
    windows.push({ name: minutes > 0 && minutes <= 360 ? "five_hour" : "weekly", usedPercent: w.usedPercent,
      ...(typeof w.resetsAt === "number" ? { resetsAt: new Date(w.resetsAt * 1000).toISOString() } : {}) });
  }
  return { available: windows.length > 0, windows, readAt, ...(snapshot.planType ? { plan: String(snapshot.planType) } : {}), ...(windows.length ? {} : { reason: "no_plan_limits" }) };
}

/** The window that is used up, if any: its name and when it resets. */
export function reachedLimit(usage: Usage): UsageWindow | undefined {
  return usage.windows.find((w) => w.usedPercent >= 100);
}

/** Reads the subscription's usage with a short-lived app-server in the account's home. */
export async function readCodexUsage(connect: Connect): Promise<Usage> {
  const conn = await connect({ notification: () => undefined, request: async () => ({}), closed: () => undefined });
  try { return toUsage(await conn.request("account/rateLimits/read", {})); } finally { conn.close(); }
}

export interface LoginStart { verificationUrl: string; userCode: string }
export interface LoginState { signedIn: boolean; pending: boolean; email?: string; plan?: string }

/**
 * Runs the device-code sign-in. The app-server that started it must stay running until the user has
 * approved in the browser, so each pending sign-in keeps its connection until Codex reports the end.
 */
export class LoginManager {
  #pending = new Map<string, RpcConnection>();
  constructor(private readonly connect: (home: string) => Connect) {}

  async start(home: string): Promise<LoginStart> {
    this.#pending.get(home)?.close();
    this.#pending.delete(home);
    const conn = await this.connect(home)({
      notification: (method, params) => { if (method === "account/login/completed") setTimeout(() => this.#end(home, conn!), 1000); },
      request: async () => ({}),
      closed: () => { if (this.#pending.get(home) === conn) this.#pending.delete(home); },
    });
    this.#pending.set(home, conn);
    try {
      const started = await conn.request("account/login/start", { type: "chatgptDeviceCode" });
      return { verificationUrl: String(started.verificationUrl), userCode: String(started.userCode) };
    } catch (error) { this.#end(home, conn); throw error; }
  }

  #end(home: string, conn: RpcConnection) {
    if (this.#pending.get(home) === conn) this.#pending.delete(home);
    conn.close();
  }

  /** Signed in once Codex has saved its sign-in file in the home. */
  async state(home: string): Promise<LoginState> {
    const pending = this.#pending.has(home);
    if (!existsSync(join(home, "auth.json"))) return { signedIn: false, pending };
    try {
      const conn = await this.connect(home)({ notification: () => undefined, request: async () => ({}), closed: () => undefined });
      try {
        const read = await conn.request("account/read", { refreshToken: false });
        const account = read?.account;
        return { signedIn: !!account, pending, ...(account?.email ? { email: String(account.email) } : {}), ...(account?.planType ? { plan: String(account.planType) } : {}) };
      } finally { conn.close(); }
    } catch { return { signedIn: true, pending }; }
  }
}

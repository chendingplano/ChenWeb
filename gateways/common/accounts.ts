// Whose account a session uses (openspec assistant-accounts). ChenWeb resolves the account for
// each turn and sends it; a gateway applies it to the session it starts and reports usage for it.
import { createHash } from "node:crypto";

export interface Account { mode: "system" | "own"; kind: "subscription" | "api_key"; secret?: string }

/** One usage window of a subscription, for example the 5-hour window. */
export interface UsageWindow { name: "five_hour" | "weekly" | string; usedPercent: number; resetsAt?: string }
export interface Usage { available: boolean; windows: UsageWindow[]; readAt: string; plan?: string; reason?: string }

/** A turn the account cannot serve; the message is shown to the user as it is. */
export class AccountError extends Error { constructor(readonly code: string, message: string, readonly status = 422) { super(message); } }

/** Checks the account a turn carries. Undefined means the caller sent none (an old ChenWeb). */
export function validateAccount(value: unknown): Account | undefined {
  if (value === undefined || value === null) return undefined;
  const a = value as Partial<Account>;
  if (typeof a !== "object" || (a.mode !== "system" && a.mode !== "own") || (a.kind !== "subscription" && a.kind !== "api_key")) throw new Error("invalid account");
  if (a.secret !== undefined && (typeof a.secret !== "string" || !a.secret || a.secret.length > 8192 || /[\s\u0000-\u001f]/.test(a.secret))) throw new Error("invalid account");
  if (a.mode === "own" && !a.secret) throw new Error("invalid account");
  return { mode: a.mode, kind: a.kind, ...(a.secret ? { secret: a.secret } : {}) };
}

/** A name for the account that does not reveal it; a session started on another one is restarted. */
export function accountId(account: Account | undefined): string {
  if (!account) return "none";
  if (account.mode === "system") return "system";
  return `${account.kind}:${createHash("sha256").update(`${account.kind}\0${account.secret}`).digest("hex").slice(0, 16)}`;
}

const WINDOW_LABEL: Record<string, string> = { five_hour: "5-hour", weekly: "weekly", seven_day: "weekly" };

/** The message for a turn stopped because a subscription's limit is reached. SemOS never switches accounts. */
export function limitMessage(window: string | undefined, resetsAt: string | undefined, loc: string): string {
  const label = (window && WINDOW_LABEL[window]) || "usage";
  const reset = resetsAt ? ` It resets at ${new Date(resetsAt).toISOString().slice(0, 16).replace("T", " ")} UTC.` : "";
  return `Your subscription's ${label} limit is reached.${reset} The message was not sent on another account (${loc})`;
}

/** Remembers a usage reading for a short time, per account. */
export class UsageCache {
  #entries = new Map<string, { usage: Usage; expires: number }>();
  constructor(private readonly ttlMs = 60_000, private readonly now = () => Date.now()) {}
  forget(id: string) { this.#entries.delete(id); }
  async get(id: string, read: () => Promise<Usage>): Promise<Usage> {
    const hit = this.#entries.get(id);
    if (hit && hit.expires > this.now()) return hit.usage;
    const usage = await read();
    this.#entries.set(id, { usage, expires: this.now() + this.ttlMs });
    return usage;
  }
}

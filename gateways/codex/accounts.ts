import { chmodSync, existsSync, mkdirSync, renameSync, symlinkSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { AccountError, accountId, type Account } from "../common/accounts.ts";

/**
 * The Codex home folder for a session's account (openspec assistant-accounts). Codex prefers a
 * ChatGPT sign-in saved in its home over any key in the environment, so every account gets a home
 * of its own, with the shared home's session history and configuration linked in, so sessions stay
 * listed and resumable whichever account runs them.
 *  - An API key (own, or the system's) is written to the home's sign-in file.
 *  - An own subscription is a ChatGPT sign-in that Codex saved in the home itself (see
 *    subscription.ts); this code never writes it, and refuses a turn until it exists.
 * Returns undefined when the caller sent no account (an old ChenWeb): the shared home stays in use.
 * forLogin lets the sign-in itself start in a home that has no sign-in yet.
 */
export function accountHome(options: { stateDir: string; sharedHome: string; systemApiKey?: string; account: Account | undefined; forLogin?: boolean }): string | undefined {
  const { account } = options;
  if (!account) return undefined;
  let key: string | undefined;
  if (account.mode === "system") {
    key = options.systemApiKey;
    if (!key) throw new AccountError("system_account_missing", "The system account has no pay-as-you-go API key for Codex; ask an administrator to set CODEX_SYSTEM_API_KEY, or use your own account (MID-20261201-22)");
  } else if (account.kind === "api_key") key = account.secret;
  const home = join(options.stateDir, "accounts", accountId(account).replace(/[^A-Za-z0-9_-]/g, "-"));
  mkdirSync(home, { recursive: true, mode: 0o700 });
  if (key === undefined) {
    if (!options.forLogin && !existsSync(join(home, "auth.json"))) throw new AccountError("codex_not_signed_in", "Sign in to ChatGPT for Codex in Settings → Accounts first (MID-20261201-27)", 409);
  } else {
    const temp = join(home, `.auth-${crypto.randomUUID()}.tmp`);
    writeFileSync(temp, JSON.stringify({ OPENAI_API_KEY: key }), { mode: 0o600 });
    renameSync(temp, join(home, "auth.json"));
    chmodSync(join(home, "auth.json"), 0o600);
  }
  linkShared(home, options.sharedHome);
  return home;
}

/** Links the shared home's session history and configuration into an account's home. */
function linkShared(home: string, sharedHome: string) {
  for (const name of ["sessions", "config.toml"]) {
    const from = join(sharedHome, name);
    if (existsSync(from) && !existsSync(join(home, name))) symlinkSync(from, join(home, name));
  }
}

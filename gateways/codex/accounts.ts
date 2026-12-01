import { chmodSync, existsSync, mkdirSync, renameSync, symlinkSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { AccountError, accountId, type Account } from "../common/accounts.ts";

/**
 * The Codex home folder for a session's account (openspec assistant-accounts). Codex prefers a
 * ChatGPT sign-in saved in its home over any key in the environment, so an account with an API key
 * gets a home of its own: its own sign-in file, and the shared home's session history and
 * configuration linked in, so sessions stay listed and resumable whichever account runs them.
 * Returns undefined when the caller sent no account (an old ChenWeb): the shared home stays in use.
 */
export function accountHome(options: { stateDir: string; sharedHome: string; systemApiKey?: string; account: Account | undefined }): string | undefined {
  const { account } = options;
  if (!account) return undefined;
  let key: string | undefined;
  if (account.mode === "system") {
    key = options.systemApiKey;
    if (!key) throw new AccountError("system_account_missing", "The system account has no pay-as-you-go API key for Codex; ask an administrator to set CODEX_SYSTEM_API_KEY, or use your own account (MID-20261201-18)");
  } else if (account.kind === "subscription") {
    throw new AccountError("subscription_unsupported", "Codex subscriptions cannot be used here yet; add your Codex API key in Settings instead (MID-20261201-20)");
  } else key = account.secret;
  const home = join(options.stateDir, "accounts", accountId(account).replace(/[^A-Za-z0-9_-]/g, "-"));
  mkdirSync(home, { recursive: true, mode: 0o700 });
  const temp = join(home, `.auth-${crypto.randomUUID()}.tmp`);
  writeFileSync(temp, JSON.stringify({ OPENAI_API_KEY: key }), { mode: 0o600 });
  renameSync(temp, join(home, "auth.json"));
  chmodSync(join(home, "auth.json"), 0o600);
  for (const name of ["sessions", "config.toml"]) {
    const from = join(options.sharedHome, name);
    if (existsSync(from) && !existsSync(join(home, name))) symlinkSync(from, join(home, name));
  }
  return home;
}

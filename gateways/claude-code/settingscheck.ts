import { existsSync, readFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";

// Claude Code applies an `env` block in its settings files over the process
// environment, so a stale block (for example one written by an old model
// switcher) would send a subscription session to another endpoint. Only the
// SDK's flag-settings layer outranks those files, and an Anthropic session
// cannot unset a variable there. So the gateway looks before it starts one
// and refuses, naming the file and the variable.

/** Variables that decide which endpoint, key or model a session uses. */
export const MANAGED_VARIABLES = /^(ANTHROPIC_|CLAUDE_CODE_SUBAGENT_MODEL$|CLAUDE_CODE_USE_(BEDROCK|VERTEX|FOUNDRY)$)/;

export interface EnvConflict { file: string; variable: string }

export class ManagedEnvError extends Error {
  constructor(readonly conflicts: EnvConflict[]) {
    const first = conflicts[0]!;
    super(`Claude Code settings file ${first.file} sets ${first.variable}, which would route this session away from your subscription. `
      + `Remove it from the file's "env" block${conflicts.length > 1 ? ` (${conflicts.length} entries in all)` : ""}.`);
  }
}

export interface SettingsLocations { cwd: string; env: Record<string, string | undefined>; home?: string }

/** The settings files Claude Code reads for a session: user, project, local. */
export function settingsFiles(where: SettingsLocations): string[] {
  const userDir = where.env.CLAUDE_CONFIG_DIR || join(where.home ?? homedir(), ".claude");
  return [join(userDir, "settings.json"), join(where.cwd, ".claude", "settings.json"), join(where.cwd, ".claude", "settings.local.json")];
}

/** Managed variables named in the `env` block of any settings file. */
export function managedEnvConflicts(where: SettingsLocations): EnvConflict[] {
  const found: EnvConflict[] = [];
  for (const file of settingsFiles(where)) {
    if (!existsSync(file)) continue;
    let parsed: unknown;
    try { parsed = JSON.parse(readFileSync(file, "utf8")); } catch { continue; }
    const block = (parsed as { env?: unknown } | null)?.env;
    if (!block || typeof block !== "object") continue;
    for (const variable of Object.keys(block)) if (MANAGED_VARIABLES.test(variable)) found.push({ file, variable });
  }
  return found;
}

/** Throws ManagedEnvError when an Anthropic session would be redirected. */
export function checkAnthropicSettings(where: SettingsLocations): void {
  const conflicts = managedEnvConflicts(where);
  if (conflicts.length) throw new ManagedEnvError(conflicts);
}

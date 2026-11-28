import { existsSync, mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";

// Third-party providers that speak Anthropic's Messages API. ChenWeb owns the
// definitions and pushes them here; this file validates them, keeps the last
// valid copy, picks a plan, and builds a provider session's settings. The
// table never holds a key.

export { ProviderStore, ProviderUnavailableError, TableError, activePlan, planOrder, providerPrefix, resolveModel, validateTable } from "../common/providers.ts";
export type { Billing, Plan, Tiers, ProviderModel, Provider, Table, Resolved } from "../common/providers.ts";
import type { Resolved } from "../common/providers.ts";

/** The flag-settings `env` block for a provider session. Tiers default to the chosen model so Claude Code never asks the provider for a claude-* name. */
export function providerSettingsEnv(r: Resolved): Record<string, string> {
  const t = r.model.tiers ?? {};
  return {
    ...r.plan.env,
    ANTHROPIC_BASE_URL: r.plan.baseUrl,
    ANTHROPIC_AUTH_TOKEN: r.key,
    ANTHROPIC_MODEL: r.model.modelId,
    ANTHROPIC_DEFAULT_OPUS_MODEL: t.opus ?? r.model.modelId,
    ANTHROPIC_DEFAULT_SONNET_MODEL: t.sonnet ?? r.model.modelId,
    ANTHROPIC_DEFAULT_HAIKU_MODEL: t.haiku ?? r.model.modelId,
    CLAUDE_CODE_SUBAGENT_MODEL: t.subagent ?? r.model.modelId,
  };
}

/** Which provider each session started with, so a resumed session restarts the same way. A missing entry means Anthropic. */
export class Bindings {
  #map = new Map<string, { provider: string; model: string }>();
  constructor(readonly path: string) {
    if (!existsSync(path)) return;
    try {
      for (const [id, value] of Object.entries(JSON.parse(readFileSync(path, "utf8")) as Record<string, { provider?: unknown; model?: unknown }>)) {
        if (typeof value?.provider === "string" && typeof value.model === "string") this.#map.set(id, { provider: value.provider, model: value.model });
      }
    } catch { /* a damaged file means no bindings; sessions then resume as Anthropic */ }
  }
  get(sessionId: string) { return this.#map.get(sessionId); }
  set(sessionId: string, provider: string, model: string): void {
    const have = this.#map.get(sessionId);
    if (have?.provider === provider && have.model === model) return;
    this.#map.set(sessionId, { provider, model });
    mkdirSync(dirname(this.path), { recursive: true, mode: 0o700 });
    const temp = join(dirname(this.path), `.bindings-${Math.random().toString(36).slice(2)}.tmp`);
    writeFileSync(temp, JSON.stringify(Object.fromEntries(this.#map)), { mode: 0o600 });
    renameSync(temp, this.path);
  }
}

/**
 * Writes a provider session's flag settings to an owner-only file and returns
 * its path. A file, not inline JSON: inline settings would put the key on the
 * Claude Code command line, readable by any local user.
 */
export function writeSessionSettings(dir: string, env: Record<string, string>): string {
  mkdirSync(dir, { recursive: true, mode: 0o700 });
  const path = join(dir, `${crypto.randomUUID()}.json`);
  writeFileSync(path, JSON.stringify({ env }), { mode: 0o600 });
  return path;
}

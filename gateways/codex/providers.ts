import { homedir } from "node:os";
import { mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { KeyFile, keyName } from "../common/keyfile.ts";
import { ProviderStore, activePlan, type Resolved } from "../common/providers.ts";
import type { ModelOption } from "./protocol.ts";

export interface ProviderSupport { store: ProviderStore; keys: KeyFile; stateDir: string }

export function providerModels(support?: ProviderSupport): ModelOption[] {
  return (support?.store.table?.providers ?? []).flatMap((p) => {
    const plan = p.enabled ? activePlan(p, support!.keys) : undefined;
    if (!plan) return [];
    return p.models.filter((m) => !plan.models || plan.models.includes(m.alias)).map((m) => ({
      value: `${p.id}:${m.alias}`, displayName: m.displayName, description: m.description ?? "", provider: p.id, plan: plan.label,
    }));
  });
}

/** Metadata fields required by the installed Codex catalogue format. Codex supplies its own agent instructions. */
export function modelCatalog(r: Resolved, instructions: { base_instructions?: string; model_messages?: Record<string, unknown> }) {
  return { models: r.provider.models.map((m, priority) => ({
    ...instructions, slug: m.modelId, display_name: m.displayName, description: m.description ?? "",
    shell_type: "shell_command", visibility: "list", supported_in_api: true, priority,
    default_reasoning_level: m.reasoningLevels?.[0] ?? null,
    supported_reasoning_levels: (m.reasoningLevels ?? []).map((effort) => ({ effort, description: effort })),
    support_verbosity: false, experimental_supported_tools: [],
    ...(m.contextWindow ? { context_window: m.contextWindow } : {}),
    truncation_policy: { mode: "tokens", limit: 10000 }, input_modalities: ["text"],
  })) };
}

/** All overrides are non-secret. The key is passed only in the child environment. */
export function providerProcess(r: Resolved, stateDir: string, env: Record<string, string | undefined>, catalogSource?: string) {
  mkdirSync(stateDir, { recursive: true, mode: 0o700 });
  const catalog = join(stateDir, `catalog-${r.provider.id}.json`);
  const temp = `${catalog}.${crypto.randomUUID()}.tmp`;
  // Reuse Codex's own instructions from its locally cached catalogue. Never embed a copied agent prompt in gateway code.
  const source = catalogSource ?? process.env.CODEX_PROVIDER_CATALOG_SOURCE ?? join(process.env.CODEX_HOME ?? join(homedir(), ".codex"), "models_cache.json");
  let template: any;
  try {
    const models = JSON.parse(readFileSync(source, "utf8")).models;
    template = models.find((m: any) => m.model_messages?.instructions_template || m.base_instructions);
  } catch { /* report the configuration needed below */ }
  if (!template) throw new Error("Codex's instruction catalogue is missing. Run the native Codex model picker, or set CODEX_PROVIDER_CATALOG_SOURCE to its models_cache.json.");
  const instructions = template.model_messages?.instructions_template ? { model_messages: template.model_messages } : { base_instructions: template.base_instructions };
  writeFileSync(temp, JSON.stringify(modelCatalog(r, instructions)), { mode: 0o600 });
  renameSync(temp, catalog);
  const prefix = `model_providers.${r.provider.id}`;
  const key = keyName(r.provider.id, r.plan.id);
  return {
    env: { ...env, ...r.plan.env, [key]: r.key },
    config: {
      model_provider: r.provider.id, model: r.model.modelId,
      model_reasoning_effort: r.model.reasoningLevels?.[0] ?? "none",
      [`${prefix}.name`]: r.provider.name, [`${prefix}.base_url`]: r.plan.baseUrl,
      [`${prefix}.env_key`]: key, [`${prefix}.wire_api`]: "responses",
      model_catalog_json: catalog,
      "shell_environment_policy.inherit": "core",
      "shell_environment_policy.ignore_default_excludes": false,
      "shell_environment_policy.exclude": ["*KEY*", "*SECRET*", "*TOKEN*", "*PASSWORD*", "*CREDENTIAL*"],
      // A user config's explicit set map is applied after excludes; replace it too.
      "shell_environment_policy.set": {},
    },
  };
}

export function scrub(value: string, secret?: string): string {
  return (secret ? value.split(secret).join("[key]") : value).replace(/(authorization["']?\s*[:=]\s*["']?)(?:Bearer\s+)?[^\s,"'\\]+/gi, "$1[redacted]");
}

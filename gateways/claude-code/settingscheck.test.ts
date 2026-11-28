import { describe, expect, test } from "bun:test";
import { mkdirSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { ManagedEnvError, checkAnthropicSettings, managedEnvConflicts } from "./settingscheck.ts";

function folders() {
  const home = mkdtempSync(join(tmpdir(), "scheck-home-"));
  const cwd = mkdtempSync(join(tmpdir(), "scheck-work-"));
  mkdirSync(join(home, ".claude"));
  mkdirSync(join(cwd, ".claude"));
  return { home, cwd, env: {} as Record<string, string | undefined> };
}

describe("managed variables in Claude Code settings", () => {
  test("clean or missing settings pass", () => {
    const where = folders();
    expect(() => checkAnthropicSettings(where)).not.toThrow();
    writeFileSync(join(where.home, ".claude", "settings.json"), JSON.stringify({ env: { MY_FLAG: "1" }, permissions: {} }));
    expect(managedEnvConflicts(where)).toEqual([]);
  });

  test("each layer is checked and the error names file and variable", () => {
    const where = folders();
    writeFileSync(join(where.home, ".claude", "settings.json"), JSON.stringify({ env: { ANTHROPIC_BASE_URL: "http://x" } }));
    writeFileSync(join(where.cwd, ".claude", "settings.json"), JSON.stringify({ env: { CLAUDE_CODE_SUBAGENT_MODEL: "m" } }));
    writeFileSync(join(where.cwd, ".claude", "settings.local.json"), JSON.stringify({ env: { CLAUDE_CODE_USE_BEDROCK: "1" } }));
    expect(managedEnvConflicts(where).map((c) => c.variable)).toEqual(["ANTHROPIC_BASE_URL", "CLAUDE_CODE_SUBAGENT_MODEL", "CLAUDE_CODE_USE_BEDROCK"]);
    try { checkAnthropicSettings(where); throw new Error("expected refusal"); } catch (error) {
      expect(error).toBeInstanceOf(ManagedEnvError);
      expect((error as Error).message).toContain(join(where.home, ".claude", "settings.json"));
      expect((error as Error).message).toContain("ANTHROPIC_BASE_URL");
      expect((error as Error).message).not.toContain("http://x");
    }
  });

  test("a config folder override replaces the home folder; bad JSON is ignored", () => {
    const where = folders();
    const config = mkdtempSync(join(tmpdir(), "scheck-cfg-"));
    writeFileSync(join(config, "settings.json"), JSON.stringify({ env: { ANTHROPIC_MODEL: "m" } }));
    writeFileSync(join(where.home, ".claude", "settings.json"), "{ not json");
    expect(managedEnvConflicts({ ...where, env: { CLAUDE_CONFIG_DIR: config } }).map((c) => c.variable)).toEqual(["ANTHROPIC_MODEL"]);
    expect(managedEnvConflicts(where)).toEqual([]);
  });
});

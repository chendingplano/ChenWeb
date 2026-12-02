// DeepSeek Harness in walled sessions (openspec walled-off-sessions). A walled workspace's dsh ACP
// process runs inside that workspace's container, with the user's own dsh home (DSH_HOME). The
// DeepSeek key stays in the gateway (DEEPSEEK_HARNESS_SYSTEM_API_KEY): dsh gets the key proxy as its
// DeepSeek endpoint and the container's token as its key. A key stored in a dsh home would win over
// those, so the user's home holds none; only the gateway's profiles are copied in.
import { cpSync, existsSync, mkdirSync } from "node:fs";
import { join } from "node:path";
import type { WalledFolder } from "../common/folders.ts";
import { acpServer, type Connect } from "./acp.ts";

export const DEEPSEEK_API = "https://api.deepseek.com";

/** The user's dsh home, with the gateway's ACP profile copied in once (profiles hold no keys). */
export function userDshHome(home: string, gatewayDshHome: string): string {
  const dsh = join(home, ".dsh");
  mkdirSync(join(dsh, "sessions"), { recursive: true, mode: 0o700 });
  const profile = join(gatewayDshHome, "profiles", "acp");
  const target = join(dsh, "profiles", "acp");
  if (existsSync(profile) && !existsSync(target)) cpSync(profile, target, { recursive: true, filter: (source) => !/(^|\/)\.(credentials|env)/.test(source.slice(profile.length)) });
  return dsh;
}

/** Starts dsh's ACP server in the walled folder's container, reaching DeepSeek through the key proxy. */
export function walledAcp(options: { folder: string; walled: WalledFolder; gatewayDshHome: string; apiKey: string }): Connect {
  const { folder, walled } = options;
  const dsh = userDshHome(walled.home, options.gatewayDshHome);
  const upstreams = [{ id: "deepseek", baseUrl: DEEPSEEK_API, key: options.apiKey }];
  return acpServer({
    bin: "dsh", cwd: folder, env: {},
    spawn: async (argv, _env, cwd) => {
      const lease = await walled.walls.ensure(folder, { upstreams });
      return walled.walls.spawnBun(folder, cwd, { HOME: walled.home, DSH_HOME: dsh, DEEPSEEK_BASE_URL: `${lease.proxy}/u/deepseek/anthropic`, DEEPSEEK_API_KEY: lease.token },
        ["dsh", ...argv.slice(1)], { stderr: "inherit", upstreams });
    },
  });
}

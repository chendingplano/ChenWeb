// Walled-off sessions (openspec walled-off-sessions). On a Linux server a gateway started with
// SEMOS_WALLED=1 runs each server workspace's assistant processes in a container of their own: one
// container per workspace and harness, holding only the folders on the session's folder list (sent
// by ChenWeb in the X-SemOS-Wall header) at their real server paths, plus the user's own assistant
// home and sign-in folders. No API key enters a container: it gets the key proxy's address and a
// token instead (see keyproxy.ts).
import { createHash } from "node:crypto";
import { spawn as spawnChild, type ChildProcess } from "node:child_process";
import { mkdirSync, statSync } from "node:fs";
import { isAbsolute, join, normalize, sep } from "node:path";
import type { KeyProxy, Upstream } from "./keyproxy.ts";

export class WallError extends Error {}

export interface WalledSettings {
  runtime: "docker" | "podman";
  image: string;
  network: string;
  /** host:port the key proxy listens on; containers reach it at this address. */
  proxyAddr: string;
  idleMs: number;
  memory?: string;
  cpus?: string;
  pids?: number;
  /** The server's workspace root folders: a request for a folder inside one must carry a folder list. */
  workspaceRoots: string[];
  /** Extra host:port pairs the reach check expects to be closed from a container. */
  reachClosed: string[];
  /** A public host:port the reach check expects to be open. */
  reachOpen: string;
}

const list = (value: string | undefined) => (value ?? "").split(/[,:]/).map((v) => v.trim()).filter(Boolean);
const pairs = (value: string | undefined) => (value ?? "").split(",").map((v) => v.trim()).filter(Boolean);

/**
 * The walled settings from the environment, or undefined when SEMOS_WALLED is not "1". Walled mode
 * needs Linux; elsewhere it is refused, so a gateway never believes it is walled when it is not.
 */
export function walledSettings(env: Record<string, string | undefined>, platform: string = process.platform): WalledSettings | undefined {
  if (env.SEMOS_WALLED !== "1") return undefined;
  if (platform !== "linux") throw new WallError(`SEMOS_WALLED=1 needs a Linux server; this one runs ${platform}. Start the gateway without it (MID-20261202-42)`);
  const runtime = env.SEMOS_WALLED_RUNTIME || "docker";
  if (runtime !== "docker" && runtime !== "podman") throw new WallError(`SEMOS_WALLED_RUNTIME must be docker or podman (MID-20261202-44)`);
  const image = env.SEMOS_WALLED_IMAGE ?? "";
  if (!image) throw new WallError("SEMOS_WALLED_IMAGE must name the session image, as scripts/build-semos-session-image.sh printed it (MID-20261202-46)");
  const proxyAddr = env.SEMOS_WALLED_PROXY_ADDR ?? "";
  if (!/^[A-Za-z0-9.-]+:\d{1,5}$/.test(proxyAddr)) throw new WallError("SEMOS_WALLED_PROXY_ADDR must be host:port on the container network, such as 172.30.0.1:4418 (MID-20261202-48)");
  const workspaceRoots = list(env.SEMOS_WALLED_WORKSPACES).map((p) => normalize(p).replace(/\/+$/, ""));
  if (!workspaceRoots.length || workspaceRoots.some((p) => !isAbsolute(p))) throw new WallError("SEMOS_WALLED_WORKSPACES must list the server's workspace root folders, separated by commas (MID-20261202-50)");
  const idle = Number(env.SEMOS_WALLED_IDLE_MINUTES ?? "30");
  const pids = env.SEMOS_WALLED_PIDS ? Number(env.SEMOS_WALLED_PIDS) : 512;
  return {
    runtime, image, proxyAddr, workspaceRoots,
    network: env.SEMOS_WALLED_NETWORK || "semos-sessions",
    idleMs: (Number.isFinite(idle) && idle > 0 ? idle : 30) * 60_000,
    memory: env.SEMOS_WALLED_MEMORY || "4g",
    cpus: env.SEMOS_WALLED_CPUS || "2",
    pids: Number.isSafeInteger(pids) && pids > 0 ? pids : 512,
    reachClosed: pairs(env.SEMOS_WALLED_REACH_CLOSED),
    reachOpen: env.SEMOS_WALLED_REACH_OPEN || "api.anthropic.com:443",
  };
}

export interface Mount { path: string; rw: boolean }
/** A session's folder list as ChenWeb sends it. unreachable is for logs only. */
export interface Wall { user: string; workspace: number; mounts: Mount[]; unreachable?: { path: string; level: string }[] }

const USER = /^[A-Za-z0-9_-]{1,128}$/;

const within = (path: string, dir: string) => path === dir || path.startsWith(dir.endsWith(sep) ? dir : dir + sep);

/** Reads and checks the X-SemOS-Wall header: base64url JSON, absolute existing folders, cwd among the read-write ones. */
export function parseWall(header: string | null, cwd: string): Wall {
  if (!header) throw new WallError("this folder needs its folder list (X-SemOS-Wall) on a walled gateway (MID-20261202-75)");
  let raw: unknown;
  try { raw = JSON.parse(Buffer.from(header, "base64url").toString("utf8")); } catch { throw new WallError("the folder list is not readable (MID-20261202-77)"); }
  const w = raw as Partial<Wall>;
  if (!w || typeof w !== "object" || typeof w.user !== "string" || !USER.test(w.user) || !Number.isSafeInteger(w.workspace) || !Array.isArray(w.mounts) || w.mounts.length === 0 || w.mounts.length > 500) {
    throw new WallError("the folder list is not valid (MID-20261202-80)");
  }
  const mounts: Mount[] = [];
  for (const m of w.mounts as Partial<Mount>[]) {
    if (!m || typeof m.path !== "string" || typeof m.rw !== "boolean" || !isAbsolute(m.path) || /[\0,\n\r]/.test(m.path)) throw new WallError("the folder list names a folder that is not valid (MID-20261202-84)");
    const path = normalize(m.path).replace(/\/+$/, "") || "/";
    let dir = false;
    try { dir = statSync(path).isDirectory(); } catch { /* reported below */ }
    if (!dir) throw new WallError(`the folder list names a folder that does not exist: ${path} (MID-20261202-88)`);
    mounts.push({ path, rw: m.rw });
  }
  if (!mounts.some((m) => m.rw && m.path === cwd)) throw new WallError("the session's folder is not a writable folder on its list (MID-20261202-91)");
  return { user: w.user, workspace: w.workspace as number, mounts };
}

/** Drops a mount inside (or equal to) another of the same or a higher level; a deeper writable one under a read-only one stays. */
export function reduceMounts(mounts: Mount[]): Mount[] {
  const sorted = [...mounts].sort((a, b) => a.path < b.path ? -1 : a.path > b.path ? 1 : Number(b.rw) - Number(a.rw));
  const kept: Mount[] = [];
  for (const m of sorted) if (!kept.some((k) => within(m.path, k.path) && (k.rw || !m.rw))) kept.push(m);
  return kept;
}

/** The hash a container is labelled with: the image and its mounts. A request whose hash differs replaces the container. */
export function wallHash(image: string, mounts: Mount[]): string {
  return createHash("sha256").update(image + "\n" + reduceMounts(mounts).map((m) => `${m.rw ? "rw" : "ro"} ${m.path}`).join("\n")).digest("hex").slice(0, 32);
}

/** A user's own assistant home on this gateway, readable by the server's account only. */
export function userHome(stateDir: string, user: string): string {
  if (!USER.test(user)) throw new WallError("invalid user ID (MID-20261202-10)");
  const home = join(stateDir, "homes", user);
  mkdirSync(home, { recursive: true, mode: 0o700 });
  return home;
}

/** Runs the container runtime and returns its exit code and output. Replaced by a fake in tests. */
export type Runner = (args: string[]) => Promise<{ code: number; stdout: string; stderr: string }>;

export function runtimeRunner(runtime: string): Runner {
  return async (args) => {
    const proc = Bun.spawn([runtime, ...args], { env: clientEnv(process.env), stdout: "pipe", stderr: "pipe" });
    const [stdout, stderr, code] = await Promise.all([new Response(proc.stdout).text(), new Response(proc.stderr).text(), proc.exited]);
    return { code, stdout, stderr };
  };
}

// What the runtime's own command needs from the gateway's environment; nothing else, secrets least of all.
const CLIENT_VARS = ["PATH", "HOME", "USER", "LANG", "DOCKER_HOST", "DOCKER_CONFIG", "DOCKER_CONTEXT", "DOCKER_CERT_PATH", "DOCKER_TLS_VERIFY", "XDG_RUNTIME_DIR", "CONTAINER_HOST", "CONTAINERS_CONF"];
export function clientEnv(source: Record<string, string | undefined>): Record<string, string> {
  const env: Record<string, string> = {};
  for (const name of CLIENT_VARS) if (source[name]) env[name] = source[name]!;
  return env;
}

const SECRET_NAME = /SECRET|PASSWORD|API_KEY|TOKEN|CREDENTIAL|_KEY$/i;
const ENV_NAME = /^[A-Za-z_][A-Za-z0-9_]{0,127}$/;

/**
 * The command that runs a program in a container. Values of secret-looking variables (tokens) are
 * passed by name only (`-e NAME`): the runtime's client takes them from its own environment, so they
 * never appear on the server's process list. Other values are given inline.
 */
export function execCommand(settings: Pick<WalledSettings, "runtime">, container: string, cwd: string, env: Record<string, string | undefined>, argv: string[], base: Record<string, string | undefined> = process.env): { argv: string[]; env: Record<string, string> } {
  const client = clientEnv(base);
  const flags: string[] = [];
  for (const [name, value] of Object.entries(env)) {
    if (value === undefined) continue;
    if (!ENV_NAME.test(name) || /[\0\n]/.test(value)) throw new WallError(`environment variable ${name} cannot be passed into a container (MID-20261202-48)`);
    if (SECRET_NAME.test(name) && !(name in client)) { flags.push("-e", name); client[name] = value; } else flags.push("-e", `${name}=${value}`);
  }
  return { argv: [settings.runtime, "exec", "-i", "-w", cwd, ...flags, container, ...argv], env: client };
}

export interface ContainerSpec { name: string; user: string; workspace: number; harness: string; hash: string; mounts: Mount[]; uid: number; gid: number }

/** The arguments that start a session container: no added privileges, a read-only system, limits, identity mounts. */
export function runArgs(settings: WalledSettings, spec: ContainerSpec): string[] {
  const args = ["run", "-d", "--init", "--name", spec.name,
    "--label", `semos.user=${spec.user}`, "--label", `semos.workspace=${spec.workspace}`, "--label", `semos.harness=${spec.harness}`, "--label", `semos.wall=${spec.hash}`,
    "--user", `${spec.uid}:${spec.gid}`, "--cap-drop=ALL", "--security-opt=no-new-privileges", "--read-only", "--tmpfs", "/tmp:rw,exec,nosuid,nodev,size=1g", // exec: Docker's tmpfs is noexec by default, which breaks dsh's native addon, go run/test, compiled helpers
    "--network", settings.network];
  if (settings.runtime === "podman") args.push("--userns=keep-id");
  if (settings.memory) args.push("--memory", settings.memory);
  if (settings.cpus) args.push("--cpus", settings.cpus);
  if (settings.pids) args.push("--pids-limit", String(settings.pids));
  // Parents before children, so a writable folder inside a read-only one stays writable.
  for (const m of reduceMounts(spec.mounts).sort((a, b) => a.path.split(sep).length - b.path.split(sep).length || (a.path < b.path ? -1 : 1))) {
    args.push("--mount", `type=bind,src=${m.path},dst=${m.path}${m.rw ? "" : ",readonly"}`);
  }
  args.push(settings.image, "sleep", "infinity");
  return args;
}

/** What a session's processes need from its container: its name and the token that works through the key proxy. */
export interface Lease { name: string; token: string; proxy: string }

interface Container { name: string; hash: string; token: string; procs: Set<object>; idle?: ReturnType<typeof setTimeout>; mounts: Mount[] }
interface Box { user: string; workspace: number; home: string; wall: Mount[]; extras: Mount[]; container?: Container; queue: Promise<unknown> }

export interface WallsOptions { settings: WalledSettings; harness: string; proxy: KeyProxy; run?: Runner; uid?: number; gid?: number; log?: (line: string) => void; spawnNode?: typeof spawnChild; spawnBun?: typeof Bun.spawn }

/** The containers of one gateway, one per workspace. */
export class Walls {
  readonly settings: WalledSettings;
  readonly harness: string;
  #boxes = new Map<string, Box>();
  #run: Runner;
  #proxy: KeyProxy;
  #uid: number;
  #gid: number;
  #log: (line: string) => void;
  #spawnNode: typeof spawnChild;
  #spawnBun: typeof Bun.spawn;

  constructor(options: WallsOptions) {
    this.settings = options.settings;
    this.harness = options.harness;
    this.#proxy = options.proxy;
    this.#run = options.run ?? runtimeRunner(options.settings.runtime);
    this.#uid = options.uid ?? process.getuid?.() ?? 0;
    this.#gid = options.gid ?? process.getgid?.() ?? 0;
    this.#log = options.log ?? ((line) => console.log(line));
    this.#spawnNode = options.spawnNode ?? spawnChild;
    this.#spawnBun = options.spawnBun ?? Bun.spawn;
  }

  /** Whether a folder is inside one of the server's workspace roots, so it must be walled. */
  needsWall(folder: string): boolean { return this.settings.workspaceRoots.some((root) => within(folder, root) && folder !== root); }

  /** Removes every container this harness left behind; their processes were cut off when the gateway stopped. */
  async removeLeftovers(): Promise<number> {
    const listed = await this.#run(["ps", "-aq", "--filter", `label=semos.harness=${this.harness}`]);
    const ids = listed.stdout.split("\n").map((s) => s.trim()).filter(Boolean);
    if (ids.length) await this.#run(["rm", "-f", ...ids]);
    return ids.length;
  }

  /**
   * Records a request's folder list for a workspace folder. A container started with another list is
   * stopped now; the next process starts a new one. The workspace's user never changes.
   */
  async update(folder: string, wall: Wall, home: string): Promise<void> {
    let box = this.#boxes.get(folder);
    if (box && (box.user !== wall.user || box.workspace !== wall.workspace)) throw new WallError("this folder belongs to another workspace's user (MID-20261202-24)");
    if (!box) {
      box = { user: wall.user, workspace: wall.workspace, home, wall: wall.mounts, extras: [], queue: Promise.resolve() };
      this.#boxes.set(folder, box);
      return;
    }
    box.wall = wall.mounts;
    const current = box.container;
    if (current && current.hash !== wallHash(this.settings.image, this.#mounts(box))) {
      this.#log(`walled container ${current.name} replaced: the folder list changed (MID-20261202-33)`);
      await this.#locked(box, () => this.#stop(box!));
    }
  }

  #mounts(box: Box): Mount[] { return [...box.wall, { path: box.home, rw: true }, ...box.extras]; }

  #locked<T>(box: Box, work: () => Promise<T>): Promise<T> {
    const next = box.queue.then(work, work);
    box.queue = next.catch(() => undefined);
    return next;
  }

  /**
   * The workspace's running container, started first when needed. extras are further folders of the
   * user (sign-in folders); upstreams are the providers the token may reach through the key proxy.
   */
  ensure(folder: string, options: { extras?: Mount[]; upstreams?: Upstream[] } = {}): Promise<Lease> {
    const box = this.#boxes.get(folder);
    if (!box) return Promise.reject(new WallError("no folder list was received for this folder (MID-20261202-52)"));
    return this.#locked(box, async () => {
      for (const extra of options.extras ?? []) if (!box.extras.some((e) => e.path === extra.path && e.rw === extra.rw)) box.extras.push(extra);
      const mounts = this.#mounts(box);
      const hash = wallHash(this.settings.image, mounts);
      if (box.container && box.container.hash !== hash) await this.#stop(box);
      if (box.container && !(await this.#alive(box.container.name))) {
        // Removed behind our back (a runtime restart, a manual removal): forget it and start a new one.
        this.#log(`walled container ${box.container.name} is gone; starting a new one (MID-20261203-60)`);
        clearTimeout(box.container.idle);
        this.#proxy.revoke(box.container.token);
        box.container = undefined;
      }
      if (!box.container) {
        const name = `semos-${this.harness}-ws${box.workspace}`;
        await this.#run(["rm", "-f", name]);
        const started = await this.#run(runArgs(this.settings, { name, user: box.user, workspace: box.workspace, harness: this.harness, hash, mounts, uid: this.#uid, gid: this.#gid }));
        if (started.code !== 0) throw new WallError(`the session container could not start: ${started.stderr.trim().slice(0, 300)} (MID-20261202-69)`);
        const token = this.#proxy.issue(name, box.user);
        box.container = { name, hash, token, procs: new Set(), mounts };
        this.#log(`walled container ${name} started for user ${box.user} with ${reduceMounts(mounts).length} folders (MID-20261202-72)`);
        this.#armIdle(box);
      }
      for (const upstream of options.upstreams ?? []) this.#proxy.allow(box.container.token, upstream);
      return { name: box.container.name, token: box.container.token, proxy: `http://${this.settings.proxyAddr}` };
    });
  }

  /** Runs a program in the folder's container with node's spawn (Claude Code's SDK needs a ChildProcess). The lease must be current. */
  spawnNode(folder: string, lease: Lease, cwd: string, env: Record<string, string | undefined>, argv: string[]): ChildProcess {
    const command = execCommand(this.settings, lease.name, cwd, env, argv);
    const child = this.#spawnNode(command.argv[0]!, command.argv.slice(1), { env: command.env, stdio: ["pipe", "pipe", "pipe"] });
    this.#track(folder, lease, child, new Promise((resolve) => child.once("exit", resolve)));
    child.stderr?.on("data", (chunk) => process.stderr.write(chunk));
    return child;
  }

  /** Runs a program in the folder's container with Bun.spawn, piped like the harness's own process. */
  async spawnBun<E extends "pipe" | "inherit">(folder: string, cwd: string, env: Record<string, string | undefined>, argv: string[], options: { stderr: E; extras?: Mount[]; upstreams?: Upstream[] }) {
    const lease = await this.ensure(folder, options);
    const command = execCommand(this.settings, lease.name, cwd, env, argv);
    const proc = this.#spawnBun(command.argv, { env: command.env, stdin: "pipe", stdout: "pipe", stderr: options.stderr });
    this.#track(folder, lease, proc, proc.exited);
    return proc;
  }

  #track(folder: string, lease: Lease, handle: object, exited: Promise<unknown>) {
    const box = this.#boxes.get(folder);
    const container = box?.container;
    if (!box || !container || container.name !== lease.name || container.token !== lease.token) return;
    container.procs.add(handle);
    clearTimeout(container.idle);
    void exited.then(() => {
      container.procs.delete(handle);
      if (box.container === container) this.#armIdle(box);
    });
  }

  #armIdle(box: Box) {
    const container = box.container;
    if (!container || container.procs.size > 0) return;
    clearTimeout(container.idle);
    container.idle = setTimeout(() => {
      if (box.container !== container || container.procs.size > 0) return;
      this.#log(`walled container ${container.name} stopped after ${Math.round(this.settings.idleMs / 60_000)} idle minutes (MID-20261202-16)`);
      void this.#locked(box, () => box.container === container ? this.#stop(box) : Promise.resolve());
    }, this.settings.idleMs);
  }

  async #stop(box: Box) {
    const container = box.container;
    if (!container) return;
    box.container = undefined;
    clearTimeout(container.idle);
    this.#proxy.revoke(container.token);
    await this.#remove(container.name);
  }

  /** Whether the runtime says the container is running. */
  async #alive(name: string): Promise<boolean> {
    const state = await this.#run(["inspect", "-f", "{{.State.Running}}", name]).catch(() => undefined);
    return state?.code === 0 && state.stdout.trim() === "true";
  }

  /**
   * Removes a container. On some hosts the runtime takes about ten seconds to act on rm -f, and
   * the processes inside run until then, so they are killed first (a quick exec) and the removal follows.
   */
  async #remove(name: string): Promise<void> {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const limit = new Promise<undefined>((resolve) => { timer = setTimeout(() => resolve(undefined), 5000); });
    await Promise.race([this.#run(["exec", name, "sh", "-c", "kill -9 -1"]).catch(() => undefined), limit]);
    clearTimeout(timer);
    await this.#run(["rm", "-f", name]);
  }

  /** Stops every container holding one of these folders, or a folder inside or around one. Returns how many stopped. */
  async stopContaining(paths: string[]): Promise<number> {
    const clean = paths.filter((p) => typeof p === "string" && isAbsolute(p)).map((p) => normalize(p).replace(/\/+$/, "") || "/");
    let stopped = 0;
    for (const box of this.#boxes.values()) {
      const container = box.container;
      if (!container || !container.mounts.some((m) => clean.some((p) => within(m.path, p) || within(p, m.path)))) continue;
      await this.#locked(box, () => box.container === container ? this.#stop(box) : Promise.resolve());
      this.#log(`walled container ${container.name} stopped: access to one of its folders was removed (MID-20261202-56)`);
      stopped++;
    }
    return stopped;
  }

  /** The containers running now, for tests and logs. */
  running(): string[] { return [...this.#boxes.values()].flatMap((b) => b.container ? [b.container.name] : []); }
}

/**
 * Checks before a walled gateway serves anything: the network exists, the harness program is in the
 * image, and from a container the key proxy and a public address answer while the server's own
 * ports and private addresses do not. Throws WallError naming what is wrong.
 */
export async function startChecks(settings: WalledSettings, program: string[], run: Runner = runtimeRunner(settings.runtime)): Promise<void> {
  if ((await run(["network", "inspect", settings.network])).code !== 0) {
    throw new WallError(`the container network ${settings.network} is missing; create it as the runbook says (MID-20261202-73)`);
  }
  const version = await run(["run", "--rm", "--network", "none", settings.image, ...program]);
  if (version.code !== 0) throw new WallError(`the session image ${settings.image} cannot run ${program.join(" ")}: ${version.stderr.trim().slice(0, 200)} (MID-20261202-76)`);
  const proxyHost = settings.proxyAddr.slice(0, settings.proxyAddr.lastIndexOf(":"));
  const closed = [`${proxyHost}:5432`, `${proxyHost}:22`, ...settings.reachClosed];
  const targets = [settings.proxyAddr, settings.reachOpen, ...closed];
  const script = targets.map((t) => {
    const at = t.lastIndexOf(":");
    return `if timeout 4 bash -c 'exec 3<>/dev/tcp/${t.slice(0, at)}/${t.slice(at + 1)}' 2>/dev/null; then echo "open ${t}"; else echo "closed ${t}"; fi`;
  }).join("; ");
  if (targets.some((t) => !/^[A-Za-z0-9.-]+:\d{1,5}$/.test(t))) throw new WallError("a reach-check address is not host:port (MID-20261202-84)");
  const reach = await run(["run", "--rm", "--network", settings.network, "--cap-drop=ALL", "--security-opt=no-new-privileges", settings.image, "bash", "-c", script]);
  const open = new Set(reach.stdout.split("\n").filter((l) => l.startsWith("open ")).map((l) => l.slice(5).trim()));
  if (!open.has(settings.proxyAddr)) throw new WallError(`a container cannot reach the key proxy at ${settings.proxyAddr} (MID-20261202-87)`);
  if (!open.has(settings.reachOpen)) throw new WallError(`a container cannot reach ${settings.reachOpen}; sessions need the internet (MID-20261202-88)`);
  const leaks = closed.filter((t) => open.has(t));
  if (leaks.length) throw new WallError(`a container can reach ${leaks.join(", ")}, which must be closed; fix the firewall as the runbook says (MID-20261202-90)`);
}

/** Answers the routes every walled gateway shares: POST /v1/walls/stop. Undefined for other requests. */
export async function wallRoutes(request: Request, walls: Walls): Promise<Response | undefined> {
  const path = new URL(request.url).pathname;
  if (path !== "/v1/walls/stop") return undefined;
  if (request.method !== "POST") return Response.json({ error: "use POST (MID-20261202-97)" }, { status: 405 });
  let paths: unknown;
  try { paths = ((await request.json()) as { paths?: unknown }).paths; } catch { /* reported below */ }
  if (!Array.isArray(paths) || paths.length === 0 || paths.length > 1000 || paths.some((p) => typeof p !== "string" || !isAbsolute(p))) {
    return Response.json({ error: "send the folders as {\"paths\": [\"/absolute/path\"]} (MID-20261202-01)" }, { status: 400 });
  }
  return Response.json({ stopped: await walls.stopContaining(paths as string[]) });
}

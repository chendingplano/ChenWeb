import { describe, expect, test } from "bun:test";
import { mkdirSync, mkdtempSync, statSync } from "node:fs";
import { tmpdir } from "node:os";
import { spawn as spawnChild } from "node:child_process";
import { join } from "node:path";
import { KeyProxy } from "./keyproxy.ts";
import { WallError, Walls, execCommand, parseWall, reduceMounts, runArgs, startChecks, userHome, wallHash, wallRoutes, walledSettings, type Runner, type WalledSettings } from "./walled.ts";
import { routeByFolder } from "./folders.ts";

const base = (): WalledSettings => ({ runtime: "docker", image: "semos-session:abc", network: "semos-sessions", proxyAddr: "172.30.0.1:4418", idleMs: 60_000,
  memory: "4g", cpus: "2", pids: 512, workspaceRoots: [], reachClosed: [], reachOpen: "api.anthropic.com:443" });

const header = (wall: unknown) => Buffer.from(JSON.stringify(wall)).toString("base64url");

/** A fake runtime that records each command and answers from a script. */
function fakeRuntime(answer: (args: string[]) => { code?: number; stdout?: string; stderr?: string } = () => ({})): { run: Runner; calls: string[][] } {
  const calls: string[][] = [];
  // An unscripted `inspect` says the container is running, as a healthy runtime would.
  return { calls, run: async (args) => { calls.push(args); let a = answer(args); if (args[0] === "inspect" && Object.keys(a).length === 0) a = { stdout: "true\n" }; return { code: a.code ?? 0, stdout: a.stdout ?? "", stderr: a.stderr ?? "" }; } };
}

function folders() {
  const root = mkdtempSync(join(tmpdir(), "walled-"));
  const ws = join(root, "workspaces", "u-1", "ws-7");
  const cloud = join(root, "users", "u-1");
  const projects = join(root, "shared", "Projects");
  const pumps = join(projects, "Pumps");
  for (const d of [ws, cloud, pumps]) mkdirSync(d, { recursive: true });
  return { root, ws, cloud, projects, pumps, workspaces: join(root, "workspaces") };
}

describe("walled settings", () => {
  test("off unless SEMOS_WALLED=1, refused off Linux, and complete on Linux", () => {
    expect(walledSettings({})).toBeUndefined();
    expect(() => walledSettings({ SEMOS_WALLED: "1" }, "darwin")).toThrow(/needs a Linux server.*MID-20261202-/);
    expect(() => walledSettings({ SEMOS_WALLED: "1" }, "linux")).toThrow(/SEMOS_WALLED_IMAGE/);
    const s = walledSettings({ SEMOS_WALLED: "1", SEMOS_WALLED_IMAGE: "semos-session:1", SEMOS_WALLED_PROXY_ADDR: "172.30.0.1:4418", SEMOS_WALLED_WORKSPACES: "/srv/ws,/srv/ws2/", SEMOS_WALLED_RUNTIME: "podman", SEMOS_WALLED_IDLE_MINUTES: "5" }, "linux")!;
    expect(s.runtime).toBe("podman");
    expect(s.workspaceRoots).toEqual(["/srv/ws", "/srv/ws2"]);
    expect(s.idleMs).toBe(300_000);
    expect(s.network).toBe("semos-sessions");
  });
});

describe("folder list", () => {
  test("is read from the header and checked", () => {
    const f = folders();
    const good = { user: "u-1", workspace: 7, mounts: [{ path: f.ws, rw: true }, { path: f.projects + "/", rw: false }] };
    expect(parseWall(header(good), f.ws).mounts).toEqual([{ path: f.ws, rw: true }, { path: f.projects, rw: false }]);
    expect(() => parseWall(null, f.ws)).toThrow(WallError);
    expect(() => parseWall("%%%", f.ws)).toThrow(/not readable/);
    expect(() => parseWall(header({ ...good, user: "../x" }), f.ws)).toThrow(/not valid/);
    expect(() => parseWall(header({ ...good, mounts: [{ path: "relative", rw: true }] }), f.ws)).toThrow(/not valid/);
    expect(() => parseWall(header({ ...good, mounts: [...good.mounts, { path: join(f.root, "missing"), rw: false }] }), f.ws)).toThrow(/does not exist/);
    // The session's own folder must be a writable folder on the list.
    expect(() => parseWall(header({ ...good, mounts: [{ path: f.ws, rw: false }] }), f.ws)).toThrow(/not a writable folder/);
    expect(() => parseWall(header(good), f.cloud)).toThrow(/not a writable folder/);
  });

  test("nested mounts are reduced; the hash follows the mounts", () => {
    const reduced = reduceMounts([{ path: "/a", rw: false }, { path: "/a/b", rw: true }, { path: "/a/c", rw: false }, { path: "/a/b/d", rw: false }, { path: "/a", rw: true }]);
    expect(reduced).toEqual([{ path: "/a", rw: true }]);
    expect(reduceMounts([{ path: "/a", rw: false }, { path: "/a/b", rw: true }, { path: "/ab", rw: false }])).toEqual([{ path: "/a", rw: false }, { path: "/a/b", rw: true }, { path: "/ab", rw: false }]);
    expect(wallHash("img", [{ path: "/a", rw: false }])).toBe(wallHash("img", [{ path: "/a", rw: false }, { path: "/a/x", rw: false }]));
    expect(wallHash("img", [{ path: "/a", rw: false }])).not.toBe(wallHash("img", [{ path: "/a", rw: true }]));
    expect(wallHash("img", [{ path: "/a", rw: false }])).not.toBe(wallHash("img2", [{ path: "/a", rw: false }]));
  });

  test("each user's home is private", () => {
    const state = mkdtempSync(join(tmpdir(), "state-"));
    const home = userHome(state, "u-1");
    expect(home).toBe(join(state, "homes", "u-1"));
    expect(statSync(home).mode & 0o777).toBe(0o700);
    expect(() => userHome(state, "../u-2")).toThrow(WallError);
  });
});

describe("container commands", () => {
  test("a container runs unprivileged, read-only, limited, with identity mounts, parents first", () => {
    const args = runArgs(base(), { name: "semos-codex-ws7", user: "u-1", workspace: 7, harness: "codex", hash: "h1", uid: 1001, gid: 1002,
      mounts: [{ path: "/srv/shared/Projects/Pumps", rw: true }, { path: "/srv/shared/Projects", rw: false }, { path: "/srv/ws/u-1/ws-7", rw: true }] });
    const text = args.join(" ");
    for (const part of ["run -d --init --name semos-codex-ws7", "--label semos.user=u-1", "--label semos.workspace=7", "--label semos.harness=codex", "--label semos.wall=h1",
      "--user 1001:1002", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--read-only", "--tmpfs /tmp", "--network semos-sessions",
      "--memory 4g", "--cpus 2", "--pids-limit 512", "semos-session:abc sleep infinity"]) expect(text).toContain(part);
    expect(text).not.toContain("--userns");
    const mounts = args.filter((a) => a.startsWith("type=bind"));
    expect(mounts).toEqual([
      "type=bind,src=/srv/shared/Projects,dst=/srv/shared/Projects,readonly",
      "type=bind,src=/srv/shared/Projects/Pumps,dst=/srv/shared/Projects/Pumps",
      "type=bind,src=/srv/ws/u-1/ws-7,dst=/srv/ws/u-1/ws-7",
    ]);
    expect(runArgs({ ...base(), runtime: "podman" }, { name: "n", user: "u", workspace: 1, harness: "pi", hash: "h", uid: 1, gid: 1, mounts: [] })).toContain("--userns=keep-id");
  });

  test("exec passes tokens by name only, so they never reach the process list", () => {
    const cmd = execCommand(base(), "semos-codex-ws7", "/srv/ws/u-1/ws-7", { HOME: "/state/homes/u-1", ANTHROPIC_API_KEY: "semos-token", OPENAI_BASE_URL: "http://172.30.0.1:4418/u/openai" }, ["codex", "app-server"],
      { PATH: "/usr/bin", HOME: "/home/gw", CODEX_GATEWAY_SECRET: "gw-secret", DOCKER_HOST: "unix:///run/docker.sock" });
    expect(cmd.argv).toEqual(["docker", "exec", "-i", "-w", "/srv/ws/u-1/ws-7", "-e", "HOME=/state/homes/u-1", "-e", "ANTHROPIC_API_KEY", "-e", "OPENAI_BASE_URL=http://172.30.0.1:4418/u/openai", "semos-codex-ws7", "codex", "app-server"]);
    expect(cmd.argv.join(" ")).not.toContain("semos-token");
    expect(cmd.env).toEqual({ PATH: "/usr/bin", HOME: "/home/gw", DOCKER_HOST: "unix:///run/docker.sock", ANTHROPIC_API_KEY: "semos-token" });
    expect(() => execCommand(base(), "c", "/w", { "BAD NAME": "x" }, ["true"])).toThrow(WallError);
  });
});

describe("containers", () => {
  const wallOf = (f: ReturnType<typeof folders>, extra: { path: string; rw: boolean }[] = []) => ({ user: "u-1", workspace: 7, mounts: [{ path: f.ws, rw: true }, ...extra] });

  test("one per workspace: started on first use, replaced when the list changes, stopped when idle, tokens revoked", async () => {
    const f = folders();
    const rt = fakeRuntime();
    const proxy = new KeyProxy({ log: () => {} });
    const lines: string[] = [];
    const walls = new Walls({ settings: { ...base(), idleMs: 50, workspaceRoots: [f.workspaces] }, harness: "codex", proxy, run: rt.run, uid: 1, gid: 1, log: (l) => lines.push(l) });
    expect(walls.needsWall(f.ws)).toBe(true);
    expect(walls.needsWall(f.workspaces)).toBe(false);
    expect(walls.needsWall(f.cloud)).toBe(false);
    await expect(walls.ensure(f.ws)).rejects.toThrow(/no folder list/);
    const home = join(f.root, "homes", "u-1");
    await walls.update(f.ws, wallOf(f), home);
    const first = await walls.ensure(f.ws, { upstreams: [{ id: "openai", baseUrl: "https://api.openai.com/v1", key: "sk-real" }] });
    expect(first.name).toBe("semos-codex-ws7");
    expect(first.proxy).toBe("http://172.30.0.1:4418");
    const run = rt.calls.find((c) => c[0] === "run")!;
    expect(run.join(" ")).toContain(`src=${home},dst=${home}`);
    // The same list again: the same container. Another list: a new one, and the old token stops working.
    await walls.update(f.ws, wallOf(f), home);
    expect((await walls.ensure(f.ws)).token).toBe(first.token);
    await walls.update(f.ws, wallOf(f, [{ path: f.projects, rw: false }]), home);
    expect(walls.running()).toEqual([]);
    expect(proxy.size).toBe(0);
    const second = await walls.ensure(f.ws);
    expect(second.token).not.toBe(first.token);
    // A sign-in folder added later replaces the container too.
    const third = await walls.ensure(f.ws, { extras: [{ path: f.cloud, rw: true }] });
    expect(third.token).not.toBe(second.token);
    // Another user's list for the same folder is refused.
    await expect(walls.update(f.ws, { ...wallOf(f), user: "u-2" }, home)).rejects.toThrow(/another workspace's user/);
    // No process ran: stopped after the idle time.
    await Bun.sleep(120);
    expect(walls.running()).toEqual([]);
    expect(lines.some((l) => l.includes("idle minutes"))).toBe(true);
    expect(rt.calls.filter((c) => c[0] === "rm" && c.includes("semos-codex-ws7")).length).toBeGreaterThanOrEqual(3);
  });

  test("a running process keeps the container; stopContaining stops it for a folder inside, equal to or around a mount", async () => {
    const f = folders();
    const rt = fakeRuntime();
    const proxy = new KeyProxy({ log: () => {} });
    const spawned: string[][] = [];
    const walls = new Walls({ settings: { ...base(), runtime: "docker", idleMs: 30, workspaceRoots: [f.workspaces] }, harness: "pi", proxy, run: rt.run, uid: 1, gid: 1, log: () => {},
      spawnNode: ((command: string, args: string[]) => { spawned.push([command, ...args]); return spawnChild("sleep", ["5"]); }) as typeof spawnChild });
    const home = join(f.root, "homes", "u-1");
    await walls.update(f.ws, wallOf(f, [{ path: f.projects, rw: false }]), home);
    const lease = await walls.ensure(f.ws);
    // A process that stays: the container outlives the idle time.
    const child = walls.spawnNode(f.ws, lease, f.ws, {}, ["sleep", "5"]);
    await Bun.sleep(80);
    expect(walls.running()).toEqual(["semos-pi-ws7"]);
    expect(spawned[0]!.slice(0, 7)).toEqual(["docker", "exec", "-i", "-w", f.ws, "semos-pi-ws7", "sleep"]);
    expect(await walls.stopContaining(["/elsewhere"])).toBe(0);
    expect(await walls.stopContaining([f.pumps])).toBe(1);
    expect(walls.running()).toEqual([]);
    child.kill();
    await walls.ensure(f.ws);
    expect(await walls.stopContaining([join(f.root, "shared")])).toBe(1);
  });

  test("a stopped container's processes are killed from inside first, then it is removed", async () => {
    const f = folders();
    const rt = fakeRuntime();
    const walls = new Walls({ settings: { ...base(), workspaceRoots: [f.workspaces] }, harness: "codex", proxy: new KeyProxy({ log: () => {} }), run: rt.run, uid: 1, gid: 1, log: () => {} });
    await walls.update(f.ws, wallOf(f, [{ path: f.projects, rw: false }]), join(f.root, "homes", "u-1"));
    await walls.ensure(f.ws);
    expect(await walls.stopContaining([f.pumps])).toBe(1);
    const stop = rt.calls.filter((c) => c.includes("semos-codex-ws7") && (c[0] === "exec" || (c[0] === "rm" && c[1] === "-f")));
    // The ensure's own cleanup of a same-named leftover comes first; the stop is the last two commands.
    expect(stop.slice(-2)).toEqual([["exec", "semos-codex-ws7", "sh", "-c", "kill -9 -1"], ["rm", "-f", "semos-codex-ws7"]]);
  });

  test("a container removed behind the gateway's back is started again", async () => {
    const f = folders();
    let alive = true;
    const rt = fakeRuntime((args) => args[0] === "inspect" ? { stdout: alive ? "true\n" : "", code: alive ? 0 : 1 } : {});
    const proxy = new KeyProxy({ log: () => {} });
    const lines: string[] = [];
    const walls = new Walls({ settings: { ...base(), workspaceRoots: [f.workspaces] }, harness: "deepseek-harness", proxy, run: rt.run, uid: 1, gid: 1, log: (l) => lines.push(l) });
    await walls.update(f.ws, wallOf(f), join(f.root, "homes", "u-1"));
    const first = await walls.ensure(f.ws);
    expect((await walls.ensure(f.ws)).token).toBe(first.token);
    expect(rt.calls.filter((c) => c[0] === "run").length).toBe(1);
    alive = false; // someone removed it, or the runtime restarted
    const second = await walls.ensure(f.ws);
    alive = true;
    expect(second.token).not.toBe(first.token);
    expect(rt.calls.filter((c) => c[0] === "run").length).toBe(2);
    expect(lines.some((l) => l.includes("is gone; starting a new one"))).toBe(true);
    expect(proxy.size).toBe(1); // the old token was revoked
  });

  test("leftovers are removed at start", async () => {
    const rt = fakeRuntime((args) => args[0] === "ps" ? { stdout: "abc\ndef\n" } : {});
    const walls = new Walls({ settings: base(), harness: "claude-code", proxy: new KeyProxy({ log: () => {} }), run: rt.run, log: () => {} });
    expect(await walls.removeLeftovers()).toBe(2);
    expect(rt.calls).toEqual([["ps", "-aq", "--filter", "label=semos.harness=claude-code"], ["rm", "-f", "abc", "def"]]);
  });
});

describe("start checks", () => {
  test("refuse a missing network, a missing program, an unreachable proxy and an open server port", async () => {
    const reach = (open: string[]) => fakeRuntime((args) => {
      if (args[0] === "run" && args.includes("bash")) return { stdout: ["172.30.0.1:4418", "api.anthropic.com:443", "172.30.0.1:5432", "172.30.0.1:22", "192.168.1.1:80"].map((t) => `${open.includes(t) ? "open" : "closed"} ${t}`).join("\n") };
      return {};
    });
    const s = { ...base(), reachClosed: ["192.168.1.1:80"] };
    await startChecks(s, ["codex", "--version"], reach(["172.30.0.1:4418", "api.anthropic.com:443"]).run);
    await expect(startChecks(s, ["codex", "--version"], fakeRuntime((a) => a[0] === "network" ? { code: 1 } : {}).run)).rejects.toThrow(/network semos-sessions is missing/);
    await expect(startChecks(s, ["codex", "--version"], fakeRuntime((a) => a.includes("--version") ? { code: 127, stderr: "not found" } : {}).run)).rejects.toThrow(/cannot run codex --version/);
    await expect(startChecks(s, ["codex", "--version"], reach(["api.anthropic.com:443"]).run)).rejects.toThrow(/cannot reach the key proxy/);
    await expect(startChecks(s, ["codex", "--version"], reach(["172.30.0.1:4418"]).run)).rejects.toThrow(/sessions need the internet/);
    await expect(startChecks(s, ["codex", "--version"], reach(["172.30.0.1:4418", "api.anthropic.com:443", "172.30.0.1:5432", "192.168.1.1:80"]).run)).rejects.toThrow(/can reach 172.30.0.1:5432, 192.168.1.1:80/);
  });
});

describe("walled routing", () => {
  test("a workspace folder needs its folder list; /health says walled; /v1/walls/stop needs the secret", async () => {
    const f = folders();
    const state = mkdtempSync(join(tmpdir(), "state-"));
    const walls = new Walls({ settings: { ...base(), workspaceRoots: [f.workspaces] }, harness: "codex", proxy: new KeyProxy({ log: () => {} }), run: fakeRuntime().run, log: () => {} });
    const made: string[] = [];
    const route = routeByFolder("s3cret", f.root, (folder, walled) => {
      made.push(`${folder} ${walled ? walled.user + " " + walled.home : "unwalled"}`);
      return async (request) => Response.json({ status: "ok", harness: "codex", cwd: folder, path: new URL(request.url).pathname });
    }, { walls, stateDir: state });
    const auth = { authorization: "Bearer s3cret" };
    const health = await (await route(new Request("http://g/health", { headers: auth }))).json() as { walled?: boolean };
    expect(health.walled).toBe(true);
    const missing = await route(new Request(`http://g/v1/sessions?cwd=${encodeURIComponent(f.ws)}`, { headers: auth }));
    expect(missing.status).toBe(400);
    expect(await missing.text()).toContain("MID-20261202-");
    const wall = header({ user: "u-1", workspace: 7, mounts: [{ path: f.ws, rw: true }] });
    const ok = await route(new Request(`http://g/v1/sessions?cwd=${encodeURIComponent(f.ws)}`, { headers: { ...auth, "x-semos-wall": wall } }));
    expect(ok.status).toBe(200);
    expect(made.at(-1)).toBe(`${f.ws} u-1 ${join(state, "homes", "u-1")}`);
    // Outside the workspace roots (a host workspace): unwalled, no list needed.
    expect((await route(new Request(`http://g/v1/sessions?cwd=${encodeURIComponent(f.cloud)}`, { headers: auth }))).status).toBe(200);
    expect(made.at(-1)).toBe(`${f.cloud} unwalled`);
    expect((await route(new Request("http://g/v1/walls/stop", { method: "POST", body: JSON.stringify({ paths: [f.ws] }) }))).status).toBe(401);
    const stop = await route(new Request("http://g/v1/walls/stop", { method: "POST", headers: auth, body: JSON.stringify({ paths: [f.ws] }) }));
    expect(await stop.json()).toEqual({ stopped: 0 });
    expect((await wallRoutes(new Request("http://g/v1/walls/stop", { method: "POST", body: "{}" }), walls))!.status).toBe(400);
  });
});

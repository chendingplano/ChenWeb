// Per-session folders for the harness gateways (openspec chat-workspaces). ChenWeb names the
// folder a session works in, its workspace, with the `cwd` query parameter or the turn's `cwd`
// field; without one the gateway's default folder is used. Each folder gets its own harness,
// made on first use.
import { statSync } from "node:fs";
import { isAbsolute, normalize } from "node:path";

export class FolderError extends Error {}

/** Checks a folder ChenWeb asked for: an absolute path to an existing directory. */
export function checkFolder(path: string): string {
  if (!path || !isAbsolute(path) || path.includes("\0")) throw new FolderError("the folder must be an absolute path");
  const folder = normalize(path).replace(/[/\\]+$/, "") || "/";
  let isDir = false;
  try { isDir = statSync(folder).isDirectory(); } catch { /* reported below */ }
  if (!isDir) throw new FolderError("the folder does not exist");
  return folder;
}

/**
 * The folder a request names, or undefined for the default: the `cwd` query parameter, or for a
 * turn the body's `cwd` field. The request body is read from a clone.
 */
export async function requestedFolder(request: Request): Promise<string | undefined> {
  const url = new URL(request.url);
  const fromQuery = url.searchParams.get("cwd");
  if (fromQuery) return fromQuery;
  if (request.method === "POST" && url.pathname === "/v1/turns") {
    const body = await request.clone().json().catch(() => undefined) as { cwd?: unknown } | undefined;
    if (typeof body?.cwd === "string" && body.cwd) return body.cwd;
  }
  return undefined;
}

/** One value per folder, made on first use. */
export class PerFolder<T> {
  #items = new Map<string, T>();
  constructor(private readonly make: (folder: string) => T) {}
  get(folder: string): T {
    let item = this.#items.get(folder);
    if (item === undefined) {
      item = this.make(folder);
      this.#items.set(folder, item);
    }
    return item;
  }
  get size(): number { return this.#items.size; }
}

/**
 * Routes each request to the handler of its folder. Only callers with the gateway secret get past
 * the check, so a folder is never examined for an unauthenticated caller.
 */
export function routeByFolder(secret: string, defaultFolder: string, make: (folder: string) => (request: Request) => Promise<Response>): (request: Request) => Promise<Response> {
  const handlers = new PerFolder(make);
  return async (request) => {
    if (!secret || request.headers.get("authorization") !== `Bearer ${secret}`) return Response.json({ error: "unauthorized" }, { status: 401 });
    const asked = await requestedFolder(request);
    if (asked === undefined) return handlers.get(defaultFolder)(request);
    let folder: string;
    try { folder = checkFolder(asked); } catch (error) {
      return Response.json({ error: `${error instanceof Error ? error.message : "invalid folder"} (MID-20261130-62)` }, { status: 400 });
    }
    return handlers.get(folder)(request);
  };
}

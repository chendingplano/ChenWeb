// The key proxy (openspec walled-off-sessions). No API key enters a session container: the gateway
// gives each container a token instead, and the container's assistant sends its model requests to
// this proxy at http://<proxy>/u/<upstream id>/... with the token where the key would go. The proxy
// puts the real key in its place and forwards the request to the provider, streaming the answer
// back. A token works only through the proxy, only for the providers it was given, and only while
// its container runs.
import { randomBytes } from "node:crypto";

/** A provider a token may reach: requests to /u/<id>/<rest> go to <baseUrl>/<rest> with this key. */
export interface Upstream { id: string; baseUrl: string; key: string }

interface Entry { container: string; user: string; upstreams: Map<string, Upstream> }

// The headers a client may carry its key in; the token is swapped in place, so each assistant keeps the header it uses.
const KEY_HEADERS = ["x-api-key", "authorization", "x-goog-api-key"];
const HOP_BY_HOP = ["host", "connection", "keep-alive", "proxy-connection", "transfer-encoding", "upgrade", "te", "trailer", "content-length", "accept-encoding"];
const UPSTREAM_ID = /^[a-z0-9][a-z0-9._-]{0,63}$/;

const json = (status: number, error: string) => Response.json({ error: { type: "authentication_error", message: error } }, { status });

export type ProxyLog = (fields: { user: string; upstream: string; status: number; ms: number; container: string }) => void;

export class KeyProxy {
  #tokens = new Map<string, Entry>();
  #log: ProxyLog;
  #fetch: typeof fetch;

  constructor(options: { log?: ProxyLog; fetch?: typeof fetch } = {}) {
    // The log line names who asked and what came back; never a key, a token or a body.
    this.#log = options.log ?? ((f) => console.log(`keyproxy user=${f.user} upstream=${f.upstream} status=${f.status} ms=${f.ms} container=${f.container} (MID-20261202-30)`));
    this.#fetch = options.fetch ?? fetch;
  }

  /** A new random token for a container. It reaches nothing until allow() gives it a provider. */
  issue(container: string, user: string): string {
    const token = `semos-${randomBytes(32).toString("base64url")}`;
    this.#tokens.set(token, { container, user, upstreams: new Map() });
    return token;
  }

  /** Lets a token reach a provider (or updates that provider's key). */
  allow(token: string, upstream: Upstream): void {
    if (!UPSTREAM_ID.test(upstream.id)) throw new Error("invalid upstream id");
    const url = new URL(upstream.baseUrl);
    if (url.protocol !== "https:" && url.protocol !== "http:") throw new Error("invalid upstream address");
    this.#tokens.get(token)?.upstreams.set(upstream.id, { ...upstream, baseUrl: upstream.baseUrl.replace(/\/+$/, "") });
  }

  /** The token stops working at once. */
  revoke(token: string): void { this.#tokens.delete(token); }

  get size(): number { return this.#tokens.size; }

  /** The proxy's request handler. */
  handle = async (request: Request): Promise<Response> => {
    const started = Date.now();
    const url = new URL(request.url);
    const match = url.pathname.match(/^\/u\/([^/]+)(\/.*)?$/);
    if (!match) return json(404, "unknown path (MID-20261202-59)");
    // Codex tries a websocket first and falls back to HTTP streaming when refused.
    if (request.headers.get("upgrade")) return new Response("websockets are not proxied; use HTTP streaming (MID-20261202-61)", { status: 426 });
    const upstreamId = decodeURIComponent(match[1]!);
    let token: string | undefined, header: string | undefined;
    for (const name of KEY_HEADERS) {
      const value = request.headers.get(name);
      if (!value) continue;
      const candidate = name === "authorization" ? value.replace(/^Bearer\s+/i, "") : value;
      if (this.#tokens.has(candidate)) { token = candidate; header = name; break; }
    }
    const entry = token ? this.#tokens.get(token) : undefined;
    const upstream = entry?.upstreams.get(upstreamId);
    if (!entry || !upstream || !header) {
      this.#log({ user: entry?.user ?? "-", upstream: upstreamId, status: 401, ms: Date.now() - started, container: entry?.container ?? "-" });
      if (!entry) return json(401, "unknown or expired session token (MID-20261202-74)");
      return json(401, "this session may not use that provider (MID-20261202-75)");
    }
    const headers = new Headers(request.headers);
    for (const name of HOP_BY_HOP) headers.delete(name);
    for (const name of KEY_HEADERS) headers.delete(name);
    headers.set(header, header === "authorization" ? `Bearer ${upstream.key}` : upstream.key);
    // Uncompressed answers pass through as they arrive; a compressed one would be decoded here but keep its header.
    headers.set("accept-encoding", "identity");
    let answer: Response;
    try {
      answer = await this.#fetch(`${upstream.baseUrl}${match[2] ?? ""}${url.search}`, {
        method: request.method, headers, redirect: "manual", signal: request.signal,
        ...(request.method === "GET" || request.method === "HEAD" ? {} : { body: request.body, duplex: "half" }),
      } as RequestInit);
    } catch (error) {
      this.#log({ user: entry.user, upstream: upstream.id, status: 502, ms: Date.now() - started, container: entry.container });
      return json(502, `the provider could not be reached (MID-20261202-91)`);
    }
    this.#log({ user: entry.user, upstream: upstream.id, status: answer.status, ms: Date.now() - started, container: entry.container });
    const out = new Headers(answer.headers);
    for (const name of ["content-encoding", "content-length", "transfer-encoding", "connection"]) out.delete(name);
    return new Response(answer.body, { status: answer.status, statusText: answer.statusText, headers: out });
  };

  /** Starts listening on host:port. */
  listen(addr: string) {
    const at = addr.lastIndexOf(":");
    return Bun.serve({ hostname: addr.slice(0, at), port: Number(addr.slice(at + 1)), fetch: this.handle, idleTimeout: 0 });
  }
}

import { afterAll, describe, expect, test } from "bun:test";
import { KeyProxy } from "./keyproxy.ts";

// A provider that streams its answer in events and says which key it received.
const seen: { path: string; auth: string | null; apiKey: string | null; body: string }[] = [];
const provider = Bun.serve({
  port: 0,
  async fetch(request) {
    const url = new URL(request.url);
    seen.push({ path: url.pathname + url.search, auth: request.headers.get("authorization"), apiKey: request.headers.get("x-api-key"), body: await request.text() });
    if (url.pathname.endsWith("/stream")) {
      const stream = new ReadableStream({
        async start(c) {
          for (const n of [1, 2, 3]) { c.enqueue(new TextEncoder().encode(`event: delta\ndata: {"n":${n}}\n\n`)); await Bun.sleep(30); }
          c.close();
        },
      });
      return new Response(stream, { headers: { "content-type": "text/event-stream" } });
    }
    return Response.json({ ok: true });
  },
});
afterAll(() => provider.stop(true));

describe("key proxy", () => {
  const logs: string[] = [];
  const tokens: string[] = [];
  const proxy = new KeyProxy({ log: (f) => logs.push(JSON.stringify(f)) });
  const issue = (container: string, user: string) => { const t = proxy.issue(container, user); tokens.push(t); return t; };
  const server = proxy.listen("127.0.0.1:0");
  afterAll(() => server.stop(true));
  const base = `http://127.0.0.1:${server.port}`;
  const upstream = { id: "anthropic", baseUrl: `http://127.0.0.1:${provider.port}/v1`, key: "sk-ant-REAL" };

  test("swaps the token for the real key in the header the client used, and forwards path, query and body", async () => {
    const token = issue("semos-claude-code-ws7", "u-1");
    proxy.allow(token, upstream);
    proxy.allow(token, { id: "deepseek", baseUrl: `http://127.0.0.1:${provider.port}/anthropic/`, key: "ds-REAL" });
    const viaApiKey = await fetch(`${base}/u/anthropic/messages?beta=true`, { method: "POST", headers: { "x-api-key": token, "content-type": "application/json" }, body: '{"model":"m"}' });
    expect(viaApiKey.status).toBe(200);
    expect(seen.at(-1)).toEqual({ path: "/v1/messages?beta=true", auth: null, apiKey: "sk-ant-REAL", body: '{"model":"m"}' });
    const viaBearer = await fetch(`${base}/u/deepseek/v1/messages`, { method: "POST", headers: { authorization: `Bearer ${token}` }, body: "{}" });
    expect(viaBearer.status).toBe(200);
    expect(seen.at(-1)!.auth).toBe("Bearer ds-REAL");
    expect(seen.at(-1)!.path).toBe("/anthropic/v1/messages");
  });

  test("streams an answer event by event", async () => {
    const token = issue("c2", "u-1");
    proxy.allow(token, upstream);
    const answer = await fetch(`${base}/u/anthropic/stream`, { method: "POST", headers: { "x-api-key": token }, body: "{}" });
    const reader = answer.body!.getReader();
    const arrivals: number[] = [];
    let text = "";
    const start = Date.now();
    while (true) {
      const { done, value } = await reader.read();
      if (done) break;
      arrivals.push(Date.now() - start);
      text += new TextDecoder().decode(value);
    }
    expect(text).toContain('data: {"n":3}');
    expect(arrivals.length).toBeGreaterThanOrEqual(2);
  });

  test("refuses unknown and revoked tokens, providers not given, and websockets", async () => {
    const token = issue("c3", "u-2");
    proxy.allow(token, upstream);
    expect((await fetch(`${base}/u/anthropic/messages`, { method: "POST", headers: { "x-api-key": "made-up" }, body: "{}" })).status).toBe(401);
    expect((await fetch(`${base}/u/openai/responses`, { method: "POST", headers: { authorization: `Bearer ${token}` }, body: "{}" })).status).toBe(401);
    expect((await fetch(`${base}/u/anthropic/responses`, { headers: { authorization: `Bearer ${token}`, upgrade: "websocket", connection: "upgrade" } })).status).toBe(426);
    proxy.revoke(token);
    const after = await fetch(`${base}/u/anthropic/messages`, { method: "POST", headers: { "x-api-key": token }, body: "{}" });
    expect(after.status).toBe(401);
    expect(await after.text()).toContain("MID-20261202-");
  });

  test("logs who, which provider, the status and the time, never a key, token or body", () => {
    expect(logs.length).toBeGreaterThan(3);
    for (const line of logs) {
      expect(line).not.toContain("REAL");
      for (const token of tokens) expect(line).not.toContain(token);
      expect(line).not.toContain("model");
      expect(Object.keys(JSON.parse(line)).sort()).toEqual(["container", "ms", "status", "upstream", "user"]);
    }
    expect(logs.some((l) => l.includes('"status":401'))).toBe(true);
  });
});

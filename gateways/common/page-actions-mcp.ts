// Standard session-scoped localhost Streamable HTTP MCP server for `chenweb-page`
// (openspec semos-browser-use). Any MCP-capable harness (Claude Code, Codex,
// DeepSeek Harness, Google Gemini, Meta Muse, Grok, open-source harnesses) can
// connect to this URL with its per-session bearer token.
import {
  PAGE_ACTION_SERVER,
  PAGE_ACTION_TOOLS,
  pageActionToolDefinitions,
  texts,
  type PageActionRequester,
  type PageActionToolName,
} from "./page-actions.ts";

const MCP_PROTOCOL_VERSION = "2025-03-26";
const KNOWN_TOOLS = new Set<string>(PAGE_ACTION_TOOLS);

export interface PageActionMcpEndpoint {
  /** Localhost Streamable HTTP MCP URL, e.g. http://127.0.0.1:<port>/mcp */
  url: string;
  /** Per-session bearer token required in the Authorization header. */
  token: string;
  /** Authorization header map ready to pass to MCP client configs. */
  headers: Record<string, string>;
  /** Stops the localhost server. */
  close: () => void;
}

interface JsonRpcRequest {
  jsonrpc?: string;
  id?: string | number | null;
  method?: string;
  params?: Record<string, unknown>;
}

function rpcResult(id: string | number | null | undefined, result: unknown): Response {
  return new Response(JSON.stringify({ jsonrpc: "2.0", id: id ?? null, result }), {
    status: 200,
    headers: { "content-type": "application/json; charset=utf-8" },
  });
}

function rpcError(id: string | number | null | undefined, code: number, message: string): Response {
  return new Response(JSON.stringify({ jsonrpc: "2.0", id: id ?? null, error: { code, message } }), {
    status: 200,
    headers: { "content-type": "application/json; charset=utf-8" },
  });
}

/**
 * Starts a localhost Streamable HTTP MCP server bound to 127.0.0.1:0 for one
 * session. Every `tools/call` forwards to `request(action, args)`.
 */
export function startPageActionMcpServer(request: PageActionRequester): PageActionMcpEndpoint {
  const token = crypto.randomUUID().replace(/-/g, "") + crypto.randomUUID().replace(/-/g, "");
  const text = texts();
  const tools = pageActionToolDefinitions(text);

  const server = Bun.serve({
    hostname: "127.0.0.1",
    port: 0,
    async fetch(req) {
      const url = new URL(req.url);
      if (url.pathname !== "/mcp") {
        return new Response("not found", { status: 404 });
      }
      if (req.headers.get("authorization") !== `Bearer ${token}`) {
        return new Response("unauthorized", { status: 401 });
      }
      if (req.method === "DELETE") {
        return new Response(null, { status: 204 });
      }
      if (req.method !== "POST") {
        return new Response("method not allowed", { status: 405 });
      }

      let body: JsonRpcRequest;
      try {
        body = (await req.json()) as JsonRpcRequest;
      } catch {
        return rpcError(null, -32700, "invalid JSON-RPC payload (MID-20261217-77)");
      }

      const method = body.method ?? "";
      // Notifications have no id and expect 202 Accepted.
      if (body.id === undefined && method.startsWith("notifications/")) {
        return new Response(null, { status: 202 });
      }

      switch (method) {
        case "initialize":
          return rpcResult(body.id, {
            protocolVersion: MCP_PROTOCOL_VERSION,
            capabilities: { tools: {} },
            serverInfo: { name: PAGE_ACTION_SERVER, version: "1.0.0" },
            instructions: text.instructions,
          });
        case "ping":
          return rpcResult(body.id, {});
        case "tools/list":
          return rpcResult(body.id, { tools });
        case "tools/call": {
          const name = String(body.params?.name ?? "");
          if (!KNOWN_TOOLS.has(name)) {
            return rpcError(body.id, -32602, `unknown page-action tool "${name}" (MID-20261217-01)`);
          }
          const rawArgs = body.params?.arguments;
          const args =
            rawArgs && typeof rawArgs === "object" && !Array.isArray(rawArgs)
              ? (rawArgs as Record<string, unknown>)
              : {};
          const answer = await request(name as PageActionToolName, args);
          return rpcResult(body.id, {
            content: [{ type: "text", text: answer.message }],
            isError: !answer.ok,
          });
        }
        default:
          return rpcError(body.id, -32601, `method not found: ${method} (MID-20261217-15)`);
      }
    },
  });

  const url = `http://127.0.0.1:${server.port}/mcp`;
  return {
    url,
    token,
    headers: { Authorization: `Bearer ${token}` },
    close: () => server.stop(true),
  };
}

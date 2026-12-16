// Thin Pi extension adapter (openspec semos-browser-use): registers the shared
// `chenweb-page` tools from `gateways/common/page-actions.ts` and forwards tool
// calls to the session's localhost Streamable HTTP MCP server.
import { pageActionToolDefinitions } from "../common/page-actions.ts";

interface PiExtensionApi {
  registerTool?: (tool: {
    name: string;
    description: string;
    parameters: Record<string, unknown>;
    execute: (args: Record<string, unknown>) => Promise<{ content: Array<{ type: "text"; text: string }>; isError?: boolean }>;
  }) => void;
}

export default function registerChenWebPageTools(pi: PiExtensionApi) {
  const url = process.env.CHENWEB_PAGE_MCP_URL;
  const token = process.env.CHENWEB_PAGE_MCP_TOKEN;
  if (!url || !token || typeof pi.registerTool !== "function") return;

  for (const def of pageActionToolDefinitions()) {
    pi.registerTool({
      name: `chenweb_page_${def.name}`,
      description: def.description,
      parameters: def.inputSchema,
      async execute(args) {
        const res = await fetch(url, {
          method: "POST",
          headers: {
            "content-type": "application/json",
            authorization: `Bearer ${token}`,
          },
          body: JSON.stringify({
            jsonrpc: "2.0",
            id: crypto.randomUUID(),
            method: "tools/call",
            params: { name: def.name, arguments: args ?? {} },
          }),
        });
        const payload = (await res.json()) as {
          result?: { content?: Array<{ type: "text"; text: string }>; isError?: boolean };
          error?: { message?: string };
        };
        if (payload.error) {
          return {
            content: [{ type: "text", text: payload.error.message ?? "Page action RPC failed (MID-20261217-44)" }],
            isError: true,
          };
        }
        return {
          content: payload.result?.content ?? [{ type: "text", text: "Page action completed (MID-20261217-49)" }],
          isError: Boolean(payload.result?.isError),
        };
      },
    });
  }
}

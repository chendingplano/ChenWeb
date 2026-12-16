import { describe, expect, test } from "bun:test";
import { startPageActionMcpServer } from "./page-actions-mcp.ts";

describe("startPageActionMcpServer", () => {
  test("requires bearer auth, lists tools, and forwards run_app_action calls", async () => {
    const calls: Array<{ action: string; args: Record<string, unknown> }> = [];
    const mcp = startPageActionMcpServer(async (action, args) => {
      calls.push({ action, args });
      return { ok: true, message: `Ran ${action} (MID-20261217-09)` };
    });
    try {
      // Unauthenticated request is rejected.
      const unauth = await fetch(mcp.url, { method: "POST", body: "{}" });
      expect(unauth.status).toBe(401);

      const post = async (body: unknown) => {
        const res = await fetch(mcp.url, {
          method: "POST",
          headers: { ...mcp.headers, "content-type": "application/json" },
          body: JSON.stringify(body),
        });
        return { status: res.status, json: res.status === 202 ? null : await res.json() };
      };

      const init = await post({ jsonrpc: "2.0", id: 1, method: "initialize", params: {} });
      expect(init.status).toBe(200);
      expect(init.json.result.serverInfo.name).toBe("chenweb-page");

      const notif = await post({ jsonrpc: "2.0", method: "notifications/initialized" });
      expect(notif.status).toBe(202);

      const listed = await post({ jsonrpc: "2.0", id: 2, method: "tools/list", params: {} });
      const names = listed.json.result.tools.map((t: { name: string }) => t.name);
      expect(names).toContain("run_app_action");
      expect(names).toContain("open_agent_doc");

      const called = await post({
        jsonrpc: "2.0",
        id: 3,
        method: "tools/call",
        params: {
          name: "run_app_action",
          arguments: { app: "agent_docs", action: "set_filters", args: { time: "today" } },
        },
      });
      expect(called.json.result.isError).toBe(false);
      expect(called.json.result.content[0].text).toContain("Ran run_app_action");
      expect(calls).toEqual([
        {
          action: "run_app_action",
          args: { app: "agent_docs", action: "set_filters", args: { time: "today" } },
        },
      ]);
    } finally {
      mcp.close();
    }
  });
});

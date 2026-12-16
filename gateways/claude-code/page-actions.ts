// Page actions for Claude Code (openspec send-page-and-page-actions & semos-browser-use):
// wraps the shared `gateways/common/page-actions.ts` catalog in Claude Agent SDK's
// in-process MCP server so Claude Code's own prompt, tools, settings and memory stay intact.
import { createSdkMcpServer, tool } from "@anthropic-ai/claude-agent-sdk";
import { z } from "zod";
import {
  PAGE_ACTION_PROMPT_FILE,
  PAGE_ACTION_SERVER,
  PAGE_ACTION_TIMEOUT_MS,
  PAGE_ACTION_TOOL_NAMES,
  PAGE_ACTION_TOOLS,
  PageActionBroker,
  pageActionTexts,
  texts,
  validatePageActionAnswer,
  type PageActionAnswer,
  type PageActionRequester,
  type PageActionText,
} from "../common/page-actions.ts";

export {
  PAGE_ACTION_PROMPT_FILE,
  PAGE_ACTION_SERVER,
  PAGE_ACTION_TIMEOUT_MS,
  PAGE_ACTION_TOOL_NAMES,
  PAGE_ACTION_TOOLS,
  PageActionBroker,
  pageActionTexts,
  texts,
  validatePageActionAnswer,
  type PageActionAnswer,
  type PageActionRequester,
  type PageActionText,
};

const result = (answer: PageActionAnswer) => ({
  content: [{ type: "text" as const, text: answer.message }],
  isError: !answer.ok,
});

/** The in-process tool server for one Claude Code session. */
export function pageActionServer(request: PageActionRequester) {
  const text = texts();
  return createSdkMcpServer({
    name: PAGE_ACTION_SERVER,
    version: "1.0.0",
    instructions: text.instructions,
    tools: [
      tool(
        "open_agent_doc",
        text.open_agent_doc,
        { document_id: z.string().describe("The agent doc's document ID, for example 20261125-01-devdoc") },
        async (args) => result(await request("open_agent_doc", { document_id: args.document_id })),
      ),
      tool(
        "open_page",
        text.open_page,
        { path: z.string().describe("A ChenWeb path starting with /") },
        async (args) => result(await request("open_page", { path: args.path })),
      ),
      tool(
        "highlight",
        text.highlight,
        { component_id: z.string().describe("A component ID such as p-1-12") },
        async (args) => result(await request("highlight", { component_id: args.component_id })),
      ),
      tool(
        "reload_page",
        text.reload_page,
        {},
        async () => result(await request("reload_page", {})),
      ),
      tool(
        "run_app_action",
        text.run_app_action,
        {
          app: z.string().describe("Logical app key, for example agent_docs"),
          action: z.string().describe("Registered control name, for example set_filters"),
          args: z.record(z.string(), z.unknown()).optional().describe("Optional arguments object for the control"),
        },
        async (args) =>
          result(
            await request("run_app_action", {
              app: args.app,
              action: args.action,
              args: args.args ?? {},
            }),
          ),
      ),
    ],
  });
}

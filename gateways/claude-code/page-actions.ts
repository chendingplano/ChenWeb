// Page actions (openspec send-page-and-page-actions): tools Claude Code can call to
// act in the ChenWeb browser tab whose message started the current turn. The
// gateway turns a call into a `page_action` event on that turn's stream and waits
// for the tab's answer. The tools are added next to Claude Code's own tools; its
// prompt, tools, settings and memory stay as they are.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { createSdkMcpServer, tool } from "@anthropic-ai/claude-agent-sdk";
import { z } from "zod";

export const PAGE_ACTION_SERVER = "chenweb-page";
export const PAGE_ACTION_TIMEOUT_MS = 15_000;

export interface PageActionAnswer { ok: boolean; message: string }
/** Sends one action to the page and resolves with its answer (or a failure). */
export type PageActionRequester = (action: string, args: Record<string, unknown>) => Promise<PageActionAnswer>;

export const PAGE_ACTION_TOOLS = ["open_agent_doc", "open_page", "highlight", "reload_page"] as const;

/** Claude Code's names for the tools; listed in allowedTools, since none of them changes data. */
export const PAGE_ACTION_TOOL_NAMES = PAGE_ACTION_TOOLS.map((name) => `mcp__${PAGE_ACTION_SERVER}__${name}`);

export function validatePageActionAnswer(value: unknown): PageActionAnswer {
  const a = (value ?? {}) as Partial<PageActionAnswer>;
  if (typeof a !== "object" || typeof a.ok !== "boolean" || typeof a.message !== "string" || a.message.length > 2000) throw new Error("invalid page action answer");
  return { ok: a.ok, message: a.message };
}

/** The prompt file with the tool server's instructions and each tool's description. */
export const PAGE_ACTION_PROMPT_FILE =
  process.env.PAGE_ACTIONS_PROMPT_FILE ?? join(import.meta.dir, "../../prompts/prompt-page-actions-v1.md");

/** The `## <name>` sections of the prompt file; every tool and `instructions` must have one. */
export type PageActionText = "instructions" | (typeof PAGE_ACTION_TOOLS)[number];

export function pageActionTexts(markdown: string): Record<PageActionText, string> {
  const texts: Record<string, string> = {};
  for (const part of markdown.split(/^## /m).slice(1)) {
    const newline = part.indexOf("\n");
    const name = (newline < 0 ? part : part.slice(0, newline)).trim();
    texts[name] = newline < 0 ? "" : part.slice(newline + 1).trim();
  }
  const missing = ["instructions", ...PAGE_ACTION_TOOLS].filter((name) => !texts[name]);
  if (missing.length) throw new Error(`page action prompt is missing the sections ${missing.join(", ")} (MID-20261216-44)`);
  return texts as Record<PageActionText, string>;
}

let loaded: Record<PageActionText, string> | undefined;
export function texts(): Record<PageActionText, string> {
  loaded ??= pageActionTexts(readFileSync(PAGE_ACTION_PROMPT_FILE, "utf8"));
  return loaded;
}

const result = (answer: PageActionAnswer) => ({ content: [{ type: "text" as const, text: answer.message }], isError: !answer.ok });

/** The in-process tool server for one session. */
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
    ],
  });
}

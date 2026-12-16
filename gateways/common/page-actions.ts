// Shared page-action broker and tool catalog (openspec semos-browser-use).
// Used by all harness gateways (Claude Code, Codex, DeepSeek Harness, Pi, and
// future harnesses) so SemOS Browser Use is harness-transparent.
import { readFileSync } from "node:fs";
import { join } from "node:path";

export const PAGE_ACTION_SERVER = "chenweb-page";
export const PAGE_ACTION_TIMEOUT_MS = 15_000;

export interface PageActionAnswer {
  ok: boolean;
  message: string;
}

export interface PageActionEvent {
  type: "page_action";
  requestId: string;
  action: string;
  args: Record<string, unknown>;
}

/** Sends one action to the page and resolves with its answer (or a failure). */
export type PageActionRequester = (action: string, args: Record<string, unknown>) => Promise<PageActionAnswer>;

export const PAGE_ACTION_TOOLS = [
  "open_agent_doc",
  "open_page",
  "highlight",
  "reload_page",
  "run_app_action",
] as const;

export type PageActionToolName = (typeof PAGE_ACTION_TOOLS)[number];

/** Claude Code's names for the tools; listed in allowedTools, since none of them changes data. */
export const PAGE_ACTION_TOOL_NAMES = PAGE_ACTION_TOOLS.map((name) => `mcp__${PAGE_ACTION_SERVER}__${name}`);

export function validatePageActionAnswer(value: unknown): PageActionAnswer {
  const a = (value ?? {}) as Partial<PageActionAnswer>;
  if (typeof a !== "object" || typeof a.ok !== "boolean" || typeof a.message !== "string" || a.message.length > 2000) {
    throw new Error("invalid page action answer (MID-20261217-41)");
  }
  return { ok: a.ok, message: a.message };
}

/** The prompt file with the tool server's instructions and each tool's description. */
export const PAGE_ACTION_PROMPT_FILE =
  process.env.PAGE_ACTIONS_PROMPT_FILE ?? join(import.meta.dir, "../../prompts/prompt-page-actions-v1.md");

/** The `## <name>` sections of the prompt file; every tool and `instructions` must have one. */
export type PageActionText = "instructions" | PageActionToolName;

export function pageActionTexts(markdown: string): Record<PageActionText, string> {
  const texts: Record<string, string> = {};
  for (const part of markdown.split(/^## /m).slice(1)) {
    const newline = part.indexOf("\n");
    const name = (newline < 0 ? part : part.slice(0, newline)).trim();
    texts[name] = newline < 0 ? "" : part.slice(newline + 1).trim();
  }
  const missing = ["instructions", ...PAGE_ACTION_TOOLS].filter((name) => !texts[name]);
  if (missing.length) {
    throw new Error(`page action prompt is missing the sections ${missing.join(", ")} (MID-20261216-44)`);
  }
  return texts as Record<PageActionText, string>;
}

let loaded: Record<PageActionText, string> | undefined;
export function texts(): Record<PageActionText, string> {
  loaded ??= pageActionTexts(readFileSync(PAGE_ACTION_PROMPT_FILE, "utf8"));
  return loaded;
}

export interface PageActionToolDef {
  name: PageActionToolName;
  description: string;
  inputSchema: Record<string, unknown>;
}

/** Standard JSON-Schema tool definitions shared by MCP servers and native extension adapters. */
export function pageActionToolDefinitions(text: Record<PageActionText, string> = texts()): PageActionToolDef[] {
  return [
    {
      name: "open_agent_doc",
      description: text.open_agent_doc,
      inputSchema: {
        type: "object",
        properties: {
          document_id: { type: "string", description: "The agent doc's document ID, for example 20261125-01-devdoc" },
        },
        required: ["document_id"],
      },
    },
    {
      name: "open_page",
      description: text.open_page,
      inputSchema: {
        type: "object",
        properties: {
          path: { type: "string", description: "A ChenWeb path starting with /" },
        },
        required: ["path"],
      },
    },
    {
      name: "highlight",
      description: text.highlight,
      inputSchema: {
        type: "object",
        properties: {
          component_id: { type: "string", description: "A component ID such as p-1-12" },
        },
        required: ["component_id"],
      },
    },
    {
      name: "reload_page",
      description: text.reload_page,
      inputSchema: {
        type: "object",
        properties: {},
      },
    },
    {
      name: "run_app_action",
      description: text.run_app_action,
      inputSchema: {
        type: "object",
        properties: {
          app: { type: "string", description: "Logical app key, for example agent_docs" },
          action: { type: "string", description: "Registered control name, for example set_filters" },
          args: { type: "object", description: "Optional arguments object for the control" },
        },
        required: ["app", "action"],
      },
    },
  ];
}

/**
 * Manages pending page-action round-trips for one session: emits `page_action`
 * on the active turn stream, waits for the browser's POST answer, or times out.
 */
export class PageActionBroker {
  #pending = new Map<string, (answer: PageActionAnswer) => void>();
  readonly #timeoutMs: number;

  constructor(timeoutMs = PAGE_ACTION_TIMEOUT_MS) {
    this.#timeoutMs = timeoutMs;
  }

  request(
    emit: ((event: PageActionEvent) => void) | null | undefined,
    action: string,
    args: Record<string, unknown>,
  ): Promise<PageActionAnswer> {
    if (!emit) {
      return Promise.resolve({
        ok: false,
        message: "No ChenWeb page is attached: page actions work only while answering a message sent from ChenWeb's page chat. (MID-20261217-53)",
      });
    }
    const requestId = crypto.randomUUID();
    const timeoutMs = this.#timeoutMs;
    return new Promise<PageActionAnswer>((resolve) => {
      const timer = setTimeout(() => {
        if (this.#pending.delete(requestId)) {
          resolve({
            ok: false,
            message: `The page did not answer within ${Math.round(timeoutMs / 1000)} seconds; it may have been closed. (MID-20261217-64)`,
          });
        }
      }, timeoutMs);
      this.#pending.set(requestId, (answer) => {
        clearTimeout(timer);
        resolve(answer);
      });
      emit({ type: "page_action", requestId, action, args });
    });
  }

  answer(requestId: string, answer: PageActionAnswer): boolean {
    const pending = this.#pending.get(requestId);
    if (!pending) return false;
    this.#pending.delete(requestId);
    pending(answer);
    return true;
  }

  failAll(message: string): void {
    for (const [id, pending] of this.#pending) {
      this.#pending.delete(id);
      pending({ ok: false, message });
    }
  }
}

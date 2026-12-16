// Harness front-end protocol v1: what ChenWeb sends to a harness gateway and
// the events it gets back. The protocol is harness-neutral; this gateway
// implements it for Claude Code.
import { validateAccount, type Account } from "../common/accounts.ts";

export const PERMISSION_MODES = ["default", "acceptEdits", "plan", "auto"] as const;
export type FrontendPermissionMode = typeof PERMISSION_MODES[number];

/** cwd (the session's folder) is read before the turn reaches a folder's handler; instructions is SemOS's guidance. */
/** A picture sent with a message (openspec send-page-and-page-actions): base64, at most MAX_IMAGE_BASE64 characters. */
export interface TurnImage { mediaType: "image/jpeg" | "image/png"; data: string }
export const MAX_IMAGE_BASE64 = 3 * 1024 * 1024;
const BASE64 = /^[A-Za-z0-9+/]+={0,2}$/;
export interface TurnRequest { sessionId?: string; message: string; permissionMode?: FrontendPermissionMode; model?: string; instructions?: string; account?: Account; image?: TurnImage }
/** A model the harness offers, as its own model picker shows it. */
export interface ModelOption { value: string; resolvedModel?: string; displayName: string; description: string; provider?: string; plan?: string }
export interface Decision { behavior: "allow" | "deny"; updatedInput?: Record<string, unknown>; message?: string }

/** One event of a turn, written to ChenWeb as a line of NDJSON. */
export type HarnessEvent =
  | { type: "session"; sessionId: string; model: string; cwd: string; permissionMode: string; provider?: string }
  | { type: "text"; text: string }
  | { type: "tool_use"; id: string; name: string; input: unknown; parentToolUseId: string | null }
  | { type: "tool_result"; toolUseId: string; isError: boolean; text: string }
  | { type: "permission_request"; requestId: string; toolName: string; input: unknown; title?: string; description?: string; reason?: string }
  /** Asks the browser tab that sent the turn to act on its page (see page-actions.ts); it answers at /v1/sessions/:id/page-actions/:requestId. */
  | { type: "page_action"; requestId: string; action: string; args: Record<string, unknown> }
  | { type: "status"; status: "retrying"; attempt: number }
  | { type: "result"; status: "completed" | "interrupted" | "max_turns" | "error"; sessionId: string; durationMs: number; numTurns: number; costUsd: number; usage: Usage; text?: string }
  | { type: "error"; message: string; provider?: string };

export interface Usage { inputTokens: number; outputTokens: number; cacheReadTokens: number; cacheWriteTokens: number }

/** A content block as ChenWeb sees it, in live events and in session history alike. */
export type Block =
  | { type: "text"; text: string }
  | { type: "tool_use"; id: string; name: string; input: unknown }
  | { type: "tool_result"; toolUseId: string; isError: boolean; text: string }
  | { type: "image" };

export interface HistoryMessage { uuid: string; role: "user" | "assistant"; parentToolUseId: string | null; blocks: Block[] }

export const MAX_TOOL_RESULT_TEXT = 8 * 1024;
const MODEL = /^[A-Za-z0-9._:\[\]-]{1,128}$/;
const SESSION_ID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
export const isSessionId = (value: unknown): value is string => typeof value === "string" && SESSION_ID.test(value);

export function validateTurnRequest(value: unknown): TurnRequest {
  const r = (value ?? {}) as Partial<TurnRequest>;
  if (typeof r !== "object" || typeof r.message !== "string" || !r.message.trim() || r.message.length > 100_000) throw new Error("invalid turn request");
  if (r.sessionId !== undefined && !isSessionId(r.sessionId)) throw new Error("invalid session id");
  if (r.permissionMode !== undefined && !PERMISSION_MODES.includes(r.permissionMode)) throw new Error("invalid permission mode");
  if (r.model !== undefined && (typeof r.model !== "string" || !MODEL.test(r.model))) throw new Error("invalid model");
  if (r.instructions !== undefined && (typeof r.instructions !== "string" || r.instructions.length > 64_000)) throw new Error("invalid instructions");
  return { sessionId: r.sessionId, message: r.message, permissionMode: r.permissionMode, model: r.model, instructions: r.instructions || undefined, account: validateAccount(r.account), image: validateImage(r.image) };
}

function validateImage(value: unknown): TurnImage | undefined {
  if (value === undefined || value === null) return undefined;
  const image = value as Partial<TurnImage>;
  if (typeof image !== "object" || (image.mediaType !== "image/jpeg" && image.mediaType !== "image/png")) throw new Error("invalid image: only image/jpeg and image/png");
  if (typeof image.data !== "string" || !image.data || image.data.length > MAX_IMAGE_BASE64 || !BASE64.test(image.data)) throw new Error("invalid image: data must be base64, at most 3 MB");
  return { mediaType: image.mediaType, data: image.data };
}

export function validateDecision(value: unknown): Decision {
  const d = (value ?? {}) as Partial<Decision>;
  if (typeof d !== "object" || (d.behavior !== "allow" && d.behavior !== "deny")) throw new Error("invalid decision");
  if (d.updatedInput !== undefined && (typeof d.updatedInput !== "object" || d.updatedInput === null || Array.isArray(d.updatedInput))) throw new Error("invalid decision");
  if (d.message !== undefined && (typeof d.message !== "string" || d.message.length > 2000)) throw new Error("invalid decision");
  return { behavior: d.behavior, updatedInput: d.updatedInput, message: d.message };
}

/** Maps Messages API content to front-end blocks. Thinking is not relayed. */
export function toBlocks(content: unknown): Block[] {
  if (typeof content === "string") return content ? [{ type: "text", text: content }] : [];
  if (!Array.isArray(content)) return [];
  const blocks: Block[] = [];
  for (const raw of content) {
    const block = raw as Record<string, unknown>;
    if (block?.type === "text" && typeof block.text === "string") blocks.push({ type: "text", text: block.text });
    else if (block?.type === "tool_use" && typeof block.id === "string" && typeof block.name === "string") blocks.push({ type: "tool_use", id: block.id, name: block.name, input: block.input });
    else if (block?.type === "tool_result" && typeof block.tool_use_id === "string") blocks.push({ type: "tool_result", toolUseId: block.tool_use_id, isError: Boolean(block.is_error), text: capped(resultText(block.content)) });
    else if (block?.type === "image") blocks.push({ type: "image" });
  }
  return blocks;
}

function resultText(content: unknown): string {
  if (typeof content === "string") return content;
  if (!Array.isArray(content)) return "";
  return content.map((part) => ((part as { type?: string; text?: unknown }).type === "text" ? String((part as { text: unknown }).text) : "")).join("");
}

function capped(text: string): string {
  return text.length > MAX_TOOL_RESULT_TEXT ? `${text.slice(0, MAX_TOOL_RESULT_TEXT)}\n[truncated]` : text;
}

/** Maps one transcript entry from Claude Code's session history. */
export function toHistoryMessage(entry: { type: string; uuid: string; message: unknown; parent_tool_use_id: string | null }): HistoryMessage | undefined {
  if (entry.type !== "user" && entry.type !== "assistant") return undefined;
  const blocks = toBlocks((entry.message as { content?: unknown } | null)?.content);
  if (blocks.length === 0) return undefined;
  return { uuid: entry.uuid, role: entry.type, parentToolUseId: entry.parent_tool_use_id, blocks };
}

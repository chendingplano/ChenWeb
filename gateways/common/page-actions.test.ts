import { describe, expect, test } from "bun:test";
import {
  PAGE_ACTION_TOOLS,
  PageActionBroker,
  pageActionTexts,
  pageActionToolDefinitions,
  texts,
  validatePageActionAnswer,
  type PageActionEvent,
} from "./page-actions.ts";

describe("shared page-actions broker", () => {
  test("loads prompt texts including run_app_action", () => {
    const t = texts();
    expect(t.instructions.length).toBeGreaterThan(10);
    for (const tool of PAGE_ACTION_TOOLS) {
      expect(t[tool].length).toBeGreaterThan(10);
    }
    const defs = pageActionToolDefinitions(t);
    expect(defs.map((d) => d.name)).toEqual([...PAGE_ACTION_TOOLS]);
  });

  test("rejects prompts missing required sections", () => {
    expect(() => pageActionTexts("## instructions\nhi\n")).toThrow("missing the sections");
  });

  test("validates answers", () => {
    expect(validatePageActionAnswer({ ok: true, message: "done" })).toEqual({ ok: true, message: "done" });
    expect(() => validatePageActionAnswer({ ok: "yes", message: "done" })).toThrow();
    expect(() => validatePageActionAnswer({ ok: true, message: "x".repeat(2001) })).toThrow();
  });

  test("round-trips a request and browser answer", async () => {
    const broker = new PageActionBroker(500);
    const emitted: PageActionEvent[] = [];
    const pending = broker.request((e) => emitted.push(e), "run_app_action", {
      app: "agent_docs",
      action: "set_filters",
      args: { time: "today" },
    });
    expect(emitted).toHaveLength(1);
    expect(emitted[0]!.action).toBe("run_app_action");
    expect(broker.answer(emitted[0]!.requestId, { ok: true, message: "Filtered (MID-20261217-42)" })).toBe(true);
    expect(broker.answer(emitted[0]!.requestId, { ok: true, message: "again" })).toBe(false);
    expect(await pending).toEqual({ ok: true, message: "Filtered (MID-20261217-42)" });
  });

  test("returns error immediately when no turn is attached", async () => {
    const broker = new PageActionBroker(500);
    const res = await broker.request(null, "reload_page", {});
    expect(res.ok).toBe(false);
    expect(res.message).toContain("No ChenWeb page is attached");
  });

  test("times out when the browser does not answer", async () => {
    const broker = new PageActionBroker(40);
    const res = await broker.request(() => {}, "reload_page", {});
    expect(res.ok).toBe(false);
    expect(res.message).toContain("did not answer");
  });
});

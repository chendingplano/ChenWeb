import { describe, expect, test } from "bun:test";
import { TurnRelay } from "./turnrelay.ts";

const SESSION = "11111111-2222-3333-4444-555555555555";
const lines = async (response: Response) => (await response.text()).trim().split("\n").filter(Boolean).map((line) => JSON.parse(line));

/** A turn that emits `first`, waits for release(), then emits `last`. */
function heldTurn() {
  let release!: () => void;
  const held = new Promise<void>((resolve) => { release = resolve; });
  let aborted = false;
  const run = async (emit: (event: object) => void, signal: AbortSignal) => {
    signal.addEventListener("abort", () => { aborted = true; release(); });
    emit({ type: "session", sessionId: SESSION });
    emit({ type: "text", text: "working" });
    await held;
    emit({ type: "text", text: "more" });
    emit({ type: "result", status: aborted ? "interrupted" : "completed" });
  };
  return { run, release, wasAborted: () => aborted };
}

describe("TurnRelay", () => {
  test("streams a turn's events and ends with it", async () => {
    const relay = new TurnRelay();
    const response = relay.start(undefined, async (emit) => { emit({ type: "text", text: "a" }); emit({ type: "result" }); });
    expect((await lines(response)).map((event) => event.type)).toEqual(["text", "result"]);
  });

  test("a client that disconnects does not stop the turn; attaching replays and follows it", async () => {
    const relay = new TurnRelay();
    const turn = heldTurn();
    const response = relay.start(undefined, turn.run);
    await Bun.sleep(5);
    await response.body!.cancel();
    expect(turn.wasAborted()).toBe(false);
    const again = relay.attach(SESSION, 0)!;
    turn.release();
    const events = await lines(again);
    expect(events.map((event) => event.type)).toEqual(["text", "text", "result"]);
    expect(events[0].text).toBe("working");
    expect(events.at(-1).status).toBe("completed");
  });

  test("attaching to a finished turn replays what is left and ends", async () => {
    const relay = new TurnRelay();
    const turn = heldTurn();
    turn.release();
    const all = await lines(relay.start(SESSION, turn.run));
    expect(await lines(relay.attach(SESSION, all.length - 2)!)).toEqual(all.slice(-1));
    expect(await lines(relay.attach(SESSION, -1)!)).toEqual(all);
  });

  test("there is nothing to attach to for an unknown session", () => {
    expect(new TurnRelay().attach(SESSION, -1)).toBeUndefined();
  });

  test("a turn that nobody follows any more is aborted after detachMs", async () => {
    const relay = new TurnRelay(20);
    const turn = heldTurn();
    const response = relay.start(undefined, turn.run);
    await Bun.sleep(5);
    await response.body!.cancel();
    expect(turn.wasAborted()).toBe(false);
    await Bun.sleep(60);
    expect(turn.wasAborted()).toBe(true);
  });

  test("attaching again in time keeps the turn alive", async () => {
    const relay = new TurnRelay(40);
    const turn = heldTurn();
    const response = relay.start(undefined, turn.run);
    await Bun.sleep(5);
    await response.body!.cancel();
    await Bun.sleep(15);
    const again = relay.attach(SESSION, -1)!;
    await Bun.sleep(60);
    expect(turn.wasAborted()).toBe(false);
    turn.release();
    expect((await lines(again)).at(-1).status).toBe("completed");
  });
});

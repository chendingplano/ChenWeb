// Keeps a harness turn running when its client disconnects, and lets a client
// attach to it again. ChenWeb restarts (a rebuilt dev server, a deploy) and
// connections drop; none of that should end the agent's work.
//
// Events of a turn are numbered from 0 in the order they are emitted. A client
// that saw events up to number N attaches with `after = N` and gets the rest,
// then follows the turn live. A turn that no client follows for detachMs is
// aborted, so none runs unattended for good.

export type Emit = (event: object) => void;

interface TurnRecord {
  log: object[];
  followers: Map<Emit, () => void>;
  done: boolean;
  abort: AbortController;
  timer?: ReturnType<typeof setTimeout>;
}

/** How long a finished turn's events stay available for a late attach. */
const KEEP_FINISHED_MS = 30 * 60_000;
export const DEFAULT_DETACH_MS = 10 * 60_000;

const HEADERS = { "content-type": "application/x-ndjson; charset=utf-8", "cache-control": "no-store" };

export class TurnRelay {
  #turns = new Map<string, TurnRecord>();
  #detachMs: number;

  constructor(detachMs: number = DEFAULT_DETACH_MS) {
    this.#detachMs = detachMs;
  }

  /**
   * Runs a turn and streams its events as NDJSON. `run` emits events and
   * resolves when the turn is over; its signal fires when nobody has followed
   * the turn for detachMs. The turn is attachable by session ID once its
   * `session` event (or `sessionId`) names the session.
   */
  start(sessionId: string | undefined, run: (emit: Emit, signal: AbortSignal) => Promise<void>): Response {
    const record: TurnRecord = { log: [], followers: new Map(), done: false, abort: new AbortController() };
    if (sessionId) this.#turns.set(sessionId, record);
    const response = this.#follow(record, -1);
    const emit: Emit = (event) => {
      record.log.push(event);
      const named = event as { type?: unknown; sessionId?: unknown };
      if (named.type === "session" && typeof named.sessionId === "string") this.#turns.set(named.sessionId, record);
      for (const send of [...record.followers.keys()]) send(event);
    };
    void run(emit, record.abort.signal).catch(() => {}).finally(() => this.#finish(record));
    return response;
  }

  /** Follows the current or last turn of a session after event number `after` (-1 for all); undefined when there is none. */
  attach(sessionId: string, after: number): Response | undefined {
    const record = this.#turns.get(sessionId);
    return record ? this.#follow(record, after) : undefined;
  }

  #follow(record: TurnRecord, after: number): Response {
    const encoder = new TextEncoder();
    let controller!: ReadableStreamDefaultController<Uint8Array>;
    const send: Emit = (event) => { try { controller.enqueue(encoder.encode(`${JSON.stringify(event)}\n`)); } catch { /* disconnected client */ } };
    const close = () => { try { controller.close(); } catch { /* already closed */ } };
    const stream = new ReadableStream<Uint8Array>({
      start(value) {
        controller = value;
        for (const event of record.log.slice(after + 1)) send(event);
      },
      cancel: () => this.#unfollow(record, send),
    });
    if (record.done) close();
    else {
      clearTimeout(record.timer);
      record.timer = undefined;
      record.followers.set(send, close);
    }
    return new Response(stream, { status: 200, headers: HEADERS });
  }

  #unfollow(record: TurnRecord, send: Emit) {
    if (!record.followers.delete(send) || record.done || record.followers.size > 0) return;
    clearTimeout(record.timer);
    record.timer = setTimeout(() => record.abort.abort(), this.#detachMs);
  }

  #finish(record: TurnRecord) {
    record.done = true;
    clearTimeout(record.timer);
    const ends = [...record.followers.values()];
    record.followers.clear();
    for (const end of ends) end();
    const forget = setTimeout(() => {
      for (const [id, candidate] of this.#turns) if (candidate === record) this.#turns.delete(id);
    }, KEEP_FINISHED_MS);
    (forget as { unref?: () => void }).unref?.();
  }
}

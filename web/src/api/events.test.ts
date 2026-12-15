// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";
import type { BusEvent } from "./types";
import { EventStream, closePolicy, closeResync, silenceTimeoutMs, staleAfterMs, type ConnectionState, type SocketLike, type Timers } from "./events";

class FakeSocket implements SocketLike {
  onopen: ((ev: Event) => void) | null = null;
  onmessage: ((ev: MessageEvent) => void) | null = null;
  onclose: ((ev: CloseEvent) => void) | null = null;
  onerror: ((ev: Event) => void) | null = null;
  closed = false;
  constructor(readonly url: string) {}
  close(): void {
    this.closed = true;
  }
  send(msg: object): void {
    this.onmessage?.({ data: JSON.stringify(msg) } as MessageEvent);
  }
  hello(epoch: string, seq: number, resync = false): void {
    this.send({ type: "hello", epoch, seq, resync });
  }
  event(seq: number, type = "reading"): void {
    this.send({ type: "event", seq: 0, resync: false, event: { seq, time: "", type, data: {} } });
  }
  serverClose(code: number, reason = ""): void {
    this.onclose?.({ code, reason } as CloseEvent);
  }
}

class FakeTimers implements Timers {
  now = 0;
  private next = 1;
  private pending = new Map<number, { at: number; fn: () => void }>();
  setTimeout(fn: () => void, ms: number): number {
    const id = this.next++;
    this.pending.set(id, { at: this.now + ms, fn });
    return id;
  }
  clearTimeout(id: number): void {
    this.pending.delete(id);
  }
  advance(ms: number): void {
    const end = this.now + ms;
    for (;;) {
      let first: [number, { at: number; fn: () => void }] | undefined;
      for (const e of this.pending) {
        if (e[1].at <= end && (first === undefined || e[1].at < first[1].at)) first = e;
      }
      if (first === undefined) break;
      this.pending.delete(first[0]);
      this.now = first[1].at;
      first[1].fn();
    }
    this.now = end;
  }
}

function setup() {
  const sockets: FakeSocket[] = [];
  const events: number[] = [];
  const states: ConnectionState[] = [];
  const counts = { resync: 0, failed: 0, rejected: 0 };
  const timers = new FakeTimers();
  const stream = new EventStream({
    url: (q) => `ws://test/api/v1/ws${q}`,
    connect: (url) => {
      const s = new FakeSocket(url);
      sockets.push(s);
      return s;
    },
    timers,
    random: () => 0.5,
    now: () => timers.now,
    handlers: {
      onEvent: (ev: BusEvent) => events.push(ev.seq),
      onResync: () => counts.resync++,
      onStateChange: (s) => states.push(s),
      onConnectFailed: () => counts.failed++,
      onRejected: () => counts.rejected++,
    },
  });
  const last = () => {
    const s = sockets.at(-1);
    if (s === undefined) throw new Error("no socket");
    return s;
  };
  return { stream, sockets, events, states, counts, timers, last };
}

describe("EventStream", () => {
  it("asks for missed events and delivers each sequence number once", () => {
    const t = setup();
    t.stream.start("e1", 10);
    expect(t.last().url).toBe("ws://test/api/v1/ws?epoch=e1&since=10");
    t.last().hello("e1", 12);
    t.last().event(11);
    t.last().event(12);
    t.last().event(12);
    t.last().event(9);
    expect(t.events).toEqual([11, 12]);
    expect(t.states.at(-1)).toBe("open");
  });

  it("reconnects with backoff from the last event it saw", () => {
    const t = setup();
    t.stream.start("e1", 0);
    t.last().hello("e1", 0);
    t.last().event(1);
    t.last().event(2);
    t.last().serverClose(1006);
    expect(t.states.at(-1)).toBe("reconnecting");
    expect(t.sockets).toHaveLength(1);
    t.timers.advance(499);
    expect(t.sockets).toHaveLength(1);
    t.timers.advance(1);
    expect(t.sockets).toHaveLength(2);
    expect(t.last().url).toBe("ws://test/api/v1/ws?epoch=e1&since=2");
    // A failed attempt doubles the delay.
    t.last().serverClose(1006);
    expect(t.counts.failed).toBe(1);
    t.timers.advance(999);
    expect(t.sockets).toHaveLength(2);
    t.timers.advance(1);
    expect(t.sockets).toHaveLength(3);
  });

  it("caps the backoff at five seconds", () => {
    const t = setup();
    t.stream.start("e1", 0);
    for (let i = 0; i < 10; i++) {
      t.last().serverClose(1006);
      t.timers.advance(5000);
    }
    expect(t.sockets).toHaveLength(11);
  });

  it("requests a resync when the server cannot replay", () => {
    const t = setup();
    t.stream.start("e1", 5);
    t.last().hello("e1", 900, true);
    expect(t.counts.resync).toBe(1);
    t.last().event(900);
    t.last().event(901);
    expect(t.events).toEqual([901]);
    expect(t.stream.position).toEqual({ epoch: "e1", seq: 901 });
  });

  it("treats a new server epoch as a resync", () => {
    const t = setup();
    t.stream.start("old", 50);
    t.last().hello("new", 3);
    expect(t.counts.resync).toBe(1);
    expect(t.stream.position).toEqual({ epoch: "new", seq: 3 });
  });

  it("reconnects at once after a resync close", () => {
    const t = setup();
    t.stream.start("e1", 0);
    t.last().hello("e1", 0);
    t.last().event(1);
    t.last().serverClose(closeResync);
    t.timers.advance(0);
    expect(t.sockets).toHaveLength(2);
    expect(t.last().url).toContain("since=1");
  });

  it("stops for good when signed out or revoked", () => {
    const t = setup();
    t.stream.start("e1", 0);
    t.last().hello("e1", 0);
    t.last().serverClose(closePolicy, "device revoked");
    t.timers.advance(60_000);
    expect(t.sockets).toHaveLength(1);
    expect(t.counts.rejected).toBe(1);
    expect(t.states.at(-1)).toBe("stopped");
  });

  it("abandons a silent connection and reconnects", () => {
    const t = setup();
    t.stream.start("e1", 0);
    t.last().hello("e1", 0);
    t.timers.advance(silenceTimeoutMs - 1);
    t.last().send({ type: "keepalive", seq: 0, resync: false });
    t.timers.advance(silenceTimeoutMs - 1);
    expect(t.sockets).toHaveLength(1);
    t.timers.advance(1);
    expect(t.sockets[0]?.closed).toBe(true);
    t.timers.advance(500);
    expect(t.sockets).toHaveLength(2);
  });

  it("ignores messages from a socket it has replaced", () => {
    const t = setup();
    t.stream.start("e1", 0);
    const first = t.last();
    first.hello("e1", 0);
    first.serverClose(1006);
    t.stream.nudge();
    expect(t.sockets).toHaveLength(2);
    first.event(1);
    expect(t.events).toEqual([]);
  });

  it("replaces a connection that went quiet while the page was hidden", () => {
    const t = setup();
    t.stream.start("e1", 0);
    t.last().hello("e1", 0);
    t.timers.advance(staleAfterMs - 1);
    t.stream.nudge();
    expect(t.sockets).toHaveLength(1);
    t.timers.advance(1);
    t.stream.nudge();
    expect(t.sockets).toHaveLength(2);
    expect(t.sockets[0]?.closed).toBe(true);
  });

  it("asks for a replay with the plain query string", () => {
    const t = setup();
    t.stream.start("", 0);
    expect(t.last().url).toBe("ws://test/api/v1/ws");
  });

  it("does nothing after stop", () => {
    const t = setup();
    t.stream.start("e1", 0);
    t.last().hello("e1", 0);
    t.stream.stop();
    expect(t.last().closed).toBe(true);
    t.timers.advance(60_000);
    t.stream.nudge();
    expect(t.sockets).toHaveLength(1);
  });
});

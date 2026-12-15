// SPDX-License-Identifier: AGPL-3.0-only
import type { BusEvent, WSMessage } from "./types";

export type ConnectionState = "connecting" | "open" | "reconnecting" | "stopped";

export interface StreamHandlers {
  /** Called for every new event, in order and at most once per sequence number. */
  onEvent(ev: BusEvent): void;
  /** The server could not replay what was missed: reload all state. */
  onResync(): void;
  onStateChange(state: ConnectionState): void;
  /** A connection closed before it was established (maybe signed out). */
  onConnectFailed(): void;
  /** The server closed the stream for good (signed out or revoked). */
  onRejected(reason: string): void;
}

/** Minimal WebSocket surface used by the stream, so tests can fake it. */
export interface SocketLike {
  onopen: ((ev: Event) => void) | null;
  onmessage: ((ev: MessageEvent) => void) | null;
  onclose: ((ev: CloseEvent) => void) | null;
  onerror: ((ev: Event) => void) | null;
  close(code?: number, reason?: string): void;
}

export interface Timers {
  setTimeout(fn: () => void, ms: number): number;
  clearTimeout(id: number): void;
}

export interface StreamOptions {
  url: (query: string) => string;
  connect: (url: string) => SocketLike;
  handlers: StreamHandlers;
  timers?: Timers;
  random?: () => number;
  now?: () => number;
}

/** Close code the server sends when a client fell too far behind. */
export const closeResync = 4000;
/** Policy violation: signed out or device revoked. */
export const closePolicy = 1008;

/** Without any message for this long the connection is considered dead. */
export const silenceTimeoutMs = 40_000;
/**
 * When the page comes back (screen unlocked, tab restored), a connection
 * silent for longer than this is replaced at once rather than waiting for
 * the silence timeout: it most likely died while the page was asleep.
 */
export const staleAfterMs = 20_000;
const backoffBaseMs = 500;
const backoffMaxMs = 5_000;

/**
 * EventStream keeps a WebSocket to /api/v1/ws open, reconnecting with
 * backoff and asking the server to replay events missed while offline
 * (epoch + last sequence number). A measurement keeps running on the server
 * whatever happens to this connection.
 */
export class EventStream {
  private readonly opts: StreamOptions;
  private readonly timers: Timers;
  private readonly random: () => number;
  private readonly now: () => number;
  private lastMessageAt = 0;
  private socket: SocketLike | null = null;
  private epoch = "";
  private lastSeq = 0;
  private attempt = 0;
  private retryTimer: number | null = null;
  private silenceTimer: number | null = null;
  private stopped = true;
  private state: ConnectionState = "stopped";

  constructor(opts: StreamOptions) {
    this.opts = opts;
    this.timers = opts.timers ?? {
      setTimeout: (fn, ms) => window.setTimeout(fn, ms),
      clearTimeout: (id) => window.clearTimeout(id),
    };
    this.random = opts.random ?? Math.random;
    this.now = opts.now ?? Date.now;
  }

  /** Starts streaming events after `seq` of server epoch `epoch`. */
  start(epoch: string, seq: number): void {
    this.epoch = epoch;
    this.lastSeq = seq;
    this.stopped = false;
    this.attempt = 0;
    this.open();
  }

  stop(): void {
    this.stopped = true;
    this.clearRetry();
    this.clearSilence();
    this.drop();
    this.setState("stopped");
  }

  /**
   * Reconnects immediately if not connected, or if the connection has been
   * silent for a while (page became visible again, network back).
   */
  nudge(): void {
    if (this.stopped) {
      return;
    }
    if (this.state === "open" && this.now() - this.lastMessageAt < staleAfterMs) {
      return;
    }
    this.clearRetry();
    this.attempt = 0;
    this.open();
  }

  get position(): { epoch: string; seq: number } {
    return { epoch: this.epoch, seq: this.lastSeq };
  }

  private setState(s: ConnectionState): void {
    if (s !== this.state) {
      this.state = s;
      this.opts.handlers.onStateChange(s);
    }
  }

  private open(): void {
    this.drop();
    this.setState(this.attempt === 0 ? "connecting" : "reconnecting");
    const q = new URLSearchParams();
    if (this.epoch !== "") {
      q.set("epoch", this.epoch);
      q.set("since", String(this.lastSeq));
    }
    // URLSearchParams.size is missing before Safari 17; use the string.
    const qs = q.toString();
    const query = qs !== "" ? `?${qs}` : "";
    let sock: SocketLike;
    try {
      sock = this.opts.connect(this.opts.url(query));
    } catch {
      this.scheduleRetry(false);
      return;
    }
    this.socket = sock;
    let greeted = false;
    sock.onmessage = (ev: MessageEvent) => {
      if (this.socket !== sock) {
        return;
      }
      this.lastMessageAt = this.now();
      this.armSilence();
      let msg: WSMessage;
      try {
        msg = JSON.parse(String(ev.data)) as WSMessage;
      } catch {
        return;
      }
      if (msg.type === "hello") {
        greeted = true;
        this.attempt = 0;
        const resync = msg.resync || (this.epoch !== "" && msg.epoch !== this.epoch);
        this.epoch = msg.epoch ?? "";
        if (resync) {
          this.lastSeq = msg.seq;
        }
        this.setState("open");
        if (resync) {
          this.opts.handlers.onResync();
        }
        return;
      }
      if (msg.type === "event" && msg.event !== undefined) {
        if (msg.event.seq <= this.lastSeq) {
          return;
        }
        this.lastSeq = msg.event.seq;
        this.opts.handlers.onEvent(msg.event);
      }
    };
    sock.onclose = (ev: CloseEvent) => {
      if (this.socket !== sock) {
        return;
      }
      this.socket = null;
      this.clearSilence();
      if (ev.code === closePolicy) {
        this.stopped = true;
        this.setState("stopped");
        this.opts.handlers.onRejected(ev.reason);
        return;
      }
      if (!greeted) {
        this.opts.handlers.onConnectFailed();
      }
      this.scheduleRetry(ev.code === closeResync);
    };
    sock.onerror = () => {
      // A close event always follows.
    };
    this.armSilence();
  }

  private drop(): void {
    const s = this.socket;
    this.socket = null;
    if (s !== null) {
      s.onopen = s.onmessage = s.onclose = s.onerror = null;
      try {
        s.close(1000, "reconnecting");
      } catch {
        // Already closed.
      }
    }
  }

  private scheduleRetry(immediate: boolean): void {
    if (this.stopped) {
      return;
    }
    this.setState("reconnecting");
    this.clearRetry();
    const delay = immediate
      ? 0
      : Math.min(backoffMaxMs, backoffBaseMs * 2 ** this.attempt) * (0.8 + 0.4 * this.random());
    this.attempt++;
    this.retryTimer = this.timers.setTimeout(() => {
      this.retryTimer = null;
      this.open();
    }, delay);
  }

  private armSilence(): void {
    this.clearSilence();
    this.silenceTimer = this.timers.setTimeout(() => {
      this.silenceTimer = null;
      // No hello, event or keepalive for too long: the network is gone
      // without the browser noticing. Abandon the socket and reconnect.
      this.drop();
      this.scheduleRetry(false);
    }, silenceTimeoutMs);
  }

  private clearRetry(): void {
    if (this.retryTimer !== null) {
      this.timers.clearTimeout(this.retryTimer);
      this.retryTimer = null;
    }
  }

  private clearSilence(): void {
    if (this.silenceTimer !== null) {
      this.timers.clearTimeout(this.silenceTimer);
      this.silenceTimer = null;
    }
  }
}

/** URL of the event stream on the current origin. */
export function eventStreamURL(query: string): string {
  const scheme = window.location.protocol === "https:" ? "wss:" : "ws:";
  return `${scheme}//${window.location.host}/api/v1/ws${query}`;
}

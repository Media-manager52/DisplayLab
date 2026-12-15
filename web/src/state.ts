// SPDX-License-Identifier: AGPL-3.0-only
import type { ConnectionState } from "./api/events";
import type {
  BusEvent,
  Device,
  LANStatus,
  Me,
  ReadingEvent,
  Session,
  SessionDetail,
  SessionEvent,
  Status,
  StepEvent,
  WarningEvent,
} from "./api/types";

export interface LiveState {
  step: StepEvent | null;
  reading: ReadingEvent | null;
}

export interface Notice {
  id: number;
  sessionId: string;
  message: string;
}

export interface AppState {
  me: Me;
  status: Status | null;
  sessions: Session[];
  selectedId: string | null;
  /** Whether the user picked a session (otherwise follow the active one). */
  pinned: boolean;
  detail: SessionDetail | null;
  live: Record<string, LiveState>;
  connection: ConnectionState;
  notices: Notice[];
  lan: LANStatus | null;
  devices: Device[];
  /** A full reload is in progress (after a resync). */
  syncing: boolean;
}

export type Action =
  | { type: "loaded"; status: Status; sessions: Session[] }
  | { type: "status"; status: Status }
  | { type: "sessions"; sessions: Session[] }
  | { type: "select"; id: string | null; pinned: boolean }
  | { type: "detail"; detail: SessionDetail }
  | { type: "connection"; state: ConnectionState }
  | { type: "event"; event: BusEvent }
  | { type: "dismissNotice"; id: number }
  | { type: "lan"; lan: LANStatus }
  | { type: "devices"; devices: Device[] }
  | { type: "sessionChanged"; session: Session }
  | { type: "syncing"; value: boolean };

export function initialState(me: Me): AppState {
  return {
    me,
    status: null,
    sessions: [],
    selectedId: null,
    pinned: false,
    detail: null,
    live: {},
    connection: "connecting",
    notices: [],
    lan: null,
    devices: [],
    syncing: false,
  };
}

function time(s: { updatedAt: string }): number {
  const t = Date.parse(s.updatedAt);
  return Number.isNaN(t) ? 0 : t;
}

/**
 * The newer of two versions of a session. A REST response can be older
 * than an event already applied (it was fetched first), so a snapshot never
 * replaces a newer state.
 */
export function newerSession(current: Session | undefined, incoming: Session): Session {
  return current !== undefined && time(current) > time(incoming) ? current : incoming;
}

function mergeSessions(current: readonly Session[], incoming: Session[]): Session[] {
  const byId = new Map(current.map((s) => [s.id, s]));
  return incoming.map((s) => newerSession(byId.get(s.id), s));
}

const maxNotices = 5;

/** Chooses the session to show when the user has not picked one. */
export function defaultSelection(sessions: readonly Session[], activeId: string): string | null {
  if (activeId !== "" && sessions.some((s) => s.id === activeId)) {
    return activeId;
  }
  return sessions[0]?.id ?? null;
}

function upsertSession(list: Session[], s: Session): Session[] {
  const i = list.findIndex((x) => x.id === s.id);
  if (i < 0) {
    return [s, ...list];
  }
  const next = list.slice();
  next[i] = newerSession(list[i], s);
  return next;
}

function applySessionEvent(state: AppState, ev: SessionEvent): AppState {
  const sessions = state.sessions.map((s) =>
    s.id === ev.id ? { ...s, state: ev.state, stateReason: ev.stateReason, updatedAt: ev.updatedAt } : s,
  );
  let detail = state.detail;
  if (detail?.session.id === ev.id) {
    detail = {
      ...detail,
      session: { ...detail.session, state: ev.state, stateReason: ev.stateReason, updatedAt: ev.updatedAt },
      active: ev.state === "running",
    };
  }
  let live = state.live;
  if (ev.state !== "running" && ev.id in live) {
    live = { ...live, [ev.id]: { step: null, reading: live[ev.id]?.reading ?? null } };
  }
  let { selectedId } = state;
  if (!state.pinned && ev.state === "running") {
    selectedId = ev.id;
  }
  return { ...state, sessions, detail, live, selectedId };
}

function liveFor(state: AppState, id: string): LiveState {
  return state.live[id] ?? { step: null, reading: null };
}

export function reducer(state: AppState, action: Action): AppState {
  switch (action.type) {
    case "loaded": {
      const sessions = mergeSessions(state.sessions, action.sessions);
      const selectedId =
        state.pinned && state.selectedId !== null && action.sessions.some((s) => s.id === state.selectedId)
          ? state.selectedId
          : defaultSelection(action.sessions, action.status.activeSessionId);
      return {
        ...state,
        status: action.status,
        sessions,
        selectedId,
        pinned: state.pinned && selectedId === state.selectedId,
        lan: action.status.lan ?? state.lan,
        // A (re)load may follow missed events: live data comes from the detail again.
        live: {},
      };
    }
    case "status":
      return { ...state, status: action.status, lan: action.status.lan ?? state.lan };
    case "sessions":
      return { ...state, sessions: mergeSessions(state.sessions, action.sessions) };
    case "syncing":
      return { ...state, syncing: action.value };
    case "select":
      return {
        ...state,
        selectedId: action.id,
        pinned: action.pinned,
        detail: state.detail?.session.id === action.id ? state.detail : null,
      };
    case "detail": {
      const d = action.detail;
      if (d.session.id !== state.selectedId) {
        return state;
      }
      // Events are newer than a REST snapshot; use the snapshot only to fill gaps.
      const known = liveFor(state, d.session.id);
      const live =
        d.live !== null && (known.step === null || known.reading === null)
          ? { ...state.live, [d.session.id]: { step: known.step ?? d.live.step, reading: known.reading ?? d.live.reading } }
          : state.live;
      const sessions = upsertSession(state.sessions, d.session);
      const session = sessions.find((x) => x.id === d.session.id) ?? d.session;
      return { ...state, detail: { ...d, session, active: session.state === "running" }, live, sessions };
    }
    case "sessionChanged": {
      const sessions = upsertSession(state.sessions, action.session);
      const session = sessions.find((x) => x.id === action.session.id) ?? action.session;
      return {
        ...state,
        sessions,
        detail: state.detail?.session.id === session.id ? { ...state.detail, session, active: session.state === "running" } : state.detail,
      };
    }
    case "connection":
      return { ...state, connection: action.state };
    case "dismissNotice":
      return { ...state, notices: state.notices.filter((n) => n.id !== action.id) };
    case "lan":
      return { ...state, lan: action.lan };
    case "devices":
      return { ...state, devices: action.devices };
    case "event":
      return applyEvent(state, action.event);
  }
}

function applyEvent(state: AppState, ev: BusEvent): AppState {
  switch (ev.type) {
    case "session.updated":
      return applySessionEvent(state, ev.data as SessionEvent);
    case "step.started": {
      const d = ev.data as StepEvent;
      return { ...state, live: { ...state.live, [d.sessionId]: { ...liveFor(state, d.sessionId), step: d } } };
    }
    case "reading": {
      const d = ev.data as ReadingEvent;
      return { ...state, live: { ...state.live, [d.sessionId]: { ...liveFor(state, d.sessionId), reading: d } } };
    }
    case "engine.warning": {
      const d = ev.data as WarningEvent;
      const notice: Notice = { id: ev.seq, sessionId: d.sessionId, message: d.message };
      return { ...state, notices: [...state.notices, notice].slice(-maxNotices) };
    }
    case "lan.updated":
      return { ...state, lan: { ...(ev.data as LANStatus), candidates: state.lan?.candidates ?? [] } };
    default:
      return state;
  }
}

/** Whether an event means the selected session's stored data changed. */
export function touchesStoredData(ev: BusEvent, sessionId: string | null): boolean {
  if (sessionId === null) {
    return false;
  }
  switch (ev.type) {
    case "measurement.saved":
      return (ev.data as { sessionId: string }).sessionId === sessionId;
    case "session.updated":
      return (ev.data as SessionEvent).id === sessionId;
    default:
      return false;
  }
}

/** Whether an event means the session list changed in a way events do not describe. */
export function needsSessionList(ev: BusEvent, sessions: readonly Session[]): boolean {
  return ev.type === "session.updated" && !sessions.some((s) => s.id === (ev.data as SessionEvent).id);
}

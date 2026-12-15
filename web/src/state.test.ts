// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";
import type { BusEvent, Measurement, Session, SessionDetail, Status } from "./api/types";
import { buildRows, signalOf } from "./components/SessionView";
import { defaultSelection, initialState, needsSessionList, reducer, touchesStoredData, type AppState } from "./state";

const me = { role: "device" as const, name: "iPhone", csrfToken: "t", transport: "lan-https" as const, insecure: false };

function session(id: string, state: Session["state"] = "created"): Session {
  return {
    id,
    name: id,
    kind: "grayscale",
    simulated: true,
    state,
    stateReason: "",
    plan: {
      kind: "grayscale",
      points: 10,
      windowPercent: 10,
      bitDepth: 10,
      steps: [
        { index: 0, role: "step", level: 0 },
        { index: 1, role: "step", level: 0.1 },
        { index: 2, role: "step", level: 1 },
        { index: 3, role: "drift_check", level: 1 },
      ],
      analysis: { observer: "CIE1931_2", whitePoint: "D65", standard: "BT709_BT1886" },
    },
    context: {
      simulated: true,
      signalPath: "simulated",
      meter: { kind: "sim", model: "m", simulated: true, lowSignalY: 0.05 },
      generator: { kind: "sim", model: "g", simulated: true, signalPath: "simulated" },
      software: "test",
      createdBy: "admin",
    },
    createdAt: "2026-12-15T10:00:00Z",
    updatedAt: "2026-12-15T10:00:00Z",
  };
}

const status: Status = {
  version: "test",
  time: "",
  activeSessionId: "",
  simulatorProfiles: ["fast"],
  hardwareSupported: false,
  epoch: "e",
  seq: 0,
};

function ev(seq: number, type: string, data: unknown): BusEvent {
  return { seq, time: "", type, data };
}

function loaded(sessions: Session[], active = ""): AppState {
  return reducer(initialState(me), { type: "loaded", status: { ...status, activeSessionId: active }, sessions });
}

describe("selection", () => {
  it("follows the active session, else the newest", () => {
    expect(defaultSelection([session("a"), session("b")], "b")).toBe("b");
    expect(defaultSelection([session("a"), session("b")], "")).toBe("a");
    expect(defaultSelection([], "")).toBeNull();
    expect(loaded([session("a"), session("b")], "b").selectedId).toBe("b");
  });

  it("jumps to a session that starts unless the user picked one", () => {
    let s = loaded([session("a"), session("b")]);
    s = reducer(s, { type: "event", event: ev(1, "session.updated", { id: "b", name: "b", state: "running", stateReason: "started", simulated: true, updatedAt: "" }) });
    expect(s.selectedId).toBe("b");
    expect(s.sessions[1]?.state).toBe("running");

    s = reducer(s, { type: "select", id: "a", pinned: true });
    s = reducer(s, { type: "event", event: ev(2, "session.updated", { id: "b", name: "b", state: "running", stateReason: "resumed", simulated: true, updatedAt: "" }) });
    expect(s.selectedId).toBe("a");
  });

  it("keeps a pinned selection across reloads while it exists", () => {
    let s = loaded([session("a"), session("b")], "a");
    s = reducer(s, { type: "select", id: "b", pinned: true });
    s = reducer(s, { type: "loaded", status: { ...status, activeSessionId: "a" }, sessions: [session("a"), session("b")] });
    expect(s.selectedId).toBe("b");
    s = reducer(s, { type: "loaded", status: { ...status, activeSessionId: "a" }, sessions: [session("a")] });
    expect(s.selectedId).toBe("a");
    expect(s.pinned).toBe(false);
  });
});

describe("ordering", () => {
  it("never lets an older REST snapshot replace a newer state", () => {
    let s = loaded([session("a", "running")], "a");
    const completed = { ...session("a", "completed"), updatedAt: "2026-12-15T10:05:00Z" };
    s = reducer(s, { type: "event", event: ev(9, "session.updated", { id: "a", name: "a", state: "completed", stateReason: "completed", simulated: true, updatedAt: completed.updatedAt }) });
    // The response to an earlier Resume arrives after the completion event.
    const stale = { ...session("a", "running"), updatedAt: "2026-12-15T10:01:00Z" };
    s = reducer(s, { type: "sessionChanged", session: stale });
    expect(s.sessions[0]?.state).toBe("completed");
    s = reducer(s, { type: "sessions", sessions: [stale] });
    expect(s.sessions[0]?.state).toBe("completed");
    s = reducer(s, { type: "sessionChanged", session: { ...completed, name: "renamed later", updatedAt: "2026-12-15T10:06:00Z" } });
    expect(s.sessions[0]?.name).toBe("renamed later");
  });
});

describe("events", () => {
  it("drops detail responses for a session that is no longer selected", () => {
    const s = loaded([session("a"), session("b")], "a");
    const detail = { session: session("b"), measurements: [], transitions: [], report: { sessionId: "b", simulated: true, complete: false, reference: null, drift: null, notes: [] }, active: false, simulator: null, live: null };
    expect(reducer(s, { type: "detail", detail }).detail).toBeNull();
  });

  it("tracks the live step and reading per session and clears the step when it stops", () => {
    let s = loaded([session("a", "running")], "a");
    s = reducer(s, { type: "event", event: ev(1, "step.started", { sessionId: "a", stepIndex: 1, steps: 4, role: "step", level: 0.1, patternId: 5, attempt: 1 }) });
    s = reducer(s, { type: "event", event: ev(2, "reading", { sessionId: "a", stepIndex: 1, level: 0.1, patternId: 5, phase: "stabilize", seq: 0, xyz: { X: 1, Y: 1, Z: 1 }, xy: null, deltaUVPrime: null, rgbBalancePct: null, simulated: true, end: "" }) });
    expect(s.live.a?.step?.stepIndex).toBe(1);
    expect(s.live.a?.reading?.patternId).toBe(5);
    s = reducer(s, { type: "event", event: ev(3, "session.updated", { id: "a", name: "a", state: "paused", stateReason: "paused_by_user", simulated: true, updatedAt: "" }) });
    expect(s.live.a?.step).toBeNull();
  });

  it("fills live data from the session detail without overriding newer events", () => {
    let s = loaded([session("a", "running")], "a");
    const step = { sessionId: "a", stepIndex: 3, steps: 4, role: "step" as const, level: 0.5, patternId: 9, attempt: 1, simulated: true };
    const base = { session: session("a", "running"), measurements: [], transitions: [], report: { sessionId: "a", simulated: true, complete: false, reference: null, drift: null, notes: [] }, active: true, simulator: null };
    s = reducer(s, { type: "detail", detail: { ...base, live: { sessionId: "a", step, reading: null } } });
    expect(s.live.a?.step?.stepIndex).toBe(3);
    s = reducer(s, { type: "event", event: ev(5, "step.started", { ...step, stepIndex: 4 }) });
    s = reducer(s, { type: "detail", detail: { ...base, live: { sessionId: "a", step, reading: null } } });
    expect(s.live.a?.step?.stepIndex).toBe(4);
    // A full reload (resync) forgets live data that may be stale.
    s = reducer(s, { type: "loaded", status: { ...status, activeSessionId: "a" }, sessions: [session("a", "running")] });
    expect(s.live.a).toBeUndefined();
  });

  it("collects engine warnings, at most five", () => {
    let s = loaded([session("a")]);
    for (let i = 1; i <= 7; i++) {
      s = reducer(s, { type: "event", event: ev(i, "engine.warning", { sessionId: "a", stepIndex: 0, message: `w${i.toString()}` }) });
    }
    expect(s.notices.map((n) => n.message)).toEqual(["w3", "w4", "w5", "w6", "w7"]);
    s = reducer(s, { type: "dismissNotice", id: 7 });
    expect(s.notices).toHaveLength(4);
  });

  it("knows which events change stored data", () => {
    expect(touchesStoredData(ev(1, "measurement.saved", { sessionId: "a" }), "a")).toBe(true);
    expect(touchesStoredData(ev(1, "measurement.saved", { sessionId: "b" }), "a")).toBe(false);
    expect(touchesStoredData(ev(1, "reading", { sessionId: "a" }), "a")).toBe(false);
    expect(needsSessionList(ev(1, "session.updated", { id: "new" }), [session("a")])).toBe(true);
    expect(needsSessionList(ev(1, "session.updated", { id: "a" }), [session("a")])).toBe(false);
  });
});

describe("result rows", () => {
  function measurement(stepIndex: number, code: number): Measurement {
    return {
      id: stepIndex + 1,
      sessionId: "a",
      stepIndex,
      role: "step",
      pattern: { id: stepIndex + 10, rgb: [0, 0, 0], bitDepth: 10, code: [code, code, code] },
      simulated: true,
      xyz: { X: 1, Y: 1, Z: 1 },
      stdDev: { X: 0, Y: 0, Z: 0 },
      n: 5,
      flags: { unstable: false, lowSignal: false, noisy: false },
      stabilization: { duration: "1s", readings: 4, timedOut: false, ackAttempts: 1, stepAttempt: 1 },
      startedAt: "",
      completedAt: "",
    };
  }

  it("matches analysis to steps by the quantised signal the backend analysed", () => {
    const m = measurement(1, 102); // round(0.1 × 1023)
    expect(signalOf(m)).toBe(102 / 1023);
    const detail: SessionDetail = {
      session: session("a"),
      measurements: [measurement(0, 0), m],
      transitions: [],
      report: {
        sessionId: "a",
        simulated: true,
        complete: false,
        reference: {
          engine: "reference",
          algorithmVersion: "reference-grayscale/1",
          params: { observer: "CIE1931_2", whitePoint: "D65", standard: "BT709_BT1886" },
          whiteY: 100,
          blackY: 0,
          lowSignalY: 0.05,
          steps: [0, 102 / 1023].map((level) => ({
            level,
            measuredY: level,
            targetY: level,
            luminanceErrorPct: 0,
            deltaE2000: level,
            lowSignal: false,
            xy: null,
            deltaUVPrime: null,
            cct: null,
            duv: null,
            cctInRange: false,
            rgbBalancePct: null,
            pointGamma: null,
          })),
          summary: { averageDeltaE2000: 0, maxDeltaE2000: 0, maxDeltaUVPrime: null, averageGamma: null },
        },
        drift: null,
        notes: [],
      },
      active: false,
      simulator: null,
      live: null,
    };
    const rows = buildRows(detail);
    expect(rows.map((r) => r.step.index)).toEqual([0, 1, 2]);
    expect(rows[1]?.result?.deltaE2000).toBe(102 / 1023);
    expect(rows[2]?.measurement).toBeUndefined();
    expect(rows[2]?.result).toBeUndefined();
  });
});

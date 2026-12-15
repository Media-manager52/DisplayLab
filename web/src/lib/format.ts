// SPDX-License-Identifier: AGPL-3.0-only
import type { SessionState } from "../api/types";

const dash = "–";

/** Formats a number with fixed decimals; null, NaN and ±Inf become an en dash. */
export function fixed(v: number | null | undefined, digits: number): string {
  if (v === null || v === undefined || !Number.isFinite(v)) {
    return dash;
  }
  // Avoid "-0.00".
  const s = v.toFixed(digits);
  return /^-0\.?0*$/.test(s) ? s.slice(1) : s;
}

export function signed(v: number | null | undefined, digits: number): string {
  const s = fixed(v, digits);
  if (s === dash || s.startsWith("-") || Number(s) === 0) {
    return s.replace("-", "−");
  }
  return `+${s}`;
}

export function percentLevel(level: number): string {
  const p = Math.round(level * 1000) / 10;
  return `${fixed(p, Number.isInteger(p) ? 0 : 1)} %`;
}

/** Luminance in cd/m² with precision suited to its magnitude. */
export function luminance(y: number | null | undefined): string {
  if (y === null || y === undefined || !Number.isFinite(y)) {
    return dash;
  }
  const a = Math.abs(y);
  if (a < 1) return fixed(y, 4);
  if (a < 10) return fixed(y, 3);
  if (a < 100) return fixed(y, 2);
  return fixed(y, 1);
}

export function kelvin(v: number | null | undefined): string {
  return v === null || v === undefined || !Number.isFinite(v) ? dash : `${Math.round(v).toString()} K`;
}

/** How visible a ΔE2000 error is, by the usual calibration rule of thumb. */
export type Visibility = "invisible" | "slight" | "visible";

export function visibility(deltaE: number): Visibility {
  if (deltaE < 1) return "invisible";
  if (deltaE < 3) return "slight";
  return "visible";
}

export const visibilityLabel: Record<Visibility, string> = {
  invisible: "Invisible",
  slight: "Slight",
  visible: "Visible",
};

/** Name of a state in a transition; the first transition starts from nothing. */
export function transitionState(s: SessionState | ""): string {
  return s === "" ? "new" : stateLabel[s].toLowerCase();
}

export const stateLabel: Record<SessionState, string> = {
  created: "Ready",
  running: "Measuring",
  paused: "Paused",
  completed: "Completed",
  aborted: "Aborted",
  failed: "Failed",
};

const reasonText: Record<string, string> = {
  started: "Started",
  resumed: "Resumed",
  completed: "All steps measured",
  paused_by_user: "Paused by you",
  aborted_by_user: "Stopped by you",
  backend_shutdown: "DisplayLab was shut down during the measurement; resume to continue",
  backend_restarted: "DisplayLab restarted during the measurement; resume to continue",
  instrument_disconnected: "The instrument was disconnected; reconnect it and resume",
  instrument_unreliable: "The instrument returned unusable readings; check it and resume",
  generator_no_ack: "The pattern generator stopped confirming patterns; check it and resume",
  generator_error: "The pattern generator reported an error; check it and resume",
  generator_disconnected: "The pattern generator was disconnected; reconnect it and resume",
  internal_error: "DisplayLab hit an internal problem (see its log); stored steps are kept, resume to continue",
  interrupted: "The measurement stopped without finishing cleanly; resume to continue",
  pattern_mismatch: "The generator kept showing a different pattern than requested; check it and resume",
};

/** Human-readable text for a state reason code (unknown reasons pass through). */
export function reason(code: string): string {
  return reasonText[code] ?? code;
}

const timeFormat = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });

export function dateTime(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : timeFormat.format(d);
}

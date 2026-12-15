// SPDX-License-Identifier: AGPL-3.0-only
import type { SessionState } from "../api/types";
import { fixed, stateLabel, visibility, visibilityLabel, type Visibility } from "../lib/format";

/** Shape per visibility class, so the status never relies on colour alone. */
export function VisibilityIcon({ v }: { v: Visibility }) {
  return (
    <svg className={`vis-icon vis-${v}`} viewBox="0 0 12 12" width="12" height="12" aria-hidden="true">
      {v === "invisible" && <circle cx="6" cy="6" r="4.5" />}
      {v === "slight" && <path d="M6 1.2 11 10.5H1z" />}
      {v === "visible" && <rect x="1.5" y="1.5" width="9" height="9" />}
    </svg>
  );
}

/** ΔE2000 value with its visibility icon and label. */
export function DeltaE({ value, compact = false }: { value: number; compact?: boolean }) {
  const v = visibility(value);
  return (
    <span className={`delta-e vis-${v}`} title={`ΔE2000 ${fixed(value, 2)}: ${visibilityLabel[v].toLowerCase()}`}>
      <VisibilityIcon v={v} />
      <span className="num" aria-hidden={compact}>
        {fixed(value, 2)}
      </span>
      {compact ? (
        <span className="sr-only">{`ΔE2000 ${fixed(value, 2)}, ${visibilityLabel[v].toLowerCase()}`}</span>
      ) : (
        <span className="vis-label">{visibilityLabel[v]}</span>
      )}
    </span>
  );
}

export function StateBadge({ state }: { state: SessionState }) {
  return <span className={`state state-${state}`}>{stateLabel[state]}</span>;
}

/**
 * Marks simulated data. Shown wherever simulated numbers appear, so they can
 * never be mistaken for measurements of a real display.
 */
export function SimulatedTag() {
  return <span className="sim-tag">Simulated</span>;
}

export function SimulatedBanner() {
  return (
    <div className="sim-banner" role="note">
      <strong>Simulated measurement.</strong> Every number here comes from DisplayLab’s built-in simulator, not from a
      real display or instrument.
    </div>
  );
}

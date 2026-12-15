// SPDX-License-Identifier: AGPL-3.0-only
import { useEffect, useRef, useState, type ReactNode } from "react";
import { exportURL } from "../api/client";
import type { Measurement, PlanStep, ReadingEvent, SessionDetail, StepResult } from "../api/types";
import { patchColor, patchTextDark } from "../lib/colorimetry";
import { dateTime, fixed, kelvin, luminance, percentLevel, reason, signed, stateLabel, transitionState } from "../lib/format";
import type { LiveState } from "../state";
import { LineChart } from "./charts/LineChart";
import { UVPlot, type UVPoint } from "./charts/UVPlot";
import { DeltaE, SimulatedBanner, SimulatedTag, StateBadge } from "./Status";

export interface Row {
  step: PlanStep;
  measurement: Measurement | undefined;
  result: StepResult | undefined;
}

/** Quantised signal of a measured pattern, as the backend analyses it. */
export function signalOf(m: Measurement): number {
  return m.pattern.code[0] / ((1 << m.pattern.bitDepth) - 1);
}

/** Pairs every grayscale step of the plan with its measurement and analysis. */
export function buildRows(d: SessionDetail): Row[] {
  const byIndex = new Map(d.measurements.map((m) => [m.stepIndex, m]));
  const results = new Map((d.report.reference?.steps ?? []).map((r) => [r.level, r]));
  return d.session.plan.steps
    .filter((s) => s.role === "step")
    .sort((a, b) => a.level - b.level)
    .map((step) => {
      const m = byIndex.get(step.index);
      return { step, measurement: m, result: m === undefined ? undefined : results.get(signalOf(m)) };
    });
}

type Command = "start" | "resume" | "pause" | "abort";

interface Props {
  detail: SessionDetail;
  live: LiveState | undefined;
  onAction: (id: string, action: Command) => Promise<void>;
}

export function SessionView({ detail, live, onAction }: Props) {
  const s = detail.session;
  const rows = buildRows(detail);
  const ref = detail.report.reference;
  const running = s.state === "running";
  const currentStep = running ? live?.step : null;
  const reading = running && live?.reading?.stepIndex === currentStep?.stepIndex ? live?.reading : null;
  const measured = detail.measurements.length;
  const total = s.plan.steps.length;
  const drift = s.plan.steps.find((p) => p.role === "drift_check");
  const driftMeasured = drift !== undefined && detail.measurements.some((m) => m.stepIndex === drift.index);

  useEffect(() => {
    document.title = `${s.name}${s.simulated ? " (simulated)" : ""} – DisplayLab`;
  }, [s.name, s.simulated]);

  const uvPoints: UVPoint[] = rows.flatMap((r) =>
    r.result?.xy != null && !r.result.lowSignal ? [{ key: String(r.step.index), label: `${percentLevel(r.step.level)} grey`, xy: r.result.xy }] : [],
  );
  const levels = rows.map((r) => r.step.level);
  const bal = (i: 0 | 1 | 2) => rows.map((r) => r.result?.rgbBalancePct?.[i] ?? null);

  return (
    <article className={`session ${s.simulated ? "is-simulated" : ""}`} aria-labelledby="session-title">
      {s.simulated && <SimulatedBanner />}
      <header className="session-head">
        <div className="session-title-row">
          <h1 id="session-title">{s.name}</h1>
          <StateBadge state={s.state} />
        </div>
        <p className="session-meta">
          Grayscale, {s.plan.points} steps above black at a {s.plan.windowPercent} % window, {s.plan.bitDepth}-bit. Created{" "}
          {dateTime(s.createdAt)}.
          {s.context.simulator !== undefined && (
            <>
              {" "}
              Simulator profile “{s.context.simulator.profile}”, seed {s.context.simulator.seed}.
            </>
          )}
        </p>
        {s.stateReason !== "" && !["started", "resumed", "completed"].includes(s.stateReason) && (
          <p className={`state-reason ${s.state === "paused" || s.state === "failed" ? "attention" : ""}`}>{reason(s.stateReason)}</p>
        )}
      </header>

      <section className="ramp-section" aria-labelledby="ramp-title">
        <h2 id="ramp-title" className="section-title">
          Grayscale steps {s.simulated && <SimulatedTag />}
        </h2>
        <Ramp rows={rows} currentIndex={currentStep?.stepIndex ?? null} />
        <p className="progress">
          {measured} of {total} patches measured
          {drift !== undefined && (
            <>
              {". "}
              {driftMeasured
                ? "Drift check done"
                : currentStep?.role === "drift_check"
                  ? "Measuring the drift check (white again)"
                  : "A drift check re-measures white at the end"}
            </>
          )}
          .
        </p>
      </section>

      <Controls key={s.id} id={s.id} state={s.state} onAction={onAction} />
      <p className="sr-only" aria-live="polite">
        {`${s.name}: ${stateLabel[s.state]}${s.stateReason !== "" && !["started", "resumed", "completed"].includes(s.stateReason) ? `. ${reason(s.stateReason)}` : ""}`}
      </p>

      <div className="live-grid">
        {running ? <LivePanel detail={detail} reading={reading ?? null} step={currentStep ?? null} /> : <ResultPanel detail={detail} />}
        <UVPlot points={uvPoints} live={reading?.xy ?? null} simulated={s.simulated} />
      </div>
      {running && ref !== null && <Summary detail={detail} />}
      {detail.report.notes.length > 0 && (
        <ul className="notes">
          {detail.report.notes.map((n) => (
            <li key={n}>{n}</li>
          ))}
        </ul>
      )}

      <div className="chart-grid">
        <LineChart
          title="RGB balance"
          description={`Red, green and blue share of each grey step relative to D65, in percent. 100 % is perfect.${s.simulated ? " Simulated data." : ""}`}
          levels={levels}
          series={[
            { name: "R", className: "ch-r", values: bal(0) },
            { name: "G", className: "ch-g", values: bal(1) },
            { name: "B", className: "ch-b", values: bal(2) },
          ]}
          reference={100}
          referenceLabel="D65"
          minHalfSpan={5}
          format={(v) => fixed(v, Math.abs(v - Math.round(v)) < 1e-9 ? 0 : 1)}
          unit=" %"
          simulated={s.simulated}
        />
        <LineChart
          title="Luminance against BT.1886"
          description={`Measured luminance error of each grey step against the BT.1886 target, in percent.${s.simulated ? " Simulated data." : ""}`}
          levels={levels}
          series={[{ name: "Error", className: "ch-lum", values: rows.map((r) => r.result?.luminanceErrorPct ?? null) }]}
          reference={0}
          referenceLabel="Target"
          minHalfSpan={5}
          format={(v) => signed(v, Math.abs(v - Math.round(v)) < 1e-9 ? 0 : 1)}
          unit=" %"
          simulated={s.simulated}
        />
      </div>

      <ResultsTable rows={rows} simulated={s.simulated} />

      <footer className="session-foot">
        <a className="button" href={exportURL(s.id)} download>
          Export JSON
        </a>
        <details className="history">
          <summary>History</summary>
          <ol>
            {detail.transitions.map((t) => (
              <li key={`${t.at}-${t.to}`}>
                {dateTime(t.at)}: {transitionState(t.from)} to {transitionState(t.to)} ({reason(t.reason)})
              </li>
            ))}
          </ol>
        </details>
      </footer>
    </article>
  );
}

function Stat({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="stat">
      <div className="stat-label">{label}</div>
      <div className="stat-value">{children}</div>
    </div>
  );
}

function Ramp({ rows, currentIndex }: { rows: Row[]; currentIndex: number | null }) {
  return (
    <ol className="ramp">
      {rows.map((r) => {
        const current = r.step.index === currentIndex;
        const state = current ? "current" : r.measurement !== undefined ? "done" : "pending";
        return (
          <li key={r.step.index} className={`patch ${state}`} aria-current={current ? "step" : undefined}>
            <span
              className={`swatch ${patchTextDark(r.step.level) ? "dark-text" : ""}`}
              style={{ backgroundColor: patchColor(r.step.level) }}
            >
              {Math.round(r.step.level * 100)}
            </span>
            <span className="patch-result">
              {r.result !== undefined ? (
                r.step.level === 0 ? (
                  <span className="patch-note">black</span>
                ) : (
                  <DeltaE value={r.result.deltaE2000} compact />
                )
              ) : current ? (
                <span className="patch-note">now</span>
              ) : (
                <span className="patch-note muted">–</span>
              )}
            </span>
          </li>
        );
      })}
    </ol>
  );
}

/** Key results of the Reference Engine analysis. */
function Summary({ detail, inPanel = false }: { detail: SessionDetail; inPanel?: boolean }) {
  const ref = detail.report.reference;
  const drift = detail.report.drift;
  if (ref === null) return null;
  return (
    <section className={inPanel ? "summary in-panel" : "summary"} aria-label={detail.session.simulated ? "Summary (simulated)" : "Summary"}>
      {!inPanel && detail.session.simulated && (
        <p className="summary-tag">
          <SimulatedTag />
        </p>
      )}
      <Stat label="Average ΔE2000">
        <DeltaE value={ref.summary.averageDeltaE2000} />
      </Stat>
      <Stat label="Worst ΔE2000">
        <DeltaE value={ref.summary.maxDeltaE2000} />
      </Stat>
      <Stat label="Average gamma">{fixed(ref.summary.averageGamma, 2)}</Stat>
      <Stat label="White">{luminance(ref.whiteY)} cd/m²</Stat>
      <Stat label="Black">{luminance(ref.blackY)} cd/m²</Stat>
      {drift !== null && (
        <>
          <Stat label="White drift, luminance">{signed(drift.deltaYPct, 2)} %</Stat>
          <Stat label="White drift, Δu′v′">{fixed(drift.deltaUVPrime, 4)}</Stat>
        </>
      )}
    </section>
  );
}

/** Left-hand panel when nothing is being measured. */
function ResultPanel({ detail }: { detail: SessionDetail }) {
  const s = detail.session;
  const ref = detail.report.reference;
  return (
    <section className="live idle" aria-label={ref !== null ? "Results" : "Status"}>
      <h2>
        {ref !== null ? "Results" : "Live reading"} {ref !== null && s.simulated && <SimulatedTag />}
      </h2>
      {ref !== null && <Summary detail={detail} inPanel />}
      <p className="live-empty">
        {s.state === "created"
          ? "Start the sweep to see readings as they arrive."
          : s.state === "paused"
            ? "Paused. Resume to continue where the sweep stopped; the interrupted step is measured again."
            : ref === null
              ? "No analysis: it needs both the black and the white step."
              : "The sweep has ended. These results are stored and will not change."}
      </p>
    </section>
  );
}

function LivePanel({ detail, reading, step }: { detail: SessionDetail; reading: ReadingEvent | null; step: { stepIndex: number; steps: number; role: string; level: number; attempt: number } | null }) {
  const s = detail.session;
  const position = step === null ? null : detail.session.plan.steps.findIndex((p) => p.index === step.stepIndex) + 1;
  return (
    <section className="live" aria-label="Live reading" aria-live="off">
      <h2>
        Live reading {(reading?.simulated ?? s.simulated) && <SimulatedTag />}
      </h2>
      {step !== null && (
        <p className="live-step">
          Step {position} of {step.steps}: {step.role === "drift_check" ? "white again (drift check)" : `${percentLevel(step.level)} grey`}
          {step.attempt > 0 ? `, attempt ${(step.attempt + 1).toString()}` : ""}
        </p>
      )}
      {reading === null ? (
        <p className="live-empty">Waiting for the instrument…</p>
      ) : (
        <>
          <p className="live-phase">{reading.phase === "final" ? "Final readings" : "Settling"}</p>
          <p className="live-y">
            <span className="num">{luminance(reading.xyz.Y)}</span> <span className="unit">cd/m²</span>
          </p>
          <dl className="live-values">
            <div>
              <dt>x y</dt>
              <dd className="num">{reading.xy === null ? "–" : `${fixed(reading.xy.X, 4)} ${fixed(reading.xy.Y, 4)}`}</dd>
            </div>
            <div>
              <dt>Δu′v′ from D65</dt>
              <dd className="num">{fixed(reading.deltaUVPrime, 4)}</dd>
            </div>
          </dl>
          <Balance values={reading.rgbBalancePct} />
        </>
      )}
    </section>
  );
}

/** Horizontal bars around 100 % for the live RGB balance. */
function Balance({ values }: { values: [number, number, number] | null }) {
  if (values === null) {
    return <p className="live-empty">Too dark for reliable colour.</p>;
  }
  const span = Math.max(5, ...values.map((v) => Math.abs(v - 100) * 1.1));
  const names = ["R", "G", "B"] as const;
  const classes = ["ch-r", "ch-g", "ch-b"] as const;
  return (
    <div className="balance" role="group" aria-label="RGB balance">
      {values.map((v, i) => {
        const d = (v - 100) / span; // -1 … 1
        return (
          <div key={names[i]} className={`balance-row ${classes[i] ?? ""}`}>
            <span className="balance-name">{names[i]}</span>
            <span className="balance-track">
              <span className="balance-zero" />
              <span
                className="balance-bar"
                style={{ left: `${(50 + Math.min(0, d) * 50).toString()}%`, width: `${(Math.abs(d) * 50).toString()}%` }}
              />
            </span>
            <span className="num">{fixed(v, 1)} %</span>
          </div>
        );
      })}
    </div>
  );
}

const primaryAction: Record<string, { action: Command; label: string } | undefined> = {
  created: { action: "start", label: "Start sweep" },
  running: { action: "pause", label: "Pause" },
  paused: { action: "resume", label: "Resume" },
};

function Controls({ id, state, onAction }: { id: string; state: string; onAction: Props["onAction"] }) {
  // Each button is busy on its own, so Stop stays usable while a Pause
  // request hangs on a bad connection.
  const [busy, setBusy] = useState<Partial<Record<"primary" | "stop", boolean>>>({});
  const [error, setError] = useState("");
  const [confirmStop, setConfirmStop] = useState(false);
  const timer = useRef<number | null>(null);

  useEffect(
    () => () => {
      if (timer.current !== null) window.clearTimeout(timer.current);
    },
    [],
  );

  async function run(which: "primary" | "stop", action: Command) {
    setBusy((b) => ({ ...b, [which]: true }));
    setError("");
    try {
      await onAction(id, action);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy((b) => ({ ...b, [which]: false }));
      if (which === "stop") setConfirmStop(false);
    }
  }

  function stop() {
    if (!confirmStop) {
      setConfirmStop(true);
      timer.current = window.setTimeout(() => setConfirmStop(false), 4000);
      return;
    }
    void run("stop", "abort");
  }

  const primary = primaryAction[state];
  if (primary === undefined) {
    return null;
  }
  return (
    <div className="controls" role="group" aria-label="Measurement controls">
      {/* One element whose label changes, so keyboard focus stays on it. */}
      <button type="button" className="primary" disabled={busy.primary === true} onClick={() => void run("primary", primary.action)}>
        {primary.label}
      </button>
      <button type="button" className={confirmStop ? "danger" : "quiet"} disabled={busy.stop === true} onClick={stop}>
        {confirmStop ? "Confirm stop" : "Stop sweep"}
      </button>
      {error !== "" && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
    </div>
  );
}

function ResultsTable({ rows, simulated }: { rows: Row[]; simulated: boolean }) {
  return (
    <div className="table-wrap">
      <table className="results">
        <caption>
          Results per step {simulated && <SimulatedTag />}
        </caption>
        <thead>
          <tr>
            <th scope="col">Signal</th>
            <th scope="col">Target cd/m²</th>
            <th scope="col">Measured cd/m²</th>
            <th scope="col">Luminance</th>
            <th scope="col">ΔE2000</th>
            <th scope="col">Δu′v′</th>
            <th scope="col">CCT</th>
            <th scope="col">Duv</th>
            <th scope="col">R G B</th>
            <th scope="col">Gamma</th>
            <th scope="col">Notes</th>
          </tr>
        </thead>
        <tbody>
          {rows.map(({ step, measurement: m, result: r }) => (
            <tr key={step.index} className={m === undefined ? "pending" : ""}>
              <th scope="row">{percentLevel(step.level)}</th>
              <td className="num">{luminance(r?.targetY)}</td>
              <td className="num">{luminance(r?.measuredY ?? m?.xyz.Y)}</td>
              <td className="num">{r?.luminanceErrorPct != null ? `${signed(r.luminanceErrorPct, 1)} %` : "–"}</td>
              <td>{r !== undefined ? <DeltaE value={r.deltaE2000} /> : "–"}</td>
              <td className="num">{fixed(r?.deltaUVPrime, 4)}</td>
              <td className="num">{r?.cct != null ? `${kelvin(r.cct)}${r.cctInRange ? "" : "*"}` : "–"}</td>
              <td className="num">{signed(r?.duv, 4)}</td>
              <td className="num">{r?.rgbBalancePct != null ? r.rgbBalancePct.map((v) => fixed(v, 1)).join(" ") : "–"}</td>
              <td className="num">{fixed(r?.pointGamma, 2)}</td>
              <td>
                {m === undefined
                  ? ""
                  : [m.flags.lowSignal && "too dark for colour", m.flags.unstable && "did not settle", m.flags.noisy && "noisy"]
                      .filter(Boolean)
                      .join(", ")}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      <p className="table-note">
        Analysis: CIE 1931 2° observer, D65 white, BT.709 primaries with the BT.1886 EOTF using the measured black and white. CCT
        marked * is outside the range of the Ohno (2013) method.
      </p>
    </div>
  );
}

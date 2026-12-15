// SPDX-License-Identifier: AGPL-3.0-only
import { useId, useState, type PointerEvent } from "react";
import { SimulatedTag } from "../Status";

export interface Series {
  name: string;
  /** CSS class that sets the series colour (stroke and fill). */
  className: string;
  values: (number | null)[];
}

export interface LineChartProps {
  title: string;
  description: string;
  /** Normalised signal levels (0–1), one per value. */
  levels: number[];
  series: Series[];
  /** Horizontal reference line (the target). */
  reference: number;
  referenceLabel: string;
  /** The y range always includes reference ± minHalfSpan. */
  minHalfSpan: number;
  format: (v: number) => string;
  unit: string;
  /** Marks the chart as showing simulated data. */
  simulated: boolean;
}

const W = 520;
const H = 230;
const M = { top: 14, right: 30, bottom: 28, left: 46 };
const PW = W - M.left - M.right;
const PH = H - M.top - M.bottom;

function niceStep(span: number, target: number): number {
  const raw = span / target;
  const mag = 10 ** Math.floor(Math.log10(raw));
  const n = raw / mag;
  const nice = n <= 1 ? 1 : n <= 2 ? 2 : n <= 2.5 ? 2.5 : n <= 5 ? 5 : 10;
  return nice * mag;
}

/**
 * A small line chart of a per-level quantity against its target, with a
 * crosshair tooltip. Two or more series get a legend and end labels.
 */
export function LineChart(props: LineChartProps) {
  const { levels, series, reference, minHalfSpan } = props;
  const [hover, setHover] = useState<number | null>(null);
  const titleId = useId();
  const descId = useId();

  let half = minHalfSpan;
  for (const s of series) {
    for (const v of s.values) {
      if (v !== null && Number.isFinite(v)) half = Math.max(half, Math.abs(v - reference) * 1.1);
    }
  }
  const step = niceStep(2 * half, 4);
  half = Math.ceil(half / step) * step;
  const y0 = reference - half;
  const y1 = reference + half;
  const x = (level: number) => M.left + level * PW;
  const y = (v: number) => M.top + ((y1 - v) / (y1 - y0)) * PH;

  const ticks: number[] = [];
  for (let t = y0; t <= y1 + step / 2; t += step) ticks.push(Number(t.toFixed(10)));
  const xTicks = [0, 0.25, 0.5, 0.75, 1];

  const paths = series.map((s) => {
    let d = "";
    let pen = false;
    s.values.forEach((v, i) => {
      const lv = levels[i];
      if (v === null || !Number.isFinite(v) || lv === undefined) {
        pen = false;
        return;
      }
      d += `${pen ? "L" : "M"}${x(lv).toFixed(1)},${y(v).toFixed(1)}`;
      pen = true;
    });
    return d;
  });

  const ends = series.map((s) => {
    for (let i = s.values.length - 1; i >= 0; i--) {
      const v = s.values[i];
      const lv = levels[i];
      if (v !== null && v !== undefined && Number.isFinite(v) && lv !== undefined) return { x: x(lv), y: y(v) };
    }
    return null;
  });
  // Spread end labels that would overlap.
  const labelY = ends.map((e) => e?.y ?? null);
  const order = labelY
    .map((v, i) => ({ v, i }))
    .filter((e): e is { v: number; i: number } => e.v !== null)
    .sort((a, b) => a.v - b.v);
  for (let k = 1; k < order.length; k++) {
    const prev = order[k - 1];
    const cur = order[k];
    if (prev !== undefined && cur !== undefined && cur.v - prev.v < 12) {
      cur.v = prev.v + 12;
      labelY[cur.i] = cur.v;
    }
  }

  const hasData = paths.some((d) => d !== "");

  function onMove(e: PointerEvent<SVGRectElement>) {
    const rect = e.currentTarget.getBoundingClientRect();
    const px = ((e.clientX - rect.left) / rect.width) * PW;
    let best = -1;
    let bestDist = Infinity;
    levels.forEach((lv, i) => {
      if (!series.some((s) => s.values[i] !== null)) return;
      const dist = Math.abs(lv * PW - px);
      if (dist < bestDist) {
        bestDist = dist;
        best = i;
      }
    });
    setHover(best >= 0 ? best : null);
  }

  const hoverLevel = hover !== null ? levels[hover] : undefined;

  return (
    <figure className="chart">
      <figcaption>
        <span className="chart-title">
          <span id={titleId}>{props.title}</span>
          {props.simulated && <SimulatedTag />}
        </span>
        {series.length > 1 && (
          <span className="legend" aria-hidden="true">
            {series.map((s) => (
              <span key={s.name} className={`legend-item ${s.className}`}>
                <svg width="14" height="4" viewBox="0 0 14 4">
                  <line x1="0" y1="2" x2="14" y2="2" />
                </svg>
                {s.name}
              </span>
            ))}
          </span>
        )}
      </figcaption>
      <div className="chart-body">
        <svg viewBox={`0 0 ${W} ${H}`} role="img" aria-labelledby={titleId} aria-describedby={descId}>
          <desc id={descId}>{props.description}</desc>
          <g className="grid">
            {ticks.map((t) => (
              <g key={t}>
                <line x1={M.left} x2={W - M.right} y1={y(t)} y2={y(t)} />
                <text x={M.left - 8} y={y(t)} dy="0.32em" textAnchor="end">
                  {props.format(t)}
                </text>
              </g>
            ))}
            {xTicks.map((t) => (
              <text key={t} x={x(t)} y={H - 10} textAnchor="middle">
                {Math.round(t * 100)} %
              </text>
            ))}
          </g>
          <line className="reference" x1={M.left} x2={W - M.right} y1={y(reference)} y2={y(reference)} />
          <text className="reference-label" x={M.left + 4} y={y(reference) - 5}>
            {props.referenceLabel}
          </text>
          {series.map((s, i) => {
            const end = ends[i];
            const ly = labelY[i];
            return (
            <g key={s.name} className={`series ${s.className}`}>
              <path d={paths[i]} />
              {s.values.map((v, j) => {
                const lv = levels[j];
                return v !== null && Number.isFinite(v) && lv !== undefined ? (
                  <circle key={j} cx={x(lv)} cy={y(v)} r={hover === j ? 4.5 : 2.5} />
                ) : null;
              })}
              {series.length > 1 && end != null && ly != null && (
                <text className="end-label" x={end.x + 8} y={ly} dy="0.32em">
                  {s.name}
                </text>
              )}
            </g>
            );
          })}
          {hoverLevel !== undefined && (
            <line className="crosshair" x1={x(hoverLevel)} x2={x(hoverLevel)} y1={M.top} y2={M.top + PH} />
          )}
          {!hasData && (
            <text className="empty" x={M.left + PW / 2} y={M.top + PH / 4} textAnchor="middle">
              No measurements yet
            </text>
          )}
          <rect
            className="hit"
            x={M.left}
            y={M.top}
            width={PW}
            height={PH}
            onPointerMove={onMove}
            onPointerDown={onMove}
            onPointerLeave={() => setHover(null)}
          />
        </svg>
        {hover !== null && hoverLevel !== undefined && (
          <div className={`tooltip ${hoverLevel > 0.6 ? "left" : ""}`} style={{ left: `${((M.left + hoverLevel * PW) / W) * 100}%` }}>
            <div className="tooltip-head">{Math.round(hoverLevel * 1000) / 10} % signal</div>
            {series.map((s) => {
              const v = s.values[hover];
              return (
                <div key={s.name} className={`tooltip-row ${s.className}`}>
                  {series.length > 1 && <span className="key" />}
                  <span>{s.name}</span>
                  <span className="num">
                    {v === null || v === undefined ? "–" : props.format(v)}
                    {v === null || v === undefined ? "" : props.unit}
                  </span>
                </div>
              );
            })}
          </div>
        )}
      </div>
    </figure>
  );
}

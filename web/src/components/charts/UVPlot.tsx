// SPDX-License-Identifier: AGPL-3.0-only
import { useId, useState, type PointerEvent } from "react";
import type { XY } from "../../api/types";
import { d65, planckianUVPrime, xyToUVPrime } from "../../lib/colorimetry";
import { fixed } from "../../lib/format";
import { SimulatedTag } from "../Status";

export interface UVPoint {
  key: string;
  label: string;
  xy: XY;
}

const S = 300;
const pad = 28;
const rings = [0.002, 0.005, 0.01, 0.02];

/**
 * Chromaticity of each measured step around the D65 target in the CIE 1976
 * u′v′ diagram, where equal distances are roughly equally visible.
 */
export function UVPlot({ points, live, simulated }: { points: UVPoint[]; live: XY | null; simulated: boolean }) {
  const [hover, setHover] = useState<number | null>(null);
  const titleId = useId();
  const descId = useId();
  const clipId = `uvclip${useId().replace(/[^A-Za-z0-9_-]/g, "")}`;
  const uv = points.map((p) => xyToUVPrime(p.xy));
  const liveUV = live === null ? null : xyToUVPrime(live);

  let r = 0.006;
  for (const p of liveUV === null ? uv : [...uv, liveUV]) {
    r = Math.max(r, Math.abs(p.u - d65.u) * 1.15, Math.abs(p.v - d65.v) * 1.15);
  }
  r = Math.min(r, 0.06);
  const scale = (S - 2 * pad) / (2 * r);
  const px = (u: number) => S / 2 + (u - d65.u) * scale;
  const py = (v: number) => S / 2 - (v - d65.v) * scale;

  let locus = "";
  // Label the locus where it leaves the plot at the bottom (warm end).
  let label: { x: number; y: number } | null = null;
  for (let t = 2500; t <= 25000; t += t < 8000 ? 100 : 500) {
    const p = planckianUVPrime(t);
    const x = px(p.u);
    const y = py(p.v);
    locus += `${locus === "" ? "M" : "L"}${x.toFixed(1)},${y.toFixed(1)}`;
    if (label === null && x >= 0 && x <= S && y >= 0 && y <= S - 6) {
      label = { x, y };
    }
  }

  function onMove(e: PointerEvent<SVGRectElement>) {
    const rect = e.currentTarget.getBoundingClientRect();
    const mx = ((e.clientX - rect.left) / rect.width) * S;
    const my = ((e.clientY - rect.top) / rect.height) * S;
    let best: number | null = null;
    let bestDist = 18;
    uv.forEach((p, i) => {
      const d = Math.hypot(px(p.u) - mx, py(p.v) - my);
      if (d < bestDist) {
        bestDist = d;
        best = i;
      }
    });
    setHover(best);
  }

  const hp = hover !== null ? points[hover] : undefined;
  const huv = hover !== null ? uv[hover] : undefined;

  return (
    <figure className="chart uv-chart">
      <figcaption>
        <span className="chart-title">
          <span id={titleId}>White point</span>
          {simulated && <SimulatedTag />}
        </span>
        <span className="chart-note">CIE 1976 u′v′, centred on D65</span>
      </figcaption>
      <div className="chart-body">
        <svg viewBox={`0 0 ${S} ${S}`} role="img" aria-labelledby={titleId} aria-describedby={descId}>
          <desc id={descId}>
            {`Chromaticity of ${points.length.toString()} measured steps relative to the D65 target. Rings mark distances of ${rings
              .filter((d) => d < r)
              .join(", ")} in u′v′.${simulated ? " Simulated data." : ""}`}
          </desc>
          <defs>
            <clipPath id={clipId}>
              <rect x="0" y="0" width={S} height={S} />
            </clipPath>
          </defs>
          <g clipPath={`url(#${clipId})`}>
            {rings
              .filter((d) => d < r * 1.3)
              .map((d) => (
                <g key={d} className="ring">
                  <circle cx={S / 2} cy={S / 2} r={d * scale} />
                  <text x={S / 2 + d * scale * 0.7071 + 3} y={S / 2 - d * scale * 0.7071 - 3}>
                    {d}
                  </text>
                </g>
              ))}
            <path className="locus" d={locus} />
            <line className="axis" x1={S / 2} x2={S / 2} y1={0} y2={S} />
            <line className="axis" x1={0} x2={S} y1={S / 2} y2={S / 2} />
            <circle className="target" cx={S / 2} cy={S / 2} r={3.5} />
            {uv.map((p, i) => (
              <circle key={points[i]?.key ?? i} className={`point ${hover === i ? "hover" : ""}`} cx={px(p.u)} cy={py(p.v)} r={hover === i ? 5.5 : 4} />
            ))}
            {liveUV !== null && (
              <g className="live-mark">
                <circle cx={px(liveUV.u)} cy={py(liveUV.v)} r={8} />
                <line x1={px(liveUV.u) - 13} x2={px(liveUV.u) - 5} y1={py(liveUV.v)} y2={py(liveUV.v)} />
                <line x1={px(liveUV.u) + 5} x2={px(liveUV.u) + 13} y1={py(liveUV.v)} y2={py(liveUV.v)} />
                <line x1={px(liveUV.u)} x2={px(liveUV.u)} y1={py(liveUV.v) - 13} y2={py(liveUV.v) - 5} />
                <line x1={px(liveUV.u)} x2={px(liveUV.u)} y1={py(liveUV.v) + 5} y2={py(liveUV.v) + 13} />
              </g>
            )}
          </g>
          <text className="axis-label" x={S - 6} y={S / 2 - 6} textAnchor="end">
            u′
          </text>
          <text className="axis-label" x={S / 2 + 6} y={12}>
            v′
          </text>
          {label !== null && (
            <text className="axis-label locus-label" x={label.x > S / 2 ? label.x - 8 : label.x + 8} y={Math.min(label.y, S - 8)} textAnchor={label.x > S / 2 ? "end" : "start"}>
              Planckian locus
            </text>
          )}
          <rect className="hit" x={0} y={0} width={S} height={S} onPointerMove={onMove} onPointerDown={onMove} onPointerLeave={() => setHover(null)} />
        </svg>
        {hp !== undefined && huv !== undefined && (
          <div
            className={`tooltip ${px(huv.u) > S * 0.6 ? "left" : ""}`}
            style={{ left: `${(px(huv.u) / S) * 100}%`, top: `${(py(huv.v) / S) * 100}%` }}
          >
            <div className="tooltip-head">{hp.label}</div>
            <div className="tooltip-row">
              <span>u′ v′</span>
              <span className="num">
                {fixed(huv.u, 4)} {fixed(huv.v, 4)}
              </span>
            </div>
            <div className="tooltip-row">
              <span>Δu′v′</span>
              <span className="num">{fixed(Math.hypot(huv.u - d65.u, huv.v - d65.v), 4)}</span>
            </div>
          </div>
        )}
      </div>
    </figure>
  );
}

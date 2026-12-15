// SPDX-License-Identifier: AGPL-3.0-only
// Display helpers. All measurement analysis is done by the backend's
// Reference Engine; the only values computed here are the u′v′ coordinates
// in the white-point chart and its tooltip, from xy the backend reported.
import type { XY } from "../api/types";

export interface UV {
  u: number;
  v: number;
}

/** CIE 1976 u′v′ of a CIE 1931 xy chromaticity. */
export function xyToUVPrime(c: XY): UV {
  const d = -2 * c.X + 12 * c.Y + 3;
  return { u: (4 * c.X) / d, v: (9 * c.Y) / d };
}

/** D65 as used by the Reference Engine (x 0.3127, y 0.3290). */
export const d65: UV = xyToUVPrime({ X: 0.3127, Y: 0.329 });

/**
 * Planckian locus in u′v′ (Krystek 1985 rational approximation of CIE 1960
 * uv, v′ = 1.5 v). Used only to draw an orientation line in the chart.
 */
export function planckianUVPrime(kelvin: number): UV {
  const t = kelvin;
  const u = (0.860117757 + 1.54118254e-4 * t + 1.28641212e-7 * t * t) / (1 + 8.42420235e-4 * t + 7.08145163e-7 * t * t);
  const v = (0.317398726 + 4.22806245e-5 * t + 4.20481691e-8 * t * t) / (1 - 2.89741816e-5 * t + 1.61456053e-7 * t * t);
  return { u, v: 1.5 * v };
}

/**
 * CSS colour that approximates a grey video level on an sRGB screen, for
 * the patch strip. It identifies the patch; it is not a colour reference.
 */
export function patchColor(level: number): string {
  const c = Math.round(Math.min(1, Math.max(0, level)) * 255);
  return `rgb(${c} ${c} ${c})`;
}

/** Whether text on a patch of this level should be dark. */
export function patchTextDark(level: number): boolean {
  return level >= 0.55;
}

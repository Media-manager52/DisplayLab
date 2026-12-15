// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";
import { d65, planckianUVPrime, xyToUVPrime } from "./colorimetry";
import { fixed, kelvin, luminance, percentLevel, reason, signed, visibility } from "./format";

describe("format", () => {
  it("formats missing values as a dash and never shows -0", () => {
    expect(fixed(null, 2)).toBe("–");
    expect(fixed(Number.NaN, 2)).toBe("–");
    expect(fixed(Number.POSITIVE_INFINITY, 2)).toBe("–");
    expect(fixed(-0.0001, 2)).toBe("0.00");
    expect(fixed(-0.5, 1)).toBe("-0.5");
  });

  it("signs values with a true minus sign", () => {
    expect(signed(1.234, 1)).toBe("+1.2");
    expect(signed(-1.234, 1)).toBe("−1.2");
    expect(signed(0, 1)).toBe("0.0");
  });

  it("scales luminance precision with magnitude", () => {
    expect(luminance(0.01234)).toBe("0.0123");
    expect(luminance(5.6789)).toBe("5.679");
    expect(luminance(56.789)).toBe("56.79");
    expect(luminance(150.04)).toBe("150.0");
  });

  it("formats levels and temperatures", () => {
    expect(percentLevel(0.05)).toBe("5 %");
    expect(percentLevel(1)).toBe("100 %");
    expect(percentLevel(0.333)).toBe("33.3 %");
    expect(kelvin(6503.6)).toBe("6504 K");
  });

  it("classifies ΔE2000 visibility at 1 and 3", () => {
    expect(visibility(0.99)).toBe("invisible");
    expect(visibility(1)).toBe("slight");
    expect(visibility(2.99)).toBe("slight");
    expect(visibility(3)).toBe("visible");
  });

  it("explains known reasons and passes unknown ones through", () => {
    expect(reason("generator_no_ack")).toMatch(/pattern generator/);
    expect(reason("something new")).toBe("something new");
  });
});

describe("colorimetry display helpers", () => {
  it("places D65 at its u′v′ coordinates", () => {
    expect(d65.u).toBeCloseTo(0.19783, 5);
    expect(d65.v).toBeCloseTo(0.46832, 5);
    expect(xyToUVPrime({ X: 0.3127, Y: 0.329 })).toEqual(d65);
  });

  it("draws the Planckian locus near D65 at about 6500 K", () => {
    const p = planckianUVPrime(6504);
    // D65 lies slightly above the locus (Duv ≈ +0.0032).
    expect(Math.hypot(p.u - d65.u, p.v - d65.v)).toBeGreaterThan(0.002);
    expect(Math.hypot(p.u - d65.u, p.v - d65.v)).toBeLessThan(0.005);
  });
});

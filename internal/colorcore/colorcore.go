// SPDX-License-Identifier: AGPL-3.0-only

// Package colorcore holds the colour science shared by DisplayLab's analysis
// engines: chromaticity, CIE L*a*b*, colour differences, correlated colour
// temperature, transfer functions and ICtCp.
//
// Every function is pure and deterministic. Results are checked against
// golden data generated with a pinned colour-science release
// (tools/golden/generate.py); see docs/testing.md for tolerances.
package colorcore

import "math"

// XYZ is a CIE tristimulus value. DisplayLab stores absolute values in cd/m²
// (Y is luminance) unless a function documents a normalised domain.
type XYZ struct{ X, Y, Z float64 }

// XY is a CIE 1931 chromaticity coordinate.
type XY struct{ X, Y float64 }

// UV is a chromaticity coordinate in a CIE uniform chromaticity scale. The
// diagram (1960 uv or 1976 u′v′) is documented by the function producing it.
type UV struct{ U, V float64 }

// Lab is a CIE 1976 L*a*b* colour.
type Lab struct{ L, A, B float64 }

// D65 is the CIE 1931 2° chromaticity of illuminant D65 as specified by
// ITU-R BT.709 and BT.2020 (four significant digits).
var D65 = XY{X: 0.3127, Y: 0.3290}

// Finite reports whether all components are finite numbers.
func (c XYZ) Finite() bool {
	return finite(c.X) && finite(c.Y) && finite(c.Z)
}

// Scale returns c multiplied by k.
func (c XYZ) Scale(k float64) XYZ { return XYZ{c.X * k, c.Y * k, c.Z * k} }

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// XYZToXY returns the chromaticity of c. It reports false when the
// chromaticity is undefined (non-finite input or X+Y+Z ≤ 0, for example at
// absolute black).
func XYZToXY(c XYZ) (XY, bool) {
	if !c.Finite() {
		return XY{}, false
	}
	s := c.X + c.Y + c.Z
	if !(s > 0) {
		return XY{}, false
	}
	return XY{c.X / s, c.Y / s}, true
}

// XYYToXYZ converts chromaticity and luminance to tristimulus values. It
// reports false when xy.Y is not positive.
func XYYToXYZ(xy XY, luminance float64) (XYZ, bool) {
	if !(xy.Y > 0) || !finite(xy.X) || !finite(xy.Y) || !finite(luminance) {
		return XYZ{}, false
	}
	return XYZ{
		X: xy.X * luminance / xy.Y,
		Y: luminance,
		Z: (1 - xy.X - xy.Y) * luminance / xy.Y,
	}, true
}

// XYToUVPrime returns CIE 1976 UCS u′v′ coordinates.
func XYToUVPrime(xy XY) UV {
	d := -2*xy.X + 12*xy.Y + 3
	return UV{4 * xy.X / d, 9 * xy.Y / d}
}

// XYToUV1960 returns CIE 1960 UCS uv coordinates, the diagram used for
// correlated colour temperature and Duv.
func XYToUV1960(xy XY) UV {
	d := -2*xy.X + 12*xy.Y + 3
	return UV{4 * xy.X / d, 6 * xy.Y / d}
}

// DeltaUV returns the Euclidean distance between two coordinates in the same
// uniform chromaticity diagram (Δu′v′ for 1976 coordinates).
func DeltaUV(a, b UV) float64 { return math.Hypot(a.U-b.U, a.V-b.V) }

// spow is the sign-preserving power used by colour-science.
func spow(a, p float64) float64 {
	if a < 0 {
		return -math.Pow(-a, p)
	}
	return math.Pow(a, p)
}

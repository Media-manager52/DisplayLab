// SPDX-License-Identifier: AGPL-3.0-only

package colorcore

import (
	"math"
	"testing"
)

// FuzzCCT checks that the CCT search never panics or returns nonsense for
// any chromaticity a broken instrument could report.
func FuzzCCT(f *testing.F) {
	f.Add(0.1978, 0.4683)
	f.Add(0.0, 0.0)
	f.Add(1.0, -1.0)
	f.Add(math.Inf(1), 0.5)
	f.Add(math.NaN(), 0.5)
	f.Fuzz(func(t *testing.T, u, v float64) {
		r := CCTOhno2013(UV{U: u, V: v})
		if r.InRange && (!(r.CCT > 0) || math.IsInf(r.CCT, 0) || math.IsNaN(r.Duv)) {
			t.Fatalf("in range but invalid: %+v for (%v, %v)", r, u, v)
		}
	})
}

// FuzzLabAndDeltaE checks the colour-difference maths for panics and NaN on
// finite, physically possible input.
func FuzzLabAndDeltaE(f *testing.F) {
	f.Add(95.047, 100.0, 108.883, 20.0, 21.0, 22.0)
	f.Add(0.0, 0.0, 0.0, 0.0, 0.0, 0.0)
	f.Fuzz(func(t *testing.T, x1, y1, z1, x2, y2, z2 float64) {
		for _, v := range []float64{x1, y1, z1, x2, y2, z2} {
			if !(v >= 0 && v <= 1e4) {
				return
			}
		}
		white := XYZ{X: 95.047, Y: 100, Z: 108.883}
		a, b := XYZToLab(XYZ{X: x1, Y: y1, Z: z1}, white), XYZToLab(XYZ{X: x2, Y: y2, Z: z2}, white)
		de := DeltaE2000(a, b)
		if math.IsNaN(de) || de < 0 {
			t.Fatalf("ΔE2000 %v for %+v %+v", de, a, b)
		}
		if same := DeltaE2000(a, a); same > 1e-9 {
			t.Fatalf("ΔE2000 of identical colours %v", same)
		}
	})
}

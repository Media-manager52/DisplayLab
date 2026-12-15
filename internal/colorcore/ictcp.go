// SPDX-License-Identifier: AGPL-3.0-only

package colorcore

import "math"

// ICtCp is a colour in the ITU-R BT.2100 ICtCp representation (PQ).
type ICtCp struct{ I, Ct, Cp float64 }

var (
	ictcpRGBToLMS = Mat3{
		{1688.0 / 4096, 2146.0 / 4096, 262.0 / 4096},
		{683.0 / 4096, 2951.0 / 4096, 462.0 / 4096},
		{99.0 / 4096, 309.0 / 4096, 3688.0 / 4096},
	}
	ictcpLMSPToICtCp = Mat3{
		{2048.0 / 4096, 2048.0 / 4096, 0},
		{6610.0 / 4096, -13613.0 / 4096, 7003.0 / 4096},
		{17933.0 / 4096, -17390.0 / 4096, -543.0 / 4096},
	}
)

// BT2020ToICtCp converts absolute linear BT.2020 RGB (cd/m²) to ICtCp using
// the PQ non-linearity.
func BT2020ToICtCp(rgb Vec3) ICtCp {
	lms := ictcpRGBToLMS.MulVec(rgb)
	p := Vec3{PQInverseEOTF(lms[0]), PQInverseEOTF(lms[1]), PQInverseEOTF(lms[2])}
	v := ictcpLMSPToICtCp.MulVec(p)
	return ICtCp{I: v[0], Ct: v[1], Cp: v[2]}
}

// XYZToICtCp converts absolute XYZ (cd/m², D65 white) to ICtCp.
func XYZToICtCp(c XYZ) ICtCp {
	return BT2020ToICtCp(XYZToBT2020.MulVec(Vec3{c.X, c.Y, c.Z}))
}

// DeltaEITP returns the ITU-R BT.2124 colour difference ΔE ITP.
func DeltaEITP(a, b ICtCp) float64 {
	di := a.I - b.I
	dt := 0.5 * (a.Ct - b.Ct)
	dp := a.Cp - b.Cp
	return 720 * math.Sqrt(di*di+dt*dt+dp*dp)
}

// SPDX-License-Identifier: AGPL-3.0-only

package colorcore

import "math"

const bt1886Gamma = 2.40

// BT1886 is the ITU-R BT.1886 reference EOTF for a display with white
// luminance LW and black luminance LB (cd/m²).
type BT1886 struct{ LB, LW float64 }

func (e BT1886) ab() (a, b float64) {
	gd := 1 / bt1886Gamma
	n := math.Pow(e.LW, gd) - math.Pow(e.LB, gd)
	a = math.Pow(n, bt1886Gamma)
	b = math.Pow(e.LB, gd) / n
	return a, b
}

// Luminance returns the target luminance for normalised signal V ∈ [0, 1].
func (e BT1886) Luminance(v float64) float64 {
	a, b := e.ab()
	return a * math.Pow(math.Max(v+b, 0), bt1886Gamma)
}

// Signal returns the normalised signal that produces luminance l.
func (e BT1886) Signal(l float64) float64 {
	a, b := e.ab()
	return math.Pow(math.Max(l, 0)/a, 1/bt1886Gamma) - b
}

// SMPTE ST 2084 (PQ) constants.
const (
	pqM1 = 2610.0 / 16384
	pqM2 = 2523.0 / 4096 * 128
	pqC1 = 3424.0 / 4096
	pqC2 = 2413.0 / 4096 * 32
	pqC3 = 2392.0 / 4096 * 32

	// PQPeak is the luminance (cd/m²) encoded by a PQ signal of 1.
	PQPeak = 10000.0
)

// PQEOTF returns the absolute luminance (cd/m²) of a PQ signal N ∈ [0, 1].
func PQEOTF(n float64) float64 {
	vp := spow(n, 1/pqM2)
	num := vp - pqC1
	if num < 0 {
		num = 0
	}
	return PQPeak * spow(num/(pqC2-pqC3*vp), 1/pqM1)
}

// PQInverseEOTF returns the PQ signal for an absolute luminance (cd/m²).
func PQInverseEOTF(c float64) float64 {
	yp := spow(c/PQPeak, pqM1)
	return spow((pqC1+pqC2*yp)/(pqC3*yp+1), pqM2)
}

// SPDX-License-Identifier: AGPL-3.0-only

package colorcore

import (
	"errors"
	"math"
)

// Vec3 is a three-component vector.
type Vec3 [3]float64

// Mat3 is a row-major 3×3 matrix.
type Mat3 [3][3]float64

// MulVec returns m·v.
func (m Mat3) MulVec(v Vec3) Vec3 {
	return Vec3{
		m[0][0]*v[0] + m[0][1]*v[1] + m[0][2]*v[2],
		m[1][0]*v[0] + m[1][1]*v[1] + m[1][2]*v[2],
		m[2][0]*v[0] + m[2][1]*v[1] + m[2][2]*v[2],
	}
}

// Mul returns m·n.
func (m Mat3) Mul(n Mat3) Mat3 {
	var r Mat3
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			r[i][j] = m[i][0]*n[0][j] + m[i][1]*n[1][j] + m[i][2]*n[2][j]
		}
	}
	return r
}

// ErrSingular is returned when a matrix cannot be inverted.
var ErrSingular = errors.New("colorcore: singular matrix")

// Inverse returns m⁻¹.
func (m Mat3) Inverse() (Mat3, error) {
	c00 := m[1][1]*m[2][2] - m[1][2]*m[2][1]
	c01 := m[1][2]*m[2][0] - m[1][0]*m[2][2]
	c02 := m[1][0]*m[2][1] - m[1][1]*m[2][0]
	det := m[0][0]*c00 + m[0][1]*c01 + m[0][2]*c02
	if det == 0 || !finite(det) {
		return Mat3{}, ErrSingular
	}
	inv := 1 / det
	return Mat3{
		{c00 * inv, (m[0][2]*m[2][1] - m[0][1]*m[2][2]) * inv, (m[0][1]*m[1][2] - m[0][2]*m[1][1]) * inv},
		{c01 * inv, (m[0][0]*m[2][2] - m[0][2]*m[2][0]) * inv, (m[0][2]*m[1][0] - m[0][0]*m[1][2]) * inv},
		{c02 * inv, (m[0][1]*m[2][0] - m[0][0]*m[2][1]) * inv, (m[0][0]*m[1][1] - m[0][1]*m[1][0]) * inv},
	}, nil
}

// ConditionNumber returns the 1-norm condition number ‖m‖₁·‖m⁻¹‖₁.
func (m Mat3) ConditionNumber() (float64, error) {
	inv, err := m.Inverse()
	if err != nil {
		return math.Inf(1), err
	}
	return norm1(m) * norm1(inv), nil
}

func norm1(m Mat3) float64 {
	var best float64
	for j := 0; j < 3; j++ {
		s := math.Abs(m[0][j]) + math.Abs(m[1][j]) + math.Abs(m[2][j])
		best = math.Max(best, s)
	}
	return best
}

// Primaries are the red, green and blue chromaticities of an RGB space.
type Primaries struct{ R, G, B XY }

// Standard primaries.
var (
	PrimariesBT709  = Primaries{XY{0.64, 0.33}, XY{0.30, 0.60}, XY{0.15, 0.06}}
	PrimariesBT2020 = Primaries{XY{0.708, 0.292}, XY{0.170, 0.797}, XY{0.131, 0.046}}
)

// NormalizedPrimaryMatrix returns the matrix converting linear RGB to XYZ,
// normalised so that RGB (1, 1, 1) maps to the white point with Y = 1
// (SMPTE RP 177).
func NormalizedPrimaryMatrix(p Primaries, white XY) (Mat3, error) {
	col := func(c XY) Vec3 { return Vec3{c.X, c.Y, 1 - c.X - c.Y} }
	r, g, b := col(p.R), col(p.G), col(p.B)
	pm := Mat3{
		{r[0], g[0], b[0]},
		{r[1], g[1], b[1]},
		{r[2], g[2], b[2]},
	}
	inv, err := pm.Inverse()
	if err != nil {
		return Mat3{}, err
	}
	w, ok := XYYToXYZ(white, 1)
	if !ok {
		return Mat3{}, errors.New("colorcore: invalid white point")
	}
	s := inv.MulVec(Vec3{w.X, w.Y, w.Z})
	return pm.Mul(Mat3{{s[0], 0, 0}, {0, s[1], 0}, {0, 0, s[2]}}), nil
}

// mustNPM is used for constant matrices whose inputs are known to be valid.
func mustNPM(p Primaries, white XY) Mat3 {
	m, err := NormalizedPrimaryMatrix(p, white)
	if err != nil {
		panic(err)
	}
	return m
}

func mustInverse(m Mat3) Mat3 {
	inv, err := m.Inverse()
	if err != nil {
		panic(err)
	}
	return inv
}

// Matrices between XYZ and linear RGB for the standard spaces (D65).
var (
	BT709ToXYZ  = mustNPM(PrimariesBT709, D65)
	XYZToBT709  = mustInverse(BT709ToXYZ)
	BT2020ToXYZ = mustNPM(PrimariesBT2020, D65)
	XYZToBT2020 = mustInverse(BT2020ToXYZ)
)

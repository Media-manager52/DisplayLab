// SPDX-License-Identifier: AGPL-3.0-only

package measurement

import (
	"math"
	"time"

	"github.com/Media-manager52/DisplayLab/internal/colorcore"
	"github.com/Media-manager52/DisplayLab/internal/model"
)

// sample is a reading positioned in time (seconds from the window start).
type sample struct {
	t   float64
	xyz colorcore.XYZ
}

// windowStats describes a window of readings.
type windowStats struct {
	MeanY      float64
	DriftAbsY  float64 // fitted change of Y across the window, cd/m²
	SpreadAbsY float64 // sample standard deviation of Y, cd/m²
	DriftRel   float64
	SpreadRel  float64
	DriftUV    float64 // fitted change of u′v′ across the window
	SpreadUV   float64 // RMS distance from the mean u′v′
	UVDefined  bool
}

func midpoint(start, end time.Time) time.Time { return start.Add(end.Sub(start) / 2) }

// analyseWindow computes drift (least-squares slope × window duration) and
// spread for luminance and, where defined, u′v′ chromaticity.
func analyseWindow(w []sample) windowStats {
	var st windowStats
	n := float64(len(w))
	if len(w) < 2 {
		return st
	}
	ys := make([]float64, len(w))
	ts := make([]float64, len(w))
	for i, s := range w {
		ys[i], ts[i] = s.xyz.Y, s.t
	}
	span := ts[len(ts)-1] - ts[0]
	st.MeanY = mean(ys)
	st.SpreadAbsY = stddev(ys)
	st.DriftAbsY = math.Abs(slope(ts, ys)) * span
	if st.MeanY > 0 {
		st.DriftRel = st.DriftAbsY / st.MeanY
		st.SpreadRel = st.SpreadAbsY / st.MeanY
	} else {
		st.DriftRel, st.SpreadRel = math.Inf(1), math.Inf(1)
	}
	us := make([]float64, 0, len(w))
	vs := make([]float64, 0, len(w))
	uvTimes := make([]float64, 0, len(w))
	for _, s := range w {
		xy, ok := colorcore.XYZToXY(s.xyz)
		if !ok {
			return st
		}
		uv := colorcore.XYToUVPrime(xy)
		us, vs, uvTimes = append(us, uv.U), append(vs, uv.V), append(uvTimes, s.t)
	}
	st.UVDefined = true
	st.DriftUV = math.Hypot(slope(uvTimes, us), slope(uvTimes, vs)) * span
	mu, mv := mean(us), mean(vs)
	var ss float64
	for i := range us {
		ss += (us[i]-mu)*(us[i]-mu) + (vs[i]-mv)*(vs[i]-mv)
	}
	st.SpreadUV = math.Sqrt(ss / (n - 1))
	return st
}

// stable decides whether a window meets the limits. Luminance limits are
// relative with an absolute floor (the instrument's noise floor), so dim
// patches are not held to an impossible relative standard. Chromaticity is
// judged only at or above LowSignalY, with its limit widened by the same
// floor relative to luminance (u′v′ noise grows as luminance falls).
func stable(st windowStats, p model.Stabilization) bool {
	driftLimit := math.Max(p.MaxDriftRel*st.MeanY, p.MaxDriftAbsY)
	spreadLimit := math.Max(p.MaxSpreadRel*st.MeanY, p.MaxSpreadAbsY)
	if st.DriftAbsY > driftLimit || st.SpreadAbsY > spreadLimit {
		return false
	}
	if st.MeanY < p.LowSignalY {
		return true
	}
	if !st.UVDefined {
		return false
	}
	return st.DriftUV <= math.Max(p.MaxDriftUV, p.MaxDriftAbsY/st.MeanY) &&
		st.SpreadUV <= math.Max(p.MaxSpreadUV, p.MaxSpreadAbsY/st.MeanY)
}

// noisy applies the spread part of the same limits to final readings.
func noisy(st windowStats, p model.Stabilization) bool {
	if st.SpreadAbsY > math.Max(p.MaxSpreadRel*st.MeanY, p.MaxSpreadAbsY) {
		return true
	}
	return st.MeanY >= p.LowSignalY && st.UVDefined && st.SpreadUV > math.Max(p.MaxSpreadUV, p.MaxSpreadAbsY/st.MeanY)
}

func mean(v []float64) float64 {
	var s float64
	for _, x := range v {
		s += x
	}
	return s / float64(len(v))
}

// stddev is the sample standard deviation (n − 1).
func stddev(v []float64) float64 {
	if len(v) < 2 {
		return 0
	}
	m := mean(v)
	var s float64
	for _, x := range v {
		s += (x - m) * (x - m)
	}
	return math.Sqrt(s / float64(len(v)-1))
}

// slope is the least-squares slope of y over x (0 when x has no spread).
func slope(x, y []float64) float64 {
	mx, my := mean(x), mean(y)
	var num, den float64
	for i := range x {
		num += (x[i] - mx) * (y[i] - my)
		den += (x[i] - mx) * (x[i] - mx)
	}
	if den == 0 {
		return 0
	}
	return num / den
}

// aggregate returns the mean XYZ and per-component sample standard deviation.
func aggregate(rs []colorcore.XYZ) (meanXYZ, sd colorcore.XYZ) {
	xs := make([]float64, len(rs))
	ys := make([]float64, len(rs))
	zs := make([]float64, len(rs))
	for i, r := range rs {
		xs[i], ys[i], zs[i] = r.X, r.Y, r.Z
	}
	return colorcore.XYZ{X: mean(xs), Y: mean(ys), Z: mean(zs)},
		colorcore.XYZ{X: stddev(xs), Y: stddev(ys), Z: stddev(zs)}
}

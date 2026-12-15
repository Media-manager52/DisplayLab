// SPDX-License-Identifier: AGPL-3.0-only

package measurement

import (
	"math"
	"testing"

	"github.com/Media-manager52/DisplayLab/internal/colorcore"
	"github.com/Media-manager52/DisplayLab/internal/model"
	"github.com/Media-manager52/DisplayLab/internal/testutil"
)

// grey returns a D65 grey of luminance y.
func grey(y float64) colorcore.XYZ {
	return xyY(colorcore.D65, y)
}

func xyY(c colorcore.XY, y float64) colorcore.XYZ {
	xyz, ok := colorcore.XYYToXYZ(c, y)
	if !ok {
		panic("invalid chromaticity")
	}
	return xyz
}

func window(ys ...float64) []sample {
	w := make([]sample, len(ys))
	for i, y := range ys {
		w[i] = sample{t: float64(i), xyz: grey(y)}
	}
	return w
}

func limits() model.Stabilization { return DefaultStabilization("realistic") }

func TestAnalyseWindowLinearDrift(t *testing.T) {
	st := analyseWindow(window(100, 101, 102, 103))
	testutil.Close(t, "mean", st.MeanY, 101.5, 1e-12, 0)
	// Least-squares slope 1 cd/m² per second over a 3 s window.
	testutil.Close(t, "drift", st.DriftAbsY, 3, 1e-12, 0)
	testutil.Close(t, "spread", st.SpreadAbsY, math.Sqrt(5.0/3), 1e-12, 0)
	testutil.Close(t, "drift rel", st.DriftRel, 3/101.5, 1e-12, 0)
	if !st.UVDefined || st.DriftUV > 1e-12 || st.SpreadUV > 1e-12 {
		t.Fatalf("neutral greys should have no chromaticity change: %+v", st)
	}
}

func TestAnalyseWindowChromaticityDrift(t *testing.T) {
	w := window(50, 50, 50)
	for i := range w {
		w[i].xyz = xyY(colorcore.XY{X: 0.3127 + 0.001*float64(i), Y: 0.3290}, 50)
	}
	st := analyseWindow(w)
	if st.DriftUV <= 0 || st.SpreadUV <= 0 {
		t.Fatalf("chromaticity drift not detected: %+v", st)
	}
	if st.DriftUV <= limits().MaxDriftUV {
		t.Fatalf("test drift %v is below the limit %v", st.DriftUV, limits().MaxDriftUV)
	}
	if stable(st, limits()) {
		t.Fatalf("a window drifting %v in u′v′ counted as stable", st.DriftUV)
	}
}

func TestAnalyseWindowBlack(t *testing.T) {
	st := analyseWindow(window(0, 0, 0, 0))
	if st.UVDefined {
		t.Fatal("chromaticity of black must be undefined")
	}
	if !math.IsInf(st.DriftRel, 1) || !math.IsInf(st.SpreadRel, 1) {
		t.Fatalf("relative values of black must be infinite: %+v", st)
	}
	if !stable(st, limits()) {
		t.Fatal("a steady black within the absolute noise floor must be stable")
	}
}

func TestAnalyseWindowTooShort(t *testing.T) {
	if st := analyseWindow(window(5)); st != (windowStats{}) {
		t.Fatalf("one reading is no window: %+v", st)
	}
}

func TestStableLimits(t *testing.T) {
	p := limits()
	cases := []struct {
		name string
		ys   []float64
		want bool
	}{
		{"steady bright", []float64{100, 100.05, 99.97, 100.02}, true},
		{"settling bright", []float64{90, 94, 97, 99}, false},
		{"one outlier", []float64{100, 100, 103, 100}, false},
		{"noise within the absolute floor at a dim level", []float64{0.020, 0.023, 0.018, 0.021}, true},
		{"noise beyond the absolute floor at a dim level", []float64{0.02, 0.04, 0.0, 0.03}, false},
		{"slightly negative black from instrument noise", []float64{0.001, -0.0005, 0.0008, -0.0002}, true},
	}
	for _, c := range cases {
		if got := stable(analyseWindow(window(c.ys...)), p); got != c.want {
			t.Errorf("%s: stable = %v, want %v (%+v)", c.name, got, c.want, analyseWindow(window(c.ys...)))
		}
	}
}

func TestStableRequiresChromaticityAboveLowSignal(t *testing.T) {
	p := limits()
	st := analyseWindow(window(100, 100, 100))
	st.UVDefined = false
	if stable(st, p) {
		t.Fatal("a bright window without chromaticity must not count as stable")
	}
}

func TestNoisy(t *testing.T) {
	p := limits()
	if noisy(analyseWindow(window(100, 100.1, 99.9)), p) {
		t.Fatal("0.1 % noise flagged")
	}
	if !noisy(analyseWindow(window(100, 104, 96)), p) {
		t.Fatal("4 % noise not flagged")
	}
	// A pure drift is not noise as long as the spread stays within limits.
	if noisy(analyseWindow(window(0.01, 0.011, 0.012)), p) {
		t.Fatal("dim readings within the absolute floor flagged")
	}
}

func TestAggregate(t *testing.T) {
	m, sd := aggregate([]colorcore.XYZ{{X: 1, Y: 2, Z: 3}, {X: 3, Y: 2, Z: 5}})
	if m != (colorcore.XYZ{X: 2, Y: 2, Z: 4}) {
		t.Fatalf("mean %+v", m)
	}
	testutil.Close(t, "sd X", sd.X, math.Sqrt2, 1e-12, 0)
	if sd.Y != 0 {
		t.Fatalf("sd Y %v", sd.Y)
	}
	if _, sd := aggregate([]colorcore.XYZ{{X: 1, Y: 1, Z: 1}}); sd != (colorcore.XYZ{}) {
		t.Fatalf("single reading must have zero deviation: %+v", sd)
	}
}

func TestSlopeWithoutSpread(t *testing.T) {
	if s := slope([]float64{1, 1, 1}, []float64{1, 2, 3}); s != 0 {
		t.Fatalf("slope %v", s)
	}
}

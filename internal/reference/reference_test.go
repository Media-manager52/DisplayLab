// SPDX-License-Identifier: AGPL-3.0-only

package reference

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/Media-manager52/DisplayLab/internal/colorcore"
	"github.com/Media-manager52/DisplayLab/internal/testutil"
)

type goldenGrayscale struct {
	Cases []struct {
		Steps []struct {
			V   float64    `json:"V"`
			XYZ [3]float64 `json:"XYZ"`
		} `json:"steps"`
		Results []struct {
			V                 float64     `json:"V"`
			TargetY           float64     `json:"target_Y"`
			LuminanceErrorPct *float64    `json:"luminance_error_pct"`
			DE2000            float64     `json:"dE2000"`
			LowSignal         bool        `json:"low_signal"`
			XY                *[2]float64 `json:"xy"`
			DuvPrime          *float64    `json:"duv_prime"`
			CCT               *float64    `json:"CCT"`
			Duv               *float64    `json:"Duv"`
			RGBBalance        *[3]float64 `json:"rgb_balance_pct"`
			PointGamma        *float64    `json:"point_gamma"`
		} `json:"results"`
		Summary struct {
			AverageDE2000 float64  `json:"average_dE2000"`
			MaxDE2000     float64  `json:"max_dE2000"`
			MaxDuvPrime   *float64 `json:"max_duv_prime"`
			AverageGamma  *float64 `json:"average_gamma"`
		} `json:"summary"`
	} `json:"cases"`
}

const (
	rtol    = 1e-6
	atolSm  = 1e-9
	atolCCT = 0.1
)

func TestGoldenGrayscale(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "golden", "reference_grayscale.json"))
	if err != nil {
		t.Fatal(err)
	}
	var g goldenGrayscale
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Cases) == 0 {
		t.Fatal("no cases")
	}
	for ci, c := range g.Cases {
		steps := make([]Step, len(c.Steps))
		for i, s := range c.Steps {
			steps[i] = Step{Level: s.V, XYZ: colorcore.XYZ{X: s.XYZ[0], Y: s.XYZ[1], Z: s.XYZ[2]}}
		}
		res, err := AnalyzeGrayscale(steps, DefaultParams(), DefaultLowSignalY)
		if err != nil {
			t.Fatalf("case %d: %v", ci, err)
		}
		if len(res.Steps) != len(c.Results) {
			t.Fatalf("case %d: %d results, want %d", ci, len(res.Steps), len(c.Results))
		}
		for i, want := range c.Results {
			got := res.Steps[i]
			testutil.Close(t, "level", got.Level, want.V, 0, 0)
			testutil.Close(t, "target Y", got.TargetY, want.TargetY, rtol, atolSm)
			testutil.Close(t, "ΔE2000", got.DeltaE2000, want.DE2000, rtol, atolSm)
			if got.LowSignal != want.LowSignal {
				t.Fatalf("case %d step %d: low signal %v, want %v", ci, i, got.LowSignal, want.LowSignal)
			}
			optional(t, "luminance error", got.LuminanceErrorPct, want.LuminanceErrorPct, atolSm)
			optional(t, "Δu′v′", got.DeltaUVPrime, want.DuvPrime, atolSm)
			optional(t, "CCT", got.CCT, want.CCT, atolCCT)
			optional(t, "Duv", got.Duv, want.Duv, atolSm)
			optional(t, "point gamma", got.PointGamma, want.PointGamma, atolSm)
			if (got.RGBBalancePct == nil) != (want.RGBBalance == nil) {
				t.Fatalf("case %d step %d: RGB balance presence mismatch", ci, i)
			}
			if got.RGBBalancePct != nil {
				for k := 0; k < 3; k++ {
					testutil.Close(t, "RGB balance", got.RGBBalancePct[k], want.RGBBalance[k], rtol, atolSm)
				}
			}
			if (got.XY == nil) != (want.XY == nil) {
				t.Fatalf("case %d step %d: xy presence mismatch", ci, i)
			}
			if got.XY != nil {
				testutil.Close(t, "x", got.XY.X, want.XY[0], rtol, atolSm)
				testutil.Close(t, "y", got.XY.Y, want.XY[1], rtol, atolSm)
			}
		}
		testutil.Close(t, "average ΔE2000", res.Summary.AverageDeltaE2000, c.Summary.AverageDE2000, rtol, atolSm)
		testutil.Close(t, "worst ΔE2000", res.Summary.MaxDeltaE2000, c.Summary.MaxDE2000, rtol, atolSm)
		optional(t, "worst Δu′v′", res.Summary.MaxDeltaUVPrime, c.Summary.MaxDuvPrime, atolSm)
		optional(t, "average gamma", res.Summary.AverageGamma, c.Summary.AverageGamma, atolSm)
	}
}

func optional(t *testing.T, name string, got, want *float64, atol float64) {
	t.Helper()
	if (got == nil) != (want == nil) {
		t.Fatalf("%s: presence mismatch (got %v, want %v)", name, got, want)
	}
	if got != nil {
		r := rtol
		if name == "CCT" {
			r = 0
		}
		testutil.Close(t, name, *got, *want, r, atol)
	}
}

func TestPerfectDisplayHasZeroError(t *testing.T) {
	e := colorcore.BT1886{LB: 0, LW: 120}
	var steps []Step
	for i := 0; i <= 20; i++ {
		v := float64(i) / 20
		xyz, _ := colorcore.XYYToXYZ(colorcore.D65, e.Luminance(v))
		steps = append(steps, Step{Level: v, XYZ: xyz})
	}
	res, err := AnalyzeGrayscale(steps, DefaultParams(), DefaultLowSignalY)
	if err != nil {
		t.Fatal(err)
	}
	if res.Summary.MaxDeltaE2000 > 1e-9 {
		t.Fatalf("max ΔE2000 %v, want 0", res.Summary.MaxDeltaE2000)
	}
	for _, s := range res.Steps {
		if s.RGBBalancePct != nil {
			for _, v := range s.RGBBalancePct {
				testutil.Close(t, "balance", v, 100, 1e-9, 1e-9)
			}
		}
		if s.PointGamma != nil {
			testutil.Close(t, "gamma", *s.PointGamma, 2.4, 1e-9, 1e-9)
		}
	}
	if !res.Steps[0].LowSignal || res.Steps[0].XY != nil {
		t.Fatal("0 % step on a perfect OLED must be low-signal without chromaticity")
	}
}

func TestRejectsInvalidInput(t *testing.T) {
	ok := []Step{{0, colorcore.XYZ{}}, {1, colorcore.XYZ{X: 95, Y: 100, Z: 108}}}
	cases := map[string]struct {
		steps  []Step
		params Params
		err    error
	}{
		"missing black":  {ok[1:], DefaultParams(), ErrNeedEndpoints},
		"missing white":  {ok[:1], DefaultParams(), ErrNeedEndpoints},
		"duplicate":      {append(append([]Step{}, ok...), ok[1]), DefaultParams(), ErrInvalidStep},
		"NaN":            {[]Step{{0, colorcore.XYZ{Y: math.NaN()}}, ok[1]}, DefaultParams(), ErrInvalidStep},
		"level > 1":      {[]Step{ok[0], ok[1], {1.5, ok[1].XYZ}}, DefaultParams(), ErrInvalidStep},
		"black >= white": {[]Step{{0, ok[1].XYZ}, {1, ok[1].XYZ}}, DefaultParams(), ErrInvalidStep},
	}
	for name, c := range cases {
		if _, err := AnalyzeGrayscale(c.steps, c.params, DefaultLowSignalY); !errors.Is(err, c.err) {
			t.Errorf("%s: err = %v, want %v", name, err, c.err)
		}
	}
	bad := DefaultParams()
	bad.Observer = "CIE2015_10"
	if _, err := AnalyzeGrayscale(ok, bad, DefaultLowSignalY); err == nil {
		t.Error("reference engine accepted a non-standard observer")
	}
}

func TestNegativeBlackNoiseIsAccepted(t *testing.T) {
	steps := []Step{
		{0, colorcore.XYZ{X: 0.001, Y: -0.0003, Z: 0.0002}},
		{0.5, colorcore.XYZ{X: 17.9, Y: 18.9, Z: 20.5}},
		{1, colorcore.XYZ{X: 95.04, Y: 100, Z: 108.9}},
	}
	res, err := AnalyzeGrayscale(steps, DefaultParams(), DefaultLowSignalY)
	if err != nil {
		t.Fatal(err)
	}
	if res.BlackY != 0 || !res.Steps[0].LowSignal || res.Steps[0].XY != nil {
		t.Fatalf("black handling: %+v", res.Steps[0])
	}
}

// SPDX-License-Identifier: AGPL-3.0-only

// Package reference implements DisplayLab's Reference Engine: analysis
// locked to the industry standard (CIE 1931 2° observer, D65 white point and
// a published calibration standard). Personal calibration lives in a
// separate engine and never shares a result type with this one.
package reference

import (
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/Media-manager52/DisplayLab/internal/colorcore"
)

// AlgorithmVersion identifies the analysis definition. It is stored with
// every analysis so results can be recomputed and compared over time.
const AlgorithmVersion = "reference-grayscale/1"

// Observer identifies the colour matching functions used by an analysis.
type Observer string

// WhitePoint identifies the target white of an analysis.
type WhitePoint string

// Standard identifies the calibration standard (EOTF, gamut, luminance).
type Standard string

// Parameter values supported by the Reference Engine.
const (
	ObserverCIE1931 Observer   = "CIE1931_2"
	WhiteD65        WhitePoint = "D65"
	StandardBT1886  Standard   = "BT709_BT1886" // Rec.709 primaries, BT.1886 EOTF
)

// Params are the three independent analysis parameters. The Reference
// Engine accepts only the standard combination.
type Params struct {
	Observer   Observer   `json:"observer"`
	WhitePoint WhitePoint `json:"whitePoint"`
	Standard   Standard   `json:"standard"`
}

// DefaultParams returns the only parameters the Reference Engine accepts.
func DefaultParams() Params {
	return Params{Observer: ObserverCIE1931, WhitePoint: WhiteD65, Standard: StandardBT1886}
}

// Validate rejects any combination the Reference Engine does not own.
func (p Params) Validate() error {
	if p != DefaultParams() {
		return fmt.Errorf("reference engine: unsupported parameters %+v (requires %+v)", p, DefaultParams())
	}
	return nil
}

// DefaultLowSignalY is the luminance (cd/m²) below which chromaticity is not
// reported. Instruments may supply their own floor.
const DefaultLowSignalY = 0.05

// Step is one measured grayscale patch: normalised signal level and the
// measured absolute XYZ (cd/m²).
type Step struct {
	Level float64       `json:"level"`
	XYZ   colorcore.XYZ `json:"xyz"`
}

// StepResult holds the analysis of one step. Pointer fields are nil when the
// value is undefined (for example chromaticity at a low-signal step).
type StepResult struct {
	Level             float64       `json:"level"`
	MeasuredY         float64       `json:"measuredY"`
	TargetY           float64       `json:"targetY"`
	LuminanceErrorPct *float64      `json:"luminanceErrorPct"`
	DeltaE2000        float64       `json:"deltaE2000"`
	LowSignal         bool          `json:"lowSignal"`
	XY                *colorcore.XY `json:"xy"`
	DeltaUVPrime      *float64      `json:"deltaUVPrime"`
	CCT               *float64      `json:"cct"`
	Duv               *float64      `json:"duv"`
	CCTInRange        bool          `json:"cctInRange"`
	RGBBalancePct     *[3]float64   `json:"rgbBalancePct"`
	PointGamma        *float64      `json:"pointGamma"`
}

// Summary aggregates a grayscale analysis.
type Summary struct {
	AverageDeltaE2000 float64  `json:"averageDeltaE2000"`
	MaxDeltaE2000     float64  `json:"maxDeltaE2000"`
	MaxDeltaUVPrime   *float64 `json:"maxDeltaUVPrime"`
	AverageGamma      *float64 `json:"averageGamma"`
}

// GrayscaleResult is a complete Reference Engine grayscale analysis.
type GrayscaleResult struct {
	Engine           string       `json:"engine"`
	AlgorithmVersion string       `json:"algorithmVersion"`
	Params           Params       `json:"params"`
	WhiteY           float64      `json:"whiteY"`
	BlackY           float64      `json:"blackY"`
	LowSignalY       float64      `json:"lowSignalY"`
	Steps            []StepResult `json:"steps"`
	Summary          Summary      `json:"summary"`
}

// Errors returned by AnalyzeGrayscale.
var (
	ErrNeedEndpoints = errors.New("reference: grayscale needs measured 0% and 100% steps")
	ErrInvalidStep   = errors.New("reference: invalid step")
)

// AnalyzeGrayscale analyses measured grayscale steps against BT.1886 with
// the measured black and white luminance, D65 chromaticity and CIE 1931 2°.
//
// Definitions (docs/color-science.md):
//   - target luminance: BT.1886 with LB = Y(0 %) and LW = Y(100 %)
//   - ΔE2000: L*a*b* of measured and target XYZ, both normalised by LW,
//     relative to D65 with Y = 1
//   - Δu′v′: distance from D65 in the CIE 1976 diagram
//   - RGB balance: linear BT.709 RGB of the measurement divided by its own
//     luminance, so a perfect D65 grey reads 100/100/100 at any level
//   - point gamma: ln(Y/LW) / ln(V) for 0 < V < 1
//
// Measured values may be slightly negative near black (instrument noise);
// they are analysed as measured.
func AnalyzeGrayscale(steps []Step, params Params, lowSignalY float64) (GrayscaleResult, error) {
	if err := params.Validate(); err != nil {
		return GrayscaleResult{}, err
	}
	if !(lowSignalY >= 0) || math.IsInf(lowSignalY, 0) {
		return GrayscaleResult{}, fmt.Errorf("reference: invalid low-signal threshold %v", lowSignalY)
	}
	sorted := make([]Step, len(steps))
	copy(sorted, steps)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Level < sorted[j].Level })
	for i, s := range sorted {
		if !(s.Level >= 0 && s.Level <= 1) || !s.XYZ.Finite() {
			return GrayscaleResult{}, fmt.Errorf("%w: level %v, XYZ %+v", ErrInvalidStep, s.Level, s.XYZ)
		}
		if i > 0 && s.Level == sorted[i-1].Level {
			return GrayscaleResult{}, fmt.Errorf("%w: duplicate level %v", ErrInvalidStep, s.Level)
		}
	}
	if len(sorted) < 2 || sorted[0].Level != 0 || sorted[len(sorted)-1].Level != 1 {
		return GrayscaleResult{}, ErrNeedEndpoints
	}
	// Instrument noise can read slightly below zero at black; the display
	// cannot emit negative light, so the BT.1886 black level is floored at 0.
	lb := math.Max(sorted[0].XYZ.Y, 0)
	lw := sorted[len(sorted)-1].XYZ.Y
	if !(lw > lb) || !(lw > 0) {
		return GrayscaleResult{}, fmt.Errorf("%w: white luminance %v must exceed black %v", ErrInvalidStep, lw, lb)
	}

	eotf := colorcore.BT1886{LB: lb, LW: lw}
	labWhite, _ := colorcore.XYYToXYZ(colorcore.D65, 1)
	targetUV := colorcore.XYToUVPrime(colorcore.D65)

	res := GrayscaleResult{
		Engine:           "reference",
		AlgorithmVersion: AlgorithmVersion,
		Params:           params,
		WhiteY:           lw,
		BlackY:           lb,
		LowSignalY:       lowSignalY,
		Steps:            make([]StepResult, 0, len(sorted)),
	}

	var sumDE float64
	var nDE int
	var gammaSum float64
	var nGamma int
	for _, s := range sorted {
		m := s.XYZ
		yt := eotf.Luminance(s.Level)
		target, _ := colorcore.XYYToXYZ(colorcore.D65, yt)
		de := colorcore.DeltaE2000(
			colorcore.XYZToLab(m.Scale(1/lw), labWhite),
			colorcore.XYZToLab(target.Scale(1/lw), labWhite),
		)
		r := StepResult{
			Level:      s.Level,
			MeasuredY:  m.Y,
			TargetY:    yt,
			DeltaE2000: de,
			LowSignal:  m.Y < lowSignalY,
		}
		if yt > 0 {
			r.LuminanceErrorPct = ptr(100 * (m.Y - yt) / yt)
		}
		if xy, ok := colorcore.XYZToXY(m); ok && !r.LowSignal {
			r.XY = &xy
			r.DeltaUVPrime = ptr(colorcore.DeltaUV(colorcore.XYToUVPrime(xy), targetUV))
			cct := colorcore.CCTOhno2013(colorcore.XYToUV1960(xy))
			r.CCT, r.Duv, r.CCTInRange = ptr(cct.CCT), ptr(cct.Duv), cct.InRange
			rgb := colorcore.XYZToBT709.MulVec(colorcore.Vec3{m.X, m.Y, m.Z})
			r.RGBBalancePct = &[3]float64{100 * rgb[0] / m.Y, 100 * rgb[1] / m.Y, 100 * rgb[2] / m.Y}
			if s.Level > 0 && s.Level < 1 {
				g := math.Log(m.Y/lw) / math.Log(s.Level)
				r.PointGamma = &g
				gammaSum += g
				nGamma++
			}
		} else {
			r.LowSignal = true
		}
		if s.Level > 0 {
			sumDE += de
			nDE++
			res.Summary.MaxDeltaE2000 = math.Max(res.Summary.MaxDeltaE2000, de)
		}
		if r.DeltaUVPrime != nil {
			if res.Summary.MaxDeltaUVPrime == nil || *r.DeltaUVPrime > *res.Summary.MaxDeltaUVPrime {
				res.Summary.MaxDeltaUVPrime = ptr(*r.DeltaUVPrime)
			}
		}
		res.Steps = append(res.Steps, r)
	}
	if nDE > 0 {
		res.Summary.AverageDeltaE2000 = sumDE / float64(nDE)
	}
	if nGamma > 0 {
		res.Summary.AverageGamma = ptr(gammaSum / float64(nGamma))
	}
	return res, nil
}

func ptr(v float64) *float64 { return &v }

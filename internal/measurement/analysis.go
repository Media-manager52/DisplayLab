// SPDX-License-Identifier: AGPL-3.0-only

package measurement

import (
	"math"
	"sort"
	"strconv"

	"github.com/Media-manager52/DisplayLab/internal/colorcore"
	"github.com/Media-manager52/DisplayLab/internal/model"
	"github.com/Media-manager52/DisplayLab/internal/reference"
)

// DriftReport compares the drift-check white with the first white.
type DriftReport struct {
	InitialY       float64  `json:"initialY"`
	FinalY         float64  `json:"finalY"`
	DeltaYPct      float64  `json:"deltaYPct"`
	DeltaUVPrime   *float64 `json:"deltaUVPrime"`
	ElapsedSeconds float64  `json:"elapsedSeconds"`
}

// Report is the analysis of a session, recomputed from immutable data.
type Report struct {
	SessionID string                     `json:"sessionId"`
	Simulated bool                       `json:"simulated"`
	Complete  bool                       `json:"complete"`
	Reference *reference.GrayscaleResult `json:"reference"`
	Drift     *DriftReport               `json:"drift"`
	Notes     []string                   `json:"notes"`
}

// stepName names a plan step for people: "The 55 % step" or "The drift check".
func stepName(ps model.PlanStep) string {
	if ps.Role == model.RoleDriftCheck {
		return "The drift check"
	}
	return "The " + strconv.FormatFloat(math.Round(ps.Level*1000)/10, 'f', -1, 64) + " % step"
}

// Analyze builds the Reference Engine report for a grayscale session.
func Analyze(s model.Session, ms []model.Measurement) Report {
	rep := Report{SessionID: s.ID, Simulated: s.Simulated, Notes: []string{}}
	byIndex := map[int]model.Measurement{}
	for _, m := range ms {
		byIndex[m.StepIndex] = m
		if m.Simulated {
			rep.Simulated = true
		}
	}
	rep.Complete = len(byIndex) == len(s.Plan.Steps)

	var steps []reference.Step
	var white, drift *model.Measurement
	lowSignal := reference.DefaultLowSignalY
	for _, ps := range s.Plan.Steps {
		m, ok := byIndex[ps.Index]
		if !ok {
			continue
		}
		lowSignal = math.Max(lowSignal, m.Context.Meter.LowSignalY)
		switch ps.Role {
		case model.RoleStep:
			// Use the quantised signal actually displayed.
			steps = append(steps, reference.Step{Level: m.Pattern.Signal()[0], XYZ: m.XYZ})
			if ps.Level == 1 {
				mm := m
				white = &mm
			}
		case model.RoleDriftCheck:
			mm := m
			drift = &mm
		}
		if m.Flags.Unstable {
			rep.Notes = append(rep.Notes, stepName(ps)+" did not settle before its timeout; its value may be inaccurate.")
		}
		if m.Flags.Noisy {
			rep.Notes = append(rep.Notes, stepName(ps)+" has noisy final readings.")
		}
	}
	sort.Slice(steps, func(i, j int) bool { return steps[i].Level < steps[j].Level })
	if p := (reference.Params{Observer: reference.Observer(s.Plan.Analysis.Observer), WhitePoint: reference.WhitePoint(s.Plan.Analysis.WhitePoint), Standard: reference.Standard(s.Plan.Analysis.Standard)}); p.Validate() == nil {
		if res, err := reference.AnalyzeGrayscale(steps, p, lowSignal); err == nil {
			rep.Reference = &res
		} else if rep.Complete {
			rep.Notes = append(rep.Notes, "The analysis is unavailable: "+err.Error())
		}
	}
	if white != nil && drift != nil && white.XYZ.Y > 0 {
		d := &DriftReport{
			InitialY:       white.XYZ.Y,
			FinalY:         drift.XYZ.Y,
			DeltaYPct:      100 * (drift.XYZ.Y - white.XYZ.Y) / white.XYZ.Y,
			ElapsedSeconds: drift.CompletedAt.Sub(white.CompletedAt).Seconds(),
		}
		a, okA := colorcore.XYZToXY(white.XYZ)
		b, okB := colorcore.XYZToXY(drift.XYZ)
		if okA && okB {
			v := colorcore.DeltaUV(colorcore.XYToUVPrime(a), colorcore.XYToUVPrime(b))
			d.DeltaUVPrime = &v
		}
		rep.Drift = d
	}
	return rep
}

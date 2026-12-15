// SPDX-License-Identifier: AGPL-3.0-only

package measurement

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Media-manager52/DisplayLab/internal/model"
	"github.com/Media-manager52/DisplayLab/internal/reference"
	"github.com/Media-manager52/DisplayLab/internal/simulator"
)

// GrayscaleRequest describes a new grayscale sweep.
type GrayscaleRequest struct {
	Name          string  `json:"name"`
	Points        int     `json:"points"`        // 10 or 20 steps above black
	WindowPercent float64 `json:"windowPercent"` // default 10
	BitDepth      int     `json:"bitDepth"`      // default 10
	Simulator     struct {
		Profile string `json:"profile"`
		Seed    uint64 `json:"seed"`
	} `json:"simulator"`
}

// DefaultStabilization returns stabilization limits suited to a simulator
// profile. Real instruments will supply their own in later versions.
func DefaultStabilization(profile string) model.Stabilization {
	s := model.Stabilization{
		MinWait:       model.Duration(500 * time.Millisecond),
		Window:        4,
		MaxDriftRel:   0.004,
		MaxSpreadRel:  0.004,
		MaxDriftUV:    0.001,
		MaxSpreadUV:   0.001,
		LowSignalY:    0.05,
		MaxDriftAbsY:  0.004,
		MaxSpreadAbsY: 0.004,
		Timeout:       model.Duration(30 * time.Second),
		FinalReadings: 5,
	}
	if profile == simulator.ProfileFast {
		s.MinWait = model.Duration(20 * time.Millisecond)
		s.Window = 3
		s.Timeout = model.Duration(5 * time.Second)
		s.FinalReadings = 3
	}
	return s
}

// DefaultTiming returns timeouts and retry limits.
func DefaultTiming() model.Timing {
	return model.Timing{
		AckTimeout:        model.Duration(5 * time.Second),
		ReadTimeout:       model.Duration(15 * time.Second),
		HeartbeatInterval: model.Duration(2 * time.Second),
		MaxReadRetries:    5,
		MaxStepRetries:    2,
	}
}

// GrayscalePlan builds the steps of a grayscale sweep. Black and white come
// first: the BT.1886 target depends on both, so every later step can be
// analysed as soon as it is measured. The remaining Points−1 levels follow in
// ascending order, and a second white measurement at the end checks how much
// the display drifted during the whole sweep.
func GrayscalePlan(points int) ([]model.PlanStep, error) {
	if points != 10 && points != 20 {
		return nil, fmt.Errorf("measurement: points must be 10 or 20, got %d", points)
	}
	steps := []model.PlanStep{
		{Index: 0, Role: model.RoleStep, Level: 0},
		{Index: 1, Role: model.RoleStep, Level: 1},
	}
	for i := 1; i < points; i++ {
		steps = append(steps, model.PlanStep{Index: len(steps), Role: model.RoleStep, Level: float64(i) / float64(points)})
	}
	steps = append(steps, model.PlanStep{Index: len(steps), Role: model.RoleDriftCheck, Level: 1})
	return steps, nil
}

// ErrInvalidRequest wraps validation failures of a session request.
var ErrInvalidRequest = errors.New("measurement: invalid request")

// normalise fills defaults and validates.
func (r *GrayscaleRequest) normalise() error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" {
		r.Name = fmt.Sprintf("Grayscale %d-point", r.Points)
	}
	if len([]rune(r.Name)) > 120 {
		return fmt.Errorf("%w: name longer than 120 characters", ErrInvalidRequest)
	}
	if r.WindowPercent == 0 {
		r.WindowPercent = 10
	}
	if r.BitDepth == 0 {
		r.BitDepth = 10
	}
	if r.Simulator.Profile == "" {
		r.Simulator.Profile = simulator.ProfileRealistic
	}
	if r.Points != 10 && r.Points != 20 {
		return fmt.Errorf("%w: points must be 10 or 20", ErrInvalidRequest)
	}
	if !(r.WindowPercent >= 1 && r.WindowPercent <= 100) {
		return fmt.Errorf("%w: window must be within [1, 100] %%", ErrInvalidRequest)
	}
	if r.BitDepth != 8 && r.BitDepth != 10 && r.BitDepth != 12 {
		return fmt.Errorf("%w: bit depth must be 8, 10 or 12", ErrInvalidRequest)
	}
	return nil
}

func referenceAnalysis() model.AnalysisParams {
	p := reference.DefaultParams()
	return model.AnalysisParams{Observer: string(p.Observer), WhitePoint: string(p.WhitePoint), Standard: string(p.Standard)}
}

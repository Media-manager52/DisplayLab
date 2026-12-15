// SPDX-License-Identifier: AGPL-3.0-only

// Package model defines the domain types shared by storage, the measurement
// engine and the API.
package model

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/Media-manager52/DisplayLab/internal/colorcore"
	"github.com/Media-manager52/DisplayLab/internal/device"
	"github.com/Media-manager52/DisplayLab/internal/duration"
	"github.com/Media-manager52/DisplayLab/internal/simulator"
)

// SessionState is the lifecycle state of a measurement session.
type SessionState string

// Session states.
const (
	StateCreated   SessionState = "created"
	StateRunning   SessionState = "running"
	StatePaused    SessionState = "paused"
	StateCompleted SessionState = "completed"
	StateAborted   SessionState = "aborted"
	StateFailed    SessionState = "failed"
)

// Terminal reports whether no further transitions are possible.
func (s SessionState) Terminal() bool {
	return s == StateCompleted || s == StateAborted || s == StateFailed
}

// Step roles.
const (
	RoleStep       = "step"
	RoleDriftCheck = "drift_check"
)

// Reading phases.
const (
	PhaseStabilize = "stabilize"
	PhaseFinal     = "final"
)

// Duration is a time.Duration that encodes as a Go duration string in JSON.
type Duration = duration.Duration

// Stabilization controls step 5 and 6 of the measurement state machine.
type Stabilization struct {
	MinWait Duration `json:"minWait"`
	// Window is the number of consecutive readings evaluated together.
	Window int `json:"window"`
	// Drift is the fitted change of luminance across the window, spread its
	// sample standard deviation. Each must stay within the relative limit
	// times the mean or the absolute limit (cd/m², the noise floor),
	// whichever is larger. Chromaticity (u′v′) is judged at or above
	// LowSignalY against the u′v′ limits widened by the absolute luminance
	// limit divided by the mean luminance.
	MaxDriftRel   float64  `json:"maxDriftRel"`
	MaxSpreadRel  float64  `json:"maxSpreadRel"`
	MaxDriftUV    float64  `json:"maxDriftUV"`
	MaxSpreadUV   float64  `json:"maxSpreadUV"`
	LowSignalY    float64  `json:"lowSignalY"`
	MaxDriftAbsY  float64  `json:"maxDriftAbsY"`
	MaxSpreadAbsY float64  `json:"maxSpreadAbsY"`
	Timeout       Duration `json:"timeout"`
	FinalReadings int      `json:"finalReadings"`
}

// Validate checks the parameters.
func (s Stabilization) Validate() error {
	var errs []error
	check := func(ok bool, msg string) {
		if !ok {
			errs = append(errs, errors.New(msg))
		}
	}
	check(s.MinWait >= 0 && s.MinWait.D() <= time.Minute, "minWait must be within [0, 1m]")
	check(s.Window >= 2 && s.Window <= 50, "window must be within [2, 50]")
	for _, v := range []float64{s.MaxDriftRel, s.MaxSpreadRel, s.MaxDriftUV, s.MaxSpreadUV, s.MaxDriftAbsY, s.MaxSpreadAbsY} {
		check(v > 0 && v < 1 && !math.IsNaN(v), "limits must be within (0, 1)")
	}
	check(s.LowSignalY >= 0 && s.LowSignalY < 10, "lowSignalY must be within [0, 10)")
	check(s.Timeout.D() >= time.Second && s.Timeout.D() <= 10*time.Minute, "timeout must be within [1s, 10m]")
	check(s.FinalReadings >= 1 && s.FinalReadings <= 100, "finalReadings must be within [1, 100]")
	return errors.Join(errs...)
}

// Timing controls generator and instrument timeouts and retries.
type Timing struct {
	AckTimeout        Duration `json:"ackTimeout"`
	ReadTimeout       Duration `json:"readTimeout"`
	HeartbeatInterval Duration `json:"heartbeatInterval"`
	// MaxReadRetries consecutive failed readings pause the session.
	MaxReadRetries int `json:"maxReadRetries"`
	// MaxStepRetries is how often a step is repeated when the generator
	// reports a different pattern after the final readings.
	MaxStepRetries int `json:"maxStepRetries"`
}

// Validate checks the parameters. The heartbeat interval must leave a
// generator watchdog of watchdog room to notice contact.
func (t Timing) Validate(watchdog time.Duration) error {
	var errs []error
	if t.AckTimeout.D() < 100*time.Millisecond || t.AckTimeout.D() > time.Minute {
		errs = append(errs, errors.New("ackTimeout must be within [100ms, 1m]"))
	}
	if t.ReadTimeout.D() < time.Second || t.ReadTimeout.D() > 5*time.Minute {
		errs = append(errs, errors.New("readTimeout must be within [1s, 5m]"))
	}
	// Every generator must have a watchdog within the specification's limit,
	// and heartbeats must reach it several times per watchdog period.
	if watchdog <= 0 || watchdog > device.MaxWatchdogTimeout {
		errs = append(errs, fmt.Errorf("the generator watchdog (%v) must be within (0, %v]", watchdog, device.MaxWatchdogTimeout))
	} else if t.HeartbeatInterval <= 0 || t.HeartbeatInterval.D() > watchdog/3 {
		errs = append(errs, fmt.Errorf("heartbeatInterval must be positive and at most a third of the generator watchdog (%v)", watchdog))
	}
	if t.MaxReadRetries < 0 || t.MaxReadRetries > 20 || t.MaxStepRetries < 0 || t.MaxStepRetries > 10 {
		errs = append(errs, errors.New("retry counts out of range"))
	}
	return errors.Join(errs...)
}

// PlanStep is one patch of a sweep.
type PlanStep struct {
	Index int     `json:"index"`
	Role  string  `json:"role"`
	Level float64 `json:"level"`
}

// AnalysisParams are the three independent analysis parameters.
type AnalysisParams struct {
	Observer   string `json:"observer"`
	WhitePoint string `json:"whitePoint"`
	Standard   string `json:"standard"`
}

// Plan is the immutable description of a session.
type Plan struct {
	Kind          string         `json:"kind"`
	Points        int            `json:"points"`
	WindowPercent float64        `json:"windowPercent"`
	BitDepth      int            `json:"bitDepth"`
	Steps         []PlanStep     `json:"steps"`
	Stabilization Stabilization  `json:"stabilization"`
	Timing        Timing         `json:"timing"`
	Analysis      AnalysisParams `json:"analysis"`
}

// SessionContext records everything about the measurement setup.
type SessionContext struct {
	Simulated  bool                 `json:"simulated"`
	SignalPath string               `json:"signalPath"`
	Meter      device.MeterInfo     `json:"meter"`
	Generator  device.GeneratorInfo `json:"generator"`
	Simulator  *simulator.Config    `json:"simulator,omitempty"`
	Software   string               `json:"software"`
	CreatedBy  string               `json:"createdBy"`
}

// Session is a measurement session.
type Session struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Kind        string         `json:"kind"`
	Simulated   bool           `json:"simulated"`
	State       SessionState   `json:"state"`
	StateReason string         `json:"stateReason"`
	Plan        Plan           `json:"plan"`
	Context     SessionContext `json:"context"`
	CreatedAt   time.Time      `json:"createdAt"`
	UpdatedAt   time.Time      `json:"updatedAt"`
}

// Transition records a state change.
type Transition struct {
	At     time.Time    `json:"at"`
	From   SessionState `json:"from"`
	To     SessionState `json:"to"`
	Reason string       `json:"reason"`
}

// Flags qualify a measurement.
type Flags struct {
	Unstable  bool `json:"unstable"`
	LowSignal bool `json:"lowSignal"`
	Noisy     bool `json:"noisy"`
}

// StabilizationReport describes how a step settled.
type StabilizationReport struct {
	Duration    Duration `json:"duration"`
	Readings    int      `json:"readings"`
	DriftRel    float64  `json:"driftRel"`
	SpreadRel   float64  `json:"spreadRel"`
	DriftAbsY   float64  `json:"driftAbsY"`
	SpreadAbsY  float64  `json:"spreadAbsY"`
	DriftUV     float64  `json:"driftUV"`
	SpreadUV    float64  `json:"spreadUV"`
	TimedOut    bool     `json:"timedOut"`
	AckAttempts int      `json:"ackAttempts"`
	StepAttempt int      `json:"stepAttempt"`
}

// MeasurementContext is stored with every measurement.
type MeasurementContext struct {
	Simulated        bool                 `json:"simulated"`
	SignalPath       string               `json:"signalPath"`
	Meter            device.MeterInfo     `json:"meter"`
	Generator        device.GeneratorInfo `json:"generator"`
	Observer         string               `json:"observer"`
	Correction       string               `json:"correction"`
	Software         string               `json:"software"`
	AlgorithmVersion string               `json:"algorithmVersion"`
}

// Measurement is an immutable aggregated measurement of one step.
type Measurement struct {
	ID            int64               `json:"id"`
	SessionID     string              `json:"sessionId"`
	StepIndex     int                 `json:"stepIndex"`
	Role          string              `json:"role"`
	Pattern       device.Pattern      `json:"pattern"`
	Simulated     bool                `json:"simulated"`
	XYZ           colorcore.XYZ       `json:"xyz"`
	StdDev        colorcore.XYZ       `json:"stdDev"`
	N             int                 `json:"n"`
	Flags         Flags               `json:"flags"`
	Stabilization StabilizationReport `json:"stabilization"`
	Context       MeasurementContext  `json:"context"`
	StartedAt     time.Time           `json:"startedAt"`
	CompletedAt   time.Time           `json:"completedAt"`
}

// Reading is one stored instrument reading belonging to a measurement.
type Reading struct {
	Seq       int           `json:"seq"`
	Phase     string        `json:"phase"`
	XYZ       colorcore.XYZ `json:"xyz"`
	Start     time.Time     `json:"start"`
	End       time.Time     `json:"end"`
	Simulated bool          `json:"simulated"`
}

// Device is a paired client device (for example an iPhone).
type Device struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastSeenAt *time.Time `json:"lastSeenAt"`
	RevokedAt  *time.Time `json:"revokedAt"`
}

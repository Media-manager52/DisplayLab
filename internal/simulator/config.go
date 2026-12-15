// SPDX-License-Identifier: AGPL-3.0-only

package simulator

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/Media-manager52/DisplayLab/internal/colorcore"

	"github.com/Media-manager52/DisplayLab/internal/device"
	"github.com/Media-manager52/DisplayLab/internal/duration"
)

// Config fully determines a simulator. Two simulators with equal configs
// driven by the same sequence of calls at the same (virtual) times produce
// bit-identical readings.
type Config struct {
	Seed      uint64          `json:"seed"`
	Profile   string          `json:"profile"`
	Display   DisplayConfig   `json:"display"`
	Meter     MeterConfig     `json:"meter"`
	Generator GeneratorConfig `json:"generator"`
	Faults    FaultConfig     `json:"faults"`
}

// DisplayConfig models the simulated panel.
type DisplayConfig struct {
	Name           string              `json:"name"`
	PeakLuminance  float64             `json:"peakLuminance"`  // cd/m², small window
	BlackLuminance float64             `json:"blackLuminance"` // cd/m²
	Gamma          [3]float64          `json:"gamma"`          // per-channel power law
	Gain           [3]float64          `json:"gain"`           // per-channel relative gain
	Primaries      colorcore.Primaries `json:"primaries"`
	NativeWhite    colorcore.XY        `json:"nativeWhite"`
	// ABLFullField is the fraction of peak luminance left at a 100 % window;
	// ABL starts above ABLStartPercent.
	ABLFullField    float64           `json:"ablFullField"`
	ABLStartPercent float64           `json:"ablStartPercent"`
	ResponseTau     duration.Duration `json:"responseTau"`
	// The panel starts WarmupDeficit (fraction) dim and recovers with
	// WarmupTau; its white drifts linearly by WhiteDriftPerHour.
	WarmupDeficit     float64           `json:"warmupDeficit"`
	WarmupTau         duration.Duration `json:"warmupTau"`
	WhiteDriftPerHour colorcore.XY      `json:"whiteDriftPerHour"`
}

// MeterConfig models the simulated colorimeter.
type MeterConfig struct {
	Model    string  `json:"model"`
	Serial   string  `json:"serial"`
	RelNoise float64 `json:"relNoise"` // relative standard deviation per component
	AbsNoise float64 `json:"absNoise"` // cd/m² standard deviation floor
	// Integration time is IntegrationK / Y seconds, clamped to the range.
	IntegrationK   float64           `json:"integrationK"`
	MinIntegration duration.Duration `json:"minIntegration"`
	MaxIntegration duration.Duration `json:"maxIntegration"`
	LowSignalY     float64           `json:"lowSignalY"`
}

// GeneratorConfig models the simulated pattern generator.
type GeneratorConfig struct {
	MinDelay        duration.Duration `json:"minDelay"`
	MaxDelay        duration.Duration `json:"maxDelay"`
	AckDelay        duration.Duration `json:"ackDelay"`
	WatchdogTimeout duration.Duration `json:"watchdogTimeout"`
}

// FaultConfig injects failures. All draws come from a seeded stream.
type FaultConfig struct {
	AckDropProbability       float64           `json:"ackDropProbability"`
	ExtraDelayProbability    float64           `json:"extraDelayProbability"`
	ExtraDelay               duration.Duration `json:"extraDelay"`
	TransientReadProbability float64           `json:"transientReadProbability"`
	GarbageReadProbability   float64           `json:"garbageReadProbability"`
	HangReadProbability      float64           `json:"hangReadProbability"`
	// The meter disconnects once, after DisconnectAfterReadings readings
	// (0 = never), for DisconnectDuration.
	DisconnectAfterReadings int               `json:"disconnectAfterReadings"`
	DisconnectDuration      duration.Duration `json:"disconnectDuration"`
	// The generator's connection drops once, after GeneratorDisconnectAfter
	// patterns (0 = never), for GeneratorDisconnectDuration: every call
	// fails and no contact reaches its watchdog.
	GeneratorDisconnectAfter    int               `json:"generatorDisconnectAfter"`
	GeneratorDisconnectDuration duration.Duration `json:"generatorDisconnectDuration"`
}

// MaxWatchdogTimeout is the specification's limit for a generator's watchdog.
const MaxWatchdogTimeout = device.MaxWatchdogTimeout

// Profile names.
const (
	ProfileIdeal     = "ideal"
	ProfileRealistic = "realistic"
	ProfileStress    = "stress"
	ProfileFast      = "fast"
)

// Profiles lists the built-in profiles.
func Profiles() []string { return []string{ProfileRealistic, ProfileIdeal, ProfileStress, ProfileFast} }

func woledDisplay() DisplayConfig {
	return DisplayConfig{
		Name:              "Simulated WOLED (SDR)",
		PeakLuminance:     150,
		BlackLuminance:    0,
		Gamma:             [3]float64{2.37, 2.41, 2.46},
		Gain:              [3]float64{1.0, 0.985, 1.02},
		Primaries:         colorcore.Primaries{R: colorcore.XY{X: 0.675, Y: 0.322}, G: colorcore.XY{X: 0.27, Y: 0.68}, B: colorcore.XY{X: 0.149, Y: 0.058}},
		NativeWhite:       colorcore.XY{X: 0.3105, Y: 0.3310},
		ABLFullField:      0.72,
		ABLStartPercent:   25,
		ResponseTau:       duration.Duration(30 * time.Millisecond),
		WarmupDeficit:     0.02,
		WarmupTau:         duration.Duration(20 * time.Minute),
		WhiteDriftPerHour: colorcore.XY{X: 0.0004, Y: -0.0003},
	}
}

// Profile returns a built-in configuration.
func Profile(name string, seed uint64) (Config, error) {
	c := Config{
		Seed:    seed,
		Profile: name,
		Display: woledDisplay(),
		Meter: MeterConfig{
			Model:          "DisplayLab simulated colorimeter",
			Serial:         fmt.Sprintf("SIM-%016x", seed),
			RelNoise:       0.002,
			AbsNoise:       0.002,
			IntegrationK:   5,
			MinIntegration: duration.Duration(250 * time.Millisecond),
			MaxIntegration: duration.Duration(3 * time.Second),
			LowSignalY:     0.05,
		},
		Generator: GeneratorConfig{
			MinDelay:        duration.Duration(50 * time.Millisecond),
			MaxDelay:        duration.Duration(150 * time.Millisecond),
			AckDelay:        duration.Duration(10 * time.Millisecond),
			WatchdogTimeout: duration.Duration(8 * time.Second),
		},
	}
	switch name {
	case ProfileRealistic:
	case ProfileIdeal:
		c.Display.Gamma = [3]float64{2.4, 2.4, 2.4}
		c.Display.Gain = [3]float64{1, 1, 1}
		c.Display.NativeWhite = colorcore.D65
		c.Display.Primaries = colorcore.PrimariesBT709
		c.Display.ABLFullField = 1
		c.Display.ResponseTau = 0
		c.Display.WarmupDeficit = 0
		c.Display.WhiteDriftPerHour = colorcore.XY{}
		c.Meter.RelNoise = 0
		c.Meter.AbsNoise = 0
	case ProfileFast:
		// For automated end-to-end tests in real time.
		c.Meter.MinIntegration = duration.Duration(10 * time.Millisecond)
		c.Meter.MaxIntegration = duration.Duration(40 * time.Millisecond)
		c.Generator.MinDelay = duration.Duration(5 * time.Millisecond)
		c.Generator.MaxDelay = duration.Duration(20 * time.Millisecond)
		c.Generator.AckDelay = duration.Duration(time.Millisecond)
	case ProfileStress:
		c.Generator.MaxDelay = duration.Duration(400 * time.Millisecond)
		c.Faults = FaultConfig{
			AckDropProbability:          0.15,
			ExtraDelayProbability:       0.2,
			ExtraDelay:                  duration.Duration(1500 * time.Millisecond),
			TransientReadProbability:    0.05,
			GarbageReadProbability:      0.03,
			HangReadProbability:         0.02,
			DisconnectAfterReadings:     25,
			DisconnectDuration:          duration.Duration(3 * time.Second),
			GeneratorDisconnectAfter:    14,
			GeneratorDisconnectDuration: duration.Duration(2 * time.Second),
		}
	default:
		return Config{}, fmt.Errorf("simulator: unknown profile %q", name)
	}
	return c, c.Validate()
}

// Validate checks that a configuration is physically meaningful.
func (c Config) Validate() error {
	var errs []error
	check := func(ok bool, format string, args ...any) {
		if !ok {
			errs = append(errs, fmt.Errorf(format, args...))
		}
	}
	d := c.Display
	check(d.PeakLuminance > 0 && d.PeakLuminance <= 10000, "display peak luminance %v out of range", d.PeakLuminance)
	check(d.BlackLuminance >= 0 && d.BlackLuminance < d.PeakLuminance, "display black luminance %v out of range", d.BlackLuminance)
	for i := 0; i < 3; i++ {
		check(d.Gamma[i] >= 1 && d.Gamma[i] <= 4, "display gamma %v out of range", d.Gamma[i])
		check(d.Gain[i] > 0 && d.Gain[i] <= 2, "display gain %v out of range", d.Gain[i])
	}
	if _, err := colorcore.NormalizedPrimaryMatrix(d.Primaries, d.NativeWhite); err != nil {
		errs = append(errs, fmt.Errorf("display primaries/white: %w", err))
	}
	check(d.ABLFullField > 0 && d.ABLFullField <= 1, "ABL full-field factor %v out of range", d.ABLFullField)
	check(d.ABLStartPercent > 0 && d.ABLStartPercent <= 100, "ABL start %v out of range", d.ABLStartPercent)
	check(d.ResponseTau >= 0, "negative response time")
	check(d.WarmupDeficit >= 0 && d.WarmupDeficit < 0.5, "warm-up deficit %v out of range", d.WarmupDeficit)
	check(d.WarmupDeficit == 0 || d.WarmupTau > 0, "warm-up needs a positive time constant")
	m := c.Meter
	check(m.RelNoise >= 0 && m.RelNoise < 0.1, "meter relative noise %v out of range", m.RelNoise)
	check(m.AbsNoise >= 0 && m.AbsNoise < 1, "meter absolute noise %v out of range", m.AbsNoise)
	check(m.IntegrationK > 0, "meter integration constant must be positive")
	check(m.MinIntegration > 0 && m.MaxIntegration >= m.MinIntegration, "meter integration range invalid")
	check(m.LowSignalY >= 0, "meter low-signal floor must be non-negative")
	g := c.Generator
	check(g.MinDelay >= 0 && g.MaxDelay >= g.MinDelay, "generator delay range invalid")
	check(g.AckDelay >= 0, "negative ack delay")
	check(g.WatchdogTimeout > 0 && g.WatchdogTimeout.D() <= MaxWatchdogTimeout,
		"generator watchdog %v must be in (0, %v]", g.WatchdogTimeout, MaxWatchdogTimeout)
	f := c.Faults
	for _, p := range []float64{f.AckDropProbability, f.ExtraDelayProbability, f.TransientReadProbability, f.GarbageReadProbability, f.HangReadProbability} {
		check(p >= 0 && p <= 0.5, "fault probability %v outside [0, 0.5]", p)
	}
	check(f.ExtraDelay >= 0 && f.DisconnectDuration >= 0 && f.DisconnectAfterReadings >= 0 &&
		f.GeneratorDisconnectAfter >= 0 && f.GeneratorDisconnectDuration >= 0, "negative fault parameter")
	for _, v := range []float64{d.NativeWhite.X, d.NativeWhite.Y, d.WhiteDriftPerHour.X, d.WhiteDriftPerHour.Y} {
		check(!math.IsNaN(v) && !math.IsInf(v, 0), "non-finite display parameter")
	}
	return errors.Join(errs...)
}

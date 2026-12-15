// SPDX-License-Identifier: AGPL-3.0-only

// Package device defines the interfaces between the measurement engine and
// instruments (meters) and pattern generators. Real hardware adapters and
// the simulator implement the same interfaces.
package device

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/Media-manager52/DisplayLab/internal/colorcore"

	"github.com/Media-manager52/DisplayLab/internal/duration"
)

// Signal paths (see the specification, "Signalveje"). Every measurement
// records the path its pattern travelled.
const (
	SignalPathSimulated           = "simulated"
	SignalPathBrowser             = "browser_color_managed"
	SignalPathNative              = "native"
	SignalPathVerifiedHDMI        = "verified_reference_signal"
	IdlePatternID          uint64 = 0
)

// Pattern is a test signal. Values are normalised to [0, 1] and quantised to
// the pattern's bit depth before display; Code holds the quantised values.
type Pattern struct {
	ID              uint64     `json:"id"`
	RGB             [3]float64 `json:"rgb"`
	BitDepth        int        `json:"bitDepth"`
	Code            [3]int     `json:"code"`
	WindowPercent   float64    `json:"windowPercent"`
	BackgroundLevel float64    `json:"backgroundLevel"`
}

// NewGreyPattern returns a grey window pattern quantised to bitDepth.
func NewGreyPattern(id uint64, level float64, bitDepth int, windowPercent float64) (Pattern, error) {
	p := Pattern{ID: id, RGB: [3]float64{level, level, level}, BitDepth: bitDepth, WindowPercent: windowPercent}
	if err := p.quantise(); err != nil {
		return Pattern{}, err
	}
	return p, nil
}

func (p *Pattern) quantise() error {
	if p.BitDepth != 8 && p.BitDepth != 10 && p.BitDepth != 12 {
		return fmt.Errorf("device: unsupported bit depth %d", p.BitDepth)
	}
	if !(p.WindowPercent > 0 && p.WindowPercent <= 100) {
		return fmt.Errorf("device: window %v%% outside (0, 100]", p.WindowPercent)
	}
	if !(p.BackgroundLevel >= 0 && p.BackgroundLevel <= 1) {
		return fmt.Errorf("device: background level %v outside [0, 1]", p.BackgroundLevel)
	}
	maxCode := float64(int(1)<<p.BitDepth - 1)
	for i, v := range p.RGB {
		if !(v >= 0 && v <= 1) {
			return fmt.Errorf("device: channel value %v outside [0, 1]", v)
		}
		p.Code[i] = int(math.Round(v * maxCode))
	}
	return nil
}

// Signal returns the quantised, normalised signal actually displayed.
func (p Pattern) Signal() [3]float64 {
	maxCode := float64(int(1)<<p.BitDepth - 1)
	return [3]float64{float64(p.Code[0]) / maxCode, float64(p.Code[1]) / maxCode, float64(p.Code[2]) / maxCode}
}

// MeterInfo describes an instrument and its measurement configuration.
type MeterInfo struct {
	Kind       string `json:"kind"`
	Model      string `json:"model"`
	Serial     string `json:"serial"`
	Simulated  bool   `json:"simulated"`
	Observer   string `json:"observer"`
	Correction string `json:"correction"`
	Software   string `json:"software"`
	// LowSignalY is the luminance (cd/m²) below which the instrument's
	// chromaticity is not trustworthy.
	LowSignalY float64 `json:"lowSignalY"`
}

// Reading is one instrument reading.
type Reading struct {
	XYZ   colorcore.XYZ `json:"xyz"`
	Start time.Time     `json:"start"`
	End   time.Time     `json:"end"`
	// Truth is set only by the simulator: the pattern IDs on screen at the
	// start and end of the integration. Tests use it to prove that no
	// measurement is attributed to the wrong pattern.
	Truth *SimTruth `json:"-"`
}

// SimTruth is simulator ground truth for a reading.
type SimTruth struct {
	PatternAtStart uint64
	PatternAtEnd   uint64
}

// Meter is a light-measuring instrument. Implementations must be safe for
// use by one caller at a time; the engine holds an exclusive lock.
type Meter interface {
	Info() MeterInfo
	// Check reports whether the instrument is connected and responding,
	// without taking a reading.
	Check(ctx context.Context) error
	Read(ctx context.Context) (Reading, error)
}

// MaxWatchdogTimeout is the specification's maximum reaction time of a
// generator's watchdog: without contact from the backend for this long it
// must show its idle (dark) screen.
const MaxWatchdogTimeout = 10 * time.Second

// GeneratorInfo describes a pattern generator.
type GeneratorInfo struct {
	Kind       string `json:"kind"`
	Model      string `json:"model"`
	Simulated  bool   `json:"simulated"`
	SignalPath string `json:"signalPath"`
	// WatchdogTimeout is the generator's own limit: without contact from
	// the backend for this long it shows the idle (dark) screen.
	WatchdogTimeout duration.Duration `json:"watchdogTimeout"`
}

// Ack confirms that a generator has processed a pattern.
type Ack struct {
	PatternID uint64    `json:"patternId"`
	ShownAt   time.Time `json:"shownAt"`
}

// GeneratorStatus is what the generator reports it is showing.
type GeneratorStatus struct {
	PatternID uint64    `json:"patternId"`
	Idle      bool      `json:"idle"`
	At        time.Time `json:"at"`
}

// PatternSink is a pattern generator: it shows test patterns. Every call
// counts as contact for the generator's watchdog.
type PatternSink interface {
	Info() GeneratorInfo
	// Show asks the generator to display p. It returns once the request is
	// sent, not when the pattern is visible.
	Show(ctx context.Context, p Pattern) error
	// AwaitAck waits until the generator confirms pattern id or the timeout
	// elapses (ErrAckTimeout). Acknowledgements for other IDs are ignored.
	AwaitAck(ctx context.Context, id uint64, timeout time.Duration) (Ack, error)
	Status(ctx context.Context) (GeneratorStatus, error)
	Heartbeat(ctx context.Context) error
	// Idle shows the dark idle screen.
	Idle(ctx context.Context) error
}

// Errors reported by devices.
var (
	// ErrDisconnected means the device is unavailable until reconnected.
	ErrDisconnected = errors.New("device: disconnected")
	// ErrTransient is a one-off failure; the operation may be retried.
	ErrTransient = errors.New("device: transient failure")
	// ErrAckTimeout means the generator did not confirm a pattern in time.
	ErrAckTimeout = errors.New("device: pattern not acknowledged")
)

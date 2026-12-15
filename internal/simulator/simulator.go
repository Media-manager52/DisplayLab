// SPDX-License-Identifier: AGPL-3.0-only

// Package simulator provides a deterministic simulated display, colorimeter
// and pattern generator for development and automated tests. Every reading
// it produces is marked as simulated.
//
// The simulator evolves lazily: whenever it is queried it advances its
// state to the current time, processing pattern activations and watchdog
// timeouts in time order. All randomness comes from seeded PCG streams that
// are consumed in a fixed order, so equal configurations driven by the same
// calls at the same times (for example inside testing/synctest) reproduce
// readings bit for bit.
package simulator

import (
	"context"
	"math"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/Media-manager52/DisplayLab/internal/colorcore"
	"github.com/Media-manager52/DisplayLab/internal/device"
)

// Software identifies the simulator in measurement context records.
const Software = "displaylab-simulator/1"

// Independent random streams, so that a change in one subsystem does not
// perturb the others.
const (
	streamMeterNoise = 1 + iota
	streamMeterFaults
	streamGenerator
)

type segment struct {
	start   time.Time
	pattern device.Pattern
	idle    bool
	prev    colorcore.XYZ // true XYZ at the moment the segment started
}

type pending struct {
	pattern    device.Pattern
	activateAt time.Time
	ackAt      time.Time // zero when the acknowledgement is dropped
}

const maxSegments = 64

// Sim is a simulated display with an attached meter and generator.
type Sim struct {
	mu  sync.Mutex
	cfg Config
	npm colorcore.Mat3

	start time.Time

	meterRNG *rand.Rand
	faultRNG *rand.Rand
	genRNG   *rand.Rand

	segments    []segment
	queue       []pending
	acks        []device.Ack
	lastContact time.Time
	lastQueued  time.Time

	readings          int
	disconnected      bool
	disconnectedUntil time.Time
	disconnectUsed    bool
	shows             int
	genDownUntil      time.Time
	genDisconnectUsed bool
}

// New creates a simulator. The display starts showing the idle screen.
func New(cfg Config) (*Sim, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	npm, err := colorcore.NormalizedPrimaryMatrix(cfg.Display.Primaries, cfg.Display.NativeWhite)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	s := &Sim{
		cfg:         cfg,
		npm:         npm,
		start:       now,
		meterRNG:    rand.New(rand.NewPCG(cfg.Seed, streamMeterNoise)),
		faultRNG:    rand.New(rand.NewPCG(cfg.Seed, streamMeterFaults)),
		genRNG:      rand.New(rand.NewPCG(cfg.Seed, streamGenerator)),
		lastContact: now,
	}
	s.segments = []segment{{start: now, pattern: idlePattern(), idle: true, prev: s.steady(idlePattern(), now)}}
	return s, nil
}

// Config returns the simulator configuration.
func (s *Sim) Config() Config { return s.cfg }

func idlePattern() device.Pattern {
	p, _ := device.NewGreyPattern(device.IdlePatternID, 0, 8, 100)
	return p
}

// Meter returns the simulated colorimeter.
func (s *Sim) Meter() device.Meter { return (*simMeter)(s) }

// Generator returns the simulated pattern generator.
func (s *Sim) Generator() device.PatternSink { return (*simGenerator)(s) }

// Snapshot describes the simulator state for diagnostics and the UI.
type Snapshot struct {
	PatternID       uint64    `json:"patternId"`
	Idle            bool      `json:"idle"`
	MeterConnected  bool      `json:"meterConnected"`
	Readings        int       `json:"readings"`
	LastContact     time.Time `json:"lastContact"`
	TrueLuminanceCd float64   `json:"trueLuminance"`
}

// Snapshot returns the current state.
func (s *Sim) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.advance(now)
	seg := s.segments[len(s.segments)-1]
	return Snapshot{
		PatternID:       seg.pattern.ID,
		Idle:            seg.idle,
		MeterConnected:  !s.disconnected || !now.Before(s.disconnectedUntil),
		Readings:        s.readings,
		LastContact:     s.lastContact,
		TrueLuminanceCd: s.trueAt(now).Y,
	}
}

// advance processes pattern activations and watchdog timeouts up to now.
// Callers hold s.mu.
func (s *Sim) advance(now time.Time) {
	for {
		cur := s.segments[len(s.segments)-1]
		var next time.Time
		activation := false
		if len(s.queue) > 0 {
			next, activation = s.queue[0].activateAt, true
		}
		if !cur.idle {
			wd := s.lastContact.Add(s.cfg.Generator.WatchdogTimeout.D())
			if next.IsZero() || wd.Before(next) {
				next, activation = wd, false
			}
		}
		if next.IsZero() || next.After(now) {
			return
		}
		prev := s.trueAt(next)
		if activation {
			p := s.queue[0]
			s.queue = s.queue[1:]
			s.pushSegment(segment{start: next, pattern: p.pattern, prev: prev})
			if !p.ackAt.IsZero() {
				s.acks = append(s.acks, device.Ack{PatternID: p.pattern.ID, ShownAt: p.ackAt})
				if len(s.acks) > 64 {
					s.acks = s.acks[len(s.acks)-64:]
				}
			}
		} else {
			// Watchdog: no contact for too long. Show the idle screen and
			// abandon anything still queued.
			s.queue = nil
			s.pushSegment(segment{start: next, pattern: idlePattern(), idle: true, prev: prev})
		}
	}
}

func (s *Sim) pushSegment(seg segment) {
	s.segments = append(s.segments, seg)
	if len(s.segments) > maxSegments {
		s.segments = append([]segment(nil), s.segments[len(s.segments)-maxSegments:]...)
	}
}

func (s *Sim) contact(now time.Time) {
	if now.After(s.lastContact) {
		s.lastContact = now
	}
}

// segmentAt returns the display segment active at t.
func (s *Sim) segmentAt(t time.Time) segment {
	for i := len(s.segments) - 1; i >= 0; i-- {
		if !s.segments[i].start.After(t) {
			return s.segments[i]
		}
	}
	return s.segments[0]
}

// trueAt returns the true XYZ on screen at t, including panel response.
func (s *Sim) trueAt(t time.Time) colorcore.XYZ {
	seg := s.segmentAt(t)
	target := s.steady(seg.pattern, t)
	tau := s.cfg.Display.ResponseTau.D()
	if tau <= 0 {
		return target
	}
	k := math.Exp(-float64(t.Sub(seg.start)) / float64(tau))
	return colorcore.XYZ{
		X: target.X + (seg.prev.X-target.X)*k,
		Y: target.Y + (seg.prev.Y-target.Y)*k,
		Z: target.Z + (seg.prev.Z-target.Z)*k,
	}
}

// steady returns the settled XYZ of pattern p at time t.
func (s *Sim) steady(p device.Pattern, t time.Time) colorcore.XYZ {
	d := s.cfg.Display
	sig := p.Signal()
	var lin colorcore.Vec3
	for i := 0; i < 3; i++ {
		lin[i] = d.Gain[i] * math.Pow(sig[i], d.Gamma[i])
	}
	peak := d.PeakLuminance * s.abl(p.WindowPercent) * s.warmup(t)
	v := s.npm.MulVec(lin)
	c := colorcore.XYZ{X: v[0] * peak, Y: v[1] * peak, Z: v[2] * peak}
	black, _ := colorcore.XYYToXYZ(d.NativeWhite, d.BlackLuminance)
	c = colorcore.XYZ{X: c.X + black.X, Y: c.Y + black.Y, Z: c.Z + black.Z}
	return s.drift(c, t)
}

func (s *Sim) abl(window float64) float64 {
	d := s.cfg.Display
	if window <= d.ABLStartPercent || d.ABLFullField >= 1 {
		return 1
	}
	f := (window - d.ABLStartPercent) / (100 - d.ABLStartPercent)
	return 1 - f*(1-d.ABLFullField)
}

func (s *Sim) warmup(t time.Time) float64 {
	d := s.cfg.Display
	if d.WarmupDeficit == 0 {
		return 1
	}
	return 1 - d.WarmupDeficit*math.Exp(-float64(t.Sub(s.start))/float64(d.WarmupTau.D()))
}

func (s *Sim) drift(c colorcore.XYZ, t time.Time) colorcore.XYZ {
	d := s.cfg.Display.WhiteDriftPerHour
	if d == (colorcore.XY{}) {
		return c
	}
	xy, ok := colorcore.XYZToXY(c)
	if !ok {
		return c
	}
	h := t.Sub(s.start).Hours()
	out, ok := colorcore.XYYToXYZ(colorcore.XY{X: xy.X + d.X*h, Y: xy.Y + d.Y*h}, c.Y)
	if !ok {
		return c
	}
	return out
}

// sleep waits for d or until ctx is done.
func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func uniformDuration(r *rand.Rand, lo, hi time.Duration) time.Duration {
	if hi <= lo {
		return lo
	}
	return lo + time.Duration(r.Float64()*float64(hi-lo))
}

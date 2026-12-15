// SPDX-License-Identifier: AGPL-3.0-only

package simulator

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/Media-manager52/DisplayLab/internal/colorcore"
	"github.com/Media-manager52/DisplayLab/internal/device"
)

type simMeter Sim

func (m *simMeter) sim() *Sim { return (*Sim)(m) }

func (m *simMeter) Info() device.MeterInfo {
	c := m.cfg.Meter
	return device.MeterInfo{
		Kind:       "simulator",
		Model:      c.Model,
		Serial:     c.Serial,
		Simulated:  true,
		Observer:   "CIE1931_2",
		Correction: "",
		Software:   Software,
		LowSignalY: c.LowSignalY,
	}
}

// meterDown updates and reports the meter's simulated disconnection.
func (s *Sim) meterDown(now time.Time) bool {
	if s.disconnected && !now.Before(s.disconnectedUntil) {
		s.disconnected = false
	}
	return s.disconnected
}

// Check implements device.Meter.
func (m *simMeter) Check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s := m.sim()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.meterDown(time.Now()) {
		return fmt.Errorf("simulated meter: %w", device.ErrDisconnected)
	}
	return nil
}

// Read integrates the simulated screen over an adaptive integration time and
// adds seeded noise. Faults are injected according to the configuration.
func (m *simMeter) Read(ctx context.Context) (device.Reading, error) {
	s := m.sim()
	s.mu.Lock()
	now := time.Now()
	s.advance(now)
	f := s.cfg.Faults
	if !s.disconnectUsed && f.DisconnectAfterReadings > 0 && s.readings >= f.DisconnectAfterReadings {
		s.disconnectUsed = true
		s.disconnected = true
		s.disconnectedUntil = now.Add(f.DisconnectDuration.D())
	}
	if s.meterDown(now) {
		s.mu.Unlock()
		return device.Reading{}, fmt.Errorf("simulated meter: %w", device.ErrDisconnected)
	}
	// Draw every fault variate on every read so the stream advances by the
	// same amount whatever happens.
	hang := s.faultRNG.Float64() < f.HangReadProbability
	transient := s.faultRNG.Float64() < f.TransientReadProbability
	garbage := s.faultRNG.Float64() < f.GarbageReadProbability
	var noise [6]float64
	for i := range noise {
		noise[i] = s.meterRNG.NormFloat64()
	}
	tint := s.integrationTime(s.trueAt(now).Y)
	s.readings++
	s.mu.Unlock()

	if hang {
		<-ctx.Done()
		return device.Reading{}, ctx.Err()
	}
	if transient {
		if err := sleep(ctx, tint/2); err != nil {
			return device.Reading{}, err
		}
		return device.Reading{}, fmt.Errorf("simulated meter: %w: read error", device.ErrTransient)
	}
	if err := sleep(ctx, tint); err != nil {
		return device.Reading{}, err
	}

	s.mu.Lock()
	end := now.Add(tint)
	s.advance(end)
	avg := s.integrate(now, end)
	truth := &device.SimTruth{
		PatternAtStart: s.segmentAt(now).pattern.ID,
		PatternAtEnd:   s.segmentAt(end).pattern.ID,
	}
	s.mu.Unlock()

	c := s.cfg.Meter
	r := device.Reading{
		XYZ: colorcore.XYZ{
			X: avg.X*(1+c.RelNoise*noise[0]) + c.AbsNoise*noise[3],
			Y: avg.Y*(1+c.RelNoise*noise[1]) + c.AbsNoise*noise[4],
			Z: avg.Z*(1+c.RelNoise*noise[2]) + c.AbsNoise*noise[5],
		},
		Start: now,
		End:   end,
		Truth: truth,
	}
	if garbage {
		r.XYZ.X = math.NaN()
	}
	return r, nil
}

func (s *Sim) integrationTime(y float64) time.Duration {
	c := s.cfg.Meter
	t := time.Duration(c.IntegrationK / math.Max(y, 1e-6) * float64(time.Second))
	return min(max(t, c.MinIntegration.D()), c.MaxIntegration.D())
}

// integrate averages the true XYZ over [a, b] with Simpson's rule on each
// display segment.
func (s *Sim) integrate(a, b time.Time) colorcore.XYZ {
	const n = 16 // even number of Simpson intervals
	total := b.Sub(a)
	if total <= 0 {
		return s.trueAt(a)
	}
	var sum colorcore.XYZ
	h := total / n
	for i := 0; i <= n; i++ {
		w := 2.0
		switch {
		case i == 0 || i == n:
			w = 1
		case i%2 == 1:
			w = 4
		}
		v := s.trueAt(a.Add(time.Duration(i) * h))
		sum.X += w * v.X
		sum.Y += w * v.Y
		sum.Z += w * v.Z
	}
	return sum.Scale(1.0 / (3 * n))
}

type simGenerator Sim

func (g *simGenerator) sim() *Sim { return (*Sim)(g) }

func (g *simGenerator) Info() device.GeneratorInfo {
	return device.GeneratorInfo{
		Kind:            "simulator",
		Model:           "DisplayLab simulated pattern generator",
		Simulated:       true,
		SignalPath:      device.SignalPathSimulated,
		WatchdogTimeout: g.cfg.Generator.WatchdogTimeout,
	}
}

// genDown reports whether the simulated generator connection is down.
func (s *Sim) genDown(now time.Time) bool { return now.Before(s.genDownUntil) }

var errGeneratorDown = fmt.Errorf("simulated generator: %w", device.ErrDisconnected)

func (g *simGenerator) Show(ctx context.Context, p device.Pattern) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s := g.sim()
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.advance(now)
	f := s.cfg.Faults
	if !s.genDisconnectUsed && f.GeneratorDisconnectAfter > 0 && s.shows >= f.GeneratorDisconnectAfter {
		s.genDisconnectUsed = true
		s.genDownUntil = now.Add(f.GeneratorDisconnectDuration.D())
	}
	if s.genDown(now) {
		return errGeneratorDown
	}
	s.shows++
	s.contact(now)
	gc, f := s.cfg.Generator, s.cfg.Faults
	delay := uniformDuration(s.genRNG, gc.MinDelay.D(), gc.MaxDelay.D())
	if s.genRNG.Float64() < f.ExtraDelayProbability {
		delay += f.ExtraDelay.D()
	}
	drop := s.genRNG.Float64() < f.AckDropProbability
	at := now.Add(delay)
	if at.Before(s.lastQueued) {
		at = s.lastQueued // the generator processes requests in order
	}
	s.lastQueued = at
	item := pending{pattern: p, activateAt: at}
	if !drop {
		item.ackAt = at.Add(gc.AckDelay.D())
	}
	s.queue = append(s.queue, item)
	return nil
}

func (g *simGenerator) AwaitAck(ctx context.Context, id uint64, timeout time.Duration) (device.Ack, error) {
	s := g.sim()
	deadline := time.Now().Add(timeout)
	for {
		s.mu.Lock()
		now := time.Now()
		s.advance(now)
		if s.genDown(now) {
			s.mu.Unlock()
			return device.Ack{}, errGeneratorDown
		}
		s.contact(now)
		for _, a := range s.acks {
			if a.PatternID == id && !a.ShownAt.After(now) {
				s.mu.Unlock()
				return a, nil
			}
		}
		wake := deadline
		for _, p := range s.queue {
			if p.pattern.ID == id && !p.ackAt.IsZero() && p.ackAt.Before(wake) {
				wake = p.ackAt
			}
		}
		for _, a := range s.acks {
			if a.PatternID == id && a.ShownAt.Before(wake) {
				wake = a.ShownAt
			}
		}
		s.mu.Unlock()
		if !now.Before(deadline) {
			return device.Ack{}, fmt.Errorf("simulated generator: pattern %d: %w", id, device.ErrAckTimeout)
		}
		if err := sleep(ctx, wake.Sub(now)); err != nil {
			return device.Ack{}, err
		}
	}
}

func (g *simGenerator) Status(ctx context.Context) (device.GeneratorStatus, error) {
	if err := ctx.Err(); err != nil {
		return device.GeneratorStatus{}, err
	}
	s := g.sim()
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.advance(now)
	if s.genDown(now) {
		return device.GeneratorStatus{}, errGeneratorDown
	}
	s.contact(now)
	seg := s.segments[len(s.segments)-1]
	return device.GeneratorStatus{PatternID: seg.pattern.ID, Idle: seg.idle, At: now}, nil
}

func (g *simGenerator) Heartbeat(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s := g.sim()
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.advance(now)
	if s.genDown(now) {
		return errGeneratorDown
	}
	s.contact(now)
	return nil
}

func (g *simGenerator) Idle(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s := g.sim()
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.advance(now)
	if s.genDown(now) {
		// The generator's own watchdog shows the idle screen anyway.
		return errGeneratorDown
	}
	s.contact(now)
	s.queue = nil
	s.lastQueued = time.Time{}
	if !s.segments[len(s.segments)-1].idle {
		s.pushSegment(segment{start: now, pattern: idlePattern(), idle: true, prev: s.trueAt(now)})
	}
	return nil
}

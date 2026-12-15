// SPDX-License-Identifier: AGPL-3.0-only

package simulator

import (
	"context"
	"errors"
	"github.com/Media-manager52/DisplayLab/internal/duration"
	"math"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Media-manager52/DisplayLab/internal/colorcore"
	"github.com/Media-manager52/DisplayLab/internal/device"
	"github.com/Media-manager52/DisplayLab/internal/testutil"
)

func mustProfile(t *testing.T, name string, seed uint64) Config {
	t.Helper()
	c, err := Profile(name, seed)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func grey(t *testing.T, id uint64, level, window float64) device.Pattern {
	t.Helper()
	p, err := device.NewGreyPattern(id, level, 10, window)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// show displays p and waits for its acknowledgement plus settling time.
func show(t *testing.T, s *Sim, p device.Pattern) {
	t.Helper()
	ctx := context.Background()
	if err := s.Generator().Show(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Generator().AwaitAck(ctx, p.ID, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
}

func runSequence(t *testing.T, cfg Config) []colorcore.XYZ {
	var out []colorcore.XYZ
	synctest.Test(t, func(t *testing.T) {
		s, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		for i, level := range []float64{1, 0.5, 0.1, 0} {
			show(t, s, grey(t, uint64(i+1), level, 10))
			for j := 0; j < 3; j++ {
				r, err := s.Meter().Read(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				out = append(out, r.XYZ)
			}
		}
	})
	return out
}

func TestDeterministicReadings(t *testing.T) {
	cfg := mustProfile(t, ProfileRealistic, 42)
	a := runSequence(t, cfg)
	b := runSequence(t, cfg)
	if len(a) != len(b) || len(a) == 0 {
		t.Fatalf("unexpected lengths %d, %d", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("reading %d differs: %+v vs %+v", i, a[i], b[i])
		}
	}
	c := runSequence(t, mustProfile(t, ProfileRealistic, 43))
	same := true
	for i := range a {
		if a[i] != c[i] {
			same = false
		}
	}
	if same {
		t.Fatal("different seeds produced identical noise")
	}
}

func TestIdealDisplayMatchesTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, err := New(mustProfile(t, ProfileIdeal, 1))
		if err != nil {
			t.Fatal(err)
		}
		show(t, s, grey(t, 1, 1, 10))
		r, err := s.Meter().Read(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		testutil.Close(t, "Y", r.XYZ.Y, 150, 1e-9, 1e-9)
		xy, _ := colorcore.XYZToXY(r.XYZ)
		testutil.Close(t, "x", xy.X, colorcore.D65.X, 1e-9, 1e-12)
		testutil.Close(t, "y", xy.Y, colorcore.D65.Y, 1e-9, 1e-12)
		if r.Truth == nil || r.Truth.PatternAtStart != 1 || r.Truth.PatternAtEnd != 1 {
			t.Fatalf("unexpected truth %+v", r.Truth)
		}
	})
}

func TestABLReducesFullField(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := New(mustProfile(t, ProfileRealistic, 1))
		show(t, s, grey(t, 1, 1, 10))
		small, _ := s.Meter().Read(context.Background())
		show(t, s, grey(t, 2, 1, 100))
		full, _ := s.Meter().Read(context.Background())
		if ratio := full.XYZ.Y / small.XYZ.Y; math.Abs(ratio-0.72) > 0.01 {
			t.Fatalf("full-field ratio %v, want ≈ 0.72", ratio)
		}
	})
}

func TestReadingBeforeActivationSeesOldPattern(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := mustProfile(t, ProfileIdeal, 1)
		cfg.Generator.MinDelay = duration.Duration(2 * time.Second)
		cfg.Generator.MaxDelay = duration.Duration(2 * time.Second)
		s, _ := New(cfg)
		ctx := context.Background()
		if err := s.Generator().Show(ctx, grey(t, 7, 1, 10)); err != nil {
			t.Fatal(err)
		}
		r, err := s.Meter().Read(ctx) // starts immediately, pattern not yet shown
		if err != nil {
			t.Fatal(err)
		}
		if r.Truth.PatternAtStart != device.IdlePatternID {
			t.Fatalf("reading attributed to %d before activation", r.Truth.PatternAtStart)
		}
		if _, err := s.Generator().AwaitAck(ctx, 7, 5*time.Second); err != nil {
			t.Fatal(err)
		}
		st, _ := s.Generator().Status(ctx)
		if st.PatternID != 7 || st.Idle {
			t.Fatalf("status %+v after ack", st)
		}
	})
}

func TestWatchdogShowsIdleWithinLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := New(mustProfile(t, ProfileRealistic, 1))
		show(t, s, grey(t, 1, 1, 100))
		ctx := context.Background()
		if err := s.Generator().Heartbeat(ctx); err != nil {
			t.Fatal(err)
		}
		lastContact := time.Now()
		time.Sleep(s.cfg.Generator.WatchdogTimeout.D() - time.Millisecond)
		if snap := s.Snapshot(); snap.Idle {
			t.Fatal("generator went idle before its watchdog timeout")
		}
		time.Sleep(MaxWatchdogTimeout - time.Since(lastContact))
		snap := s.Snapshot()
		if !snap.Idle || snap.PatternID != device.IdlePatternID {
			t.Fatalf("generator not idle %v after last contact: %+v", time.Since(lastContact), snap)
		}
		// The idle screen is dark.
		time.Sleep(time.Second)
		if y := s.Snapshot().TrueLuminanceCd; y > 0.01 {
			t.Fatalf("idle screen luminance %v", y)
		}
		// Contact alone does not resume the old pattern.
		if err := s.Generator().Heartbeat(ctx); err != nil {
			t.Fatal(err)
		}
		if st, _ := s.Generator().Status(ctx); !st.Idle {
			t.Fatal("heartbeat resumed a pattern")
		}
	})
}

func TestHeartbeatKeepsPatternAlive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := New(mustProfile(t, ProfileRealistic, 1))
		show(t, s, grey(t, 1, 1, 10))
		for i := 0; i < 10; i++ {
			time.Sleep(5 * time.Second)
			if err := s.Generator().Heartbeat(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		if s.Snapshot().Idle {
			t.Fatal("generator idled despite heartbeats")
		}
	})
}

func TestDroppedAckTimesOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := mustProfile(t, ProfileIdeal, 1)
		cfg.Faults.AckDropProbability = 0.5
		s, _ := New(cfg)
		ctx := context.Background()
		var timeouts, acks int
		for id := uint64(1); id <= 40; id++ {
			_ = s.Generator().Show(ctx, grey(t, id, 0.5, 10))
			_, err := s.Generator().AwaitAck(ctx, id, time.Second)
			switch {
			case err == nil:
				acks++
			case errors.Is(err, device.ErrAckTimeout):
				timeouts++
			default:
				t.Fatal(err)
			}
		}
		if timeouts == 0 || acks == 0 {
			t.Fatalf("acks %d, timeouts %d: fault injection not effective", acks, timeouts)
		}
	})
}

func TestMeterFaults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := mustProfile(t, ProfileIdeal, 3)
		cfg.Faults.DisconnectAfterReadings = 2
		cfg.Faults.DisconnectDuration = duration.Duration(3 * time.Second)
		s, _ := New(cfg)
		ctx := context.Background()
		show(t, s, grey(t, 1, 1, 10))
		for i := 0; i < 2; i++ {
			if _, err := s.Meter().Read(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.Meter().Read(ctx); !errors.Is(err, device.ErrDisconnected) {
			t.Fatalf("expected disconnect, got %v", err)
		}
		_ = s.Generator().Heartbeat(ctx)
		time.Sleep(3 * time.Second)
		if _, err := s.Meter().Read(ctx); err != nil {
			t.Fatalf("meter did not reconnect: %v", err)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		cfg := mustProfile(t, ProfileIdeal, 4)
		cfg.Faults.HangReadProbability = 0.5
		cfg.Faults.GarbageReadProbability = 0.5
		cfg.Faults.TransientReadProbability = 0.5
		s, _ := New(cfg)
		var hung, garbage, transient int
		for i := 0; i < 60; i++ {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			r, err := s.Meter().Read(ctx)
			cancel()
			_ = s.Generator().Heartbeat(context.Background())
			switch {
			case errors.Is(err, context.DeadlineExceeded):
				hung++
			case errors.Is(err, device.ErrTransient):
				transient++
			case err == nil && math.IsNaN(r.XYZ.X):
				garbage++
			case err != nil:
				t.Fatal(err)
			}
		}
		if hung == 0 || garbage == 0 || transient == 0 {
			t.Fatalf("hung %d, garbage %d, transient %d", hung, garbage, transient)
		}
	})
}

func TestConfigValidation(t *testing.T) {
	for _, p := range Profiles() {
		if _, err := Profile(p, 1); err != nil {
			t.Errorf("profile %s invalid: %v", p, err)
		}
	}
	if _, err := Profile("nope", 1); err == nil {
		t.Error("unknown profile accepted")
	}
	c := mustProfile(t, ProfileRealistic, 1)
	c.Generator.WatchdogTimeout = duration.Duration(11 * time.Second)
	if c.Validate() == nil {
		t.Error("watchdog above the 10 s limit accepted")
	}
	c = mustProfile(t, ProfileRealistic, 1)
	c.Faults.AckDropProbability = 0.9
	if c.Validate() == nil {
		t.Error("absurd fault probability accepted")
	}
}

func TestInfoMarksSimulated(t *testing.T) {
	s, _ := New(mustProfile(t, ProfileRealistic, 1))
	if !s.Meter().Info().Simulated || !s.Generator().Info().Simulated {
		t.Fatal("simulated devices must report Simulated")
	}
	if s.Generator().Info().SignalPath != device.SignalPathSimulated {
		t.Fatal("simulated generator must report the simulated signal path")
	}
}

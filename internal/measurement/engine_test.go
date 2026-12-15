// SPDX-License-Identifier: AGPL-3.0-only

package measurement

import (
	"context"
	"database/sql"
	"errors"
	"github.com/Media-manager52/DisplayLab/internal/duration"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Media-manager52/DisplayLab/internal/device"
	"github.com/Media-manager52/DisplayLab/internal/events"
	"github.com/Media-manager52/DisplayLab/internal/model"
	"github.com/Media-manager52/DisplayLab/internal/simulator"
	"github.com/Media-manager52/DisplayLab/internal/storage"
)

// recordingProvider wraps the simulator provider and remembers simulator
// ground truth for every reading, keyed by its start time.
type recordingProvider struct {
	*SimulatorProvider
	mu     sync.Mutex
	truths map[time.Time]device.SimTruth
	tweak  func(*simulator.Config)
	// final holds each released simulator's state at release time.
	final map[string]simulator.Snapshot
}

func (p *recordingProvider) Release(id string) {
	snap, ok := p.SimulatorProvider.Snapshot(id)
	p.SimulatorProvider.Release(id)
	if ok {
		p.mu.Lock()
		if p.final == nil {
			p.final = map[string]simulator.Snapshot{}
		}
		p.final[id] = snap
		p.mu.Unlock()
	}
}

func (p *recordingProvider) finalSnapshot(id string) (simulator.Snapshot, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	snap, ok := p.final[id]
	return snap, ok
}

func (p *recordingProvider) Describe(req GrayscaleRequest) (model.SessionContext, error) {
	c, err := p.SimulatorProvider.Describe(req)
	if err == nil && p.tweak != nil {
		p.tweak(c.Simulator)
		if err := c.Simulator.Validate(); err != nil {
			return model.SessionContext{}, err
		}
	}
	return c, err
}

func (p *recordingProvider) Devices(s model.Session) (Devices, error) {
	d, err := p.SimulatorProvider.Devices(s)
	if err != nil {
		return d, err
	}
	d.Meter = &recordingMeter{Meter: d.Meter, p: p}
	return d, nil
}

type recordingMeter struct {
	device.Meter
	p *recordingProvider
}

func (m *recordingMeter) Read(ctx context.Context) (device.Reading, error) {
	r, err := m.Meter.Read(ctx)
	if err == nil && r.Truth != nil {
		m.p.mu.Lock()
		m.p.truths[r.Start.UTC()] = *r.Truth
		m.p.mu.Unlock()
	}
	return r, err
}

type harness struct {
	t      *testing.T
	path   string
	store  *storage.Store
	bus    *events.Bus
	prov   *recordingProvider
	engine *Engine
}

func newHarness(t *testing.T, tweak func(*simulator.Config)) *harness {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	store, err := storage.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	bus := events.NewBus(0)
	prov := &recordingProvider{SimulatorProvider: NewSimulatorProvider(), truths: map[time.Time]device.SimTruth{}, tweak: tweak}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &harness{t: t, path: path, store: store, bus: bus, prov: prov, engine: New(store, bus, prov, log, "test")}
}

// exec runs SQL on the harness database through a separate connection,
// to simulate storage faults underneath the engine.
func (h *harness) exec(query string) {
	h.t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(h.path))
	if err != nil {
		h.t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(query); err != nil {
		h.t.Fatal(err)
	}
}

// restart replaces the engine, as a new DisplayLab process would.
func (h *harness) restart() {
	h.engine = New(h.store, h.bus, h.prov, slog.New(slog.NewTextHandler(io.Discard, nil)), "test")
}

func (h *harness) create(profile string, points int) model.Session {
	h.t.Helper()
	req := GrayscaleRequest{Points: points}
	req.Simulator.Profile = profile
	req.Simulator.Seed = 7
	s, err := h.engine.CreateGrayscale(context.Background(), req, "test")
	if err != nil {
		h.t.Fatal(err)
	}
	return s
}

// waitFor polls (in virtual time) until cond holds or a virtual hour passes.
func (h *harness) waitFor(what string, cond func() bool) {
	h.t.Helper()
	for i := 0; i < 3600*4; i++ {
		if cond() {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	h.t.Fatalf("timed out waiting for %s", what)
}

func (h *harness) state(id string) model.Session {
	h.t.Helper()
	s, err := h.store.GetSession(context.Background(), id)
	if err != nil {
		h.t.Fatal(err)
	}
	return s
}

func (h *harness) waitStopped(id string) model.Session {
	h.t.Helper()
	h.waitFor("session to stop", func() bool {
		_, active := h.engine.Active()
		return !active && h.state(id).State != model.StateRunning
	})
	return h.state(id)
}

func (h *harness) measurements(id string) []model.Measurement {
	h.t.Helper()
	ms, err := h.store.Measurements(context.Background(), id)
	if err != nil {
		h.t.Fatal(err)
	}
	return ms
}

// checkAttribution proves that every stored reading was taken while the
// measurement's own pattern was on screen for the whole integration.
func (h *harness) checkAttribution(ms []model.Measurement) {
	h.t.Helper()
	h.prov.mu.Lock()
	defer h.prov.mu.Unlock()
	for _, m := range ms {
		rs, err := h.store.Readings(context.Background(), m.ID)
		if err != nil {
			h.t.Fatal(err)
		}
		if len(rs) == 0 {
			h.t.Fatalf("measurement %d has no readings", m.ID)
		}
		for _, r := range rs {
			truth, ok := h.prov.truths[r.Start.UTC()]
			if !ok {
				h.t.Fatalf("no ground truth for reading at %v", r.Start)
			}
			if truth.PatternAtStart != m.Pattern.ID || truth.PatternAtEnd != m.Pattern.ID {
				h.t.Fatalf("step %d reading %d attributed to pattern %d but screen showed %d→%d",
					m.StepIndex, r.Seq, m.Pattern.ID, truth.PatternAtStart, truth.PatternAtEnd)
			}
			if !r.Simulated {
				h.t.Fatal("simulated reading not marked as simulated")
			}
		}
	}
}

func (h *harness) checkComplete(s model.Session) []model.Measurement {
	h.t.Helper()
	ms := h.measurements(s.ID)
	if len(ms) != len(s.Plan.Steps) {
		h.t.Fatalf("%d measurements for %d steps", len(ms), len(s.Plan.Steps))
	}
	seen := map[int]bool{}
	for _, m := range ms {
		if seen[m.StepIndex] {
			h.t.Fatalf("step %d measured twice", m.StepIndex)
		}
		seen[m.StepIndex] = true
		if !m.Simulated || !m.Context.Simulated || m.Context.SignalPath != device.SignalPathSimulated {
			h.t.Fatalf("measurement %d not marked as simulated", m.ID)
		}
	}
	return ms
}

func TestSweepCompletesWithCorrectAttribution(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, nil)
		s := h.create(simulator.ProfileRealistic, 20)
		if _, err := h.engine.Start(context.Background(), s.ID); err != nil {
			t.Fatal(err)
		}
		final := h.waitStopped(s.ID)
		if final.State != model.StateCompleted {
			t.Fatalf("state %s (%s)", final.State, final.StateReason)
		}
		ms := h.checkComplete(final)
		h.checkAttribution(ms)
		rep := Analyze(final, ms)
		if rep.Reference == nil || !rep.Complete || !rep.Simulated || rep.Drift == nil {
			t.Fatalf("incomplete report %+v", rep)
		}
		if rep.Reference.Summary.MaxDeltaE2000 > 15 || rep.Reference.Summary.AverageDeltaE2000 <= 0 {
			t.Fatalf("implausible analysis %+v", rep.Reference.Summary)
		}
		if snap, ok := h.prov.finalSnapshot(s.ID); !ok || !snap.Idle {
			t.Fatal("generator left a pattern on screen after the session")
		}
	})
}

func TestDelayedGeneratorNeverMisattributes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, func(c *simulator.Config) {
			c.Generator.MinDelay = duration.Duration(1500 * time.Millisecond) // longer than the minimum wait
			c.Generator.MaxDelay = duration.Duration(3 * time.Second)
			c.Generator.AckDelay = duration.Duration(200 * time.Millisecond)
			c.Faults.ExtraDelayProbability = 0.3
			c.Faults.ExtraDelay = duration.Duration(1 * time.Second)
		})
		s := h.create(simulator.ProfileRealistic, 10)
		if _, err := h.engine.Start(context.Background(), s.ID); err != nil {
			t.Fatal(err)
		}
		final := h.waitStopped(s.ID)
		if final.State != model.StateCompleted {
			t.Fatalf("state %s (%s)", final.State, final.StateReason)
		}
		h.checkAttribution(h.checkComplete(final))
	})
}

func TestPauseResumeLosesAndDuplicatesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, nil)
		s := h.create(simulator.ProfileRealistic, 20)
		ctx := context.Background()
		if _, err := h.engine.Start(ctx, s.ID); err != nil {
			t.Fatal(err)
		}
		h.waitFor("some measurements", func() bool { return len(h.measurements(s.ID)) >= 6 })
		if err := h.engine.Pause(ctx, s.ID); err != nil {
			t.Fatal(err)
		}
		paused := h.state(s.ID)
		if paused.State != model.StatePaused || paused.StateReason != ReasonPausedByUser {
			t.Fatalf("after pause: %s %s", paused.State, paused.StateReason)
		}
		before := len(h.measurements(s.ID))
		time.Sleep(time.Minute)
		if n := len(h.measurements(s.ID)); n != before {
			t.Fatalf("measurements changed while paused: %d → %d", before, n)
		}
		if _, err := h.engine.Start(ctx, s.ID); err != nil {
			t.Fatal(err)
		}
		final := h.waitStopped(s.ID)
		if final.State != model.StateCompleted {
			t.Fatalf("state %s", final.State)
		}
		h.checkAttribution(h.checkComplete(final))
		trs, _ := h.store.Transitions(ctx, s.ID)
		var reasons []string
		for _, tr := range trs {
			reasons = append(reasons, tr.Reason)
		}
		want := []string{"created", ReasonStarted, ReasonPausedByUser, ReasonResumed, ReasonCompleted}
		if len(reasons) != len(want) {
			t.Fatalf("transitions %v", reasons)
		}
		for i := range want {
			if reasons[i] != want[i] {
				t.Fatalf("transitions %v, want %v", reasons, want)
			}
		}
	})
}

func TestDeviceFaultsPauseAndResumeToCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, nil)
		s := h.create(simulator.ProfileStress, 20)
		ctx := context.Background()
		reasons := map[string]int{}
		for i := 0; i < 30; i++ {
			if _, err := h.engine.Start(ctx, s.ID); err != nil {
				t.Fatal(err)
			}
			st := h.waitStopped(s.ID)
			if st.State == model.StateCompleted {
				break
			}
			if st.State != model.StatePaused {
				t.Fatalf("unexpected state %s (%s)", st.State, st.StateReason)
			}
			reasons[st.StateReason]++
			time.Sleep(5 * time.Second) // let the simulated meter reconnect
		}
		final := h.state(s.ID)
		if final.State != model.StateCompleted {
			t.Fatalf("never completed; pauses: %v", reasons)
		}
		if reasons[ReasonInstrumentDisconnect] == 0 || reasons[ReasonGeneratorDisconnect] == 0 {
			t.Fatalf("expected instrument and generator disconnect pauses, got %v", reasons)
		}
		for r := range reasons {
			switch r {
			case ReasonInstrumentDisconnect, ReasonInstrumentUnreliable, ReasonGeneratorNoAck, ReasonGeneratorDisconnect, ReasonPatternMismatch:
			default:
				t.Fatalf("unexpected pause reason %q", r)
			}
		}
		h.checkAttribution(h.checkComplete(final))
	})
}

func TestAckTimeoutPausesSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, func(c *simulator.Config) {
			c.Generator.MinDelay = duration.Duration(20 * time.Second)
			c.Generator.MaxDelay = duration.Duration(20 * time.Second)
		})
		s := h.create(simulator.ProfileIdeal, 10)
		if _, err := h.engine.Start(context.Background(), s.ID); err != nil {
			t.Fatal(err)
		}
		st := h.waitStopped(s.ID)
		if st.State != model.StatePaused || st.StateReason != ReasonGeneratorNoAck {
			t.Fatalf("state %s (%s)", st.State, st.StateReason)
		}
		if n := len(h.measurements(s.ID)); n != 0 {
			t.Fatalf("%d measurements stored without confirmation", n)
		}
	})
}

func TestAbortRecoverShutdownAndBusy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, nil)
		ctx := context.Background()
		a := h.create(simulator.ProfileRealistic, 10)
		b := h.create(simulator.ProfileRealistic, 10)
		if _, err := h.engine.Start(ctx, a.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := h.engine.Start(ctx, b.ID); !errors.Is(err, ErrBusy) {
			t.Fatalf("second session started concurrently: %v", err)
		}
		if err := h.engine.Shutdown(ctx); err != nil {
			t.Fatal(err)
		}
		if st := h.state(a.ID); st.State != model.StatePaused || st.StateReason != ReasonBackendShutdown {
			t.Fatalf("after shutdown: %s %s", st.State, st.StateReason)
		}
		// A shut-down engine starts and creates nothing.
		if _, err := h.engine.Start(ctx, a.ID); !errors.Is(err, ErrShuttingDown) {
			t.Fatalf("start after shutdown: %v", err)
		}
		if _, err := h.engine.CreateGrayscale(ctx, GrayscaleRequest{Points: 10}, "test"); !errors.Is(err, ErrShuttingDown) {
			t.Fatalf("create after shutdown: %v", err)
		}
		h.restart()
		if err := h.engine.Abort(ctx, a.ID); err != nil {
			t.Fatal(err)
		}
		if st := h.state(a.ID); st.State != model.StateAborted {
			t.Fatalf("after abort: %s", st.State)
		}
		if _, err := h.engine.Start(ctx, a.ID); !errors.Is(err, ErrInvalidState) {
			t.Fatalf("aborted session restarted: %v", err)
		}
		// Simulate a crash: b is left "running" without an engine.
		if _, err := h.store.Transition(ctx, b.ID, []model.SessionState{model.StateCreated}, model.StateRunning, "test", time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := h.engine.Recover(ctx); err != nil {
			t.Fatal(err)
		}
		if st := h.state(b.ID); st.State != model.StatePaused || st.StateReason != ReasonBackendRestarted {
			t.Fatalf("after recover: %s %s", st.State, st.StateReason)
		}
		if _, err := h.engine.Start(ctx, b.ID); err != nil {
			t.Fatal(err)
		}
		if err := h.engine.Abort(ctx, b.ID); err != nil {
			t.Fatal(err)
		}
		if st := h.waitStopped(b.ID); st.State != model.StateAborted {
			t.Fatalf("running abort: %s", st.State)
		}
	})
}

func TestRejectsInvalidRequests(t *testing.T) {
	h := newHarness(t, nil)
	for _, req := range []GrayscaleRequest{
		{Points: 7},
		{Points: 10, WindowPercent: 150},
		{Points: 10, BitDepth: 9},
		{Points: 10, Name: string(make([]rune, 200))},
	} {
		if _, err := h.engine.CreateGrayscale(context.Background(), req, "test"); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("request %+v accepted: %v", req, err)
		}
	}
	bad := GrayscaleRequest{Points: 10}
	bad.Simulator.Profile = "nonexistent"
	if _, err := h.engine.CreateGrayscale(context.Background(), bad, "test"); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("unknown profile accepted: %v", err)
	}
	big := GrayscaleRequest{Points: 10}
	big.Simulator.Seed = MaxSeed + 1
	if _, err := h.engine.CreateGrayscale(context.Background(), big, "test"); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("seed beyond 2^53-1 accepted: %v", err)
	}
}

func TestRandomSeedsAreJSONSafeAndSimulatorsReleased(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, nil)
		req := GrayscaleRequest{Points: 10}
		req.Simulator.Profile = simulator.ProfileFast
		s, err := h.engine.CreateGrayscale(context.Background(), req, "test")
		if err != nil {
			t.Fatal(err)
		}
		if seed := s.Context.Simulator.Seed; seed == 0 || seed > MaxSeed {
			t.Fatalf("random seed %d outside [1, 2^53-1]", seed)
		}
		if _, err := h.engine.Start(context.Background(), s.ID); err != nil {
			t.Fatal(err)
		}
		if _, ok := h.prov.Snapshot(s.ID); !ok {
			t.Fatal("running session has no simulator")
		}
		if st := h.waitStopped(s.ID); st.State != model.StateCompleted {
			t.Fatalf("state %s", st.State)
		}
		if _, ok := h.prov.Snapshot(s.ID); ok {
			t.Fatal("simulator of a completed session was not released")
		}
	})
}

func TestSeededSessionsReproduce(t *testing.T) {
	var runs [2][]model.Measurement
	for i := range runs {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t, nil)
			s := h.create(simulator.ProfileRealistic, 10)
			if _, err := h.engine.Start(context.Background(), s.ID); err != nil {
				t.Fatal(err)
			}
			if st := h.waitStopped(s.ID); st.State != model.StateCompleted {
				t.Fatalf("state %s", st.State)
			}
			runs[i] = h.measurements(s.ID)
		})
	}
	for i := range runs[0] {
		if runs[0][i].XYZ != runs[1][i].XYZ {
			t.Fatalf("step %d differs between identical seeded runs: %+v vs %+v", i, runs[0][i].XYZ, runs[1][i].XYZ)
		}
	}
}

// A session left "running" without a run (its final state could not be
// stored) can be paused, resumed or stopped without restarting DisplayLab.
func TestRunningWithoutRunIsRecoverable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, nil)
		ctx := context.Background()
		for _, action := range []string{"pause", "start", "abort"} {
			s := h.create(simulator.ProfileFast, 10)
			if _, err := h.store.Transition(ctx, s.ID, []model.SessionState{model.StateCreated}, model.StateRunning, "test", time.Now()); err != nil {
				t.Fatal(err)
			}
			switch action {
			case "pause":
				if err := h.engine.Pause(ctx, s.ID); err != nil {
					t.Fatal(err)
				}
				if st := h.state(s.ID); st.State != model.StatePaused || st.StateReason != ReasonInterrupted {
					t.Fatalf("pause: %s %s", st.State, st.StateReason)
				}
			case "start":
				if _, err := h.engine.Start(ctx, s.ID); err != nil {
					t.Fatal(err)
				}
				if st := h.waitStopped(s.ID); st.State != model.StateCompleted {
					t.Fatalf("start: %s %s", st.State, st.StateReason)
				}
			case "abort":
				if err := h.engine.Abort(ctx, s.ID); err != nil {
					t.Fatal(err)
				}
				if st := h.state(s.ID); st.State != model.StateAborted {
					t.Fatalf("abort: %s", st.State)
				}
			}
		}
	})
}

// A storage failure pauses the session (it can resume); it never fails it.
func TestInternalErrorPausesSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, nil)
		ctx := context.Background()
		s := h.create(simulator.ProfileFast, 10)
		if _, err := h.engine.Start(ctx, s.ID); err != nil {
			t.Fatal(err)
		}
		h.waitFor("two measurements", func() bool { return len(h.measurements(s.ID)) >= 2 })
		// Break pattern ID allocation underneath the running session.
		h.exec(`UPDATE meta SET value = 'broken' WHERE key = 'next_pattern_id'`)
		st := h.waitStopped(s.ID)
		if st.State != model.StatePaused || st.StateReason != ReasonInternalError {
			t.Fatalf("state %s (%s)", st.State, st.StateReason)
		}
		h.exec(`UPDATE meta SET value = '100000' WHERE key = 'next_pattern_id'`)
		if _, err := h.engine.Start(ctx, s.ID); err != nil {
			t.Fatal(err)
		}
		h.checkComplete(h.waitStopped(s.ID))
	})
}

// Sessions need a generator watchdog within the specification's 10 s,
// with heartbeats at least three times per watchdog period.
func TestTimingRequiresAWatchdog(t *testing.T) {
	timing := DefaultTiming()
	for _, wd := range []time.Duration{0, -time.Second, 11 * time.Second} {
		if err := timing.Validate(wd); err == nil {
			t.Errorf("watchdog %v accepted", wd)
		}
	}
	if err := timing.Validate(3 * timing.HeartbeatInterval.D()); err != nil {
		t.Errorf("valid watchdog refused: %v", err)
	}
	if err := timing.Validate(3*timing.HeartbeatInterval.D() - time.Millisecond); err == nil {
		t.Error("heartbeat slower than a third of the watchdog accepted")
	}
}

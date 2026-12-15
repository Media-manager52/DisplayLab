// SPDX-License-Identifier: AGPL-3.0-only

// Package measurement runs measurement sessions. Each step passes through
// the state machine from the specification: prepare, lock, send pattern,
// confirm, minimum wait, stabilise, measure, validate and store. The engine
// runs independently of any client connection.
package measurement

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/Media-manager52/DisplayLab/internal/colorcore"
	"github.com/Media-manager52/DisplayLab/internal/device"
	"github.com/Media-manager52/DisplayLab/internal/events"
	"github.com/Media-manager52/DisplayLab/internal/model"
	"github.com/Media-manager52/DisplayLab/internal/storage"
)

// AlgorithmVersion identifies the measurement procedure stored with each
// measurement.
const AlgorithmVersion = "engine/1"

// Store is the persistence the engine needs.
type Store interface {
	CreateSession(ctx context.Context, s model.Session) error
	GetSession(ctx context.Context, id string) (model.Session, error)
	SessionsInState(ctx context.Context, state model.SessionState) ([]model.Session, error)
	Transition(ctx context.Context, id string, from []model.SessionState, to model.SessionState, reason string, at time.Time) (model.Session, error)
	NextPatternID(ctx context.Context) (uint64, error)
	MeasuredSteps(ctx context.Context, sessionID string) (map[int]bool, error)
	SaveMeasurement(ctx context.Context, m model.Measurement, readings []model.Reading) (model.Measurement, error)
}

// Devices is a meter and generator pair for one session.
type Devices struct {
	Meter     device.Meter
	Generator device.PatternSink
}

// DeviceProvider supplies devices for sessions.
type DeviceProvider interface {
	// Describe returns the session context (device descriptions) for a new
	// session built from req.
	Describe(req GrayscaleRequest) (model.SessionContext, error)
	// Devices returns the devices for an existing session.
	Devices(s model.Session) (Devices, error)
	// Release frees the devices of a session that has ended for good.
	Release(sessionID string)
}

// Engine errors.
var (
	ErrBusy         = errors.New("measurement: another session is running")
	ErrInvalidState = errors.New("measurement: session cannot do that in its current state")
	ErrNotActive    = errors.New("measurement: session is not running")
	ErrShuttingDown = errors.New("measurement: DisplayLab is shutting down")
)

// Cancellation causes.
var (
	errPauseRequested = errors.New("pause requested")
	errAbortRequested = errors.New("abort requested")
	errShutdown       = errors.New("backend shutting down")
)

// Reasons recorded with state transitions.
const (
	ReasonStarted              = "started"
	ReasonResumed              = "resumed"
	ReasonCompleted            = "completed"
	ReasonPausedByUser         = "paused_by_user"
	ReasonAbortedByUser        = "aborted_by_user"
	ReasonBackendShutdown      = "backend_shutdown"
	ReasonBackendRestarted     = "backend_restarted"
	ReasonInstrumentDisconnect = "instrument_disconnected"
	ReasonInstrumentUnreliable = "instrument_unreliable"
	ReasonGeneratorNoAck       = "generator_no_ack"
	ReasonGeneratorError       = "generator_error"
	ReasonGeneratorDisconnect  = "generator_disconnected"
	ReasonPatternMismatch      = "pattern_mismatch"
	// ReasonInternalError pauses a session after a problem that is not the
	// devices' (for example the database); the session can be resumed.
	ReasonInternalError = "internal_error"
	// ReasonInterrupted pauses a session whose run ended without recording
	// its final state (found running with no active run).
	ReasonInterrupted = "interrupted"
)

// StepError is a device problem that pauses the session; the reason is
// recorded so the user knows what to fix before resuming.
type StepError struct {
	Reason string
	Err    error
}

func (e *StepError) Error() string { return e.Reason + ": " + e.Err.Error() }
func (e *StepError) Unwrap() error { return e.Err }

var errPatternMismatch = errors.New("generator reports a different pattern after measuring")

// Engine runs at most one session at a time: the instrument and generator
// are exclusive resources (state machine step 2).
type Engine struct {
	store   Store
	bus     *events.Bus
	devices DeviceProvider
	log     *slog.Logger
	now     func() time.Time
	version string

	mu     sync.Mutex
	active *run
	closed bool // set by Shutdown: no new runs

	liveMu sync.Mutex
	live   LiveSnapshot
}

// LiveSnapshot is the latest step and reading of the running session, so a
// client that connects mid-step can show it without waiting for events.
type LiveSnapshot struct {
	SessionID string        `json:"sessionId"`
	Step      *StepEvent    `json:"step"`
	Reading   *ReadingEvent `json:"reading"`
}

// Live returns the live snapshot of a running session.
func (e *Engine) Live(sessionID string) (LiveSnapshot, bool) {
	e.liveMu.Lock()
	defer e.liveMu.Unlock()
	if e.live.SessionID != sessionID || sessionID == "" {
		return LiveSnapshot{}, false
	}
	return e.live, true
}

func (e *Engine) publishStep(ev StepEvent) {
	e.liveMu.Lock()
	e.live = LiveSnapshot{SessionID: ev.SessionID, Step: &ev}
	e.liveMu.Unlock()
	e.bus.Publish("step.started", ev)
}

func (e *Engine) publishReading(ev ReadingEvent) {
	e.liveMu.Lock()
	if e.live.SessionID == ev.SessionID {
		e.live.Reading = &ev
	}
	e.liveMu.Unlock()
	e.bus.Publish("reading", ev)
}

func (e *Engine) clearLive() {
	e.liveMu.Lock()
	e.live = LiveSnapshot{}
	e.liveMu.Unlock()
}

type run struct {
	sessionID string
	cancel    context.CancelCauseFunc
	done      chan struct{}
}

// New creates an engine. version is the DisplayLab software version.
func New(store Store, bus *events.Bus, devices DeviceProvider, log *slog.Logger, version string) *Engine {
	return &Engine{store: store, bus: bus, devices: devices, log: log, now: time.Now, version: version}
}

// SessionEvent is the payload of "session.updated" events.
type SessionEvent struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	State       model.SessionState `json:"state"`
	StateReason string             `json:"stateReason"`
	Simulated   bool               `json:"simulated"`
	UpdatedAt   time.Time          `json:"updatedAt"`
}

func (e *Engine) publishSession(s model.Session) {
	e.bus.Publish("session.updated", SessionEvent{ID: s.ID, Name: s.Name, State: s.State, StateReason: s.StateReason, Simulated: s.Simulated, UpdatedAt: s.UpdatedAt})
}

func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// CreateGrayscale validates req and stores a new session in state created.
func (e *Engine) CreateGrayscale(ctx context.Context, req GrayscaleRequest, createdBy string) (model.Session, error) {
	e.mu.Lock()
	closed := e.closed
	e.mu.Unlock()
	if closed {
		return model.Session{}, ErrShuttingDown
	}
	if err := req.normalise(); err != nil {
		return model.Session{}, err
	}
	steps, err := GrayscalePlan(req.Points)
	if err != nil {
		return model.Session{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	sctx, err := e.devices.Describe(req)
	if err != nil {
		return model.Session{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	sctx.Software = e.version
	sctx.CreatedBy = createdBy
	plan := model.Plan{
		Kind:          "grayscale",
		Points:        req.Points,
		WindowPercent: req.WindowPercent,
		BitDepth:      req.BitDepth,
		Steps:         steps,
		Stabilization: DefaultStabilization(req.Simulator.Profile),
		Timing:        DefaultTiming(),
		Analysis:      referenceAnalysis(),
	}
	if err := plan.Stabilization.Validate(); err != nil {
		return model.Session{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	if err := plan.Timing.Validate(sctx.Generator.WatchdogTimeout.D()); err != nil {
		return model.Session{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	now := e.now().UTC()
	s := model.Session{
		ID: newID(), Name: req.Name, Kind: "grayscale", Simulated: sctx.Simulated,
		State: model.StateCreated, Plan: plan, Context: sctx, CreatedAt: now, UpdatedAt: now,
	}
	if err := e.store.CreateSession(ctx, s); err != nil {
		return model.Session{}, err
	}
	e.publishSession(s)
	return s, nil
}

// Recover pauses sessions left running by a previous process.
func (e *Engine) Recover(ctx context.Context) error {
	running, err := e.store.SessionsInState(ctx, model.StateRunning)
	if err != nil {
		return err
	}
	for _, s := range running {
		updated, err := e.store.Transition(ctx, s.ID, []model.SessionState{model.StateRunning}, model.StatePaused, ReasonBackendRestarted, e.now())
		if err != nil {
			return err
		}
		e.log.Warn("session interrupted by restart; paused", "session", s.ID)
		e.publishSession(updated)
	}
	return nil
}

// Active returns the running session ID, if any.
func (e *Engine) Active() (string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active == nil {
		return "", false
	}
	return e.active.sessionID, true
}

// Start runs a created or paused session.
func (e *Engine) Start(ctx context.Context, id string) (model.Session, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return model.Session{}, ErrShuttingDown
	}
	if e.active != nil {
		return model.Session{}, ErrBusy
	}
	s, err := e.store.GetSession(ctx, id)
	if err != nil {
		return model.Session{}, err
	}
	if s.State == model.StateRunning {
		// Running without a run: its final state was never recorded.
		if s, err = e.recordInterruptedLocked(ctx, id); err != nil {
			return model.Session{}, err
		}
	}
	reason := ReasonStarted
	switch s.State {
	case model.StateCreated:
	case model.StatePaused:
		reason = ReasonResumed
	default:
		return model.Session{}, fmt.Errorf("%w: %s", ErrInvalidState, s.State)
	}
	devs, err := e.devices.Devices(s)
	if err != nil {
		return model.Session{}, err
	}
	if err := s.Plan.Timing.Validate(devs.Generator.Info().WatchdogTimeout.D()); err != nil {
		return model.Session{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	s, err = e.store.Transition(ctx, id, []model.SessionState{model.StateCreated, model.StatePaused}, model.StateRunning, reason, e.now())
	if err != nil {
		return model.Session{}, err
	}
	e.publishSession(s)
	runCtx, cancel := context.WithCancelCause(context.Background())
	r := &run{sessionID: id, cancel: cancel, done: make(chan struct{})}
	e.active = r
	go e.execute(runCtx, r, s, devs)
	return s, nil
}

// Pause stops the running session at once; the step in progress is
// discarded and repeated on resume, so no measurement is lost or duplicated.
// (A step whose measurement is already being stored when the pause arrives
// is kept; resuming continues after it.)
func (e *Engine) Pause(ctx context.Context, id string) error {
	err := e.stop(ctx, id, errPauseRequested)
	if !errors.Is(err, ErrNotActive) {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active != nil && e.active.sessionID == id {
		return ErrBusy // resumed in the meantime
	}
	if _, rerr := e.recordInterruptedLocked(ctx, id); rerr != nil {
		if errors.Is(rerr, ErrNotActive) {
			return err // not running at all
		}
		return rerr
	}
	return nil
}

// recordInterruptedLocked pauses a session that the database shows as
// running although no run exists (its final state failed to be stored).
// e.mu must be held and the session must not be active.
func (e *Engine) recordInterruptedLocked(ctx context.Context, id string) (model.Session, error) {
	s, err := e.store.Transition(ctx, id, []model.SessionState{model.StateRunning}, model.StatePaused, ReasonInterrupted, e.now())
	if err != nil {
		if errors.Is(err, storage.ErrInvalidTransition) {
			return model.Session{}, fmt.Errorf("%w: %v", ErrNotActive, err)
		}
		return model.Session{}, err
	}
	e.publishSession(s)
	return s, nil
}

// Abort ends a session permanently.
func (e *Engine) Abort(ctx context.Context, id string) error {
	err := e.stop(ctx, id, errAbortRequested)
	if !errors.Is(err, ErrNotActive) {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active != nil && e.active.sessionID == id {
		return ErrBusy // started in the meantime
	}
	// Running here means a run whose final state was never stored.
	s, err := e.store.Transition(ctx, id, []model.SessionState{model.StateCreated, model.StatePaused, model.StateRunning}, model.StateAborted, ReasonAbortedByUser, e.now())
	if err != nil {
		if errors.Is(err, storage.ErrInvalidTransition) {
			return fmt.Errorf("%w: %v", ErrInvalidState, err)
		}
		return err
	}
	e.devices.Release(id)
	e.publishSession(s)
	return nil
}

// Shutdown refuses new runs, pauses the running session, if any, and waits
// for it to stop.
func (e *Engine) Shutdown(ctx context.Context) error {
	e.mu.Lock()
	e.closed = true
	r := e.active
	e.mu.Unlock()
	if r == nil {
		return nil
	}
	r.cancel(errShutdown)
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e *Engine) stop(ctx context.Context, id string, cause error) error {
	e.mu.Lock()
	r := e.active
	e.mu.Unlock()
	if r == nil || r.sessionID != id {
		return ErrNotActive
	}
	r.cancel(cause)
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e *Engine) execute(ctx context.Context, r *run, s model.Session, devs Devices) {
	defer func() {
		e.clearLive()
		e.mu.Lock()
		e.active = nil
		e.mu.Unlock()
		close(r.done)
	}()
	hbDone := make(chan struct{})
	go func() {
		defer close(hbDone)
		e.heartbeat(ctx, devs.Generator, s.Plan.Timing.HeartbeatInterval.D())
	}()

	err := e.prepare(ctx, devs)
	if err == nil {
		err = e.sweep(ctx, s, devs)
	}
	r.cancel(nil) // stop the heartbeat
	<-hbDone

	to, reason := model.StateCompleted, ReasonCompleted
	cause := context.Cause(ctx)
	var stepErr *StepError
	switch {
	case err == nil:
	case errors.Is(cause, errPauseRequested):
		to, reason = model.StatePaused, ReasonPausedByUser
	case errors.Is(cause, errShutdown):
		to, reason = model.StatePaused, ReasonBackendShutdown
	case errors.Is(cause, errAbortRequested):
		to, reason = model.StateAborted, ReasonAbortedByUser
	case errors.As(err, &stepErr):
		to, reason = model.StatePaused, stepErr.Reason
		e.log.Warn("session paused by device problem", "session", s.ID, "reason", stepErr.Reason, "err", stepErr.Err)
	default:
		// Not a device problem (for example the database). Stored steps
		// stay valid, so pause rather than fail: the session can resume.
		to, reason = model.StatePaused, ReasonInternalError
		e.log.Error("session paused by an internal error", "session", s.ID, "err", err)
	}

	// Protect OLED panels: never leave a test pattern on screen.
	idleCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := devs.Generator.Idle(idleCtx); err != nil {
		e.log.Warn("could not switch generator to idle", "session", s.ID, "err", err)
	}
	cancel()

	finalCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var updated model.Session
	var terr error
	for attempt := 0; attempt < 3; attempt++ {
		if updated, terr = e.store.Transition(finalCtx, s.ID, []model.SessionState{model.StateRunning}, to, reason, e.now()); terr == nil {
			break
		}
		_ = sleepCtx(finalCtx, time.Second)
	}
	if terr != nil {
		// The session stays "running" in the database without a run; Start,
		// Pause and Abort recover such a session.
		e.log.Error("could not record final session state", "session", s.ID, "state", to, "err", terr)
		return
	}
	if to.Terminal() {
		e.devices.Release(s.ID)
	}
	e.publishSession(updated)
}

func (e *Engine) heartbeat(ctx context.Context, g device.PatternSink, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := g.Heartbeat(ctx); err != nil && ctx.Err() == nil {
				e.log.Warn("generator heartbeat failed", "err", err)
			}
		}
	}
}

func (e *Engine) sweep(ctx context.Context, s model.Session, devs Devices) error {
	measured, err := e.store.MeasuredSteps(ctx, s.ID)
	if err != nil {
		return err
	}
	for _, step := range s.Plan.Steps {
		if measured[step.Index] {
			continue
		}
		for attempt := 0; ; attempt++ {
			err := e.measureStep(ctx, s, devs, step, attempt)
			if err == nil {
				break
			}
			if errors.Is(err, errPatternMismatch) && attempt < s.Plan.Timing.MaxStepRetries {
				e.warn(s.ID, step.Index, "generator changed pattern during the measurement; repeating step")
				continue
			}
			if errors.Is(err, errPatternMismatch) {
				return &StepError{Reason: ReasonPatternMismatch, Err: err}
			}
			return err
		}
	}
	return nil
}

func (e *Engine) warn(sessionID string, step int, msg string) {
	e.bus.Publish("engine.warning", map[string]any{"sessionId": sessionID, "stepIndex": step, "message": msg})
}

// StepEvent is the payload of "step.started" events.
type StepEvent struct {
	SessionID string  `json:"sessionId"`
	StepIndex int     `json:"stepIndex"`
	Steps     int     `json:"steps"`
	Role      string  `json:"role"`
	Level     float64 `json:"level"`
	PatternID uint64  `json:"patternId"`
	// Attempt counts repetitions of the step, from 0.
	Attempt   int  `json:"attempt"`
	Simulated bool `json:"simulated"`
}

// ReadingEvent is the payload of "reading" events. The derived values are
// computed here so clients only display data: chromaticity, distance from
// D65 in u′v′ and BT.709 RGB balance (Reference Engine definitions). They
// are nil below the instrument's low-signal threshold.
type ReadingEvent struct {
	SessionID     string        `json:"sessionId"`
	StepIndex     int           `json:"stepIndex"`
	Level         float64       `json:"level"`
	PatternID     uint64        `json:"patternId"`
	Phase         string        `json:"phase"`
	Seq           int           `json:"seq"`
	XYZ           colorcore.XYZ `json:"xyz"`
	XY            *colorcore.XY `json:"xy"`
	DeltaUVPrime  *float64      `json:"deltaUVPrime"`
	RGBBalancePct *[3]float64   `json:"rgbBalancePct"`
	Simulated     bool          `json:"simulated"`
	End           time.Time     `json:"end"`
}

func newReadingEvent(sessionID string, step model.PlanStep, pid uint64, phase string, seq int, r device.Reading, simulated bool, lowSignalY float64) ReadingEvent {
	ev := ReadingEvent{SessionID: sessionID, StepIndex: step.Index, Level: step.Level, PatternID: pid, Phase: phase, Seq: seq, XYZ: r.XYZ, Simulated: simulated, End: r.End}
	if r.XYZ.Y < lowSignalY {
		return ev
	}
	if xy, ok := colorcore.XYZToXY(r.XYZ); ok {
		ev.XY = &xy
		d := colorcore.DeltaUV(colorcore.XYToUVPrime(xy), colorcore.XYToUVPrime(colorcore.D65))
		ev.DeltaUVPrime = &d
		rgb := colorcore.XYZToBT709.MulVec(colorcore.Vec3{r.XYZ.X, r.XYZ.Y, r.XYZ.Z})
		ev.RGBBalancePct = &[3]float64{100 * rgb[0] / r.XYZ.Y, 100 * rgb[1] / r.XYZ.Y, 100 * rgb[2] / r.XYZ.Y}
	}
	return ev
}

// measureStep executes state machine steps 3-9 for one plan step.
func (e *Engine) measureStep(ctx context.Context, s model.Session, devs Devices, step model.PlanStep, attempt int) error {
	plan := s.Plan
	pid, err := e.store.NextPatternID(ctx)
	if err != nil {
		return err
	}
	pattern, err := device.NewGreyPattern(pid, step.Level, plan.BitDepth, plan.WindowPercent)
	if err != nil {
		return err
	}
	started := e.now()
	e.publishStep(StepEvent{SessionID: s.ID, StepIndex: step.Index, Steps: len(plan.Steps), Role: step.Role, Level: step.Level, PatternID: pid, Attempt: attempt, Simulated: s.Simulated})

	// 3-4: send the pattern and wait for its confirmation; resend once.
	ackAttempts := 0
	for {
		ackAttempts++
		if err := devs.Generator.Show(ctx, pattern); err != nil {
			return e.generatorErr(ctx, err)
		}
		_, err := devs.Generator.AwaitAck(ctx, pid, plan.Timing.AckTimeout.D())
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if !errors.Is(err, device.ErrAckTimeout) {
			return e.generatorErr(ctx, err)
		}
		if ackAttempts < 2 {
			e.warn(s.ID, step.Index, "pattern not confirmed in time; resending")
			continue
		}
		return &StepError{Reason: ReasonGeneratorNoAck, Err: err}
	}

	// 5: minimum wait.
	if err := sleepCtx(ctx, plan.Stabilization.MinWait.D()); err != nil {
		return context.Cause(ctx)
	}

	// 6: stabilise.
	var stored []model.Reading
	seq := 0
	meterInfo := devs.Meter.Info()
	simulated := meterInfo.Simulated || s.Simulated
	liveFloor := math.Max(meterInfo.LowSignalY, plan.Stabilization.LowSignalY)
	// Chromaticity is judged only above the higher of the plan's and the
	// instrument's low-signal floors, everywhere.
	limits := plan.Stabilization
	limits.LowSignalY = liveFloor
	record := func(r device.Reading, phase string) {
		stored = append(stored, model.Reading{Seq: seq, Phase: phase, XYZ: r.XYZ, Start: r.Start, End: r.End, Simulated: simulated})
		e.publishReading(newReadingEvent(s.ID, step, pid, phase, seq, r, simulated, liveFloor))
		seq++
	}
	stabStart := e.now()
	var window []device.Reading
	var stats windowStats
	timedOut := false
	for {
		r, err := e.read(ctx, s.ID, step.Index, devs.Meter, plan.Timing)
		if err != nil {
			return err
		}
		record(r, model.PhaseStabilize)
		window = append(window, r)
		if len(window) > plan.Stabilization.Window {
			window = window[1:]
		}
		if len(window) == plan.Stabilization.Window {
			stats = analyseWindow(toSamples(window))
			if stable(stats, limits) {
				break
			}
		}
		if e.now().Sub(stabStart) >= plan.Stabilization.Timeout.D() {
			timedOut = true
			if len(window) >= 2 {
				stats = analyseWindow(toSamples(window))
			}
			break
		}
	}

	// 7: final readings.
	finals := make([]device.Reading, 0, plan.Stabilization.FinalReadings)
	for len(finals) < plan.Stabilization.FinalReadings {
		r, err := e.read(ctx, s.ID, step.Index, devs.Meter, plan.Timing)
		if err != nil {
			return err
		}
		record(r, model.PhaseFinal)
		finals = append(finals, r)
	}

	// 8: validate. The generator must still show this pattern.
	status, err := devs.Generator.Status(ctx)
	if err != nil {
		return e.generatorErr(ctx, err)
	}
	if status.PatternID != pid || status.Idle {
		return fmt.Errorf("%w (expected %d, generator shows %d, idle %v)", errPatternMismatch, pid, status.PatternID, status.Idle)
	}
	xyzs := make([]colorcore.XYZ, len(finals))
	for i, r := range finals {
		xyzs[i] = r.XYZ
	}
	meanXYZ, sd := aggregate(xyzs)
	final := analyseWindow(toSamples(finals))
	meter := meterInfo
	lowSignal := meanXYZ.Y < liveFloor
	isNoisy := len(finals) >= 2 && noisy(final, limits)

	m := model.Measurement{
		SessionID: s.ID,
		StepIndex: step.Index,
		Role:      step.Role,
		Pattern:   pattern,
		Simulated: simulated,
		XYZ:       meanXYZ,
		StdDev:    sd,
		N:         len(finals),
		Flags:     model.Flags{Unstable: timedOut, LowSignal: lowSignal, Noisy: isNoisy},
		Stabilization: model.StabilizationReport{
			Duration:    model.Duration(e.now().Sub(stabStart)),
			Readings:    seq - len(finals),
			DriftRel:    finiteOrZero(stats.DriftRel),
			SpreadRel:   finiteOrZero(stats.SpreadRel),
			DriftAbsY:   stats.DriftAbsY,
			SpreadAbsY:  stats.SpreadAbsY,
			DriftUV:     stats.DriftUV,
			SpreadUV:    stats.SpreadUV,
			TimedOut:    timedOut,
			AckAttempts: ackAttempts,
			StepAttempt: attempt,
		},
		Context: model.MeasurementContext{
			Simulated:        s.Simulated,
			SignalPath:       devs.Generator.Info().SignalPath,
			Meter:            meter,
			Generator:        devs.Generator.Info(),
			Observer:         meter.Observer,
			Correction:       meter.Correction,
			Software:         e.version,
			AlgorithmVersion: AlgorithmVersion,
		},
		StartedAt:   started,
		CompletedAt: e.now(),
	}

	// 9: store atomically and announce.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if ctx.Err() != nil {
		// Paused or aborted after the last reading: discard the step.
		return context.Cause(ctx)
	}
	saved, err := e.store.SaveMeasurement(saveCtx, m, stored)
	if err != nil {
		return fmt.Errorf("store measurement for step %d: %w", step.Index, err)
	}
	e.bus.Publish("measurement.saved", saved)
	return nil
}

func finiteOrZero(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func toSamples(rs []device.Reading) []sample {
	out := make([]sample, len(rs))
	if len(rs) == 0 {
		return out
	}
	t0 := midpoint(rs[0].Start, rs[0].End)
	for i, r := range rs {
		out[i] = sample{t: midpoint(r.Start, r.End).Sub(t0).Seconds(), xyz: r.XYZ}
	}
	return out
}

// meterErr turns an instrument error into a pause reason.
func (e *Engine) meterErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if errors.Is(err, device.ErrDisconnected) {
		return &StepError{Reason: ReasonInstrumentDisconnect, Err: err}
	}
	return &StepError{Reason: ReasonInstrumentUnreliable, Err: err}
}

// generatorErr turns a pattern generator error into a pause reason.
func (e *Engine) generatorErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if errors.Is(err, device.ErrDisconnected) {
		return &StepError{Reason: ReasonGeneratorDisconnect, Err: err}
	}
	return &StepError{Reason: ReasonGeneratorError, Err: err}
}

// prepare checks that both devices respond before the sweep starts.
func (e *Engine) prepare(ctx context.Context, devs Devices) error {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := devs.Meter.Check(cctx); err != nil {
		return e.meterErr(ctx, err)
	}
	if _, err := devs.Generator.Status(cctx); err != nil {
		return e.generatorErr(ctx, err)
	}
	return nil
}

// read takes one valid reading, retrying transient failures, timeouts and
// invalid data up to MaxReadRetries consecutive times.
func (e *Engine) read(ctx context.Context, sessionID string, step int, m device.Meter, timing model.Timing) (device.Reading, error) {
	failures := 0
	for {
		if ctx.Err() != nil {
			return device.Reading{}, context.Cause(ctx)
		}
		rctx, cancel := context.WithTimeout(ctx, timing.ReadTimeout.D())
		r, err := m.Read(rctx)
		cancel()
		if ctx.Err() != nil {
			return device.Reading{}, context.Cause(ctx)
		}
		if err == nil && !r.XYZ.Finite() {
			err = errors.New("instrument returned non-finite values")
		}
		if err == nil {
			return r, nil
		}
		if errors.Is(err, device.ErrDisconnected) {
			return device.Reading{}, &StepError{Reason: ReasonInstrumentDisconnect, Err: err}
		}
		failures++
		if failures > timing.MaxReadRetries {
			return device.Reading{}, &StepError{Reason: ReasonInstrumentUnreliable, Err: err}
		}
		e.warn(sessionID, step, "instrument reading failed; retrying: "+err.Error())
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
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

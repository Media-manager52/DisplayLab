// SPDX-License-Identifier: AGPL-3.0-only

package storage

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Media-manager52/DisplayLab/internal/colorcore"
	"github.com/Media-manager52/DisplayLab/internal/device"
	"github.com/Media-manager52/DisplayLab/internal/model"
)

func openTemp(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "displaylab.db")
	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func newSession(id string) model.Session {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	return model.Session{
		ID: id, Name: "test", Kind: "grayscale", Simulated: true,
		Plan:      model.Plan{Kind: "grayscale", Points: 2, Steps: []model.PlanStep{{Index: 0, Role: model.RoleStep}, {Index: 1, Role: model.RoleStep, Level: 1}}},
		Context:   model.SessionContext{Simulated: true, SignalPath: device.SignalPathSimulated},
		CreatedAt: now, UpdatedAt: now,
	}
}

func measurement(sessionID string, step int, patternID uint64) model.Measurement {
	p, _ := device.NewGreyPattern(patternID, 1, 8, 10)
	now := time.Now()
	return model.Measurement{
		SessionID: sessionID, StepIndex: step, Role: model.RoleStep, Pattern: p, Simulated: true,
		XYZ: colorcore.XYZ{X: 95, Y: 100, Z: 108}, N: 3, StartedAt: now, CompletedAt: now,
	}
}

func TestMigrationsAreIdempotent(t *testing.T) {
	s, path := openTemp(t)
	v, err := s.SchemaVersion(context.Background())
	if err != nil || v != 1 {
		t.Fatalf("schema version %d, %v", v, err)
	}
	s.Close()
	s2, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	s2.Close()
}

func TestSessionLifecycle(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if err := s.CreateSession(ctx, newSession("a")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSession(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing session: %v", err)
	}
	if _, err := s.Transition(ctx, "a", []model.SessionState{model.StatePaused}, model.StateRunning, "x", time.Now()); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("invalid transition accepted: %v", err)
	}
	sess, err := s.Transition(ctx, "a", []model.SessionState{model.StateCreated}, model.StateRunning, "start", time.Now())
	if err != nil || sess.State != model.StateRunning {
		t.Fatalf("transition: %v %v", sess.State, err)
	}
	trs, err := s.Transitions(ctx, "a")
	if err != nil || len(trs) != 2 || trs[1].From != model.StateCreated || trs[1].To != model.StateRunning {
		t.Fatalf("transitions %+v %v", trs, err)
	}
	got, err := s.GetSession(ctx, "a")
	if err != nil || got.Plan.Points != 2 || !got.Simulated || got.Context.SignalPath != device.SignalPathSimulated {
		t.Fatalf("round trip %+v %v", got, err)
	}
	list, err := s.ListSessions(ctx, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("list %v %v", list, err)
	}
}

func TestMeasurementsAreImmutableAndUnique(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if err := s.CreateSession(ctx, newSession("a")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveMeasurement(ctx, measurement("a", 0, 1), nil); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("saved into a non-running session: %v", err)
	}
	if _, err := s.Transition(ctx, "a", []model.SessionState{model.StateCreated}, model.StateRunning, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	readings := []model.Reading{{Seq: 0, Phase: model.PhaseFinal, XYZ: colorcore.XYZ{X: 1, Y: 2, Z: 3}, Start: time.Now(), End: time.Now(), Simulated: true}}
	m, err := s.SaveMeasurement(ctx, measurement("a", 0, 1), readings)
	if err != nil || m.ID == 0 {
		t.Fatalf("save: %v", err)
	}
	if _, err := s.SaveMeasurement(ctx, measurement("a", 0, 2), nil); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate step accepted: %v", err)
	}
	if _, err := s.SaveMeasurement(ctx, measurement("a", 1, 1), nil); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("reused pattern ID accepted: %v", err)
	}
	for _, q := range []string{
		`UPDATE measurements SET y = 0`,
		`DELETE FROM measurements`,
		`UPDATE readings SET y = 0`,
		`DELETE FROM readings`,
		`DELETE FROM session_transitions`,
		`UPDATE sessions SET plan_json = '{}'`,
		`DELETE FROM sessions`,
		`UPDATE sessions SET name = 'renamed'`,
		// Without a matching transition, the state cannot change.
		`UPDATE sessions SET state = 'completed'`,
		// INSERT OR REPLACE deletes first; recursive_triggers stops it.
		`INSERT OR REPLACE INTO readings (id, measurement_id, seq, phase, x, y, z, start_at, end_at, simulated)
		   SELECT id, measurement_id, seq, phase, x, 999, z, start_at, end_at, 0 FROM readings`,
		`INSERT OR REPLACE INTO measurements SELECT * FROM measurements`,
	} {
		if _, err := s.db.ExecContext(ctx, q); err == nil {
			t.Errorf("%q succeeded on immutable data", q)
		}
	}
	ms, err := s.Measurements(ctx, "a")
	if err != nil || len(ms) != 1 || ms[0].XYZ.Y != 100 || !ms[0].Simulated {
		t.Fatalf("measurements %+v %v", ms, err)
	}
	rs, err := s.Readings(ctx, ms[0].ID)
	if err != nil || len(rs) != 1 || rs[0].XYZ.Z != 3 {
		t.Fatalf("readings %+v %v", rs, err)
	}
	steps, err := s.MeasuredSteps(ctx, "a")
	if err != nil || !steps[0] || steps[1] {
		t.Fatalf("measured steps %v %v", steps, err)
	}
}

func TestPatternIDsAreUnique(t *testing.T) {
	s, _ := openTemp(t)
	seen := map[uint64]bool{}
	for i := 0; i < 50; i++ {
		id, err := s.NextPatternID(context.Background())
		if err != nil || id == 0 || seen[id] {
			t.Fatalf("id %d err %v", id, err)
		}
		seen[id] = true
	}
}

func TestDevices(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	hash := sha256.Sum256([]byte("token"))
	if err := s.CreateDevice(ctx, model.Device{ID: "d1", Name: "iPhone", CreatedAt: time.Now()}, hash); err != nil {
		t.Fatal(err)
	}
	d, err := s.DeviceByTokenHash(ctx, hash)
	if err != nil || d.ID != "d1" {
		t.Fatalf("lookup %v %v", d, err)
	}
	if err := s.TouchDevice(ctx, "d1", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeDevice(ctx, "d1", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeviceByTokenHash(ctx, hash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked device still authenticates: %v", err)
	}
	if err := s.RevokeDevice(ctx, "d1", time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("double revoke: %v", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE devices SET revoked_at = NULL`); err == nil {
		t.Fatal("revocation was undone")
	}
	// Deleting and re-creating the device would make its token valid again.
	if _, err := s.db.ExecContext(ctx, `DELETE FROM devices`); err == nil {
		t.Fatal("a device was deleted")
	}
	list, err := s.Devices(ctx)
	if err != nil || len(list) != 1 || list[0].RevokedAt == nil || list[0].LastSeenAt == nil {
		t.Fatalf("devices %+v %v", list, err)
	}
}

func TestReadingsOnlyWithTheirMeasurement(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if err := s.CreateSession(ctx, newSession("a")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transition(ctx, "a", []model.SessionState{model.StateCreated}, model.StateRunning, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	r := model.Reading{Seq: 0, Phase: model.PhaseFinal, XYZ: colorcore.XYZ{X: 1, Y: 2, Z: 3}, Start: time.Now(), End: time.Now(), Simulated: true}
	first, err := s.SaveMeasurement(ctx, measurement("a", 0, 1), []model.Reading{r})
	if err != nil {
		t.Fatal(err)
	}
	// A reading whose simulated flag differs from its measurement's.
	mixed := r
	mixed.Simulated = false
	if _, err := s.SaveMeasurement(ctx, measurement("a", 1, 2), []model.Reading{mixed}); err == nil {
		t.Fatal("reading with a different simulated flag accepted")
	}
	if _, err := s.SaveMeasurement(ctx, measurement("a", 1, 3), []model.Reading{r}); err != nil {
		t.Fatal(err)
	}
	// Appending a reading to an earlier, stored measurement.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO readings (measurement_id, seq, phase, x, y, z, start_at, end_at, simulated) VALUES (?, 7, 'final', 0, 0, 0, '', '', 1)`, first.ID); err == nil {
		t.Fatal("reading appended to a stored measurement")
	}
}

func TestOpenEscapesThePath(t *testing.T) {
	dirs := []string{"hash#dir", "pct%41dir", "space dir", "ünïcode"}
	if runtime.GOOS != "windows" { // '?' is not allowed in Windows file names
		dirs = append(dirs, "q?dir")
	}
	for _, dir := range dirs {
		path := filepath.Join(t.TempDir(), dir, "displaylab.db")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		s, err := Open(context.Background(), path)
		if err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		s.Close()
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s: database not created at %s: %v", dir, path, err)
		}
	}
}

func TestNewerSchemaIsRefused(t *testing.T) {
	s, path := openTemp(t)
	if _, err := s.db.Exec(`INSERT INTO schema_migrations (version, name, checksum, applied_at) VALUES (999, '0999_future.sql', 'x', '')`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := Open(context.Background(), path); !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("opened a database from a newer DisplayLab: %v", err)
	}
}

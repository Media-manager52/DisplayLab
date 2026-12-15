// SPDX-License-Identifier: AGPL-3.0-only

// Package storage persists DisplayLab data in SQLite. Measurements, readings
// and session transitions are immutable (enforced by triggers in the
// schema), so recalculating an analysis never changes original data.
package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/Media-manager52/DisplayLab/internal/model"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Errors returned by the store.
var (
	ErrNotFound          = errors.New("storage: not found")
	ErrInvalidTransition = errors.New("storage: invalid state transition")
	ErrDuplicate         = errors.New("storage: duplicate measurement")
	ErrNotRunning        = errors.New("storage: session is not running")
	ErrNewerSchema       = errors.New("storage: database is from a newer DisplayLab")
)

const timeLayout = "2006-01-02T15:04:05.000000000Z"

func fmtTime(t time.Time) string { return t.UTC().Format(timeLayout) }

func parseTime(s string) (time.Time, error) { return time.Parse(timeLayout, s) }

// Store is a DisplayLab database.
type Store struct {
	db *sql.DB
}

// Open opens (creating if needed) the database at path and applies
// migrations.
func Open(ctx context.Context, path string) (*Store, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn(abs))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	s := &Store{db: db}
	if err := s.checkPragmas(ctx); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// pragmas apply to every connection. recursive_triggers makes INSERT OR
// REPLACE fire the delete triggers, so it cannot bypass immutability.
var pragmas = []string{"foreign_keys(1)", "recursive_triggers(1)", "journal_mode(WAL)", "synchronous(FULL)", "busy_timeout(10000)"}

// dsn builds an SQLite URI for an absolute path. The path is escaped, so
// characters such as '#', '?' or '%' in a directory name cannot move the
// database or cut off the pragmas.
func dsn(abs string) string {
	q := url.Values{}
	for _, p := range pragmas {
		q.Add("_pragma", p)
	}
	q.Set("_txlock", "immediate")
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // Windows: file:///C:/...
	}
	return (&url.URL{Scheme: "file", Path: p, RawQuery: q.Encode()}).String()
}

// checkPragmas verifies that the connection settings took effect.
func (s *Store) checkPragmas(ctx context.Context) error {
	var fk, rt int
	var mode string
	if err := s.db.QueryRowContext(ctx, `SELECT foreign_keys, recursive_triggers, journal_mode FROM pragma_foreign_keys, pragma_recursive_triggers, pragma_journal_mode`).Scan(&fk, &rt, &mode); err != nil {
		return fmt.Errorf("storage: read settings: %w", err)
	}
	if fk != 1 || rt != 1 || !strings.EqualFold(mode, "wal") {
		return fmt.Errorf("storage: database settings not applied (foreign_keys=%d, recursive_triggers=%d, journal_mode=%s)", fk, rt, mode)
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY, name TEXT NOT NULL, checksum TEXT NOT NULL, applied_at TEXT NOT NULL) STRICT`); err != nil {
		return fmt.Errorf("storage: create migration table: %w", err)
	}
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	known := 0
	for _, e := range entries {
		if v, err := strconv.Atoi(strings.SplitN(e.Name(), "_", 2)[0]); err == nil && v > known {
			known = v
		}
	}
	var newest int
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&newest); err != nil {
		return err
	}
	if newest > known {
		return fmt.Errorf("%w: the database has schema version %d, this DisplayLab knows up to %d; use a newer DisplayLab", ErrNewerSchema, newest, known)
	}
	for _, e := range entries {
		name := e.Name()
		version, err := strconv.Atoi(strings.SplitN(name, "_", 2)[0])
		if err != nil {
			return fmt.Errorf("storage: bad migration name %q", name)
		}
		body, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		checksum := hex.EncodeToString(sum[:])
		var existing string
		err = s.db.QueryRowContext(ctx, `SELECT checksum FROM schema_migrations WHERE version = ?`, version).Scan(&existing)
		switch {
		case err == nil:
			if existing != checksum {
				return fmt.Errorf("storage: migration %s was modified after it was applied", name)
			}
			continue
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("storage: apply %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, name, checksum, applied_at) VALUES (?, ?, ?, ?)`,
			version, name, checksum, fmtTime(time.Now())); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// SchemaVersion returns the highest applied migration.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&v)
	return v, err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// CreateSession inserts a new session in state "created".
func (s *Store) CreateSession(ctx context.Context, sess model.Session) error {
	plan, err := json.Marshal(sess.Plan)
	if err != nil {
		return err
	}
	cctx, err := json.Marshal(sess.Context)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := fmtTime(sess.CreatedAt)
	if _, err := tx.ExecContext(ctx, `INSERT INTO sessions (id, name, kind, simulated, state, state_reason, plan_json, context_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.Name, sess.Kind, boolInt(sess.Simulated), model.StateCreated, "", string(plan), string(cctx), now, now); err != nil {
		return fmt.Errorf("storage: create session: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO session_transitions (session_id, at, from_state, to_state, reason) VALUES (?, ?, '', ?, 'created')`,
		sess.ID, now, model.StateCreated); err != nil {
		return err
	}
	return tx.Commit()
}

type scanner interface{ Scan(...any) error }

func scanSession(r scanner) (model.Session, error) {
	var sess model.Session
	var simulated int
	var plan, cctx, created, updated string
	if err := r.Scan(&sess.ID, &sess.Name, &sess.Kind, &simulated, &sess.State, &sess.StateReason, &plan, &cctx, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.Session{}, ErrNotFound
		}
		return model.Session{}, err
	}
	sess.Simulated = simulated == 1
	if err := json.Unmarshal([]byte(plan), &sess.Plan); err != nil {
		return model.Session{}, fmt.Errorf("storage: decode plan: %w", err)
	}
	if err := json.Unmarshal([]byte(cctx), &sess.Context); err != nil {
		return model.Session{}, fmt.Errorf("storage: decode context: %w", err)
	}
	var err error
	if sess.CreatedAt, err = parseTime(created); err != nil {
		return model.Session{}, err
	}
	if sess.UpdatedAt, err = parseTime(updated); err != nil {
		return model.Session{}, err
	}
	return sess, nil
}

const sessionColumns = `id, name, kind, simulated, state, state_reason, plan_json, context_json, created_at, updated_at`

// GetSession returns a session.
func (s *Store) GetSession(ctx context.Context, id string) (model.Session, error) {
	return scanSession(s.db.QueryRowContext(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE id = ?`, id))
}

// ListSessions returns sessions, newest first.
func (s *Store) ListSessions(ctx context.Context, limit int) ([]model.Session, error) {
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+sessionColumns+` FROM sessions ORDER BY created_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Session
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

// SessionsInState returns sessions currently in state.
func (s *Store) SessionsInState(ctx context.Context, state model.SessionState) ([]model.Session, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE state = ? ORDER BY created_at`, state)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Session
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

// Transition moves a session to state to if its current state is one of
// from, recording the transition. It returns the updated session.
func (s *Store) Transition(ctx context.Context, id string, from []model.SessionState, to model.SessionState, reason string, at time.Time) (model.Session, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return model.Session{}, err
	}
	defer tx.Rollback()
	var cur model.SessionState
	if err := tx.QueryRowContext(ctx, `SELECT state FROM sessions WHERE id = ?`, id).Scan(&cur); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.Session{}, ErrNotFound
		}
		return model.Session{}, err
	}
	allowed := false
	for _, f := range from {
		if f == cur {
			allowed = true
		}
	}
	if !allowed {
		return model.Session{}, fmt.Errorf("%w: %s → %s", ErrInvalidTransition, cur, to)
	}
	// The transition is recorded first: the schema only lets a session's
	// state change to match its newest transition.
	ts := fmtTime(at)
	if _, err := tx.ExecContext(ctx, `INSERT INTO session_transitions (session_id, at, from_state, to_state, reason) VALUES (?, ?, ?, ?, ?)`,
		id, ts, cur, to, reason); err != nil {
		return model.Session{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET state = ?, state_reason = ?, updated_at = ? WHERE id = ?`, to, reason, ts, id); err != nil {
		return model.Session{}, err
	}
	sess, err := scanSession(tx.QueryRowContext(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE id = ?`, id))
	if err != nil {
		return model.Session{}, err
	}
	return sess, tx.Commit()
}

// Transitions returns a session's state history.
func (s *Store) Transitions(ctx context.Context, id string) ([]model.Transition, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT at, from_state, to_state, reason FROM session_transitions WHERE session_id = ? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Transition
	for rows.Next() {
		var tr model.Transition
		var at string
		if err := rows.Scan(&at, &tr.From, &tr.To, &tr.Reason); err != nil {
			return nil, err
		}
		if tr.At, err = parseTime(at); err != nil {
			return nil, err
		}
		out = append(out, tr)
	}
	return out, rows.Err()
}

// NextPatternID allocates a pattern ID that is unique for the lifetime of
// the database.
func (s *Store) NextPatternID(ctx context.Context) (uint64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var v string
	if err := tx.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'next_pattern_id'`).Scan(&v); err != nil {
		return 0, err
	}
	id, err := strconv.ParseUint(v, 10, 63)
	if err != nil || id == 0 {
		return 0, fmt.Errorf("storage: corrupt pattern counter %q", v)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE meta SET value = ? WHERE key = 'next_pattern_id'`, strconv.FormatUint(id+1, 10)); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// MeasuredSteps returns the step indices that already have a measurement.
func (s *Store) MeasuredSteps(ctx context.Context, sessionID string) (map[int]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT step_index FROM measurements WHERE session_id = ?`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var i int
		if err := rows.Scan(&i); err != nil {
			return nil, err
		}
		out[i] = true
	}
	return out, rows.Err()
}

// SaveMeasurement stores a measurement with its readings atomically. It
// fails with ErrNotRunning unless the session is running, and with
// ErrDuplicate if the step already has a measurement.
func (s *Store) SaveMeasurement(ctx context.Context, m model.Measurement, readings []model.Reading) (model.Measurement, error) {
	pattern, err := json.Marshal(m.Pattern)
	if err != nil {
		return model.Measurement{}, err
	}
	stab, err := json.Marshal(m.Stabilization)
	if err != nil {
		return model.Measurement{}, err
	}
	mctx, err := json.Marshal(m.Context)
	if err != nil {
		return model.Measurement{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return model.Measurement{}, err
	}
	defer tx.Rollback()
	var state model.SessionState
	if err := tx.QueryRowContext(ctx, `SELECT state FROM sessions WHERE id = ?`, m.SessionID).Scan(&state); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.Measurement{}, ErrNotFound
		}
		return model.Measurement{}, err
	}
	if state != model.StateRunning {
		return model.Measurement{}, ErrNotRunning
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO measurements (session_id, step_index, role, pattern_id, pattern_json, simulated,
		x, y, z, sd_x, sd_y, sd_z, n, unstable, low_signal, noisy, stabilization_json, context_json, started_at, completed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.SessionID, m.StepIndex, m.Role, m.Pattern.ID, string(pattern), boolInt(m.Simulated),
		m.XYZ.X, m.XYZ.Y, m.XYZ.Z, m.StdDev.X, m.StdDev.Y, m.StdDev.Z, m.N,
		boolInt(m.Flags.Unstable), boolInt(m.Flags.LowSignal), boolInt(m.Flags.Noisy),
		string(stab), string(mctx), fmtTime(m.StartedAt), fmtTime(m.CompletedAt))
	if err != nil {
		if isUniqueViolation(err) {
			return model.Measurement{}, ErrDuplicate
		}
		return model.Measurement{}, fmt.Errorf("storage: insert measurement: %w", err)
	}
	if m.ID, err = res.LastInsertId(); err != nil {
		return model.Measurement{}, err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO readings (measurement_id, seq, phase, x, y, z, start_at, end_at, simulated) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return model.Measurement{}, err
	}
	defer stmt.Close()
	for _, r := range readings {
		if _, err := stmt.ExecContext(ctx, m.ID, r.Seq, r.Phase, r.XYZ.X, r.XYZ.Y, r.XYZ.Z, fmtTime(r.Start), fmtTime(r.End), boolInt(r.Simulated)); err != nil {
			return model.Measurement{}, fmt.Errorf("storage: insert reading: %w", err)
		}
	}
	return m, tx.Commit()
}

func isUniqueViolation(err error) bool {
	var se *sqlite.Error
	if errors.As(err, &se) {
		return se.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE || se.Code() == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY
	}
	return false
}

const measurementColumns = `id, session_id, step_index, role, pattern_json, simulated, x, y, z, sd_x, sd_y, sd_z, n,
	unstable, low_signal, noisy, stabilization_json, context_json, started_at, completed_at`

// Measurements returns a session's measurements ordered by step.
func (s *Store) Measurements(ctx context.Context, sessionID string) ([]model.Measurement, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+measurementColumns+` FROM measurements WHERE session_id = ? ORDER BY step_index`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Measurement
	for rows.Next() {
		var m model.Measurement
		var pattern, stab, mctx, started, completed string
		var simulated, unstable, low, noisy int
		if err := rows.Scan(&m.ID, &m.SessionID, &m.StepIndex, &m.Role, &pattern, &simulated, &m.XYZ.X, &m.XYZ.Y, &m.XYZ.Z,
			&m.StdDev.X, &m.StdDev.Y, &m.StdDev.Z, &m.N, &unstable, &low, &noisy, &stab, &mctx, &started, &completed); err != nil {
			return nil, err
		}
		m.Simulated, m.Flags = simulated == 1, model.Flags{Unstable: unstable == 1, LowSignal: low == 1, Noisy: noisy == 1}
		if err := json.Unmarshal([]byte(pattern), &m.Pattern); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(stab), &m.Stabilization); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(mctx), &m.Context); err != nil {
			return nil, err
		}
		if m.StartedAt, err = parseTime(started); err != nil {
			return nil, err
		}
		if m.CompletedAt, err = parseTime(completed); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Readings returns the readings of a measurement in order.
func (s *Store) Readings(ctx context.Context, measurementID int64) ([]model.Reading, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT seq, phase, x, y, z, start_at, end_at, simulated FROM readings WHERE measurement_id = ? ORDER BY seq`, measurementID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Reading
	for rows.Next() {
		var r model.Reading
		var start, end string
		var simulated int
		if err := rows.Scan(&r.Seq, &r.Phase, &r.XYZ.X, &r.XYZ.Y, &r.XYZ.Z, &start, &end, &simulated); err != nil {
			return nil, err
		}
		r.Simulated = simulated == 1
		if r.Start, err = parseTime(start); err != nil {
			return nil, err
		}
		if r.End, err = parseTime(end); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CreateDevice stores a paired device with the SHA-256 hash of its token.
func (s *Store) CreateDevice(ctx context.Context, d model.Device, tokenHash [32]byte) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO devices (id, name, token_hash, created_at) VALUES (?, ?, ?, ?)`,
		d.ID, d.Name, tokenHash[:], fmtTime(d.CreatedAt))
	return err
}

func scanDevice(r scanner) (model.Device, error) {
	var d model.Device
	var created string
	var seen, revoked sql.NullString
	if err := r.Scan(&d.ID, &d.Name, &created, &seen, &revoked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.Device{}, ErrNotFound
		}
		return model.Device{}, err
	}
	var err error
	if d.CreatedAt, err = parseTime(created); err != nil {
		return model.Device{}, err
	}
	for _, p := range []struct {
		src sql.NullString
		dst **time.Time
	}{{seen, &d.LastSeenAt}, {revoked, &d.RevokedAt}} {
		if p.src.Valid {
			t, err := parseTime(p.src.String)
			if err != nil {
				return model.Device{}, err
			}
			*p.dst = &t
		}
	}
	return d, nil
}

// DeviceByTokenHash returns the non-revoked device with the token hash.
func (s *Store) DeviceByTokenHash(ctx context.Context, hash [32]byte) (model.Device, error) {
	return scanDevice(s.db.QueryRowContext(ctx, `SELECT id, name, created_at, last_seen_at, revoked_at FROM devices
		WHERE token_hash = ? AND revoked_at IS NULL`, hash[:]))
}

// Devices returns all paired devices, newest first.
func (s *Store) Devices(ctx context.Context) ([]model.Device, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, created_at, last_seen_at, revoked_at FROM devices ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// TouchDevice records that a device was seen.
func (s *Store) TouchDevice(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE devices SET last_seen_at = ? WHERE id = ? AND revoked_at IS NULL`, fmtTime(at), id)
	return err
}

// RevokeDevice revokes a device permanently.
func (s *Store) RevokeDevice(ctx context.Context, id string, at time.Time) error {
	res, err := s.db.ExecContext(ctx, `UPDATE devices SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, fmtTime(at), id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

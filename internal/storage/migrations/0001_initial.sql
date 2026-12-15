-- SPDX-License-Identifier: AGPL-3.0-only
-- DisplayLab schema version 1.
-- Measurements, readings and session transitions are immutable: triggers
-- reject every UPDATE and DELETE (the connection enables recursive_triggers,
-- so INSERT OR REPLACE cannot bypass them either). Readings can only be
-- added to the newest measurement (DisplayLab writes both in one
-- transaction). New analysis never overwrites stored data.

CREATE TABLE meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
) STRICT;

INSERT INTO meta (key, value) VALUES ('next_pattern_id', '1');

CREATE TABLE sessions (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    kind         TEXT NOT NULL CHECK (kind IN ('grayscale')),
    simulated    INTEGER NOT NULL CHECK (simulated IN (0, 1)),
    state        TEXT NOT NULL CHECK (state IN ('created', 'running', 'paused', 'completed', 'aborted', 'failed')),
    state_reason TEXT NOT NULL,
    plan_json    TEXT NOT NULL CHECK (json_valid(plan_json)),
    context_json TEXT NOT NULL CHECK (json_valid(context_json)),
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL
) STRICT;

CREATE INDEX sessions_created_at ON sessions (created_at);

CREATE TRIGGER sessions_identity_immutable
BEFORE UPDATE OF id, name, kind, simulated, plan_json, context_json, created_at ON sessions
BEGIN
    SELECT RAISE(ABORT, 'session identity, plan and context are immutable');
END;

CREATE TRIGGER sessions_no_delete
BEFORE DELETE ON sessions
BEGIN
    SELECT RAISE(ABORT, 'sessions cannot be deleted');
END;

CREATE TABLE session_transitions (
    id         INTEGER PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES sessions (id),
    at         TEXT NOT NULL,
    from_state TEXT NOT NULL,
    to_state   TEXT NOT NULL,
    reason     TEXT NOT NULL
) STRICT;

CREATE INDEX session_transitions_session ON session_transitions (session_id, id);

-- A session's state only changes together with a recorded transition: the
-- newest transition must lead from the old state to the new one.
CREATE TRIGGER sessions_state_follows_transition
BEFORE UPDATE OF state, state_reason ON sessions
WHEN NOT EXISTS (
    SELECT 1 FROM session_transitions t
    WHERE t.id = (SELECT MAX(id) FROM session_transitions WHERE session_id = NEW.id)
      AND t.from_state = OLD.state AND t.to_state = NEW.state AND t.reason = NEW.state_reason
)
BEGIN
    SELECT RAISE(ABORT, 'session state changes require a matching transition');
END;

CREATE TRIGGER session_transitions_no_update BEFORE UPDATE ON session_transitions
BEGIN
    SELECT RAISE(ABORT, 'session transitions are immutable');
END;

CREATE TRIGGER session_transitions_no_delete BEFORE DELETE ON session_transitions
BEGIN
    SELECT RAISE(ABORT, 'session transitions are immutable');
END;

CREATE TABLE measurements (
    id                 INTEGER PRIMARY KEY,
    session_id         TEXT NOT NULL REFERENCES sessions (id),
    step_index         INTEGER NOT NULL CHECK (step_index >= 0),
    role               TEXT NOT NULL CHECK (role IN ('step', 'drift_check')),
    pattern_id         INTEGER NOT NULL CHECK (pattern_id > 0),
    pattern_json       TEXT NOT NULL CHECK (json_valid(pattern_json)),
    simulated          INTEGER NOT NULL CHECK (simulated IN (0, 1)),
    x                  REAL NOT NULL,
    y                  REAL NOT NULL,
    z                  REAL NOT NULL,
    sd_x               REAL NOT NULL CHECK (sd_x >= 0),
    sd_y               REAL NOT NULL CHECK (sd_y >= 0),
    sd_z               REAL NOT NULL CHECK (sd_z >= 0),
    n                  INTEGER NOT NULL CHECK (n > 0),
    unstable           INTEGER NOT NULL CHECK (unstable IN (0, 1)),
    low_signal         INTEGER NOT NULL CHECK (low_signal IN (0, 1)),
    noisy              INTEGER NOT NULL CHECK (noisy IN (0, 1)),
    stabilization_json TEXT NOT NULL CHECK (json_valid(stabilization_json)),
    context_json       TEXT NOT NULL CHECK (json_valid(context_json)),
    started_at         TEXT NOT NULL,
    completed_at       TEXT NOT NULL,
    UNIQUE (session_id, step_index),
    UNIQUE (pattern_id)
) STRICT;

CREATE TRIGGER measurements_no_update BEFORE UPDATE ON measurements
BEGIN
    SELECT RAISE(ABORT, 'measurements are immutable');
END;

CREATE TRIGGER measurements_no_delete BEFORE DELETE ON measurements
BEGIN
    SELECT RAISE(ABORT, 'measurements are immutable');
END;

CREATE TABLE readings (
    id             INTEGER PRIMARY KEY,
    measurement_id INTEGER NOT NULL REFERENCES measurements (id),
    seq            INTEGER NOT NULL CHECK (seq >= 0),
    phase          TEXT NOT NULL CHECK (phase IN ('stabilize', 'final')),
    x              REAL NOT NULL,
    y              REAL NOT NULL,
    z              REAL NOT NULL,
    start_at       TEXT NOT NULL,
    end_at         TEXT NOT NULL,
    simulated      INTEGER NOT NULL CHECK (simulated IN (0, 1)),
    UNIQUE (measurement_id, seq)
) STRICT;

-- Readings belong to the newest measurement (DisplayLab writes them in the
-- same transaction) and carry its simulated flag.
CREATE TRIGGER readings_with_their_measurement BEFORE INSERT ON readings
WHEN NEW.measurement_id IS NOT (SELECT MAX(id) FROM measurements)
  OR NEW.simulated IS NOT (SELECT simulated FROM measurements WHERE id = NEW.measurement_id)
BEGIN
    SELECT RAISE(ABORT, 'readings can only be added with their measurement and its simulated flag');
END;

CREATE TRIGGER readings_no_update BEFORE UPDATE ON readings
BEGIN
    SELECT RAISE(ABORT, 'readings are immutable');
END;

CREATE TRIGGER readings_no_delete BEFORE DELETE ON readings
BEGIN
    SELECT RAISE(ABORT, 'readings are immutable');
END;

CREATE TABLE devices (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    token_hash   BLOB NOT NULL UNIQUE CHECK (length(token_hash) = 32),
    created_at   TEXT NOT NULL,
    last_seen_at TEXT,
    revoked_at   TEXT
) STRICT;

CREATE TRIGGER devices_no_delete
BEFORE DELETE ON devices
BEGIN
    SELECT RAISE(ABORT, 'devices are kept for the record; revoke instead');
END;

CREATE TRIGGER devices_no_unrevoke
BEFORE UPDATE OF revoked_at ON devices
WHEN OLD.revoked_at IS NOT NULL
BEGIN
    SELECT RAISE(ABORT, 'a revoked device stays revoked');
END;

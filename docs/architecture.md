# Architecture

This document describes DisplayLab as built in version 0.1 and how it fits the roadmap in specification 1.0.

## Overview

One Go service, `displaylab`, owns every measurement and all colour maths. Instruments and pattern generators are interchangeable adapters behind two interfaces, `Meter` and `PatternSink`. Frontends only display data and send commands.

```
 Browser on the computer        Phone on the LAN (paired)
        │ http://127.0.0.1               │ https://<lan-address> (local CA or own cert)
        ▼                                ▼
 ┌──────────────────────────── displaylab (Go) ─────────────────────────────┐
 │  api: REST commands + one WebSocket event stream, auth, LAN listener     │
 │     │                         ▲                                          │
 │     ▼                         │ events (epoch + sequence numbers)        │
 │  measurement: Engine ──── state machine per step ──── analysis           │
 │     │            │                                      │                │
 │     │            ▼                                      ▼                │
 │     │   device.Meter / device.PatternSink        reference (Reference    │
 │     │      └─ simulator (0.1)                     Engine) → colorcore    │
 │     ▼                                                                    │
 │  storage: SQLite (immutable measurements and readings, migrations)       │
 └──────────────────────────────────────────────────────────────────────────┘
```

The web UI is React + TypeScript built with Vite and embedded in the binary (`internal/webui`). The binary has no cgo and no runtime dependencies. It is built for Windows, macOS and Linux on amd64 and arm64.

## Packages

| Package | Responsibility |
|---|---|
| `cmd/displaylab` | Flags, data directory and single-instance lock, start-up and graceful shutdown. |
| `internal/colorcore` | Colour maths: chromaticity, CIE Lab, ΔE76/ΔE2000, Ohno (2013) CCT and Duv, BT.1886, PQ, ICtCp and ΔE ITP, matrices. No I/O. |
| `internal/reference` | The **Reference Engine**: analyses a grayscale against a fixed observer (CIE 1931 2°), white point (D65) and standard (BT.709/BT.1886). These are independent parameters, and 0.1 accepts only these values. |
| `internal/device` | The `Meter` and `PatternSink` interfaces, patterns with unique IDs and quantised code values, and signal paths. |
| `internal/simulator` | A deterministic display, colorimeter and pattern generator with a watchdog. Its profiles are `realistic`, `ideal`, `fast` and `stress`. |
| `internal/measurement` | The measurement engine: sweep plans, the per-step state machine, stabilisation, pause, resume and recovery, live events and session reports. |
| `internal/storage` | SQLite through the pure-Go `modernc.org/sqlite`. It has embedded, checksummed migrations and triggers that make stored data immutable. |
| `internal/events` | The event bus. It is ordered by sequence number within a server epoch and keeps a ring buffer for replay after reconnects. |
| `internal/auth` | Admin sign-in, pairing codes, device tokens, CSRF tokens and rate limits. |
| `internal/tlsutil` | The local certificate authority (name-constrained) and server certificates. |
| `internal/api` | HTTP handlers, security middleware, the WebSocket stream and the LAN listener manager. |
| `internal/webui` | The embedded, built web UI. |
| `web/` | Source of the web UI, with unit tests (Vitest) and end-to-end tests (Playwright). |
| `tools/` | Generators for the golden files, the icons and the licence notices. |

## Measurement

### Sweep plan

A grayscale sweep with *n* = 10 or 20 steps measures, in this order: black (0 %), white (100 %), the remaining levels *i*/*n* in ascending order, and white again as a **drift check**. Black and white come first because the BT.1886 target depends on both, so every later step is analysed as soon as it is stored. The drift check compares white at the end with white at the start.

### State machine per step

Every step runs through the same states, so a reading can never be attributed to the previous pattern:

1. **Prepare.** Before the first step of every run (start and each resume), confirm that the meter (`Check`) and the generator (`Status`) respond. A device that does not respond pauses the session with a reason before any pattern is shown.
2. **Lock.** One session runs at a time. The engine owns both devices for the whole session.
3. **Send pattern.** Each pattern gets a unique, persistent ID (`meta.next_pattern_id`, never reused) and quantised code values for the chosen bit depth. Its signal path is recorded.
4. **Confirm.** The generator must acknowledge that pattern ID before a timeout. Acknowledgements for other IDs are ignored. Without confirmation the pattern is sent once more, and then the session pauses with reason `generator_no_ack`.
5. **Minimum wait.** A fixed settling time per profile.
6. **Stabilise.** Readings form a sliding window. Drift (least-squares slope × window span) and spread are computed for luminance and u′v′. Each luminance limit is relative with an absolute floor, so dim patches are not held to an impossible relative standard. Chromaticity is judged only above the low-signal threshold. When the window is stable, the engine moves on. On timeout, the step is stored with the flag *unstable*; it is not discarded.
7. **Measure.** The final readings are taken; their mean and standard deviation become the measurement.
8. **Validate.** The generator must still report the same pattern ID and must not have fallen back to its idle screen. Otherwise the whole step is repeated, and repeated mismatches pause the session (`pattern_mismatch`). Non-finite readings are rejected and retried, noisy final readings are flagged, and luminance below the meter's low-signal threshold is flagged *low signal*.
9. **Store.** The measurement and every reading behind it are written in one transaction. Then a `measurement.saved` event follows.

Instrument errors are handled by type. Transient errors are retried a bounded number of times. A disconnected or unreliable instrument pauses the session with a reason. A heartbeat goroutine keeps the generator's watchdog fed during the whole session. The watchdog shows a dark idle screen if heartbeats stop; its maximum reaction time is 10 s and the simulator's default is 8 s. When a session ends, the generator returns to idle.

### Pause, resume, stop and recovery

Pausing cancels the step in progress, and resuming measures it again from the start. The one exception is a pause that arrives while the step's measurement is being written: that transaction completes, the step is kept, and resuming continues after it. Already stored steps are never measured twice, because `(session, step)` is unique in the database.

Other interruptions also pause the session:

- **DisplayLab stops during a sweep:** paused with `backend_shutdown`. A stopping DisplayLab refuses new runs.
- **DisplayLab crashed:** paused at the next start with `backend_restarted`.
- **A device fault:** paused with a device-specific reason (instrument or generator disconnected, unreliable readings, no confirmation, pattern mismatch).
- **Any other problem, such as the database:** paused with `internal_error`. Stored steps stay valid, so a sweep is never failed for good.
- **The final state cannot be written:** the session stays `running` with no run behind it. Start, Pause and Stop all recover such a session (`interrupted`).

Every paused session can be resumed.

The measurement runs entirely in the backend. Clients only send commands and follow events, so a phone that loses its connection does not affect the sweep.

## Data model

SQLite runs in WAL mode with `synchronous=FULL`, foreign keys on and every write transaction `IMMEDIATE`. Tables are `STRICT`. The database path is URI-escaped, so any directory name works, and the settings are verified after opening. A database from a newer DisplayLab (an unknown schema version) is refused rather than used. Triggers enforce what the specification requires:

- `measurements` and `readings` can be neither updated nor deleted. `recursive_triggers` is on, so `INSERT OR REPLACE` cannot get around this.
- New readings can only belong to the newest measurement and must carry its `simulated` flag. DisplayLab writes a measurement and its readings in one transaction, so readings cannot be added to an earlier step.
- Session transitions are append-only.
- A session's identity, name, plan and context are immutable.
- A session's state only changes together with a transition record that leads from the old state to the new one.
- Devices cannot be deleted, and a revocation cannot be undone.

Every measurement stores the pattern (ID, code values, bit depth, window), the mean XYZ, standard deviation, the number of readings, flags, stabilisation statistics and timestamps. Every reading stores its own raw XYZ, phase (settling or final) and times. Every row carries a `simulated` flag. A simulated measurement is marked in the database, in the API, in exports and in the UI.

The analysis is not stored. It is computed from the stored measurements by a versioned algorithm (`reference-grayscale/1`), and the report records the algorithm version and its parameters. New maths therefore produces a new analysis and never overwrites a measurement. This is the *AnalysisRun* principle from the specification. Persisted analysis runs arrive with the Perceptual Engine.

## Events

The server keeps one ordered event stream per process lifetime (an *epoch*). These events are emitted:

| Event | Meaning |
|---|---|
| `session.updated` | A session changed state. |
| `step.started` | A step started, with its pattern ID and attempt number. |
| `reading` | A live reading during settling or the final readings. Chromaticity, Δu′v′ and RGB balance are already computed. |
| `measurement.saved` | A step was stored. |
| `engine.warning` | A recoverable problem, such as a retried reading. |
| `lan.updated`, `device.paired`, `device.revoked` | Administrative changes, sent only to the desktop. |

A client connects with `?epoch=…&since=<last sequence number>` and receives exactly the events it missed from a ring buffer of 4,096 events. If that is no longer possible (a new epoch or an overflowed buffer), the server sets `resync: true`, and the client reloads its state over REST. The server sends a keepalive every 15 s, and the client reconnects after 40 s of silence. Stored data in the UI is always re-read from the API rather than derived from events. The session detail also includes the current step and latest reading, so a client that connects mid-step can show it at once.

## Simulator

The simulator is a pure function of its configuration, its seed and the times of the calls made to it. Under the virtual clock the tests use, a seed reproduces a session exactly. In real time the same seed gives the same simulated display, noise and faults, but readings can differ slightly (around 10⁻⁶ relative), because the display model and integration depend on when each reading happens. Seeds are limited to 2⁵³ − 1, so they survive JSON in JavaScript. The simulator models:

- **Display:** BT.709 primaries, per-channel gamma and gain, black level, brightness limiting (ABL) above a window size, warm-up recovery, white drift and an exponential panel response.
- **Meter:** relative and absolute noise, integration time inversely proportional to luminance, and integration over the displayed light (including panel response) during the reading interval.
- **Generator:** acknowledgement delays, extra random delays, dropped acknowledgements, and a watchdog that falls back to a dark idle screen.
- **Faults:** hanging readings, transient errors, NaN readings, a one-time instrument disconnection and a one-time generator disconnection. While the generator is disconnected every call fails and its watchdog receives no contact.

The simulator records ground truth for every reading, so tests can prove that no reading is attributed to a wrong pattern.

## Roadmap

The versions have no dates; order and acceptance gates drive the plan.

| Version | Content |
|---|---|
| **0.1** (this release) | The foundation: Reference Engine with golden tests, simulator, measurement engine, database, web UI and live control from a phone. No hardware. |
| 0.2 | A colorimeter through ArgyllCMS `spotread` behind the `Meter` interface (one persistent process with an exclusive lock). Noise-based default thresholds. Recovery from a USB disconnection. |
| 0.3 (MVP) | The first complete SDR calibration: Reference Engine and Perceptual Engine reported separately, Capture White Point, and A–B–A observer comparison. |
| 0.4 | Other observers (CIE 2015 10°, custom CMF files) and personal white points that are marked for re-verification. |
| 0.5 | HDR10 (HGiG and DTM off reported separately, ΔE ITP), verified signal paths, PGenerator+ and the optional DisplayLab Agent. |
| 1.0 | Installation packages for Windows, macOS and Linux, and a ValidationReport at levels 1 and 2. |

An experimental camera sensor is a side track and never blocks the main track.

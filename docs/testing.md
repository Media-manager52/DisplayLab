# Testing and validation

This document lists DisplayLab's quality gates, what each test proves, and what version 0.1 cannot validate without physical equipment.

## Quality gates

All gates run in CI ([.github/workflows/ci.yml](../.github/workflows/ci.yml)) on every push and pull request. A release tag runs them again before anything is built.

| Gate | Where | Command |
|---|---|---|
| Module files tidy and verified | Linux, macOS, Windows | `go mod verify`, `go mod tidy -diff` |
| Formatting | Linux, macOS, Windows | `gofmt -l` on all tracked Go files must be empty |
| Static analysis | Linux, macOS, Windows | `go vet ./...` |
| Static analysis | Linux | `go tool staticcheck ./...` |
| Unit, integration, golden and acceptance tests with the race detector | Linux, macOS, Windows | `go test -race -count=1 ./...` |
| Fuzzing of every parser (20 s each) | Linux | `go test -fuzz …` for six targets |
| Pure-Go build (no cgo) | Linux, macOS, Windows | `CGO_ENABLED=0 go build ./cmd/displaylab` |
| TypeScript strict type check | Linux | `npm run typecheck` |
| Lint | Linux | `npm run lint` (ESLint with `typescript-eslint` strict type-checked and React hooks rules, no warnings allowed) |
| UI unit tests | Linux | `npm test` (Vitest) |
| UI production build | Linux | `npm run build` |
| Dependency audit | Linux | `npm audit` (any advisory for shipped packages, high or critical for tools) |
| End-to-end tests against the real binary | Linux, macOS, Windows | `npx playwright test`, including the phone test over HTTPS on a real private network address (required on Linux, and in practice it runs on all three) |
| Golden files reproducible | Linux | Regenerate with the pinned colour-science. The CMF table must be byte-identical; every golden number must agree within 1·10⁻⁹ relative, or 1 mK for CCT (`tools/golden/compare.py`) |
| Licences of shipped dependencies | Linux | `python3 tools/licenses/check.py` |
| Known vulnerabilities in Go code paths | Linux | `go tool govulncheck ./...` |

Every tool version is pinned:

- **Go:** 1.27.5 via `toolchain`, and staticcheck and govulncheck as `tool` dependencies in `go.mod`.
- **Node.js:** 22.23.5 in CI, with exact versions and `package-lock.json`.
- **Python:** colour-science and numpy with hashes.
- **GitHub Actions:** referenced by commit SHA.

## Acceptance criteria of version 0.1

| Criterion (specification 1.0) | Proven by |
|---|---|
| Golden tests pass: CCT within 0.1 K, everything else within 1·10⁻⁶ relative deviation from colour-science | `internal/colorcore` `TestGolden*` (1,373 cases) and `internal/reference` `TestGoldenGrayscale` (14 complete analyses, with summaries); tolerances in [color-science.md](color-science.md). The `golden` CI job proves the files are reproducible. |
| A simulated 20-point sweep is controlled from the iPhone and can be paused and resumed without lost or duplicated measurements | `TestAcceptancePhoneControlsSweepWithPauseResume` (paired device over the LAN handler, virtual time), `TestPauseResumeLosesAndDuplicatesNothing` (a pause mid-step, a minute paused, then resume; every step stored exactly once, with ground-truth attribution) and the Playwright test *a paired phone controls a sweep…* (real binary, HTTPS with the local CA, iPhone 13 emulation, pause and resume tapped on the phone). |
| A lost iPhone signal for 60 s does not stop a running sweep | `TestAcceptancePhoneOffline60Seconds`. The phone disconnects for 60 s of virtual time, the sweep continues, and after reconnecting the phone receives exactly the missed events, in order and without gaps. In the Playwright test, every connection of the emulated phone runs through a WebSocket route. The test cuts the connection mid-sweep and refuses reconnections while more steps are stored. The phone must show that it is reconnecting. After the network returns, it must reconnect with `epoch` and `since`, and the server must replay the missed events (no resync). The phone then catches up and sees the sweep complete. The 60 s is a test scenario, not a limit: the sweep never depends on the phone. The phone itself can only reconnect while phone access is on; it turns itself off after the configured time without use (30 minutes by default). |
| With a deliberately delayed generator in the simulator, no measurement is recorded on a wrong pattern ID | `TestDelayedGeneratorNeverMisattributes`. Generator acknowledgements are delayed by 1.5–3 s with extra random delays. For every reading, the simulator's ground truth (the pattern actually on screen during the integration) is compared with the pattern the measurement was stored under, and no reading may come from another pattern. `TestReadingBeforeActivationSeesOldPattern` shows that the simulator really does show the old pattern until activation, so the test can fail. |
| All quality gates are green in CI on Windows, macOS and Linux | The CI workflow above. |

## What else is tested

- **Measurement engine.**
  - A full sweep, with ground-truth attribution and reproducibility from a seed.
  - Faults must pause the session with a specific reason, and resuming must complete it. The faults are hanging, transient and NaN readings, an instrument disconnect, a generator disconnect and dropped acknowledgements. A missing acknowledgement must pause without storing anything.
  - A database failure mid-sweep pauses the session (`internal_error`) and it can resume.
  - A session left `running` without a run can be paused, resumed and stopped.
  - A shutting-down engine refuses new runs.
  - Every session needs a generator watchdog within 10 s.
  - Stop, recovery after a restart, graceful shutdown, rejection of a second concurrent session, invalid requests and the order of the sweep plan.
  - The stabilisation maths: drift, spread, noise floors, black and chromaticity limits.
- **Simulator.** The tests cover deterministic readings, configuration validation, ABL, an ideal display matching the BT.1886 target, meter faults, dropped acknowledgements, and a watchdog that shows the idle screen within its timeout. They also check that heartbeats keep the pattern alive, that a reading started before a pattern is active sees the old pattern, and that every device reports itself as simulated.
- **Storage.**
  - Migrations are idempotent and checksummed, and a database from a newer version is refused.
  - Measurements, readings and transitions are immutable, also against `INSERT OR REPLACE`.
  - Readings can only be added to the newest measurement, with its `simulated` flag.
  - Session names cannot change, and states only change through transitions.
  - Measured steps and pattern IDs are unique.
  - Devices cannot be deleted and revocation is permanent.
  - Data directories with `#`, `?`, `%`, spaces or non-ASCII characters work.
- **Security.**
  - Sign-in only on loopback, single-use pairing codes, CSRF, cross-origin requests, DNS rebinding (`421`), security headers and rate limits.
  - Request limits: size (`413`), `null` or non-object bodies, unknown fields and trailing data.
  - Device permissions.
  - Revocation ends all of a device's WebSockets within a second, even when the phone does not answer, and the revoking request returns at once.
  - Devices never receive admin-only events, even in a replay.
  - The WebSocket origin check and LAN settings validation.
  - Overlapping requests to turn on phone access never leave a listener running.
  - Hosts for wildcard certificates.
  - The local CA's name constraints (no public or link-local addresses), and that it is never replaced silently when a file is corrupt, missing or unreadable.
- **Event stream.** Replay, resynchronisation after a restart or an overflow, and dropping slow subscribers.
- **Fuzzing.** The targets are the JSON request decoder, device names, durations, pattern quantisation, CCT for any input, and Lab and ΔE2000 for any physical input.
- **UI.** Vitest covers the reconnecting event stream (backoff, replay position, resync, silent connections, revocation), the API client, the state reducer, matching analysis rows to quantised steps, and the formatting. Playwright covers sign-in, a complete simulated sweep, pause and resume, stopping with confirmation, the phone layout, and simulated marking in the UI, title and export. It also covers the whole phone flow over HTTPS: pairing, single-use codes, control, losing the network, removal and turning phone access off.

## Limits of validation without physical equipment

Version 0.1 has no hardware support, and the following can only be validated with real equipment in later versions:

- **Agreement with a real instrument.** Whether DisplayLab's XYZ matches DisplayCAL/ArgyllCMS with the same colorimeter, correction file and observer within 2σ of the measured noise. This is a version 0.2 criterion.
- **Noise-based thresholds.** The default stabilisation limits, minimum waits and timeouts are reasonable starting values tuned on the simulator. The specification sets the final defaults per display profile in version 0.2, from measured instrument noise (30 repeated readings of white).
- **USB disconnection.** Recovery is tested with simulated disconnections. Restarting a real `spotread` process after a USB disconnect is a version 0.2 criterion.
- **Real displays.** Settling times of real panels (local dimming, ABL, OLED behaviour), near-black performance of real colorimeters, and whether the simulator's display model is representative.
- **Pattern generators.** The acknowledgement and watchdog protocol is tested against the simulated generator only. PGenerator+ and other generators arrive in later versions.
- **Real iPhones.** Phone tests use Chromium with iPhone 13 emulation. Installing and trusting the local CA on a real iOS device, Safari's behaviour and Wake Lock on iOS need a manual check on a device.

Everything a user sees in 0.1 is simulated, and the UI, the API, the database and every export say so.

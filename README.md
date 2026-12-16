# DisplayLab

DisplayLab is an open-source program for measuring and calibrating displays: TVs, monitors and projectors. It runs on your computer, shows the measurement live in a browser, and can be controlled from a phone on the same network while you sit in front of the screen.

**Status: version 0.1.** This first release is the foundation: a validated colour-science reference engine, a deterministic display and instrument simulator, the measurement engine and live control from a phone. It does **not** drive real instruments yet. Every measurement in 0.1 comes from the built-in simulator and is marked **simulated** in the UI, the API, the database and every export. Colorimeter support through ArgyllCMS is planned for a later release (see the roadmap in [docs/architecture.md](docs/architecture.md)).

## What 0.1 does

- Grayscale sweeps with 10 or 20 steps above black, at 8, 10 or 12 bits and any window size. Black and white are measured first, and white is measured again at the end to check drift.
- Reference Engine analysis per step: luminance against the BT.1886 target, ΔE2000, Δu′v′ from D65, CCT and Duv (Ohno 2013), RGB balance and point gamma. The analysis uses the CIE 1931 2° observer, D65 and BT.709/BT.1886, and is checked against [colour-science](https://www.colour-science.org/) in golden tests.
- A measurement state machine that never records a reading against the wrong pattern. Each pattern has a unique ID, the generator must confirm it, and readings must settle before they count. Faults pause the sweep with a reason instead of storing bad data.
- Pause, resume and stop, from the computer or a paired phone. Resuming loses and duplicates nothing.
- A simulator with seeded, reproducible noise, warm-up drift, brightness limiting, delayed patterns, dropped connections and instrument faults.
- Stored measurements and readings are immutable, and each session's full history can be exported as JSON.

## Quick start

1. Download the archive for your system from the [latest release](https://github.com/Media-manager52/DisplayLab/releases/latest) and unpack it. Each archive contains one program with the web interface built in; there is nothing else to install.
2. Run `displaylab` (or `displaylab.exe` on Windows) in a terminal. It prints a sign-in link:

   ```
   Open the desktop UI on this computer:
   http://127.0.0.1:8710/#login=…
   ```

3. Open the link in a browser on the same computer and start a sweep.

DisplayLab only listens on `127.0.0.1` until you turn on phone access. The sign-in link changes every time DisplayLab starts. Data is kept in your user configuration folder (`DisplayLab/` under `%AppData%`, `~/Library/Application Support` or `~/.config`); use `-data-dir` to choose another folder.

```
displaylab [-data-dir DIR] [-port 8710] [-log-level info] [-version]
```

### Control from a phone

In the desktop UI, open **Phone access** and choose how the phone connects:

- **Encrypted with a local certificate** (recommended). DisplayLab creates a certificate authority that is restricted to your network addresses. You install it on the phone once, after checking its fingerprint.
- **Encrypted with your own certificate.** Use this if you have a certificate for a domain you control.
- **Unencrypted HTTP.** This is an explicitly insecure compatibility mode, and you must confirm the risk to use it.

Then scan the pairing code with the phone. Each phone gets its own access, which you can remove at any time. Phone access turns itself off after a period without use (30 minutes by default). See [docs/security.md](docs/security.md) for the design.

## Building from source

You need Go 1.27.5 and Node.js 22.12 or later.

```sh
cd web
npm ci
npm run build        # builds the UI into internal/webui/dist
cd ..
go build -trimpath -o displaylab ./cmd/displaylab
```

Release archives are built by [.github/workflows/release.yml](.github/workflows/release.yml), after the full CI has passed, for Linux, macOS and Windows on amd64 and arm64. It runs when a `v*.*.*` tag is pushed, or from the Actions tab (**Release → Run workflow** with the version), which also creates the tag. `scripts/release.sh` builds the same reproducible archives locally.

For UI development, run the backend with `go run ./cmd/displaylab -port 8710`, then run `npm run dev` in `web/`. Vite proxies `/api` to the backend. Open the backend's sign-in link once, and replace its port with 5173.

## Testing

```sh
go test -race ./...                 # unit, integration, golden and acceptance tests
go tool staticcheck ./...
cd web && npm run typecheck && npm run lint && npm test
DISPLAYLAB_BIN=/path/to/displaylab npx playwright test   # end-to-end, from web/
```

[docs/testing.md](docs/testing.md) lists every quality gate, what each test proves, and what cannot be validated without physical equipment.

## Documentation

- [Architecture](docs/architecture.md): components, measurement state machine, data model and roadmap.
- [Colour science](docs/color-science.md): Reference Engine definitions, formulas, references and tolerances.
- [Security](docs/security.md): threat model, authentication, phone pairing and transport modes.
- [Testing](docs/testing.md): quality gates and validation status.

## Licence

DisplayLab is free software under the [GNU Affero General Public License v3.0 only](LICENSE). Third-party components and their licences are listed in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

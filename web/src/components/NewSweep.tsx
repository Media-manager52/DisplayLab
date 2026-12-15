// SPDX-License-Identifier: AGPL-3.0-only
import { useId, useState } from "react";
import type { GrayscaleRequest } from "../api/types";

const profileText: Record<string, string> = {
  realistic: "Realistic: WOLED-like TV with warm-up drift, brightness limiting and instrument noise",
  ideal: "Ideal: perfect BT.709 / BT.1886 display and a noiseless instrument",
  fast: "Fast: the realistic TV with very short instrument readings, for quick tests",
  stress: "Stress: late and lost patterns, a dropped instrument and faulty readings",
};

/** Largest seed that survives JSON in JavaScript (2^53 − 1). */
const maxSeed = Number.MAX_SAFE_INTEGER;

interface Props {
  profiles: string[];
  hardwareSupported: boolean;
  onCreate: (req: GrayscaleRequest) => Promise<string>;
  onCancel: (() => void) | null;
}

export function NewSweep({ profiles, hardwareSupported, onCreate, onCancel }: Props) {
  const [name, setName] = useState("");
  const [points, setPoints] = useState<10 | 20>(20);
  const [windowPercent, setWindow] = useState("10");
  const [bitDepth, setBitDepth] = useState(10);
  const [profile, setProfile] = useState(profiles.includes("realistic") ? "realistic" : (profiles[0] ?? "realistic"));
  const [seed, setSeed] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const ids = { name: useId(), window: useId(), bits: useId(), profile: useId(), seed: useId() };

  const seedValue = seed.trim() === "" ? 0 : Number(seed);
  const seedValid = Number.isSafeInteger(seedValue) && seedValue >= 0 && seedValue <= maxSeed;
  // Phones in comma locales offer "," on the decimal keypad.
  const windowValue = Number(windowPercent.trim().replace(",", "."));
  const windowValid = Number.isFinite(windowValue) && windowValue >= 1 && windowValue <= 100;

  async function submit() {
    if (!seedValid || !windowValid) return;
    setBusy(true);
    setError("");
    try {
      await onCreate({
        name: name.trim(),
        points,
        windowPercent: windowValue,
        bitDepth,
        simulator: { profile, seed: seedValue },
        start: true,
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
      setBusy(false);
    }
  }

  return (
    <form className="new-sweep" onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }} aria-labelledby={`${ids.name}-title`}>
      <h1 id={`${ids.name}-title`}>New grayscale sweep</h1>
      {!hardwareSupported && (
        <p className="sim-notice">
          This version measures with the built-in simulator only. Results are marked as simulated everywhere they appear.
          Colorimeter support follows in a later version.
        </p>
      )}

      <label htmlFor={ids.name}>Name</label>
      <input id={ids.name} value={name} maxLength={120} placeholder={`Grayscale ${points.toString()}-point`} onChange={(e) => setName(e.target.value)} />

      <fieldset>
        <legend>Steps above black</legend>
        <div className="segmented">
          {([10, 20] as const).map((p) => (
            <label key={p}>
              <input type="radio" name="points" value={p} checked={points === p} onChange={() => setPoints(p)} />
              <span>{p} steps</span>
            </label>
          ))}
        </div>
      </fieldset>

      <div className="field-row">
        <div>
          <label htmlFor={ids.window}>Window size</label>
          <div className="with-unit">
            <input
              id={ids.window}
              inputMode="decimal"
              value={windowPercent}
              aria-invalid={!windowValid}
              aria-describedby={windowValid ? undefined : `${ids.window}-error`}
              onChange={(e) => setWindow(e.target.value)}
            />
            <span>% of the screen</span>
          </div>
        </div>
        <div>
          <label htmlFor={ids.bits}>Bit depth</label>
          <select id={ids.bits} value={bitDepth} onChange={(e) => setBitDepth(Number(e.target.value))}>
            <option value={8}>8-bit</option>
            <option value={10}>10-bit</option>
            <option value={12}>12-bit</option>
          </select>
        </div>
      </div>
      {!windowValid && (
        <p id={`${ids.window}-error`} className="field-error">
          Use a window between 1 and 100 %.
        </p>
      )}

      <label htmlFor={ids.profile}>Simulated display</label>
      <select id={ids.profile} value={profile} onChange={(e) => setProfile(e.target.value)}>
        {profiles.map((p) => (
          <option key={p} value={p}>
            {profileText[p] ?? p}
          </option>
        ))}
      </select>

      <label htmlFor={ids.seed}>Seed</label>
      <input
        id={ids.seed}
        inputMode="numeric"
        value={seed}
        placeholder="Random"
        aria-invalid={!seedValid}
        aria-describedby={seedValid ? `${ids.seed}-help` : `${ids.seed}-help ${ids.seed}-error`}
        onChange={(e) => setSeed(e.target.value.replace(/\s/g, ""))}
      />
      <p id={`${ids.seed}-help`} className="help">
        The same seed and settings give the same simulated display, noise and faults. Readings can still differ slightly because
        they depend on measurement timing. Leave it empty for a random seed; it is stored with the session.
      </p>
      {!seedValid && (
        <p id={`${ids.seed}-error`} className="field-error">
          The seed must be a whole number from 0 to {maxSeed}.
        </p>
      )}

      {error !== "" && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
      <div className="form-actions">
        <button type="submit" className="primary" disabled={busy || !seedValid || !windowValid}>
          {busy ? "Starting…" : "Start sweep"}
        </button>
        {onCancel !== null && (
          <button type="button" className="quiet" onClick={onCancel}>
            Cancel
          </button>
        )}
      </div>
    </form>
  );
}

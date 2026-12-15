// SPDX-License-Identifier: AGPL-3.0-only
import { useId, useState } from "react";
import type { Client } from "../api/client";

/** Reads the pairing code from the URL fragment (#code=…), which never reaches the server or logs. */
export function pairingCodeFromHash(hash: string): string {
  return new URLSearchParams(hash.replace(/^#/, "")).get("code") ?? "";
}

function defaultName(): string {
  const ua = navigator.userAgent;
  if (ua.includes("iPhone")) return "iPhone";
  if (ua.includes("iPad")) return "iPad";
  if (ua.includes("Android")) return "Android phone";
  return "Phone";
}

export function Pair({ client, onPaired }: { client: Client; onPaired: () => void }) {
  const [code] = useState(() => pairingCodeFromHash(window.location.hash));
  const [name, setName] = useState(defaultName);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const nameId = useId();
  const insecure = window.location.protocol !== "https:";

  async function submit() {
    setBusy(true);
    setError("");
    try {
      await client.completePairing(code, name.trim());
      onPaired();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
      setBusy(false);
    }
  }

  if (code === "") {
    return (
      <main className="center-page">
        <h1>Pair this phone</h1>
        <p>Open Phone access in DisplayLab on the computer and scan the pairing code with this phone’s camera.</p>
      </main>
    );
  }
  return (
    <main className="center-page">
      <form onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }}>
        <h1>Pair this phone with DisplayLab</h1>
        {insecure && (
          <p className="insecure-warning">
            <strong>Unencrypted connection.</strong> Others on this network can read what this phone sends to DisplayLab.
          </p>
        )}
        <label htmlFor={nameId}>Name of this phone</label>
        <input id={nameId} value={name} maxLength={60} onChange={(e) => setName(e.target.value)} />
        <p className="help">Shown on the computer, so you can remove this phone later.</p>
        {error !== "" && (
          <p className="error" role="alert">
            {error}
          </p>
        )}
        <div className="form-actions">
          <button type="submit" className="primary" disabled={busy || name.trim() === ""}>
            Pair
          </button>
        </div>
      </form>
    </main>
  );
}

export function SignedOut({ message }: { message: string }) {
  const host = window.location.hostname;
  const loopback = host === "127.0.0.1" || host === "localhost" || host === "[::1]" || host === "::1";
  return (
    <main className="center-page">
      <h1>DisplayLab</h1>
      {message !== "" && (
        <p className="error" role="alert">
          {message}
        </p>
      )}
      {loopback ? (
        <p>
          Open DisplayLab with the sign-in link shown in the terminal where it is running. The link starts with{" "}
          <code>
            http://127.0.0.1:{window.location.port || "8710"}/#login=
          </code>
          .
        </p>
      ) : (
        <p>This phone is not paired, or it was removed. On the computer, open Phone access and scan the pairing code with this phone.</p>
      )}
    </main>
  );
}

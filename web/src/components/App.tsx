// SPDX-License-Identifier: AGPL-3.0-only
import { useCallback, useEffect, useRef, useState } from "react";
import { APIError, type Client } from "../api/client";
import type { Me } from "../api/types";
import { Main } from "./Main";
import { Pair, SignedOut, pairingCodeFromHash } from "./Pair";

type Boot =
  | { kind: "loading" }
  | { kind: "pair" }
  | { kind: "signedOut"; message: string }
  | { kind: "ready"; me: Me }
  | { kind: "error"; message: string };

/** Removes the fragment (login token or pairing code) from the address bar and history. */
function clearFragment(path?: string) {
  window.history.replaceState(null, "", path ?? window.location.pathname + window.location.search);
}

function isPairingLink(): boolean {
  return window.location.pathname === "/pair" && pairingCodeFromHash(window.location.hash) !== "";
}

/** Signs in with a login link (#login=…) if present, then identifies the caller. */
async function authenticate(client: Client): Promise<Boot> {
  const fragment = new URLSearchParams(window.location.hash.replace(/^#/, ""));
  const token = fragment.get("login");
  if (token !== null) {
    clearFragment();
    try {
      await client.login(token);
    } catch (e) {
      return { kind: "signedOut", message: e instanceof Error ? e.message : String(e) };
    }
  }
  try {
    const me = await client.me();
    client.setCSRFToken(me.csrfToken);
    return { kind: "ready", me };
  } catch (e) {
    if (e instanceof APIError && e.status === 401) {
      return { kind: "signedOut", message: "" };
    }
    return { kind: "error", message: e instanceof Error ? e.message : String(e) };
  }
}

export function App({ client }: { client: Client }) {
  const [boot, setBoot] = useState<Boot>(() => (isPairingLink() ? { kind: "pair" } : { kind: "loading" }));

  // One sign-in per page load: the link's token is removed from the address
  // bar on first use, so a repeated effect (React development mode runs
  // effects twice) must share the first attempt instead of starting over.
  const firstBoot = useRef<Promise<Boot> | null>(null);
  useEffect(() => {
    if (isPairingLink()) return;
    firstBoot.current ??= authenticate(client);
    void firstBoot.current.then(setBoot);
  }, [client]);

  const retry = useCallback(() => {
    setBoot({ kind: "loading" });
    void authenticate(client).then(setBoot);
  }, [client]);

  switch (boot.kind) {
    case "loading":
      return <p className="center-page muted">Loading DisplayLab…</p>;
    case "pair":
      return (
        <Pair
          client={client}
          onPaired={() => {
            clearFragment("/");
            retry();
          }}
        />
      );
    case "signedOut":
      return window.location.pathname === "/pair" ? <Pair client={client} onPaired={() => undefined} /> : <SignedOut message={boot.message} />;
    case "error":
      return (
        <main className="center-page">
          <h1>DisplayLab</h1>
          <p className="error" role="alert">
            {boot.message}
          </p>
          <button type="button" className="primary" onClick={retry}>
            Try again
          </button>
        </main>
      );
    case "ready":
      return <Main key={boot.me.role + boot.me.name} client={client} me={boot.me} onSignedOut={() => setBoot({ kind: "signedOut", message: "" })} />;
  }
}

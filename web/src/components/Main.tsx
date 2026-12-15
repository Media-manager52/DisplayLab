// SPDX-License-Identifier: AGPL-3.0-only
import { useEffect, useState } from "react";
import type { Client } from "../api/client";
import type { ConnectionState } from "../api/events";
import type { Me } from "../api/types";
import { stateLabel } from "../lib/format";
import { useDisplayLab } from "../useDisplayLab";
import { useWakeLock } from "../useWakeLock";
import { NewSweep } from "./NewSweep";
import { PhoneAccess } from "./PhoneAccess";
import { SessionView } from "./SessionView";
import { SimulatedTag } from "./Status";

type View = "session" | "new" | "phone";

const connectionText: Record<ConnectionState, string> = {
  connecting: "Connecting",
  open: "Live",
  reconnecting: "Reconnecting. Measurements continue on the computer.",
  stopped: "Disconnected",
};

export function Main({ client, me, onSignedOut }: { client: Client; me: Me; onSignedOut: () => void }) {
  const [state, actions] = useDisplayLab(client, me, onSignedOut);
  const [view, setView] = useState<View>("session");
  const admin = me.role === "admin";
  const loaded = state.status !== null;
  const noSessions = loaded && state.sessions.length === 0;
  const shown: View = view === "session" && noSessions ? "new" : view;
  useWakeLock(state.sessions.some((s) => s.state === "running"));

  useEffect(() => {
    if (shown !== "session") document.title = "DisplayLab";
    if (shown === "phone") void actions.refreshLAN().catch(() => undefined);
  }, [shown, actions]);

  const live = state.selectedId !== null ? state.live[state.selectedId] : undefined;
  const detail = state.detail?.session.id === state.selectedId ? state.detail : null;

  return (
    <div className={`app role-${me.role}`}>
      <header className="topbar">
        <span className="brand" aria-label="DisplayLab">
          <span className="brand-ramp" aria-hidden="true">
            <span />
            <span />
            <span />
            <span />
            <span />
          </span>
          DisplayLab
        </span>
        <span className={`conn conn-${state.syncing && state.connection === "open" ? "reconnecting" : state.connection}`} role="status">
          {state.syncing && state.connection === "open" ? "Updating after a reconnect" : connectionText[state.connection]}
        </span>
        <nav className="topnav" aria-label="Main">
          <button type="button" className={shown === "new" ? "nav current" : "nav"} onClick={() => setView("new")}>
            New sweep
          </button>
          {admin && (
            <button type="button" className={shown === "phone" ? "nav current" : "nav"} onClick={() => setView("phone")}>
              Phone access{state.lan?.enabled === true ? " (on)" : ""}
            </button>
          )}
          {admin && (
            <button type="button" className="nav quiet" onClick={() => void actions.logout().catch(() => onSignedOut())}>
              Sign out
            </button>
          )}
        </nav>
      </header>
      {me.insecure && (
        <p className="insecure-warning banner" role="alert">
          <strong>Unencrypted connection.</strong> Others on this network can read and copy this phone’s access to DisplayLab.
        </p>
      )}
      {admin && state.lan?.enabled === true && state.lan.insecure && (
        <p className="insecure-warning banner" role="alert">
          <strong>Phone access is unencrypted.</strong> Anyone on this network can read the traffic and copy a phone’s access.
          Switch to an encrypted mode under Phone access when you can.
        </p>
      )}

      <div className="layout">
        <aside className="sessions" aria-label="Sessions">
          <h2>Sessions</h2>
          {state.sessions.length > 0 && (
            <>
              <select
                className="session-select"
                aria-label="Session"
                value={state.selectedId ?? ""}
                onChange={(e) => {
                  actions.select(e.target.value);
                  setView("session");
                }}
              >
                {state.sessions.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name} ({stateLabel[s.state].toLowerCase()}
                    {s.simulated ? ", simulated" : ""})
                  </option>
                ))}
              </select>
              <ul className="session-list">
                {state.sessions.map((s) => (
                  <li key={s.id}>
                    <button
                      type="button"
                      className={s.id === state.selectedId && shown === "session" ? "current" : ""}
                      aria-current={s.id === state.selectedId && shown === "session" ? "true" : undefined}
                      onClick={() => {
                        actions.select(s.id);
                        setView("session");
                      }}
                    >
                      <span className="session-name">{s.name}</span>
                      <span className={`session-state state-text-${s.state}`}>
                        {stateLabel[s.state]}
                        {s.simulated && <SimulatedTag />}
                      </span>
                    </button>
                  </li>
                ))}
              </ul>
            </>
          )}
        </aside>

        <main className="content">
          {/* Always present, so screen readers announce the first notice too. */}
          <ul className="notices" aria-live="polite">
            {state.notices.map((n) => (
              <li key={n.id}>
                <span>{n.message}</span>
                <button type="button" className="quiet" onClick={() => actions.dismissNotice(n.id)}>
                  Dismiss
                </button>
              </li>
            ))}
          </ul>
          {!loaded && <p className="muted">Loading…</p>}
          {loaded && shown === "new" && (
            <NewSweep
              profiles={state.status?.simulatorProfiles ?? []}
              hardwareSupported={state.status?.hardwareSupported ?? false}
              onCreate={async (req) => {
                const id = await actions.createSession(req);
                setView("session");
                return id;
              }}
              onCancel={noSessions ? null : () => setView("session")}
            />
          )}
          {loaded && shown === "phone" && admin && (
            <PhoneAccess
              client={client}
              lan={state.lan}
              devices={state.devices}
              onSetLAN={actions.setLAN}
              onRevoke={actions.revokeDevice}
              onClose={() => setView("session")}
            />
          )}
          {loaded && shown === "session" && (detail !== null ? <SessionView detail={detail} live={live} onAction={actions.sessionAction} /> : <p className="muted">Loading session…</p>)}
        </main>
      </div>
      <footer className="appfoot">
        DisplayLab {state.status?.version ?? ""}. Free software under the GNU AGPL v3.
      </footer>
    </div>
  );
}

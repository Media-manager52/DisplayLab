// SPDX-License-Identifier: AGPL-3.0-only
import { useCallback, useEffect, useLayoutEffect, useMemo, useReducer, useRef } from "react";
import { APIError, type Client } from "./api/client";
import { EventStream, eventStreamURL } from "./api/events";
import type { BusEvent, GrayscaleRequest, LANRequest, Me } from "./api/types";
import { initialState, needsSessionList, reducer, touchesStoredData, type AppState } from "./state";

export interface Actions {
  select: (id: string | null) => void;
  createSession: (req: GrayscaleRequest) => Promise<string>;
  sessionAction: (id: string, action: "start" | "resume" | "pause" | "abort") => Promise<void>;
  dismissNotice: (id: number) => void;
  refreshLAN: () => Promise<void>;
  setLAN: (req: LANRequest | { enabled: false }) => Promise<void>;
  refreshDevices: () => Promise<void>;
  revokeDevice: (id: string) => Promise<void>;
  logout: () => Promise<void>;
}

const detailDebounceMs = 150;
const retryMs = 2_000;

/**
 * Keeps the application state in sync with the backend: an initial load
 * over REST, then the event stream. Stored data (measurements, analysis) is
 * always re-read from the API, never derived from events, so what the UI
 * shows is what the database holds.
 */
export function useDisplayLab(client: Client, me: Me, onSignedOut: () => void): [AppState, Actions] {
  const [state, dispatch] = useReducer(reducer, me, initialState);
  const stateRef = useRef(state);
  const signedOut = useRef(onSignedOut);
  useLayoutEffect(() => {
    stateRef.current = state;
    signedOut.current = onSignedOut;
  });
  const detailTimer = useRef<number | null>(null);
  const detailRetry = useRef<number | null>(null);
  const detailGen = useRef(0);

  const loadDetail = useCallback(
    (id: string) => {
      const gen = ++detailGen.current;
      const attempt = () => {
        client
          .session(id)
          .then((d) => {
            if (gen === detailGen.current) {
              dispatch({ type: "detail", detail: d });
            }
          })
          .catch((e: unknown) => {
            if (e instanceof APIError && e.status === 401) {
              signedOut.current();
              return;
            }
            if (e instanceof APIError && e.status === 404) {
              return; // the session list reload will drop it
            }
            // Connection trouble: try again while this session is still
            // shown and no newer request has replaced this one.
            detailRetry.current = window.setTimeout(() => {
              detailRetry.current = null;
              if (gen === detailGen.current && stateRef.current.selectedId === id) {
                attempt();
              }
            }, retryMs);
          });
      };
      attempt();
    },
    [client],
  );

  const scheduleDetail = useCallback(() => {
    if (detailTimer.current !== null) {
      window.clearTimeout(detailTimer.current);
    }
    detailTimer.current = window.setTimeout(() => {
      detailTimer.current = null;
      const id = stateRef.current.selectedId;
      if (id !== null) {
        loadDetail(id);
      }
    }, detailDebounceMs);
  }, [loadDetail]);

  const refreshDevices = useCallback(async () => {
    if (me.role !== "admin") return;
    try {
      dispatch({ type: "devices", devices: await client.devices() });
    } catch {
      // Shown again with the next device event or when the panel opens.
    }
  }, [client, me.role]);

  const loadAll = useCallback(async () => {
    // After a backend restart the CSRF token changes (paired devices keep
    // their access): refresh it with everything else.
    client.setCSRFToken((await client.me()).csrfToken);
    const status = await client.status();
    const sessions = await client.sessions();
    dispatch({ type: "loaded", status, sessions });
    if (me.role === "admin") {
      dispatch({ type: "lan", lan: await client.lan() });
      await refreshDevices();
    }
    scheduleDetail();
    return status;
  }, [client, me.role, refreshDevices, scheduleDetail]);

  const streamRef = useRef<EventStream | null>(null);

  useEffect(() => {
    let cancelled = false;
    let resyncTimer: number | null = null;
    // Reload everything after a resync, retrying until it succeeds; until
    // then the UI says it is updating rather than "Live".
    const resync = () => {
      if (resyncTimer !== null) window.clearTimeout(resyncTimer);
      dispatch({ type: "syncing", value: true });
      loadAll()
        .then(() => {
          if (!cancelled) dispatch({ type: "syncing", value: false });
        })
        .catch((e: unknown) => {
          if (e instanceof APIError && e.status === 401) {
            signedOut.current();
          } else if (!cancelled) {
            resyncTimer = window.setTimeout(resync, retryMs);
          }
        });
    };
    const stream = new EventStream({
      url: eventStreamURL,
      connect: (url) => new WebSocket(url),
      handlers: {
        onEvent: (ev: BusEvent) => {
          const before = stateRef.current;
          dispatch({ type: "event", event: ev });
          if (touchesStoredData(ev, before.selectedId) || (ev.type === "session.updated" && !before.pinned)) {
            scheduleDetail();
          }
          if (needsSessionList(ev, before.sessions)) {
            client
              .sessions()
              .then((sessions) => dispatch({ type: "sessions", sessions }))
              .catch(() => undefined); // the next event or resync tries again
          }
          if (ev.type === "device.paired" || ev.type === "device.revoked") {
            void refreshDevices();
          }
        },
        onResync: resync,
        onStateChange: (s) => dispatch({ type: "connection", state: s }),
        onConnectFailed: () => {
          void client.me().catch((e: unknown) => {
            if (e instanceof APIError && e.status === 401) {
              signedOut.current();
            }
          });
        },
        onRejected: () => signedOut.current(),
      },
    });
    streamRef.current = stream;
    loadAll()
      .then((status) => {
        if (!cancelled) stream.start(status.epoch, status.seq);
      })
      .catch((e: unknown) => {
        if (e instanceof APIError && e.status === 401) {
          signedOut.current();
        } else if (!cancelled) {
          // The backend may be restarting: connect anyway and resync.
          stream.start("", 0);
        }
      });
    const nudge = () => {
      if (document.visibilityState === "visible") stream.nudge();
    };
    document.addEventListener("visibilitychange", nudge);
    window.addEventListener("online", nudge);
    window.addEventListener("pageshow", nudge);
    return () => {
      cancelled = true;
      if (resyncTimer !== null) window.clearTimeout(resyncTimer);
      stream.stop();
      streamRef.current = null;
      document.removeEventListener("visibilitychange", nudge);
      window.removeEventListener("online", nudge);
      window.removeEventListener("pageshow", nudge);
      if (detailTimer.current !== null) window.clearTimeout(detailTimer.current);
      if (detailRetry.current !== null) window.clearTimeout(detailRetry.current);
    };
  }, [client, loadAll, refreshDevices, scheduleDetail]);

  // Load the detail whenever the selection changes.
  useEffect(() => {
    if (state.selectedId !== null && state.detail?.session.id !== state.selectedId) {
      loadDetail(state.selectedId);
    }
  }, [state.selectedId, state.detail, loadDetail]);

  const actions = useMemo<Actions>(
    () => ({
      select: (id) => dispatch({ type: "select", id, pinned: id !== null }),
      createSession: async (req) => {
        const s = await client.createSession(req);
        dispatch({ type: "sessionChanged", session: s });
        dispatch({ type: "select", id: s.id, pinned: true });
        return s.id;
      },
      sessionAction: async (id, action) => {
        const s = await client.sessionAction(id, action);
        dispatch({ type: "sessionChanged", session: s });
        scheduleDetail();
      },
      dismissNotice: (id) => dispatch({ type: "dismissNotice", id }),
      refreshLAN: async () => {
        dispatch({ type: "lan", lan: await client.lan() });
      },
      setLAN: async (req) => {
        dispatch({ type: "lan", lan: await client.setLAN(req) });
      },
      refreshDevices,
      revokeDevice: async (id) => {
        await client.revokeDevice(id);
        await refreshDevices();
      },
      logout: async () => {
        await client.logout();
        streamRef.current?.stop();
        signedOut.current();
      },
    }),
    [client, refreshDevices, scheduleDetail],
  );

  return [state, actions];
}

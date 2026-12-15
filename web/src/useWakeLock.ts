// SPDX-License-Identifier: AGPL-3.0-only
import { useEffect } from "react";

/**
 * Keeps the screen on while `active`, so a phone used as a remote does not
 * lock in the middle of a sweep. Wake Lock needs a secure context (HTTPS or
 * the computer itself); on unencrypted LAN HTTP it is silently unavailable.
 * The browser drops the lock when the page is hidden, so it is requested
 * again whenever the page becomes visible.
 */
export function useWakeLock(active: boolean): void {
  useEffect(() => {
    if (!active || !window.isSecureContext || !("wakeLock" in navigator)) {
      return;
    }
    let lock: WakeLockSentinel | null = null;
    let stopped = false;
    const acquire = () => {
      if (stopped || document.visibilityState !== "visible" || (lock !== null && !lock.released)) return;
      navigator.wakeLock
        .request("screen")
        .then((l) => {
          if (stopped) {
            void l.release();
          } else {
            lock = l;
          }
        })
        .catch(() => {
          // Denied (battery saver, unsupported): the measurement is unaffected.
        });
    };
    acquire();
    document.addEventListener("visibilitychange", acquire);
    return () => {
      stopped = true;
      document.removeEventListener("visibilitychange", acquire);
      if (lock !== null && !lock.released) void lock.release();
    };
  }, [active]);
}

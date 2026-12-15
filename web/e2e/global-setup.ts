// SPDX-License-Identifier: AGPL-3.0-only
import { spawn } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";

function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const srv = createServer();
    srv.once("error", reject);
    srv.listen(0, "127.0.0.1", () => {
      const addr = srv.address();
      if (addr === null || typeof addr === "string") {
        reject(new Error("no port"));
        return;
      }
      srv.close(() => resolve(addr.port));
    });
  });
}

/** Starts DisplayLab and exposes its sign-in link to the tests. */
export default async function globalSetup(): Promise<() => Promise<void>> {
  const bin = process.env.DISPLAYLAB_BIN;
  if (bin === undefined || bin === "") {
    throw new Error("set DISPLAYLAB_BIN to a DisplayLab binary built with the web UI");
  }
  const dataDir = mkdtempSync(join(tmpdir(), "displaylab-e2e-"));
  const port = await freePort();
  const child = spawn(bin, ["-data-dir", dataDir, "-port", String(port), "-log-level", "warn"], {
    stdio: ["ignore", "inherit", "pipe"],
  });
  let log = "";
  const loginURL = await new Promise<string>((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error(`DisplayLab did not start:\n${log}`)), 20_000);
    child.stderr.on("data", (chunk: Buffer) => {
      log += chunk.toString();
      process.stderr.write(chunk);
      const m = /http:\/\/127\.0\.0\.1:\d+\/#login=[A-Za-z0-9_-]+/.exec(log);
      if (m !== null) {
        clearTimeout(timer);
        resolve(m[0]);
      }
    });
    child.once("exit", (code) => {
      clearTimeout(timer);
      reject(new Error(`DisplayLab exited with ${String(code)}:\n${log}`));
    });
  });
  process.env.DISPLAYLAB_LOGIN_URL = loginURL;
  process.env.DISPLAYLAB_BASE_URL = `http://127.0.0.1:${String(port)}`;

  return async () => {
    const exited = new Promise<void>((resolve) => child.once("exit", () => resolve()));
    child.kill(process.platform === "win32" ? undefined : "SIGTERM");
    await Promise.race([exited, new Promise((r) => setTimeout(r, 10_000))]);
    rmSync(dataDir, { recursive: true, force: true });
  };
}

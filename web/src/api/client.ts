// SPDX-License-Identifier: AGPL-3.0-only
import type {
  APIErrorBody,
  Device,
  GrayscaleRequest,
  LANRequest,
  LANStatus,
  Me,
  Pairing,
  Session,
  SessionDetail,
  Status,
} from "./types";

/** An error response from the API (or a network failure, status 0). */
export class APIError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = "APIError";
    this.status = status;
    this.code = code;
  }
}

function isErrorBody(v: unknown): v is APIErrorBody {
  if (typeof v !== "object" || v === null || !("error" in v)) {
    return false;
  }
  const e = v.error;
  return typeof e === "object" && e !== null && "code" in e && "message" in e;
}

export type FetchLike = (input: string, init: RequestInit) => Promise<Response>;

/** How long a request may take before it is given up (a dead Wi-Fi link can stall for minutes). */
export const requestTimeoutMs = 15_000;

/**
 * Client for the REST API. State-changing requests carry the CSRF token
 * the server issued for this session (GET /api/v1/auth/me).
 */
export class Client {
  private csrfToken = "";
  private readonly fetchImpl: FetchLike;

  constructor(fetchImpl: FetchLike = (input, init) => fetch(input, init)) {
    this.fetchImpl = fetchImpl;
  }

  setCSRFToken(token: string): void {
    this.csrfToken = token;
  }

  async request<T>(method: string, path: string, body?: unknown): Promise<T> {
    try {
      return await this.send<T>(method, path, body);
    } catch (e) {
      // The CSRF token changes when DisplayLab restarts. Refresh it once and
      // repeat the request, so a phone keeps working across a restart.
      if (e instanceof APIError && e.status === 403 && e.code === "csrf") {
        this.csrfToken = (await this.send<Me>("GET", "/api/v1/auth/me")).csrfToken;
        return this.send<T>(method, path, body);
      }
      throw e;
    }
  }

  private async send<T>(method: string, path: string, body?: unknown): Promise<T> {
    const headers: Record<string, string> = { Accept: "application/json" };
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), requestTimeoutMs);
    const init: RequestInit = { method, headers, credentials: "same-origin", cache: "no-store", signal: controller.signal };
    if (body !== undefined) {
      headers["Content-Type"] = "application/json";
      init.body = JSON.stringify(body);
    }
    if (method !== "GET" && method !== "HEAD") {
      headers["X-CSRF-Token"] = this.csrfToken;
    }
    let res: Response;
    try {
      res = await this.fetchImpl(path, init);
    } catch {
      clearTimeout(timer);
      if (controller.signal.aborted) {
        throw new APIError(0, "timeout", "DisplayLab did not answer in time. Check the connection and try again.");
      }
      throw new APIError(0, "network", "DisplayLab is not reachable. Check that it is running and that this device is on the same network.");
    }
    let text: string;
    try {
      text = await res.text();
    } catch {
      throw new APIError(0, "timeout", "DisplayLab did not answer in time. Check the connection and try again.");
    } finally {
      clearTimeout(timer);
    }
    let data: unknown = null;
    if (text !== "") {
      try {
        data = JSON.parse(text);
      } catch {
        throw new APIError(res.status, "bad_response", `Unexpected response from DisplayLab (HTTP ${res.status}).`);
      }
    }
    if (!res.ok) {
      if (isErrorBody(data)) {
        throw new APIError(res.status, data.error.code, data.error.message);
      }
      throw new APIError(res.status, "http_error", `Request failed with HTTP ${res.status}.`);
    }
    return data as T;
  }

  login(token: string): Promise<{ ok: boolean }> {
    return this.request("POST", "/api/v1/auth/login", { token });
  }

  logout(): Promise<{ ok: boolean }> {
    return this.request("POST", "/api/v1/auth/logout");
  }

  me(): Promise<Me> {
    return this.request("GET", "/api/v1/auth/me");
  }

  status(): Promise<Status> {
    return this.request("GET", "/api/v1/status");
  }

  async sessions(): Promise<Session[]> {
    const r = await this.request<{ sessions: Session[] }>("GET", "/api/v1/sessions");
    return r.sessions;
  }

  session(id: string): Promise<SessionDetail> {
    return this.request("GET", `/api/v1/sessions/${encodeURIComponent(id)}`);
  }

  createSession(req: GrayscaleRequest): Promise<Session> {
    return this.request("POST", "/api/v1/sessions", req);
  }

  sessionAction(id: string, action: "start" | "resume" | "pause" | "abort"): Promise<Session> {
    return this.request("POST", `/api/v1/sessions/${encodeURIComponent(id)}/${action}`);
  }

  lan(): Promise<LANStatus> {
    return this.request("GET", "/api/v1/lan");
  }

  setLAN(req: LANRequest | { enabled: false }): Promise<LANStatus> {
    return this.request("PUT", "/api/v1/lan", req);
  }

  createPairing(): Promise<Pairing> {
    return this.request("POST", "/api/v1/pairing");
  }

  completePairing(code: string, name: string): Promise<Device> {
    return this.request("POST", "/api/v1/pairing/complete", { code, name });
  }

  async devices(): Promise<Device[]> {
    const r = await this.request<{ devices: Device[] }>("GET", "/api/v1/devices");
    return r.devices;
  }

  revokeDevice(id: string): Promise<{ ok: boolean }> {
    return this.request("DELETE", `/api/v1/devices/${encodeURIComponent(id)}`);
  }
}

export function exportURL(id: string): string {
  return `/api/v1/sessions/${encodeURIComponent(id)}/export`;
}

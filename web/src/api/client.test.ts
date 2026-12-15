// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";
import { APIError, Client, type FetchLike } from "./client";

function recorder(status: number, body: unknown) {
  const calls: { input: string; init: RequestInit }[] = [];
  const fetchImpl: FetchLike = (input, init) => {
    calls.push({ input, init });
    return Promise.resolve(new Response(body === undefined ? "" : JSON.stringify(body), { status }));
  };
  return { calls, fetchImpl };
}

describe("Client", () => {
  it("sends the CSRF token on state-changing requests only", async () => {
    const r = recorder(200, { id: "s1" });
    const c = new Client(r.fetchImpl);
    c.setCSRFToken("tok");
    await c.sessionAction("s1", "pause");
    await c.status();
    const post = r.calls[0]?.init.headers as Record<string, string>;
    const get = r.calls[1]?.init.headers as Record<string, string>;
    expect(r.calls[0]?.input).toBe("/api/v1/sessions/s1/pause");
    expect(post["X-CSRF-Token"]).toBe("tok");
    expect(get["X-CSRF-Token"]).toBeUndefined();
  });

  it("encodes path parameters", async () => {
    const r = recorder(200, {});
    await new Client(r.fetchImpl).session("a/b?c");
    expect(r.calls[0]?.input).toBe("/api/v1/sessions/a%2Fb%3Fc");
  });

  it("turns error bodies into APIError", async () => {
    const r = recorder(409, { error: { code: "busy", message: "another session is running" } });
    const err = await new Client(r.fetchImpl).createSession({
      name: "",
      points: 10,
      windowPercent: 10,
      bitDepth: 10,
      simulator: { profile: "fast", seed: 0 },
      start: true,
    }).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(APIError);
    expect((err as APIError).status).toBe(409);
    expect((err as APIError).code).toBe("busy");
    expect((err as APIError).message).toBe("another session is running");
  });

  it("reports network failures as status 0", async () => {
    const c = new Client(() => Promise.reject(new TypeError("fetch failed")));
    const err = await c.me().catch((e: unknown) => e);
    expect(err).toBeInstanceOf(APIError);
    expect((err as APIError).status).toBe(0);
  });

  it("rejects non-JSON responses", async () => {
    const c = new Client(() => Promise.resolve(new Response("<html>", { status: 502 })));
    const err = await c.me().catch((e: unknown) => e);
    expect((err as APIError).code).toBe("bad_response");
  });
});

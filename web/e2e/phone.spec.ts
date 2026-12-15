// SPDX-License-Identifier: AGPL-3.0-only
import { devices, expect, test, type WebSocketRoute } from "@playwright/test";
import { baseURL, detail, expectCompleteAndSimulated, signIn, startSweep } from "./helpers";

// Live control from a phone over the LAN listener with DisplayLab's local CA.
// It needs a private network address on this machine. Set
// E2E_REQUIRE_LAN=1 (as CI does on Linux) to fail instead of skipping.
test("a paired phone controls a sweep and survives losing the network", async ({ page, browser }) => {
  await signIn(page);
  const lan = (await (await page.request.get(`${baseURL()}/api/v1/lan`)).json()) as { candidates?: string[] };
  const candidates = lan.candidates ?? [];
  if (candidates.length === 0) {
    expect(process.env.E2E_REQUIRE_LAN, "no private LAN address on this machine").not.toBe("1");
    test.skip(true, "no private LAN address on this machine");
  }

  // Turn on phone access with the local certificate authority.
  await page.getByRole("button", { name: "Phone access" }).click();
  await page.getByText("Encrypted with a local certificate").click();
  await page.getByRole("button", { name: "Turn on phone access" }).click();
  await expect(page.getByText("Phone access is on at")).toBeVisible();
  await page.getByRole("button", { name: "Show pairing code" }).click();
  await expect(page.getByText(/SHA-256 fingerprint/)).toBeVisible();
  const alt = (await page.locator("img.qr").last().getAttribute("alt")) ?? "";
  const pairURL = alt.replace(/^QR code for /, "");
  expect(pairURL).toMatch(/^https:\/\/.+\/pair#code=/);

  // The phone has installed the CA (simulated by accepting the certificate).
  const phoneCtx = await browser.newContext({ ...devices["iPhone 13"], ignoreHTTPSErrors: true });
  const phone = await phoneCtx.newPage();

  // All of the phone's event-stream connections pass through this route,
  // so the test can cut them (a phone losing Wi-Fi) and see what the
  // server answers when the phone comes back.
  let networkDown = false;
  const streams: { page: WebSocketRoute; server: WebSocketRoute }[] = [];
  const streamURLs: string[] = [];
  const hellos: { resync: boolean; seq: number }[] = [];
  await phone.routeWebSocket(/\/api\/v1\/ws/, (ws) => {
    streamURLs.push(ws.url());
    if (networkDown) {
      void ws.close({ code: 4999, reason: "no network" });
      return;
    }
    const server = ws.connectToServer();
    server.onMessage((m) => {
      const msg = JSON.parse(String(m)) as { type: string; resync: boolean; seq: number };
      if (msg.type === "hello") hellos.push({ resync: msg.resync, seq: msg.seq });
      ws.send(m);
    });
    ws.onMessage((m) => server.send(m));
    streams.push({ page: ws, server });
  });
  await phone.goto(pairURL);
  await phone.getByLabel("Name of this phone").fill("E2E iPhone");
  await phone.getByRole("button", { name: "Pair" }).click();
  await expect(phone.locator(".brand")).toBeVisible();
  expect(phone.url()).not.toContain("code=");
  await expect(phone.getByRole("button", { name: "Phone access" })).toHaveCount(0);
  await expect(page.getByText("E2E iPhone")).toBeVisible();

  // A pairing code works once.
  const again = await phoneCtx.newPage();
  await again.goto(pairURL);
  await again.getByRole("button", { name: "Pair" }).click();
  await expect(again.getByRole("alert")).toContainText("invalid or expired");
  await again.close();

  // The desktop starts a sweep; the phone follows and controls it.
  await page.getByRole("button", { name: "Close" }).click();
  const id = await startSweep(page, { profile: "fast", points: 20 });
  await expect(phone.locator(".state")).toHaveText("Measuring");
  await expect(phone.locator(".sim-banner")).toBeVisible();
  await expect.poll(async () => (await detail(page.request, id)).measurements.length, { timeout: 30_000 }).toBeGreaterThanOrEqual(4);
  await phone.getByRole("button", { name: "Pause" }).click();
  await expect(page.locator(".state")).toHaveText("Paused");
  await phone.getByRole("button", { name: "Resume" }).click();
  await expect(page.locator(".state")).toHaveText("Measuring");

  // The phone loses the network: its connection drops and every attempt to
  // reconnect fails, while the sweep carries on.
  await expect(phone.locator(".conn")).toHaveText("Live");
  const before = (await detail(page.request, id)).measurements.length;
  networkDown = true;
  for (const s of streams.splice(0)) {
    await s.server.close();
    await s.page.close({ code: 4999, reason: "no network" });
  }
  await expect(phone.locator(".conn")).toContainText("Reconnecting");
  await expect.poll(async () => (await detail(page.request, id)).measurements.length, { timeout: 30_000 }).toBeGreaterThanOrEqual(before + 2);
  const helloCount = hellos.length;

  // Back online: the phone reconnects from the last event it saw and the
  // server replays what it missed (no resync needed).
  networkDown = false;
  await phone.evaluate(() => window.dispatchEvent(new Event("online")));
  await expect(phone.locator(".conn")).toHaveText("Live", { timeout: 30_000 });
  expect(hellos.length).toBeGreaterThan(helloCount);
  expect(hellos.at(-1)?.resync).toBe(false);
  expect(streamURLs.at(-1)).toMatch(/[?&]epoch=[0-9a-f]+&since=\d+/);
  await expect
    .poll(async () => phone.locator(".ramp .patch.done").count(), { timeout: 30_000 })
    .toBeGreaterThanOrEqual(Math.min(21, before + 2));
  await expect(phone.locator(".state")).toHaveText("Completed", { timeout: 90_000 });
  await expect(phone.locator(".ramp .patch.done")).toHaveCount(21);
  expectCompleteAndSimulated(await detail(page.request, id));

  // Removing the phone on the desktop cuts it off at once.
  await page.getByRole("button", { name: "Phone access" }).click();
  await page.getByRole("button", { name: "Remove" }).click();
  await page.getByRole("button", { name: "Confirm removal" }).click();
  await expect(phone.getByText("This phone is not paired, or it was removed")).toBeVisible({ timeout: 20_000 });

  await page.getByRole("button", { name: "Turn off phone access" }).click();
  await expect(page.getByRole("button", { name: "Turn on phone access" })).toBeVisible();
  await phoneCtx.close();
});

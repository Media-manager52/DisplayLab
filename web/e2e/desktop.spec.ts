// SPDX-License-Identifier: AGPL-3.0-only
import { expect, test } from "@playwright/test";
import { baseURL, detail, expectCompleteAndSimulated, loginURL, signIn, startSweep } from "./helpers";

test("refuses access without the sign-in link", async ({ page }) => {
  await page.goto(`${baseURL()}/`);
  await expect(page.getByText("Open DisplayLab with the sign-in link")).toBeVisible();
  const res = await page.request.get(`${baseURL()}/api/v1/sessions`);
  expect(res.status()).toBe(401);
});

test("signs in and removes the token from the address bar", async ({ page }) => {
  await signIn(page);
  expect(page.url()).not.toContain("login=");
  expect(loginURL()).toContain("login=");
  await page.reload();
  await expect(page.locator(".brand")).toBeVisible();
  await expect(page.locator(".conn")).toHaveText("Live");
});

test("runs a simulated 10-step sweep to the end and marks it simulated everywhere", async ({ page }) => {
  await signIn(page);
  const id = await startSweep(page, { profile: "fast", points: 10, seed: 20261215 });
  await expect(page.locator(".sim-banner")).toContainText("Simulated measurement");
  await expect(page.locator(".live .sim-tag")).toBeVisible();
  await expect(page.locator(".state")).toHaveText("Completed", { timeout: 90_000 });

  await expect(page.locator(".ramp .patch.done")).toHaveCount(11);
  await expect(page.locator(".results tbody tr")).toHaveCount(11);
  await expect(page.locator(".results tbody .delta-e")).toHaveCount(11);
  await expect(page.locator(".results caption .sim-tag")).toBeVisible();
  // Every place that shows numbers carries the marking, not only the banner.
  const charts = await page.locator("figure.chart").all();
  expect(charts).toHaveLength(3);
  for (const chart of charts) await expect(chart.locator("figcaption .sim-tag")).toBeVisible();
  await expect(page.locator(".live.idle h2 .sim-tag")).toBeVisible();
  await expect(page.locator("#ramp-title .sim-tag")).toBeVisible();
  await expect(page.locator(".summary")).toContainText("Average ΔE2000");
  await expect(page).toHaveTitle(/\(simulated\)/);

  expectCompleteAndSimulated(await detail(page.request, id));

  const exp = await page.request.get(`${baseURL()}/api/v1/sessions/${id}/export`);
  expect(exp.ok()).toBe(true);
  const body = (await exp.json()) as { simulated: boolean; notice: string; measurements: { readings: { simulated: boolean }[] }[] };
  expect(body.simulated).toBe(true);
  expect(body.notice).toMatch(/^SIMULATED DATA/);
  for (const m of body.measurements) {
    expect(m.readings.length).toBeGreaterThan(0);
    for (const r of m.readings) expect(r.simulated).toBe(true);
  }
});

test("pauses and resumes without losing or repeating a step", async ({ page }) => {
  await signIn(page);
  const id = await startSweep(page, { profile: "fast", points: 20 });
  await expect.poll(async () => (await detail(page.request, id)).measurements.length, { timeout: 30_000 }).toBeGreaterThanOrEqual(5);
  await page.getByRole("button", { name: "Pause" }).click();
  await expect(page.locator(".state")).toHaveText("Paused");
  const paused = (await detail(page.request, id)).measurements.length;
  await page.waitForTimeout(2_000);
  expect((await detail(page.request, id)).measurements.length).toBe(paused);

  await page.getByRole("button", { name: "Resume" }).click();
  await expect(page.locator(".state")).toHaveText("Completed", { timeout: 90_000 });
  expectCompleteAndSimulated(await detail(page.request, id));
});

test("stops a sweep only after confirmation", async ({ page }) => {
  await signIn(page);
  await startSweep(page, { profile: "realistic", points: 10 });
  await page.getByRole("button", { name: "Stop sweep" }).click();
  await expect(page.locator(".state")).toHaveText("Measuring");
  await page.getByRole("button", { name: "Confirm stop" }).click();
  await expect(page.locator(".state")).toHaveText("Aborted");
});

test("shows a usable layout on a phone-sized screen", async ({ browser }) => {
  const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const page = await ctx.newPage();
  await signIn(page);
  await startSweep(page, { profile: "fast", points: 10 });
  const controls = page.locator(".controls");
  await expect(controls).toBeVisible();
  const box = await controls.boundingBox();
  expect(box).not.toBeNull();
  expect((box?.y ?? 0) + (box?.height ?? 0)).toBeGreaterThan(780);
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  expect(overflow).toBeLessThanOrEqual(0);
  await expect(page.locator(".state")).toHaveText("Completed", { timeout: 90_000 });
  await ctx.close();
});

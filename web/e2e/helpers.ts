// SPDX-License-Identifier: AGPL-3.0-only
import { expect, type APIRequestContext, type Page } from "@playwright/test";

export function loginURL(): string {
  const u = process.env.DISPLAYLAB_LOGIN_URL;
  if (u === undefined) throw new Error("global setup did not run");
  return u;
}

export function baseURL(): string {
  const u = process.env.DISPLAYLAB_BASE_URL;
  if (u === undefined) throw new Error("global setup did not run");
  return u;
}

/** Signs in on the desktop and waits for the app. */
export async function signIn(page: Page): Promise<void> {
  await page.goto(loginURL());
  await expect(page.locator(".brand")).toBeVisible();
}

export interface Detail {
  session: { id: string; state: string; simulated: boolean; plan: { steps: { index: number }[] } };
  measurements: { stepIndex: number; simulated: boolean; pattern: { id: number } }[];
  report: { simulated: boolean; complete: boolean; reference: unknown };
}

export async function detail(request: APIRequestContext, id: string): Promise<Detail> {
  const res = await request.get(`${baseURL()}/api/v1/sessions/${id}`);
  expect(res.ok()).toBe(true);
  return (await res.json()) as Detail;
}

/** Starts a sweep from the desktop form and returns its session ID. */
export async function startSweep(page: Page, opts: { profile: string; points: 10 | 20; seed?: number }): Promise<string> {
  await page.getByRole("button", { name: "New sweep" }).click();
  await page.getByText(`${opts.points.toString()} steps`, { exact: true }).click();
  await page.getByLabel("Simulated display").selectOption(opts.profile);
  if (opts.seed !== undefined) {
    await page.getByLabel("Seed").fill(String(opts.seed));
  }
  const created = page.waitForResponse((r) => r.url().endsWith("/api/v1/sessions") && r.request().method() === "POST");
  await page.getByRole("button", { name: "Start sweep" }).click();
  const res = await created;
  expect(res.status()).toBe(201);
  const body = (await res.json()) as { id: string };
  await expect(page.locator(".state")).toHaveText("Measuring");
  return body.id;
}

/** Every planned step measured exactly once, all marked simulated. */
export function expectCompleteAndSimulated(d: Detail): void {
  expect(d.session.state).toBe("completed");
  expect(d.session.simulated).toBe(true);
  const indexes = d.measurements.map((m) => m.stepIndex).sort((a, b) => a - b);
  expect(indexes).toEqual(d.session.plan.steps.map((s) => s.index));
  expect(new Set(d.measurements.map((m) => m.pattern.id)).size).toBe(d.measurements.length);
  for (const m of d.measurements) expect(m.simulated).toBe(true);
  expect(d.report.simulated).toBe(true);
  expect(d.report.complete).toBe(true);
  expect(d.report.reference).not.toBeNull();
}

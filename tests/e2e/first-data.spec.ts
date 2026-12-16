import type { Page } from "@playwright/test";
import { ingestFixtureInto } from "../integration/harness.ts";
import type { Tenant } from "../integration/seed.ts";
import { expect, test } from "./fixtures.ts";

const DAY_MS = 24 * 60 * 60 * 1000;
/** A little over `POLL_MS` of `useEnvironmentView.ts` (5 s), the poll period of an environment without data. */
const POLL_STEP_MS = 6_000;

/** Start of the UTC day of `ms`, as `YYYY-MM-DDT00:00:00.000Z`. */
const dayStart = (ms: number): string =>
  new Date(ms - (ms % DAY_MS)).toISOString();

/** The `to` of every `/metrics` request the page makes, in order. */
function trackMetricsTo(page: Page): string[] {
  const tos: string[] = [];
  page.on("request", (request) => {
    const url = new URL(request.url());
    if (url.pathname.endsWith("/metrics")) {
      tos.push(url.searchParams.get("to") ?? "");
    }
  });
  return tos;
}

/**
 * Opens Usage of an environment with a key and no spans, ingests the fixture two minutes (browser
 * clock) after the page loaded, and waits for the page to notice by itself. No reload.
 */
async function openWaitingThenIngest(
  page: Page,
  tenant: Tenant,
  query: string,
  ingest: () => Promise<void>,
): Promise<void> {
  await page.clock.install({ time: Date.now() });
  await page.goto(
    `/projects/${tenant.projectId}/environments/${tenant.environmentId}/usage${query}`,
  );
  await expect(page.getByTestId("range-picker")).toBeVisible();
  await expect(page.getByTestId("usage-grid")).toHaveCount(0);
  // Frozen: the poller must not notice the data before the clock has moved on.
  await page.clock.pauseAt(Date.now() + 5_000);
  await ingest();
  // The browser clock jumps two minutes: the minute of the page's range anchor is over. The
  // jump fires the due poll once; running one more poll period is a second chance for it.
  await page.clock.fastForward(2 * 60_000);
  await page.clock.runFor(POLL_STEP_MS);
}

test.describe("first data arrives while Usage is open", () => {
  test("a preset range moves its end to now and shows the data", async ({
    page,
    context,
    seed,
    baseURL,
    admin,
  }) => {
    const tenant = await seed.emptyTenant("e2e-first-data-preset");
    await seed.signIn(context, tenant);
    const tos = trackMetricsTo(page);
    // The first render asks for a range that ends in the minute the page opened.
    const opened = Date.now();

    await openWaitingThenIngest(page, tenant, "", () =>
      ingestFixtureInto(admin, { baseUrl: baseURL ?? "" }, tenant, "ctxobs"),
    );

    // The turns of the fixture, not an empty grid left over from the waiting state.
    await expect(
      page.getByTestId("usage-grid").getByTestId("delivered-detail"),
    ).toBeVisible();
    // The read after the first data ends in the minute of the browser clock, two minutes later.
    expect(tos.length).toBeGreaterThan(0);
    const last = tos.at(-1) ?? "";
    expect(Date.parse(last)).toBeGreaterThanOrEqual(opened + 2 * 60_000);
  });

  test("a custom range that includes today refetches and shows the data", async ({
    page,
    context,
    seed,
    baseURL,
    admin,
  }) => {
    const tenant = await seed.emptyTenant("e2e-first-data-custom");
    await seed.signIn(context, tenant);
    const now = Date.now();
    const from = dayStart(now - DAY_MS);
    const to = dayStart(now + 2 * DAY_MS);

    await openWaitingThenIngest(
      page,
      tenant,
      `?from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}`,
      () =>
        ingestFixtureInto(admin, { baseUrl: baseURL ?? "" }, tenant, "ctxobs"),
    );

    // The turns of the fixture, not an empty grid left over from the waiting state.
    await expect(
      page.getByTestId("usage-grid").getByTestId("delivered-detail"),
    ).toBeVisible();
  });
});

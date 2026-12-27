import { randomBytes } from "node:crypto";
import type { Locator, Page } from "@playwright/test";
import { ingestFixtureInto, postTraces } from "./support/harness.ts";
import type { Tenant } from "./support/seed.ts";
import { expect, test } from "./fixtures.ts";

const DAY_MS = 24 * 60 * 60 * 1000;
/** A little over `POLL_MS` of `useEnvironmentView.ts` (5 s), the poll period of an environment without data. */
const POLL_STEP_MS = 6_000;
const CLOCK_STEP_MS = 100;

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

/** Sends one span of 100 ms, ending now, with `attributes`. */
async function sendSpan(
  baseURL: string,
  secret: string,
  attributes: Record<string, string>,
) {
  const end = BigInt(Date.now()) * 1_000_000n;
  const span = {
    traceId: randomBytes(16).toString("hex"),
    spanId: randomBytes(8).toString("hex"),
    name: "first data",
    kind: 1,
    startTimeUnixNano: String(end - 100_000_000n),
    endTimeUnixNano: String(end),
    attributes: Object.entries(attributes).map(([key, stringValue]) => ({
      key,
      value: { stringValue },
    })),
  };
  const response = await postTraces({ baseUrl: baseURL }, secret, {
    resourceSpans: [{ scopeSpans: [{ spans: [span] }] }],
  });
  expect(response.status).toBe(200);
}

/** Moves the browser clock over a minute and a poll period. */
async function passAMinute(page: Page) {
  await page.clock.fastForward(60_000);
  await page.clock.runFor(POLL_STEP_MS);
}

/**
 * Moves the browser clock over a minute, then in small steps until `shown` is on screen. The answer of the poll takes
 * real time, so a notice it brings must not live through a long step of the clock that runs after it.
 */
async function passAMinuteUntilShown(page: Page, shown: Locator) {
  await page.clock.fastForward(60_000);
  await expect
    .poll(
      async () => {
        await page.clock.runFor(CLOCK_STEP_MS);
        return shown.isVisible();
      },
      { intervals: [CLOCK_STEP_MS] },
    )
    .toBe(true);
}

/**
 * Records, on the root element of the page, what is too brief to assert on: `data-waiting-lost` when
 * the waiting state is gone at any moment, and `data-notices`, the count of notices ever shown.
 */
async function recordPage(page: Page) {
  await page.evaluate(() => {
    const root = document.documentElement;
    const notice = "[data-sonner-toast]";
    root.dataset.notices = "0";
    new MutationObserver((records) => {
      if (!document.querySelector('[data-testid="waiting-for-data"]')) {
        root.dataset.waitingLost = "true";
      }
      const shown = records
        .flatMap((record) => [...record.addedNodes])
        .filter((node) => node instanceof Element)
        .reduce(
          (sum, node) =>
            sum +
            Number(node.matches(notice)) +
            node.querySelectorAll(notice).length,
          0,
        );
      root.dataset.notices = String(Number(root.dataset.notices) + shown);
    }).observe(document.body, { childList: true, subtree: true });
  });
}

test("Overview shows pipeline steps at once and reads again at the first signal", async ({
  page,
  context,
  seed,
  baseURL,
}) => {
  const tenant = await seed.emptyTenant("e2e-first-data-overview");
  await seed.signIn(context, tenant);
  await page.clock.install({ time: Date.now() });
  // The read the page asks whether any span was received with: it fails from the very first one.
  const check = "**/metrics/ingest?*";
  let failed = 0;
  await page.route(check, (route) => {
    failed += 1;
    return route.fulfill({ status: 500, body: "" });
  });
  await page.goto(
    `/projects/${tenant.projectId}/environments/${tenant.environmentId}`,
  );
  const waiting = page.getByTestId("waiting-for-data");
  await expect(waiting).toContainText("Waiting for the first trace");
  await recordPage(page);
  await page.clock.pauseAt(Date.now() + 5_000);
  const root = page.locator("html");
  const tabs = page.getByRole("navigation", { name: "Overview" });
  const notice = page.locator("[data-sonner-toast]");

  await test.step("a failed check of what was received changes nothing", async () => {
    await expect
      .poll(async () => {
        await passAMinute(page);
        await expect(waiting).toContainText("Waiting for the first trace");
        return failed;
      })
      .toBeGreaterThanOrEqual(3);
    await expect(root).not.toHaveAttribute("data-waiting-lost");
    await page.unroute(check);
  });

  await test.step("a pipeline step, which is no signal, shows the tabs", async () => {
    await sendSpan(baseURL!, tenant.secret, {
      "ctxflow.pipeline.id": "run-1",
      "ctxflow.step.name": "load",
    });
    await passAMinuteUntilShown(page, tabs);
    await expect(tabs).toBeVisible();
    await expect(waiting).toHaveCount(0);
    await expect(notice).toHaveCount(1);
    await page.clock.runFor(30_000);
    await expect(notice).toHaveCount(0);
  });

  await test.step("the first signal is read, with no second notice", async () => {
    await sendSpan(baseURL!, tenant.secret, {
      "gen_ai.operation.name": "invoke_agent",
    });
    const turns = page.getByTestId("load-turns").getByTestId("card-value");
    await expect
      .poll(async () => {
        await passAMinute(page);
        return turns.innerText();
      })
      .toBe("1");
    await page.clock.runFor(POLL_STEP_MS);
    // One notice in the whole visit: the one of the pipeline step.
    await expect(root).toHaveAttribute("data-notices", "1");
  });
});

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

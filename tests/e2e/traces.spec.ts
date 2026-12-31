import type { Locator, Page } from "@playwright/test";
import { postTraces, shiftFixtureToNow } from "./support/harness.ts";
import { expect, receivedWindowQuery, test } from "./fixtures.ts";

async function choose(
  control: Locator,
  page: Page,
  value: string,
  label: string,
) {
  if ((await control.evaluate((element) => element.tagName)) === "SELECT") {
    await control.selectOption(value);
  } else {
    await control.click();
    await page.getByRole("option", { name: label, exact: true }).click();
  }
}

/** The date (YYYY-MM-DD, in the viewer's zone) that many days before today. */
function daysAgo(days: number): string {
  const date = new Date();
  date.setDate(date.getDate() - days);
  return date.toLocaleDateString("sv-SE");
}

/**
 * Picks today (one day, in the viewer's zone) in the range picker. A sort that no index serves
 * (everything but newest and oldest) accepts a range of one day at most.
 */
async function pickToday(page: Page) {
  const today = daysAgo(0);
  await page.getByTestId("range-picker").click();
  await page.getByTestId("range-custom").click();
  await page.getByTestId("range-from").fill(today);
  await page.getByTestId("range-to").fill(today);
  await page.getByTestId("range-apply").click();
  await expect(page).toHaveURL(/[?&]from=/);
  await expect(page.getByTestId("trace-row").first()).toBeVisible();
}

/** The span the URL selects in the trace split (`?span=`). */
const spanOfUrl = (page: Page) => new URL(page.url()).searchParams.get("span");

async function noHorizontalOverflow(page: Page) {
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
}

/** Nanoseconds since the epoch of a deterministic origin plus `ms`, as OTLP sends them. */
const T0 = BigInt("1767261600000000000");
const nanos = (ms: number) => String(T0 + BigInt(Math.round(ms * 1_000_000)));

/** One trace with timing edge cases: overlap, nesting, error, sub-ms, zero, no end, inverted. */
const GANTT_TRACE_ID = "6a000000000000000000000000000001";
function ganttSpan(
  spanId: string,
  name: string,
  parent: string,
  start: string,
  end: string,
  code = 1,
) {
  return {
    traceId: GANTT_TRACE_ID,
    spanId,
    parentSpanId: parent,
    name,
    kind: 1,
    startTimeUnixNano: start,
    endTimeUnixNano: end,
    attributes: [],
    status: { code },
  };
}
const GANTT_TRACE = {
  resourceSpans: [
    {
      resource: {
        attributes: [
          { key: "service.name", value: { stringValue: "gantt-service" } },
        ],
      },
      scopeSpans: [
        {
          scope: { name: "gantt.e2e" },
          spans: [
            ganttSpan(
              "6a00000000000001",
              "gantt.root",
              "",
              nanos(0),
              nanos(100),
            ),
            ganttSpan(
              "6a00000000000002",
              "gantt.retrieve",
              "6a00000000000001",
              nanos(10),
              nanos(40),
            ),
            ganttSpan(
              "6a00000000000003",
              "gantt.generate",
              "6a00000000000001",
              nanos(30),
              nanos(90),
              2,
            ),
            ganttSpan(
              "6a00000000000004",
              "gantt.tool",
              "6a00000000000003",
              nanos(50),
              nanos(50.25),
            ),
            ganttSpan(
              "6a00000000000005",
              "gantt.instant",
              "6a00000000000001",
              nanos(70),
              nanos(70),
            ),
            ganttSpan(
              "6a00000000000006",
              "gantt.no-end",
              "6a00000000000001",
              nanos(20),
              "0",
            ),
            ganttSpan(
              "6a00000000000007",
              "gantt.inverted",
              "6a00000000000001",
              nanos(60),
              nanos(55),
            ),
          ],
        },
      ],
    },
  ],
};

test("a user explores received traces and spans on desktop and mobile", async ({
  page,
  context,
  seed,
  admin,
  baseURL,
}) => {
  test.setTimeout(240_000);
  await page.setViewportSize({ width: 1280, height: 720 });
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  const [counts] = await admin<
    { evidence: number; projected: number; traces: number }[]
  >`
    select
      (select count(*)::int from evidence_event where tenant_id = ${tenant.tenantId}
       and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId} and kind = 'span') as evidence,
      count(*)::int as projected, count(distinct trace_id)::int as traces
    from span where tenant_id = ${tenant.tenantId}
      and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId}`;
  expect(counts.evidence).toBeGreaterThan(0);
  expect(counts.projected).toBeGreaterThan(0);
  expect(counts.traces).toBeGreaterThan(10);
  const [chosen] = await admin<
    {
      trace_id: string;
      trace_ref: string;
      span_id: string;
      span_ref: string;
      service_name: string;
      name: string;
    }[]
  >`
    select trace_id, trace_ref, span_id, span_ref, service_name, name from span p
    where tenant_id = ${tenant.tenantId} and project_id = ${tenant.projectId}
      and environment_id = ${tenant.environmentId} and service_name is not null
      and (select count(*) from span s where s.tenant_id = p.tenant_id
        and s.project_id = p.project_id and s.environment_id = p.environment_id
        and s.trace_id = p.trace_id) >= 2
    order by trace_id, span_id limit 1`;
  expect(chosen).toBeTruthy();
  await seed.signIn(context, tenant);
  await page.goto(
    `/projects/${tenant.projectId}/environments/${tenant.environmentId}`,
  );
  await expect(page.getByTestId("nav-traces")).toBeVisible();
  await page.getByTestId("nav-traces").click();
  await expect(page.getByTestId("trace-explorer")).toBeVisible();
  await expect(page).toHaveTitle(/Traces · prod · ctxflow/);
  await expect(page.getByTestId("trace-tab-traces")).toBeVisible();
  await expect(page.getByTestId("trace-tab-spans")).toBeVisible();
  // The window the selector says it covers (its tooltip holds the dates).
  await expect(page.getByTestId("range-picker")).toHaveAttribute("title", /\d/);
  const firstWindowText = await page
    .getByTestId("range-picker")
    .getAttribute("title");

  const isTraceResponse = (url: string) =>
    new URL(url).pathname ===
    `/api/v1/environments/${tenant.environmentId}/traces`;
  const firstResponse = page.waitForResponse((response) =>
    isTraceResponse(response.url()),
  );
  await choose(page.getByTestId("trace-limit"), page, "10", "10");
  const firstWindow = (
    (await (await firstResponse).json()) as {
      window: { from: string; to: string };
    }
  ).window;
  await expect(page.getByTestId("trace-row")).toHaveCount(10);
  const firstRef = await page
    .getByTestId("trace-row")
    .first()
    .getAttribute("data-trace-ref");
  const traceRequestUrls: string[] = [];
  const observeTrace = (request: import("@playwright/test").Request) => {
    if (isTraceResponse(request.url())) traceRequestUrls.push(request.url());
  };
  page.on("request", observeTrace);
  const olderResponse = page.waitForResponse((response) =>
    isTraceResponse(response.url()),
  );
  await page.getByTestId("pagination-older").click();
  const olderWindow = (
    (await (await olderResponse).json()) as {
      window: { from: string; to: string };
    }
  ).window;
  expect.soft(olderWindow).toEqual(firstWindow);
  await expect(page).toHaveURL(/[?&]cursor=/);
  await expect(page.getByTestId("trace-row").first()).not.toHaveAttribute(
    "data-trace-ref",
    firstRef!,
  );
  // The newest page of this window was read a moment ago: it comes from the cache of the
  // reads (no new request), and the window it shows is the first one.
  const requestsBeforeNewer = traceRequestUrls.length;
  await page.getByTestId("pagination-newer").click();
  await expect(page.getByTestId("trace-row").first()).toHaveAttribute(
    "data-trace-ref",
    firstRef!,
  );
  expect.soft(traceRequestUrls.length).toBe(requestsBeforeNewer);
  page.off("request", observeTrace);
  expect
    .soft(await page.getByTestId("range-picker").getAttribute("title"))
    .toBe(firstWindowText);
  await expect(page.getByTestId("trace-pinned-window")).toHaveCount(0);
  for (const field of [
    "name",
    "service",
    "received",
    "duration",
    "spans",
    "errors",
  ]) {
    await expect(page.getByTestId(`sort-header-trace-${field}`)).toBeVisible();
  }
  await pickToday(page);
  const nameHeader = page.getByTestId("sort-header-trace-name");
  await expect(nameHeader).toHaveAttribute("aria-label", /sort by trace.*asc/i);
  const nameResponse = page.waitForResponse(
    (response) =>
      isTraceResponse(response.url()) &&
      new URL(response.url()).searchParams.get("sort") === "name_asc",
  );
  await nameHeader.click();
  const orderedTraces = (await (await nameResponse).json()) as {
    items: { traceRef: string }[];
  };
  await expect(page).toHaveURL(/[?&]sort=name_asc/);
  await expect
    .poll(() =>
      page
        .getByTestId("trace-row")
        .evaluateAll((rows) =>
          rows.map((row) => row.getAttribute("data-trace-ref")),
        ),
    )
    .toEqual(orderedTraces.items.map((row) => row.traceRef));
  await expect(
    nameHeader.locator("xpath=ancestor::*[@role='columnheader']"),
  ).toHaveAttribute("aria-sort", "ascending");
  await expect(nameHeader).toHaveAttribute(
    "aria-label",
    /sorted asc.*sort desc/i,
  );
  await expect(page.getByTestId("sort-icon-trace-name")).toHaveAttribute(
    "data-direction",
    "asc",
  );
  await expect(page.getByTestId("trace-sort")).toHaveAttribute(
    "data-value",
    "name_asc",
  );
  await expect(page.getByTestId("pagination-count")).toContainText(
    (await page.getByTestId("trace-sort").innerText()).trim(),
  );
  await nameHeader.focus();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/[?&]sort=name_desc/);
  await expect(page.getByTestId("pagination-count")).toContainText(
    (await page.getByTestId("trace-sort").innerText()).trim(),
  );
  await expect(page.getByTestId("sort-icon-trace-name")).toHaveAttribute(
    "data-direction",
    "desc",
  );
  await page.keyboard.press("Space");
  await expect(page).toHaveURL(/[?&]sort=name_asc/);
  await page.getByTestId("pagination-older").click();
  await expect(page).toHaveURL(/[?&]cursor=/);
  await page.getByTestId("sort-header-trace-spans").click();
  await expect(page).toHaveURL(/[?&]sort=spans_desc/);
  await expect(page).not.toHaveURL(/[?&](cursor|windowFrom|windowTo)=/);
  await expect(page.getByTestId("trace-sort")).toHaveAttribute(
    "data-value",
    "spans_desc",
  );
  await expect(page.getByTestId("pagination-count")).toContainText(
    (await page.getByTestId("trace-sort").innerText()).trim(),
  );
  const spanRequests: string[] = [];
  const observeSpan = (request: import("@playwright/test").Request) => {
    if (
      new URL(request.url()).pathname ===
      `/api/v1/environments/${tenant.environmentId}/spans`
    )
      spanRequests.push(request.url());
  };
  page.on("request", observeSpan);
  await page.getByTestId("trace-tab-spans").click();
  await expect(page).toHaveURL(/[?&]tab=spans/);
  await expect(page).not.toHaveURL(/[?&]sort=spans_desc/);
  await expect(page.getByTestId("span-row").first()).toBeVisible();
  expect(
    spanRequests.every(
      (url) => new URL(url).searchParams.get("sort") !== "spans_desc",
    ),
  ).toBe(true);
  page.off("request", observeSpan);
  for (const field of ["name", "service", "received", "duration", "status"]) {
    await expect(page.getByTestId(`sort-header-span-${field}`)).toBeVisible();
  }
  await page.getByTestId("sort-header-span-status").click();
  await expect(page).toHaveURL(/[?&]sort=status_asc/);
  await expect(page.getByTestId("sort-icon-span-status")).toHaveAttribute(
    "data-direction",
    "asc",
  );
  await expect(page.getByTestId("trace-sort")).toHaveAttribute(
    "data-value",
    "status_asc",
  );
  await expect(page.getByTestId("pagination-count")).toContainText(
    (await page.getByTestId("trace-sort").innerText()).trim(),
  );
  await page.getByTestId("sort-header-span-status").click();
  await expect(page.getByTestId("trace-sort")).toHaveAttribute(
    "data-value",
    "status_desc",
  );
  await expect(page.getByTestId("pagination-count")).toContainText(
    (await page.getByTestId("trace-sort").innerText()).trim(),
  );
  await page.getByTestId("sort-header-span-duration").click();
  await page.getByTestId("sort-header-span-duration").click();
  await expect(page.getByTestId("trace-sort")).toHaveAttribute(
    "data-value",
    "duration_asc",
  );
  await expect(page.getByTestId("pagination-count")).toContainText(
    (await page.getByTestId("trace-sort").innerText()).trim(),
  );
  await page.getByTestId("sort-header-span-name").click();
  await expect(page).toHaveURL(/[?&]sort=name_asc/);
  await page.getByTestId("trace-tab-traces").click();
  await expect(page).toHaveURL(/[?&]sort=name_asc/);
  await expect(page.getByTestId("trace-sort")).toHaveAttribute(
    "data-value",
    "name_asc",
  );
  const explorerPath = `/projects/${tenant.projectId}/environments/${tenant.environmentId}/traces`;
  const queryRequests: string[] = [];
  const observeRequest = (request: import("@playwright/test").Request) => {
    if (isTraceResponse(request.url())) queryRequests.push(request.url());
  };
  page.on("request", observeRequest);
  await page.goto(
    `${explorerPath}?sort=bogus&limit=999&status=bad&from=bad&to=bad`,
  );
  await expect
    .soft(page.getByRole("alert").filter({ hasText: /invalid|date|reset/i }))
    .toBeVisible();
  const normalized = new URL(page.url()).searchParams;
  for (const key of ["sort", "limit", "status", "from", "to"]) {
    expect.soft(normalized.has(key), `invalid ${key} removed`).toBe(false);
  }
  expect
    .soft(
      queryRequests.every((url) => {
        const query = new URL(url).searchParams;
        return (
          query.get("sort") !== "bogus" &&
          query.get("limit") !== "999" &&
          query.get("status") !== "bad" &&
          query.get("from") !== "bad" &&
          query.get("to") !== "bad"
        );
      }),
    )
    .toBe(true);
  await page.goto(explorerPath);
  await expect(page.getByTestId("trace-row").first()).toBeVisible();
  const priorUrl = page.url();
  const priorRows = await page
    .getByTestId("trace-row")
    .evaluateAll((rows) =>
      rows.map((row) => row.getAttribute("data-trace-ref")),
    );
  for (const [from, to] of [
    [daysAgo(1), daysAgo(2)],
    [daysAgo(400), ""],
  ]) {
    await page.getByTestId("range-picker").click();
    await page.getByTestId("range-custom").click();
    await page.getByTestId("range-from").fill(from);
    await page.getByTestId("range-to").fill(to);
    const before = queryRequests.length;
    await expect.soft(page.getByTestId("range-apply")).toBeDisabled();
    if (to) {
      await expect.soft(page.getByTestId("range-error")).toBeVisible();
      await expect
        .soft(page.getByTestId("range-error"))
        .toContainText(/31|after|before|range/i);
    }
    await page.keyboard.press("Escape");
    expect.soft(page.url()).toBe(priorUrl);
    expect.soft(queryRequests.length).toBe(before);
    expect
      .soft(
        await page
          .getByTestId("trace-row")
          .evaluateAll((rows) =>
            rows.map((row) => row.getAttribute("data-trace-ref")),
          ),
      )
      .toEqual(priorRows);
  }
  // A range longer than the explorer reads is refused before any request.
  const requestsBeforeLong = queryRequests.length;
  await page.getByTestId("range-picker").click();
  await page.getByTestId("range-custom").click();
  await page.getByTestId("range-from").fill(daysAgo(400));
  await page.getByTestId("range-to").fill(daysAgo(1));
  await page.getByTestId("range-apply").click();
  await expect(page.getByTestId("trace-window-error")).toBeVisible();
  expect(queryRequests.length).toBe(requestsBeforeLong);
  page.off("request", observeRequest);
  await page.goto(explorerPath);
  await expect(page.getByTestId("trace-row").first()).toBeVisible();
  await choose(page.getByTestId("trace-limit"), page, "10", "10");
  await expect(page.getByTestId("trace-row")).toHaveCount(10);
  await choose(
    page.getByTestId("trace-sort"),
    page,
    "oldest",
    "Oldest received",
  );
  await expect(page).toHaveURL(/[?&]sort=oldest/);
  await expect(page).not.toHaveURL(/[?&]cursor=/);
  await expect
    .poll(async () => {
      const received = await page
        .getByTestId("trace-row")
        .evaluateAll((rows) =>
          rows.map((row) => row.getAttribute("data-received-at")),
        );
      return (
        received.length === 10 &&
        received.every((date): date is string => date !== null) &&
        received.every((date, i) => i === 0 || date >= received[i - 1])
      );
    })
    .toBe(true);
  await pickToday(page);
  await page.setViewportSize({ width: 768, height: 900 });
  await expect(
    page.getByTestId("sidebar").locator("xpath=ancestor::*[@data-state][1]"),
  ).toHaveAttribute("data-state", "expanded");
  // From `md` the filters sit in the toolbar; below it they are in the Filters sheet.
  await expect(page.getByTestId("trace-filter-q")).toBeVisible();
  await expect(page.getByTestId("trace-filters-open")).toHaveCount(0);
  await page.setViewportSize({ width: 700, height: 900 });
  await expect(page.getByTestId("trace-filters-open")).toBeVisible();
  await page.getByTestId("trace-filters-open").click();
  await expect(page.getByTestId("trace-filters-sheet")).toBeVisible();
  for (const [field, value] of [
    ["q", "trace-search"],
    ["service", "checkout-service"],
  ]) {
    const input = page.getByTestId(`trace-filter-${field}`);
    await expect(input).toBeVisible();
    await input.fill(value);
    expect(
      await input.evaluate((element) => {
        const input = element as HTMLInputElement;
        const bounds = input.getBoundingClientRect();
        const sheet = input
          .closest('[data-testid="trace-filters-sheet"]')!
          .getBoundingClientRect();
        const style = getComputedStyle(input);
        const canvas = document.createElement("canvas");
        const context = canvas.getContext("2d")!;
        context.font = `${style.fontSize} ${style.fontFamily}`;
        return (
          bounds.left >= sheet.left &&
          bounds.right <= sheet.right &&
          context.measureText(input.value).width <=
            input.clientWidth -
              parseFloat(style.paddingLeft) -
              parseFloat(style.paddingRight)
        );
      }),
    ).toBe(true);
  }
  await page.getByTestId("trace-filters-apply").click();
  await expect(page.getByTestId("trace-filters-sheet")).not.toBeVisible();
  await expect
    .poll(() => new URL(page.url()).searchParams.get("q"))
    .toBe("trace-search");
  await expect
    .poll(() => new URL(page.url()).searchParams.get("service"))
    .toBe("checkout-service");
  await page.getByTestId("trace-filters-open").click();
  await page.getByTestId("trace-filters-reset").click();
  await expect(page.getByTestId("trace-filters-sheet")).not.toBeVisible();
  // Between `md` and `lg` the rows are cards with every field, as below `md`.
  await page.setViewportSize({ width: 768, height: 900 });
  await choose(page.getByTestId("trace-limit"), page, "10", "10");
  await expect(page.getByTestId("sort-header-trace-name")).not.toBeVisible();
  await expect(page.getByTestId("trace-sort")).toBeVisible();
  await choose(
    page.getByTestId("trace-sort"),
    page,
    "name_asc",
    "Trace name A–Z",
  );
  await expect(page.getByTestId("trace-sort")).toHaveAttribute(
    "data-value",
    "name_asc",
  );
  await expect(page.getByTestId("pagination-older")).toBeEnabled();
  await page.getByTestId("pagination-older").click();
  await expect(page.getByTestId("pagination-newer")).toBeEnabled();
  await page.getByTestId("pagination-newer").click();
  await expect(page).not.toHaveURL(/[?&]cursor=/);
  // The URL changes before the first page arrives. "Older" is enabled only once that page is
  // ready: wait for it, or the rows measured below are replaced (detached) while they are measured.
  await expect(page.getByTestId("pagination-older")).toBeEnabled();
  for (const tab of ["trace", "span"] as const) {
    if (tab === "span") {
      await page.getByTestId("trace-tab-spans").click();
      await expect(page.getByTestId("sort-header-span-name")).not.toBeVisible();
    }
    const row = page
      .getByTestId(`${tab}-row`)
      .filter({
        has: page.locator('span[title]:not([title=""])'),
      })
      .first();
    const link = row.getByTestId(`${tab}-link`);
    const service = row.locator('span[title]:not([title=""])').first();
    for (const content of [link, service]) {
      await expect(content).toBeVisible();
      await expect(content).not.toBeEmpty();
      expect(
        await content.evaluate((element) => {
          const bounds = element.getBoundingClientRect();
          const list = element
            .closest('[data-testid$="-list"]')!
            .getBoundingClientRect();
          return (
            bounds.width > 0 &&
            bounds.left >= list.left &&
            bounds.right <= list.right &&
            bounds.left >= 0 &&
            bounds.right <= window.innerWidth &&
            element.scrollWidth <= element.clientWidth
          );
        }),
      ).toBe(true);
    }
    await noHorizontalOverflow(page);
  }
  await page.setViewportSize({ width: 1280, height: 720 });
  await page.getByTestId("trace-tab-traces").click();
  await expect(page).not.toHaveURL(/[?&]tab=spans/);
  await expect(page.getByTestId("trace-row").first()).toBeVisible();
  await page.getByTestId("trace-filter-q").fill(chosen.trace_id);
  await page.getByTestId("trace-filters-apply").click();
  await expect(page.getByTestId("trace-row")).toHaveCount(1);
  await expect(page.getByTestId("trace-row").first()).toHaveAttribute(
    "data-trace-ref",
    chosen.trace_ref,
  );
  await page.getByTestId("trace-filters-reset").click();
  await page.getByTestId("trace-tab-spans").click();
  await expect(page).toHaveURL(/[?&]tab=spans/);
  await page.getByTestId("trace-filter-service").fill(chosen.service_name);
  await page.getByTestId("trace-filter-q").fill(chosen.span_id);
  await page.getByTestId("trace-filters-apply").click();
  const row = page
    .getByTestId("span-row")
    .filter({ has: page.getByTestId("span-link") });
  await expect(row).toHaveCount(1);
  await expect(row).toHaveAttribute("data-span-ref", chosen.span_ref);
  await row.getByTestId("span-link").click();
  await expect(page).toHaveURL(
    (url) =>
      url.pathname.endsWith("/traces") &&
      url.searchParams.get("trace") === chosen.trace_ref &&
      url.searchParams.get("span") === chosen.span_ref,
  );
  // The link carries opaque refs; the raw ids stay only in the search filter the user typed.
  const opened = new URL(page.url()).searchParams;
  for (const key of ["trace", "span"]) {
    expect(opened.get(key)).not.toContain(chosen.trace_id);
    expect(opened.get(key)).not.toContain(chosen.span_id);
  }
  await expect(page.getByTestId("trace-detail")).toBeVisible();
  await expect(page.getByText("Observed trace", { exact: true })).toBeVisible();
  await expect(
    page.getByText(
      "This view shows received spans; it does not infer completeness.",
    ),
  ).toBeVisible();
  await expect(page.getByTestId("span-detail")).toContainText(chosen.name);
  const nodes = page.getByTestId("trace-tree-node");
  expect(await nodes.count()).toBeGreaterThanOrEqual(2);
  const selected = page.locator(
    '[data-testid="trace-tree-node"][aria-current="true"]',
  );
  await expect(selected).toHaveCount(1);
  const selectedRef = chosen.span_ref;
  const another = page
    .locator('[data-testid="trace-tree-node"]:not([aria-current="true"])')
    .first();
  await another.click();
  await expect.poll(() => spanOfUrl(page)).not.toBe(selectedRef);
  await expect(selected).toHaveCount(1);
  const secondRef = spanOfUrl(page) ?? "";
  expect(secondRef).toMatch(/^[A-Za-z0-9_-]{22}$/);
  const [second] = await admin<{ name: string }[]>`
    select name from span where tenant_id = ${tenant.tenantId}
      and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId}
      and trace_id = ${chosen.trace_id} and span_ref = ${secondRef}`;
  expect(second).toBeTruthy();
  await expect(page.getByTestId("span-detail")).toContainText(second.name);

  await page.setViewportSize({ width: 390, height: 844 });
  await expect(page.getByTestId("trace-tree")).toBeVisible();
  await expect(page.getByTestId("span-detail")).toBeVisible();
  await noHorizontalOverflow(page);
  // Below `md` the detail takes the whole area behind a Back button (the close button is for `md` up).
  await page.getByTestId("split-back").click();
  await expect(page.getByTestId("trace-detail")).toHaveCount(0);
  await expect(page).not.toHaveURL(/[?&]trace=/);
  await expect(page.getByTestId("trace-filters-open")).toBeVisible();
  await expect(page.getByTestId("trace-sort")).toBeVisible();
  await choose(
    page.getByTestId("trace-sort"),
    page,
    "service_asc",
    "Service A–Z",
  );
  await expect(page).toHaveURL(/[?&]sort=service_asc/);
  await expect(page.getByTestId("pagination-count")).toContainText(
    (await page.getByTestId("trace-sort").innerText()).trim(),
  );
  await page.getByTestId("trace-filters-open").click();
  await expect(page.getByTestId("trace-filters-sheet")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByTestId("trace-filters-sheet")).not.toBeVisible();
  await expect(page.getByTestId("span-row").first()).toBeVisible();
  await expect(page.getByTestId("copy-trace-id").first()).toBeVisible();
  await expect(page.getByTestId("copy-span-id").first()).toBeVisible();
  await expect(page.getByTestId("copy-trace-id").first()).toHaveAttribute(
    "aria-label",
    /copy trace id/i,
  );
  await expect(page.getByTestId("copy-span-id").first()).toHaveAttribute(
    "aria-label",
    /copy span id/i,
  );
  await noHorizontalOverflow(page);

  // Execution timeline: a deterministic trace, read back from SQL and HTTP before the browser.
  const posted = await postTraces(
    { baseUrl: baseURL! },
    tenant.secret,
    GANTT_TRACE,
  );
  expect(posted.status).toBe(200);
  const ganttRows = await admin<
    {
      name: string;
      span_ref: string;
      trace_ref: string;
      started_at: Date | null;
      ended_at: Date | null;
      duration_ms: number | null;
      status: string;
    }[]
  >`
    select name, span_ref, trace_ref, started_at, ended_at, duration_ms, status
    from span where tenant_id = ${tenant.tenantId}
      and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId}
      and trace_id = ${GANTT_TRACE_ID}`;
  const byName = new Map(ganttRows.map((r) => [r.name, r]));
  expect(ganttRows).toHaveLength(7);
  expect(byName.get("gantt.root")!.duration_ms).toBe(100);
  expect(byName.get("gantt.tool")!.duration_ms).toBeCloseTo(0.25, 9);
  expect(byName.get("gantt.instant")!.duration_ms).toBe(0);
  expect(byName.get("gantt.generate")!.status).toBe("error");
  expect(byName.get("gantt.no-end")!.ended_at).toBeNull();
  expect(byName.get("gantt.no-end")!.duration_ms).toBeNull();
  expect(byName.get("gantt.inverted")!.duration_ms).toBeNull();
  const ganttRef = byName.get("gantt.root")!.trace_ref;
  const detailResponse = await page.request.get(
    `/api/v1/environments/${tenant.environmentId}/traces/${ganttRef}`,
  );
  expect(detailResponse.status()).toBe(200);
  const detail = (await detailResponse.json()) as {
    spans: {
      name: string;
      startedAt: string | null;
      durationMs: number | null;
    }[];
  };
  expect(
    Object.fromEntries(detail.spans.map((s) => [s.name, s.durationMs])),
  ).toEqual(Object.fromEntries(ganttRows.map((r) => [r.name, r.duration_ms])));

  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(
    `${explorerPath}?trace=${ganttRef}&span=${byName.get("gantt.root")!.span_ref}`,
  );
  const timeline = page.getByTestId("trace-timeline");
  await expect(timeline).toBeVisible();
  await expect(page.getByTestId("trace-timeline-extent")).toContainText(
    "100 ms",
  );
  const timelineRows = timeline.getByTestId("trace-timeline-row");
  await expect(timelineRows).toHaveCount(7);
  const rowOf = (name: string) =>
    timeline.locator(
      `[data-testid="trace-timeline-row"][data-span-ref="${byName.get(name)!.span_ref}"]`,
    );
  for (const [name, mark] of [
    ["gantt.root", "bar"],
    ["gantt.retrieve", "bar"],
    ["gantt.generate", "bar"],
    ["gantt.tool", "bar"],
    ["gantt.instant", "instant"],
    ["gantt.no-end", "unavailable"],
    ["gantt.inverted", "unavailable"],
  ] as const) {
    await expect(rowOf(name)).toHaveAttribute("data-mark", mark);
  }
  for (const name of ["gantt.no-end", "gantt.inverted"]) {
    await expect(rowOf(name).getByTestId("trace-timeline-bar")).toHaveCount(0);
    await expect(rowOf(name).getByTestId("trace-timeline-instant")).toHaveCount(
      0,
    );
    await expect(
      rowOf(name).getByTestId("trace-timeline-unavailable"),
    ).toBeVisible();
    await expect(rowOf(name).getByTestId("trace-timeline-duration")).toHaveText(
      "—",
    );
  }
  await expect(
    rowOf("gantt.tool").getByTestId("trace-timeline-duration"),
  ).toHaveText("0.25 ms");
  await expect(
    rowOf("gantt.instant").getByTestId("trace-timeline-duration"),
  ).toHaveText("0 ms");
  await expect(rowOf("gantt.generate")).toContainText("Error");
  await expect(rowOf("gantt.generate")).toContainText("gantt-service");
  // Bars sit on the axis in proportion to real offsets and durations (100 ms extent).
  for (const [name, offset, duration] of [
    ["gantt.root", 0, 100],
    ["gantt.retrieve", 10, 30],
    ["gantt.generate", 30, 60],
    ["gantt.tool", 50, 0.25],
  ] as const) {
    const geometry = await rowOf(name)
      .getByTestId("trace-timeline-bar")
      .evaluate((bar) => {
        const track = bar.parentElement!.getBoundingClientRect();
        const box = bar.getBoundingClientRect();
        return {
          left: (box.left - track.left) / track.width,
          width: box.width / track.width,
          minWidth: 2 / track.width,
        };
      });
    expect(geometry.left).toBeCloseTo(offset / 100, 2);
    expect(geometry.width).toBeCloseTo(
      Math.max(duration / 100, geometry.minWidth),
      2,
    );
  }
  const instantLeft = await rowOf("gantt.instant")
    .getByTestId("trace-timeline-instant")
    .evaluate((marker) => {
      const track = marker.parentElement!.getBoundingClientRect();
      const box = marker.getBoundingClientRect();
      return (box.left + box.width / 2 - track.left) / track.width;
    });
  expect(instantLeft).toBeCloseTo(0.7, 2);
  expect(
    await timeline.evaluate((root) =>
      [...root.querySelectorAll("[style]")].every(
        (element) => !/NaN|Infinity/.test(element.getAttribute("style") ?? ""),
      ),
    ),
  ).toBe(true);
  // Selection stays in step across timeline, tree, URL hash and metadata.
  await rowOf("gantt.generate").click();
  await expect
    .poll(() => spanOfUrl(page))
    .toBe(byName.get("gantt.generate")!.span_ref);
  await expect(rowOf("gantt.generate")).toHaveAttribute("aria-current", "true");
  await expect(
    page.locator('[data-testid="trace-tree-node"][aria-current="true"]'),
  ).toHaveAttribute("title", "gantt.generate");
  await expect(page.getByTestId("span-detail")).toContainText("gantt.generate");
  await rowOf("gantt.no-end").focus();
  await page.keyboard.press("Enter");
  await expect
    .poll(() => spanOfUrl(page))
    .toBe(byName.get("gantt.no-end")!.span_ref);
  await expect(page.getByTestId("span-detail")).toContainText("gantt.no-end");
  await page
    .locator('[data-testid="trace-tree-node"][title="gantt.tool"]')
    .click();
  await expect(rowOf("gantt.tool")).toHaveAttribute("aria-current", "true");
  await expect(
    timeline.locator('[data-testid="trace-timeline-row"][aria-current="true"]'),
  ).toHaveCount(1);
  for (const theme of ["dark", "light"] as const) {
    if (theme === "light") {
      await page.evaluate(() =>
        localStorage.setItem("ctxflow-color-mode", "light"),
      );
      await page.reload();
      await expect(page.locator("html")).not.toHaveClass(/\bdark\b/);
    }
    for (const width of [1280, 768, 390]) {
      await page.setViewportSize({ width, height: 844 });
      await expect(timeline).toBeVisible();
      await expect(timelineRows).toHaveCount(7);
      await noHorizontalOverflow(page);
    }
  }
  await page.evaluate(() => localStorage.removeItem("ctxflow-color-mode"));

  // Cross-view links. All expected refs are read from SQL after the real ingest.
  const envPath = `/projects/${tenant.projectId}/environments/${tenant.environmentId}`;
  const selectedRow = page.locator(
    '[data-testid="trace-timeline-row"][aria-current="true"]',
  );
  const otlp = (traceId: string, spans: ReturnType<typeof linkSpan>[]) => ({
    resourceSpans: [
      {
        resource: {
          attributes: [
            { key: "service.name", value: { stringValue: "links-service" } },
          ],
        },
        scopeSpans: [{ scope: { name: "links.e2e" }, spans }],
      },
    ],
  });
  const linkSpan = (
    traceId: string,
    spanId: string,
    name: string,
    parent: string,
    attributes: { key: string; value: { stringValue: string } }[] = [],
  ) => ({
    traceId,
    spanId,
    parentSpanId: parent,
    name,
    kind: 1,
    startTimeUnixNano: nanos(0),
    endTimeUnixNano: nanos(10),
    attributes,
    status: { code: 1 },
  });

  await test.step("a step span opens its pipeline run and the run opens the span", async () => {
    const stepTrace = "6b000000000000000000000000000001";
    const posted = await postTraces(
      { baseUrl: baseURL! },
      tenant.secret,
      otlp(stepTrace, [
        linkSpan(stepTrace, "6b00000000000001", "links.root", ""),
        linkSpan(
          stepTrace,
          "6b00000000000002",
          "links.step",
          "6b00000000000001",
          [
            { key: "ctxflow.step.name", value: { stringValue: "links-step" } },
            { key: "ctxflow.pipeline.id", value: { stringValue: "links-run" } },
            { key: "ctxflow.pipeline.name", value: { stringValue: "links" } },
          ],
        ),
      ]),
    );
    expect(posted.status).toBe(200);
    const [step] = await admin<
      { trace_ref: string; span_ref: string; run_ref: string }[]
    >`
      select trace_ref, span_ref, pipeline_ref as run_ref
      from span
      where environment_id = ${tenant.environmentId} and trace_id = ${stepTrace}
        and step_kind is not null order by seq desc limit 1`;
    expect(step?.run_ref).toBeTruthy();
    // The API says the same before the browser does.
    const detail = (await (
      await page.request.get(
        `/api/v1/environments/${tenant.environmentId}/traces/${step?.trace_ref}`,
      )
    ).json()) as { links: { steps: { spanRef: string; runRef: string }[] } };
    expect(detail.links.steps).toEqual([
      expect.objectContaining({
        spanRef: step?.span_ref,
        runRef: step?.run_ref,
      }),
    ]);

    await page.goto(
      `${envPath}/traces?trace=${step?.trace_ref}&span=${step?.span_ref}`,
    );
    await expect(selectedRow).toHaveAttribute(
      "data-span-ref",
      step?.span_ref ?? "",
    );
    await expect(page.getByTestId("trace-run-link")).toHaveAttribute(
      "href",
      `${envPath}/pipelines/${step?.run_ref}`,
    );
    await page.getByTestId("span-run-link").click();
    await expect(page).toHaveURL(`${envPath}/pipelines/${step?.run_ref}`);
    await page.getByTestId("panel-tab-executions").click();
    await page.getByTestId("step-group-toggle").click();
    await page.getByTestId("step-toggle").click();
    await page.getByTestId("step-span-link").click();
    await expect(page).toHaveURL(
      (url) =>
        url.pathname === `${envPath}/traces` &&
        url.searchParams.get("trace") === step?.trace_ref &&
        url.searchParams.get("span") === step?.span_ref,
    );
    await expect(selectedRow).toHaveAttribute(
      "data-span-ref",
      step?.span_ref ?? "",
    );
  });

  await test.step("a span beyond the 1000-span cap is still opened and selected", async () => {
    const bigTrace = "6c000000000000000000000000000001";
    const spans = Array.from({ length: 1001 }, (_, i) =>
      linkSpan(
        bigTrace,
        `6c${i.toString(16).padStart(14, "0")}`,
        `big.${i}`,
        i === 0 ? "" : "6c00000000000000",
      ),
    );
    const posted = await postTraces(
      { baseUrl: baseURL! },
      tenant.secret,
      otlp(bigTrace, spans),
    );
    expect(posted.status).toBe(200);
    const [last] = await admin<
      { trace_ref: string; span_ref: string; name: string; n: number }[]
    >`
      select trace_ref, span_ref, name,
        (select count(*)::int from span where environment_id = ${tenant.environmentId} and trace_id = ${bigTrace}) as n
      from span
      where environment_id = ${tenant.environmentId} and trace_id = ${bigTrace}
      order by span_id desc limit 1`;
    expect(last?.n).toBe(1001);
    expect(last?.name).toBe("big.1000");
    // Without `span`, the last span is cut; with it, it is kept.
    const apiBase = `/api/v1/environments/${tenant.environmentId}/traces/${last?.trace_ref}`;
    const plain = (await (await page.request.get(apiBase)).json()) as {
      truncated: boolean;
      spans: { spanRef: string }[];
    };
    expect(plain.truncated).toBe(true);
    expect(plain.spans.some((s) => s.spanRef === last?.span_ref)).toBe(false);
    const asked = (await (
      await page.request.get(`${apiBase}?span=${last?.span_ref}`)
    ).json()) as { truncated: boolean; spans: { spanRef: string }[] };
    expect(asked.spans.some((s) => s.spanRef === last?.span_ref)).toBe(true);
    expect(asked.spans).toHaveLength(plain.spans.length);

    await page.goto(
      `${envPath}/traces?trace=${last?.trace_ref}&span=${last?.span_ref}`,
    );
    await expect(page.getByTestId("trace-truncated")).toBeVisible();
    await expect(selectedRow).toHaveAttribute(
      "data-span-ref",
      last?.span_ref ?? "",
    );
    await expect(page.getByTestId("span-detail")).toContainText(
      last?.name ?? "",
    );
  });

  await test.step("a Tools call opens its turn with the call open and its span", async () => {
    await page.goto(
      `${envPath}/tools?${await receivedWindowQuery(admin, tenant)}`,
    );
    const row = page.getByTestId("action-row").first();
    await expect(row).toBeVisible();
    const turnHref =
      (await row.getByTestId("action-turn-link").getAttribute("href")) ?? "";
    const callId = new URL(turnHref, "http://x").searchParams.get("call") ?? "";
    expect(callId).toMatch(/^[A-Za-z0-9_-]{22}$/);
    const [call] = await admin<
      { trace_ref: string; span_ref: string; name: string }[]
    >`
      select trace_ref, span_ref, name from span
      where environment_id = ${tenant.environmentId} and span_ref = ${callId}
      order by seq desc limit 1`;
    expect(call?.span_ref).toBeTruthy();
    await expect(row.getByTestId("action-span-link")).toHaveAttribute(
      "href",
      `${envPath}/traces?trace=${call?.trace_ref}&span=${call?.span_ref}`,
    );

    await row.getByTestId("action-turn-link").click();
    await expect(page).toHaveURL(
      (url) => url.searchParams.get("call") === callId,
    );
    const open = page.locator(
      '[data-testid="call-toggle"][aria-expanded="true"]',
    );
    await expect(open).toHaveCount(1);
    await expect(
      page
        .getByTestId("call-row")
        .filter({ has: open })
        .locator(
          `[data-testid="call-span-link"][href$="&span=${call?.span_ref}"]`,
        ),
    ).toHaveCount(1);

    await page.goBack();
    await page
      .getByTestId("action-row")
      .first()
      .getByTestId("action-span-link")
      .click();
    await expect(page).toHaveURL(
      (url) =>
        url.pathname === `${envPath}/traces` &&
        url.searchParams.get("trace") === call?.trace_ref &&
        url.searchParams.get("span") === call?.span_ref,
    );
    await expect(selectedRow).toHaveAttribute(
      "data-span-ref",
      call?.span_ref ?? "",
    );
    await expect(page.getByTestId("span-detail")).toContainText(
      call?.name ?? "",
    );
  });
});

test("a trace opens in a split above the list, by click, by link and by the old URL", async ({
  page,
  context,
  seed,
}) => {
  test.setTimeout(240_000);
  await page.setViewportSize({ width: 1280, height: 900 });
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  const explorer = `/projects/${tenant.projectId}/environments/${tenant.environmentId}/traces`;
  await page.goto(explorer);
  const rows = page.getByTestId("trace-row");
  await expect(rows.first()).toBeVisible();
  await expect(page.getByTestId("trace-detail")).toHaveCount(0);

  // A click opens the split: the detail is above the list and its row is the current one.
  const ref = (await rows.first().getAttribute("data-trace-ref")) ?? "";
  await rows.first().getByTestId("trace-link").click();
  await expect(page).toHaveURL((url) => url.searchParams.get("trace") === ref);
  await expect(page.getByTestId("trace-detail")).toBeVisible();
  await expect(page.getByTestId("trace-timeline")).toBeVisible();
  await expect(page.getByTestId("span-detail")).toBeVisible();
  await expect(
    page.locator(`[data-testid="trace-row"][data-trace-ref="${ref}"]`),
  ).toHaveAttribute("aria-current", "true");
  const above = await page.evaluate(() => {
    const detail = document
      .querySelector('[data-testid="trace-detail"]')!
      .getBoundingClientRect();
    const list = document
      .querySelector('[data-testid="trace-list"]')!
      .getBoundingClientRect();
    return detail.bottom <= list.top + 1;
  });
  expect(above).toBe(true);

  // Selecting a span puts it in the URL.
  await page.locator('[data-testid="trace-tree-node"]').nth(1).click();
  await expect.poll(() => spanOfUrl(page)).not.toBeNull();
  const pickedSpan = spanOfUrl(page) ?? "";

  // The close button removes the trace from the URL and the detail from the page.
  await page.getByTestId("back-to-traces").click();
  await expect(page.getByTestId("trace-detail")).toHaveCount(0);
  await expect(page).not.toHaveURL(/[?&](trace|span)=/);
  await expect(
    page.locator('[data-testid="trace-row"][aria-current="true"]'),
  ).toHaveCount(0);
  await page.goBack();
  await expect(page.getByTestId("trace-detail")).toBeVisible();

  // A deep link opens it directly.
  await page.goto(`${explorer}?trace=${ref}`);
  await expect(page.getByTestId("trace-detail")).toBeVisible();
  await expect(page.getByTestId("trace-row").first()).toBeVisible();

  // The old URL of a trace redirects to the split, keeping its span.
  await page.goto(`${explorer}/${ref}`);
  await expect(page).toHaveURL(
    (url) => url.pathname === explorer && url.searchParams.get("trace") === ref,
  );
  await expect(page.getByTestId("trace-detail")).toBeVisible();
  // An old link with a span (`#span-<ref>`) keeps the span.
  await page.goto(`${explorer}/${ref}#span-${pickedSpan}`);
  await expect(page).toHaveURL(
    (url) =>
      url.searchParams.get("trace") === ref &&
      url.searchParams.get("span") === pickedSpan,
  );
  await expect(page.getByTestId("span-detail")).toBeVisible();
});

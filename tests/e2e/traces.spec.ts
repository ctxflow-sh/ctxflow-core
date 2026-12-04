import type { Locator, Page } from "@playwright/test";
import { expect, test } from "./fixtures.ts";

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

async function noHorizontalOverflow(page: Page) {
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
}

test("a user explores received traces and spans on desktop and mobile", async ({
  page,
  context,
  seed,
  admin,
}) => {
  test.setTimeout(240_000);
  await page.setViewportSize({ width: 1280, height: 720 });
  const tenant = await seed.ingestedTenant("ctxobs");
  const [counts] = await admin<
    { evidence: number; projected: number; traces: number }[]
  >`
    select
      (select count(*)::int from evidence_event where tenant_id = ${tenant.tenantId}
       and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId} and kind = 'span') as evidence,
      count(*)::int as projected, count(distinct trace_id)::int as traces
    from span_projection where tenant_id = ${tenant.tenantId}
      and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId}`;
  expect(counts!.evidence).toBeGreaterThan(0);
  expect(counts!.projected).toBeGreaterThan(0);
  expect(counts!.traces).toBeGreaterThan(10);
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
    select trace_id, trace_ref, span_id, span_ref, service_name, name from span_projection p
    where tenant_id = ${tenant.tenantId} and project_id = ${tenant.projectId}
      and environment_id = ${tenant.environmentId} and service_name is not null
      and (select count(*) from span_projection s where s.tenant_id = p.tenant_id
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
  await expect(page.getByText(/^Received .+ – .+/)).toBeVisible();

  const isTraceResponse = (url: string) =>
    new URL(url).pathname ===
    `/api/environments/${tenant.environmentId}/traces`;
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
  const newerResponse = page.waitForResponse((response) =>
    isTraceResponse(response.url()),
  );
  await page.getByTestId("pagination-newer").click();
  const newerWindow = (
    (await (await newerResponse).json()) as {
      window: { from: string; to: string };
    }
  ).window;
  expect.soft(newerWindow).toEqual(firstWindow);
  await expect(page.getByTestId("trace-row").first()).toHaveAttribute(
    "data-trace-ref",
    firstRef!,
  );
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
  await expect(nameHeader).toHaveAttribute("aria-pressed", "true");
  await expect(nameHeader).toHaveAttribute(
    "aria-label",
    /sorted asc.*sort desc/i,
  );
  await expect(page.getByTestId("sort-icon-trace-name")).toHaveAttribute(
    "data-direction",
    "asc",
  );
  await expect(page.getByTestId("trace-sort")).toHaveValue("name_asc");
  await expect(page.getByTestId("pagination-count")).toContainText(
    (
      await page
        .locator('[data-testid="trace-sort"] option:checked')
        .innerText()
    ).trim(),
  );
  await nameHeader.focus();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/[?&]sort=name_desc/);
  await expect(page.getByTestId("pagination-count")).toContainText(
    (
      await page
        .locator('[data-testid="trace-sort"] option:checked')
        .innerText()
    ).trim(),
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
  await expect(page.getByTestId("trace-sort")).toHaveValue("spans_desc");
  await expect(page.getByTestId("pagination-count")).toContainText(
    (
      await page
        .locator('[data-testid="trace-sort"] option:checked')
        .innerText()
    ).trim(),
  );
  const spanRequests: string[] = [];
  const observeSpan = (request: import("@playwright/test").Request) => {
    if (
      new URL(request.url()).pathname ===
      `/api/environments/${tenant.environmentId}/spans`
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
  await expect(page.getByTestId("trace-sort")).toHaveValue("status_asc");
  await expect(page.getByTestId("pagination-count")).toContainText(
    (
      await page
        .locator('[data-testid="trace-sort"] option:checked')
        .innerText()
    ).trim(),
  );
  await page.getByTestId("sort-header-span-status").click();
  await expect(page.getByTestId("trace-sort")).toHaveValue("status_desc");
  await expect(page.getByTestId("pagination-count")).toContainText(
    (
      await page
        .locator('[data-testid="trace-sort"] option:checked')
        .innerText()
    ).trim(),
  );
  await page.getByTestId("sort-header-span-duration").click();
  await page.getByTestId("sort-header-span-duration").click();
  await expect(page.getByTestId("trace-sort")).toHaveValue("duration_asc");
  await expect(page.getByTestId("pagination-count")).toContainText(
    (
      await page
        .locator('[data-testid="trace-sort"] option:checked')
        .innerText()
    ).trim(),
  );
  await page.getByTestId("sort-header-span-name").click();
  await expect(page).toHaveURL(/[?&]sort=name_asc/);
  await page.getByTestId("trace-tab-traces").click();
  await expect(page).toHaveURL(/[?&]sort=name_asc/);
  await expect(page.getByTestId("trace-sort")).toHaveValue("name_asc");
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
    ["2020-01-01T00:00", ""],
    ["2025-02-02T00:00", "2025-02-01T00:00"],
  ]) {
    await page.getByTestId("trace-filter-from").fill(from!);
    await page.getByTestId("trace-filter-to").fill(to!);
    const before = queryRequests.length;
    await page.getByTestId("trace-filters-apply").click();
    await expect.soft(page.getByTestId("trace-filter-error")).toBeVisible();
    await expect
      .soft(page.getByTestId("trace-filter-error"))
      .toContainText(/31|after|before|range/i);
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
        received.every((date, i) => i === 0 || date! >= received[i - 1]!)
      );
    })
    .toBe(true);
  await page.setViewportSize({ width: 768, height: 900 });
  await expect(
    page.getByTestId("sidebar").locator("xpath=ancestor::*[@data-state][1]"),
  ).toHaveAttribute("data-state", "expanded");
  await expect(page.getByTestId("trace-filters-open")).toBeVisible();
  await page.getByTestId("trace-filters-open").click();
  await expect(page.getByTestId("trace-filters-sheet")).toBeVisible();
  for (const [field, value] of [
    ["q", "trace-search"],
    ["service", "checkout-service"],
  ]) {
    const input = page.getByTestId(`trace-filter-${field}`);
    await expect(input).toBeVisible();
    await input.fill(value!);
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
  await choose(page.getByTestId("trace-limit"), page, "10", "10");
  await expect(page.getByTestId("sort-header-trace-name")).not.toBeVisible();
  await expect(page.getByTestId("trace-sort")).toBeVisible();
  await choose(
    page.getByTestId("trace-sort"),
    page,
    "name_asc",
    "Trace name A–Z",
  );
  await expect(page.getByTestId("trace-sort")).toHaveValue("name_asc");
  await expect(page.getByTestId("pagination-older")).toBeEnabled();
  await page.getByTestId("pagination-older").click();
  await expect(page.getByTestId("pagination-newer")).toBeEnabled();
  await page.getByTestId("pagination-newer").click();
  await expect(page).not.toHaveURL(/[?&]cursor=/);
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
  await page.getByTestId("trace-filter-q").fill(chosen!.trace_id);
  await page.getByTestId("trace-filters-apply").click();
  await expect(page.getByTestId("trace-row")).toHaveCount(1);
  await expect(page.getByTestId("trace-row").first()).toHaveAttribute(
    "data-trace-ref",
    chosen!.trace_ref,
  );
  await page.getByTestId("trace-filters-reset").click();
  await page.getByTestId("trace-tab-spans").click();
  await expect(page).toHaveURL(/[?&]tab=spans/);
  await page.getByTestId("trace-filter-service").fill(chosen!.service_name);
  await page.getByTestId("trace-filter-q").fill(chosen!.span_id);
  await page.getByTestId("trace-filters-apply").click();
  const row = page
    .getByTestId("span-row")
    .filter({ has: page.getByTestId("span-link") });
  await expect(row).toHaveCount(1);
  await expect(row).toHaveAttribute("data-span-ref", chosen!.span_ref);
  await row.getByTestId("span-link").click();
  await expect(page).toHaveURL(
    new RegExp(`/traces/${chosen!.trace_ref}.*#span-${chosen!.span_ref}$`),
  );
  expect(page.url()).not.toContain(chosen!.trace_id);
  expect(page.url()).not.toContain(chosen!.span_id);
  await expect(page.getByTestId("trace-detail")).toBeVisible();
  await expect(page.getByText("Observed trace", { exact: true })).toBeVisible();
  await expect(
    page.getByText(
      "This view shows received spans; it does not infer completeness.",
    ),
  ).toBeVisible();
  await expect(page.getByTestId("span-detail")).toContainText(chosen!.name);
  const nodes = page.getByTestId("trace-tree-node");
  expect(await nodes.count()).toBeGreaterThanOrEqual(2);
  const selected = page.locator(
    '[data-testid="trace-tree-node"][aria-current="true"]',
  );
  await expect(selected).toHaveCount(1);
  const selectedRef = chosen!.span_ref;
  const another = page
    .locator('[data-testid="trace-tree-node"]:not([aria-current="true"])')
    .first();
  await another.click();
  await expect
    .poll(() => new URL(page.url()).hash)
    .not.toBe(`#span-${selectedRef}`);
  await expect(selected).toHaveCount(1);
  const secondRef = new URL(page.url()).hash.replace(/^#span-/, "");
  expect(secondRef).toMatch(/^[A-Za-z0-9_-]{22}$/);
  const [second] = await admin<{ name: string }[]>`
    select name from span_projection where tenant_id = ${tenant.tenantId}
      and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId}
      and trace_id = ${chosen!.trace_id} and span_ref = ${secondRef}`;
  expect(second).toBeTruthy();
  await expect(page.getByTestId("span-detail")).toContainText(second!.name);

  await page.setViewportSize({ width: 390, height: 844 });
  await expect(page.getByTestId("trace-tree")).toBeVisible();
  await expect(page.getByTestId("span-detail")).toBeVisible();
  await noHorizontalOverflow(page);
  await page.getByTestId("back-to-traces").click();
  await expect(page.getByTestId("trace-explorer")).toBeVisible();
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
    (
      await page
        .locator('[data-testid="trace-sort"] option:checked')
        .innerText()
    ).trim(),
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
});

import { randomBytes } from "node:crypto";
import type { Locator, Page } from "@playwright/test";
import { postTraces, shiftFixtureToNow } from "./support/harness.ts";
import type { Tenant } from "./support/seed.ts";
import { environmentPath } from "./support/turns.ts";
import { expect, test } from "./fixtures.ts";

const DAY_MS = 86_400_000;

const text = (value: string) => ({ stringValue: value });

/** One OTLP span of `durationMs` starting at `startMs`. */
function span(input: {
  traceId: string;
  parent?: string;
  name: string;
  startMs: number;
  durationMs: number;
  attributes: Record<string, string>;
  failed?: boolean;
}) {
  const nanos = (ms: number) => String(BigInt(ms) * 1_000_000n);
  return {
    traceId: input.traceId,
    spanId: randomBytes(8).toString("hex"),
    parentSpanId: input.parent ?? "",
    name: input.name,
    kind: 1,
    startTimeUnixNano: nanos(input.startMs),
    endTimeUnixNano: nanos(input.startMs + input.durationMs),
    attributes: Object.entries(input.attributes).map(([key, value]) => ({
      key,
      value: text(value),
    })),
    status: { code: input.failed === true ? 2 : 1 },
  };
}

/** One agent turn with one child: a model call, or a tool call that fails. */
function turn(input: {
  startMs: number;
  durationMs: number;
  child: { model: string; durationMs: number } | { failedTool: string };
}) {
  const traceId = randomBytes(16).toString("hex");
  const agent = span({
    traceId,
    name: "invoke_agent helper",
    startMs: input.startMs,
    durationMs: input.durationMs,
    attributes: {
      "gen_ai.operation.name": "invoke_agent",
      "gen_ai.agent.name": "helper",
    },
  });
  const { child } = input;
  const childSpan =
    "model" in child
      ? span({
          traceId,
          parent: agent.spanId,
          name: `chat ${child.model}`,
          startMs: input.startMs,
          durationMs: child.durationMs,
          attributes: {
            "gen_ai.operation.name": "chat",
            "gen_ai.provider.name": "openai",
            "gen_ai.request.model": child.model,
          },
        })
      : span({
          traceId,
          parent: agent.spanId,
          name: `execute_tool ${child.failedTool}`,
          startMs: input.startMs,
          durationMs: 100,
          failed: true,
          attributes: {
            "gen_ai.operation.name": "execute_tool",
            "gen_ai.tool.name": child.failedTool,
          },
        });
  return [agent, childSpan];
}

async function send(
  baseURL: string,
  secret: string,
  spans: ReturnType<typeof span>[],
) {
  const response = await postTraces({ baseUrl: baseURL }, secret, {
    resourceSpans: [
      {
        resource: {
          attributes: [{ key: "service.name", value: text("helper") }],
        },
        scopeSpans: [{ scope: { name: "overview.e2e" }, spans }],
      },
    ],
  });
  expect(response.status).toBe(200);
}

/** A batch sent with the prefix of the key of `tenant` and a wrong secret. */
async function sendRejected(baseURL: string, tenant: Tenant) {
  const wrong = `${tenant.secret.slice(0, -43)}${randomBytes(32).toString("base64url")}`;
  const response = await postTraces({ baseUrl: baseURL }, wrong, {
    resourceSpans: [],
  });
  expect(response.status).toBe(401);
}

const isoDay = (daysAgo: number) =>
  new Date(Date.now() - daysAgo * DAY_MS).toLocaleDateString("sv-SE");

async function pickRange(page: Page, from: string, to: string) {
  await page.getByTestId("range-picker").click();
  await page.getByTestId("range-custom").click();
  await page.getByTestId("range-from").fill(from);
  await page.getByTestId("range-to").fill(to);
  await page.getByTestId("range-apply").click();
}

/**
 * `link` opens `path` (with its `#` part) with exactly `query`, plus the range of the page when
 * `ranged`.
 */
async function expectOpens(
  link: Locator,
  path: string | RegExp,
  options: { query?: Record<string, string>; ranged?: boolean } = {},
) {
  await expect(link).toHaveAttribute("href", /^\//);
  const url = new URL((await link.getAttribute("href"))!, "http://app.test");
  const opened = `${url.pathname}${url.hash}`;
  if (typeof path === "string") expect(opened).toBe(path);
  else expect(opened).toMatch(path);
  const { from, to, ...query } = Object.fromEntries(url.searchParams);
  expect(query).toEqual(options.query ?? {});
  const ranged = options.ranged ?? false;
  expect([from !== undefined, to !== undefined]).toEqual([ranged, ranged]);
}

test("Overview shows every block that Health showed", async ({
  page,
  context,
  seed,
  baseURL,
}) => {
  test.setTimeout(120_000);
  const server = baseURL!;
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  const base = environmentPath(tenant);
  const view = (segment: string) => `${base}/${segment}`;
  const keys = `${view("settings")}#keys`;

  await test.step("needs attention, the rows of the recorded agent", async () => {
    await page.goto(base);
    const row = (kind: string) =>
      page.getByTestId("needs-attention").locator(`[data-kind="${kind}"]`);
    await expectOpens(
      row("failed_tool"),
      /\/turns\/[0-9a-f]{32}-[0-9a-f]{16}$/,
    );
    await expectOpens(row("no_retrieval"), view("conversations"), {
      query: { issue: "missing-retrieval", agent: "ctxobs-agent" },
      ranged: true,
    });
    await expectOpens(row("deleted_still_indexed"), view("sources"));
  });

  // Enough failing tools for "Needs attention" to hold more than the rows it shows.
  const start = Date.now() - 60_000;
  const failing = Array.from({ length: 7 }, (_, i) => ({
    tool: `tool_${i}`,
    spans: turn({
      startMs: start,
      durationMs: 1000,
      child: { failedTool: `tool_${i}` },
    }),
  }));
  await send(
    server,
    tenant.secret,
    failing.flatMap((f) => f.spans),
  );
  await sendRejected(server, tenant);
  await page.goto(base);
  await expect(page.getByTestId("view-title")).toHaveText("Overview");

  await test.step("alert", async () => {
    await expect(page.getByTestId("alert-line")).toContainText("Data rejected");
    await expectOpens(page.getByTestId("alert-action"), keys);
  });

  await test.step("the four tiles, their (i) and their links", async () => {
    await expect(page.getByTestId("health-tiles")).toBeVisible();
    for (const id of [
      "stale",
      "missing-retrieval",
      "never-retrieved",
      "failed-tools",
    ]) {
      await expect(page.getByTestId(`tile-${id}`)).toBeVisible();
      await expect(page.getByTestId(`tile-${id}-info`)).toBeVisible();
    }
    // The recorded agent delivered 71 items, none of them stale: no list to open.
    const stale = page.getByTestId("tile-stale");
    await expect(stale.getByTestId("card-value")).toHaveText("0 %");
    await expect(stale).toContainText(
      "0 of 71 items with a known source state",
    );
    await expect(stale.getByTestId("card-drilldown")).toHaveCount(0);
    const lists = [
      ["missing-retrieval", "conversations", { issue: "missing-retrieval" }],
      ["never-retrieved", "documents", { tab: "never-retrieved" }],
      ["failed-tools", "conversations", { issue: "failed-tool" }],
    ] as const;
    for (const [id, segment, query] of lists) {
      await expectOpens(
        page.getByTestId(`tile-${id}`).getByTestId("card-drilldown"),
        view(segment),
        { query, ranged: true },
      );
    }
  });

  const expectSecondary = async (
    id: string,
    value: string,
    segment: string,
    options?: Parameters<typeof expectOpens>[2],
  ) => {
    const figure = page.getByTestId(`secondary-${id}`);
    await expect(figure.getByTestId("secondary-value")).toHaveText(value);
    await expectOpens(figure, view(segment), options);
  };

  await test.step("the five secondary figures", async () => {
    await expect(page.getByTestId("health-secondary")).toBeVisible();
    // Turns: 26 agent turns and 2 traces without one in the recorded agent, and the 7 sent here.
    // Its 21 retrieval calls succeed and deliver 71 items (2.0 per turn), and no ingestion span
    // says when its source changed.
    await expectSecondary("turns", "35", "conversations");
    await expectSecondary(
      "failed-retrievals",
      "0 of 21 calls",
      "conversations",
      {
        query: { issue: "failed-retrieval" },
        ranged: true,
      },
    );
    await expectSecondary("context-delivered", "2.0", "usage");
    await expectSecondary("index-lag", "not measured", "index-health");
    await expectSecondary("data-received", "7/8", "data-received");
    await expect(page.getByTestId("secondary-index-lag-info")).toBeVisible();
    await expect(
      page.getByTestId("secondary-turns").locator("svg polyline"),
    ).toHaveCount(1);
  });

  await test.step("needs attention", async () => {
    await expect(page.getByTestId("needs-attention")).toBeVisible();
    await expect(page.getByTestId("attention-count")).toBeVisible();
    // Red first: the five rows are failed tools, each one opening the turn of its call.
    for (let i = 0; i < 5; i++) {
      const row = page.getByTestId(`attention-row-${i}`);
      await expect(row).toContainText(/tool_\d|send_email/);
      const content = await row.innerText();
      const [agent] =
        failing.find((f) => content.includes(f.tool))?.spans ?? [];
      await expectOpens(
        row,
        agent === undefined
          ? /\/turns\/[0-9a-f]{32}-[0-9a-f]{16}$/
          : view(`turns/${agent.traceId}-${agent.spanId}`),
      );
    }
    await expect(page.getByTestId("attention-more")).toHaveText(/\+\d+ more/);
    await expectOpens(
      page.getByTestId("attention-more"),
      view("conversations"),
      { ranged: true },
    );
  });

  await test.step("the data-side panels", async () => {
    const figures: Record<
      string,
      [id: string, segment: string, query?: Record<string, string>][]
    > = {
      freshness: [["stale-turns", "conversations", { issue: "stale" }]],
      ingest: [
        ["spans", "data-received"],
        ["last-agent", "data-received"],
        ["last-ingestion", "data-received"],
      ],
      artifacts: [
        ["artifacts", "documents"],
        ["versions", "documents"],
        ["documents-updated", "documents"],
        ["chunks", "index-health"],
      ],
      pipelines: [
        ["runs", "pipelines"],
        ["failed-runs", "pipelines", { status: "failed" }],
        ["not-through", "pipelines", { groupBy: "status", open: "notThrough" }],
        ["duration", "pipelines"],
      ],
    };
    for (const [group, kpis] of Object.entries(figures)) {
      await expect(page.getByTestId(`health-group-${group}`)).toBeVisible();
      for (const [id, segment, query] of kpis) {
        const kpi = page.getByTestId(`kpi-${id}`);
        await expect(kpi).toBeVisible();
        await expectOpens(kpi, view(segment), { query, ranged: true });
      }
    }
    for (const id of ["failed-runs", "not-through", "duration"]) {
      await expect(page.getByTestId(`kpi-${id}-info`)).toBeVisible();
    }
    await expect(
      page.getByTestId("kpi-spans").locator("svg polyline"),
    ).toHaveCount(1);
    const ingest = page.getByTestId("health-group-ingest-lines");
    await expectOpens(ingest.getByTestId(`kpi-line-${tenant.keyId}`), keys);
    const lastEvent = ingest.getByTestId("kpi-more");
    await expect(lastEvent).toHaveAttribute("href", /seq=\d+/);
    const seq = /seq=(\d+)/.exec((await lastEvent.getAttribute("href"))!)![1];
    await expectOpens(lastEvent, view("ledger"), { query: { seq } });
    await expect(
      page.getByTestId("health-group-artifacts").getByTestId("kpi-note"),
    ).toBeVisible();
  });

  await test.step("empty-range notice", async () => {
    await pickRange(page, isoDay(12), isoDay(8));
    await expect(page.getByTestId("health-empty-range")).toBeVisible();
    await page.getByTestId("health-range-30d").click();
    await expect(page.getByTestId("health-tiles")).toBeVisible();
  });

  await test.step("the Not measured line", async () => {
    // Its own data: the recorded agent sends every signal Health asks for.
    const bare = await seed.emptyTenant("e2e-overview-bare");
    await send(
      server,
      bare.secret,
      turn({
        startMs: Date.now() - 60_000,
        durationMs: 1000,
        child: { model: "model-a", durationMs: 500 },
      }),
    );
    await context.clearCookies();
    await seed.signIn(context, bare);
    await page.goto(environmentPath(bare));
    const notMeasured = page.getByTestId("not-measured");
    await expect(notMeasured).toBeVisible();
    await notMeasured.locator("summary").click();
    await expect(notMeasured.getByRole("link").first()).toHaveAttribute(
      "href",
      /^https:\/\/docs\.ctxflow\.sh\//,
    );
  });
});

test("the latency chart follows Turn and Model call, and p95 and p99 show and hide", async ({
  page,
  context,
  seed,
  baseURL,
}) => {
  const tenant = await seed.emptyTenant("e2e-overview-latency");
  // Three days. Turns of 6, 10 and 8 s (average 8 s); model calls of 1, 3 and 2 s (average 2 s).
  const days = [
    { daysAgo: 3, turnMs: 6000, callMs: 1000 },
    { daysAgo: 2, turnMs: 10_000, callMs: 3000 },
    { daysAgo: 1, turnMs: 8000, callMs: 2000 },
  ];
  await send(
    baseURL!,
    tenant.secret,
    days.flatMap((day) =>
      turn({
        startMs: Date.now() - day.daysAgo * DAY_MS,
        durationMs: day.turnMs,
        child: { model: "model-a", durationMs: day.callMs },
      }),
    ),
  );
  await seed.signIn(context, tenant);
  await page.goto(environmentPath(tenant));

  const chart = page.getByTestId("latency-chart");
  const turnSwitch = page.getByTestId("latency-metric-turn");
  const callSwitch = page.getByTestId("latency-metric-model-call");
  // The values of each day are read from the table of the chart, never from its axis.
  const rows = chart.getByRole("table").getByRole("row");
  const daysWithData = rows.filter({ hasText: /\d\s?m?s/ });
  // One turn and one call per day, so the last column (max) is the duration of that day.
  const expectDays = async (values: RegExp[]) => {
    await expect(daysWithData).toHaveCount(values.length);
    for (const [index, value] of values.entries()) {
      await expect(daysWithData.nth(index).getByRole("cell").last()).toHaveText(
        value,
      );
    }
    // A day with no turns or calls says "no data"; "not measured" is for one that has them.
    await expect
      .soft(rows.filter({ hasText: "no data" }).first())
      .toBeAttached();
    await expect.soft(rows.filter({ hasText: "not measured" })).toHaveCount(0);
  };
  // The chart says what it draws: its name sums it up, and its table holds each day.
  const saysTurns = async () => {
    await expect(chart).toHaveAttribute("data-metric", "turn");
    await expect(chart).toHaveAccessibleName(/turn latency/i);
    await expect(chart).toHaveAccessibleName(/average 8(\.0)? s/i);
    await expectDays([/^6(\.0)? s$/, /^10(\.0)? s$/, /^8(\.0)? s$/]);
  };

  await test.step("Turn and Model call", async () => {
    await expect(turnSwitch).toHaveAttribute("aria-pressed", "true");
    await saysTurns();

    await callSwitch.click();
    await expect(callSwitch).toHaveAttribute("aria-pressed", "true");
    await expect(turnSwitch).toHaveAttribute("aria-pressed", "false");
    await expect(chart).toHaveAttribute("data-metric", "model-call");
    await expect(chart).toHaveAccessibleName(/model call latency/i);
    await expect(chart).toHaveAccessibleName(/average 2(\.0)? s/i);
    await expectDays([/^1(\.0)? s$/, /^3(\.0)? s$/, /^2(\.0)? s$/]);

    await turnSwitch.click();
    await saysTurns();
  });

  await test.step("p95 and p99", async () => {
    for (const line of ["avg", "min", "max"]) {
      await expect(page.getByTestId(`latency-line-${line}`)).toHaveAttribute(
        "aria-pressed",
        "true",
      );
      await expect(page.getByTestId(`latency-series-${line}`)).toBeVisible();
    }
    for (const line of ["p95", "p99"]) {
      const button = page.getByTestId(`latency-line-${line}`);
      const series = page.getByTestId(`latency-series-${line}`);
      await expect(button).toHaveAttribute("aria-pressed", "false");
      await expect(series).toHaveCount(0);

      await button.click();
      await expect(button).toHaveAttribute("aria-pressed", "true");
      await expect(series).toBeVisible();

      await button.click();
      await expect(button).toHaveAttribute("aria-pressed", "false");
      await expect(series).toHaveCount(0);
    }
  });
});

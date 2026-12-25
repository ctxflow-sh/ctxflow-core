import { randomBytes } from "node:crypto";
import type { Locator, Page } from "@playwright/test";
import { postTraces, shiftFixtureToNow } from "./support/harness.ts";
import type { Tenant } from "./support/seed.ts";
import { environmentPath } from "./support/turns.ts";
import { expect, test } from "./fixtures.ts";

const DAY_MS = 86_400_000;

const text = (value: string) => ({ stringValue: value });

const attributeValue = (value: string | number | string[]) => {
  if (Array.isArray(value)) return { arrayValue: { values: value.map(text) } };
  return typeof value === "number" ? { intValue: String(value) } : text(value);
};

/** One OTLP span of `durationMs` starting at `startMs`. */
function span(input: {
  traceId: string;
  parent?: string;
  name: string;
  startMs: number;
  durationMs: number;
  attributes: Record<string, string | number | string[]>;
  failed?: boolean;
  /** A client span, as an HTTP or database call is. */
  client?: boolean;
}) {
  const nanos = (ms: number) => String(BigInt(ms) * 1_000_000n);
  return {
    traceId: input.traceId,
    spanId: randomBytes(8).toString("hex"),
    parentSpanId: input.parent ?? "",
    name: input.name,
    kind: input.client === true ? 3 : 1,
    startTimeUnixNano: nanos(input.startMs),
    endTimeUnixNano: nanos(input.startMs + input.durationMs),
    attributes: Object.entries(input.attributes).map(([key, value]) => ({
      key,
      value: attributeValue(value),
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

/** Sends `spans` as the service `service`; `null` sends them with no service name. */
async function send(
  baseURL: string,
  secret: string,
  spans: ReturnType<typeof span>[],
  service: string | null = "helper",
) {
  const response = await postTraces({ baseUrl: baseURL }, secret, {
    resourceSpans: [
      {
        resource: {
          attributes:
            service === null
              ? []
              : [{ key: "service.name", value: text(service) }],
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

/**
 * One trace with a model call of `tokens` tokens, inside a turn of `agent`; without `agent` the
 * model call is the root and the trace has no agent.
 */
function tokenTurn(input: {
  startMs: number;
  agent?: string;
  model: string;
  tokens: number;
}) {
  const traceId = randomBytes(16).toString("hex");
  const root =
    input.agent === undefined
      ? undefined
      : span({
          traceId,
          name: `invoke_agent ${input.agent}`,
          startMs: input.startMs,
          durationMs: 1000,
          attributes: {
            "gen_ai.operation.name": "invoke_agent",
            "gen_ai.agent.name": input.agent,
          },
        });
  const call = span({
    traceId,
    parent: root?.spanId,
    name: `chat ${input.model}`,
    startMs: input.startMs,
    durationMs: 500,
    attributes: {
      "gen_ai.operation.name": "chat",
      "gen_ai.provider.name": "openai",
      "gen_ai.request.model": input.model,
      "gen_ai.usage.input_tokens": input.tokens - 1,
      "gen_ai.usage.output_tokens": 1,
    },
  });
  return root === undefined ? [call] : [root, call];
}

/**
 * The data table of `chart`, one record for each day with something on it, oldest first: the text
 * of each series column under its header.
 */
async function chartDays(chart: Locator) {
  const [head = [], ...body] = await chart
    .getByRole("table")
    .getByRole("row")
    .evaluateAll((rows) =>
      rows.map((row) =>
        Array.from(row.children, (cell) => cell.textContent.trim()),
      ),
    );
  return body
    .map((cells) =>
      Object.fromEntries(
        head.slice(1).map((name, i) => [name, cells[i + 1] ?? ""]),
      ),
    )
    .filter((day) => Object.values(day).some((value) => /[1-9]/.test(value)));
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

const UNIT_MS: Record<string, number> = {
  ms: 1,
  s: 1000,
  min: 60_000,
  h: 3_600_000,
  d: DAY_MS,
};

/**
 * The duration written in `locator` after `label` is `days` days, within 3 %: the rounding of one
 * decimal and the seconds between the making of the spans and their reception.
 */
async function expectDays(locator: Locator, days: number, label = "") {
  await expect(locator).toHaveText(
    new RegExp(`${label}.*\\d\\s?(ms|s|min|h|d)`),
  );
  const written = (await locator.innerText()).split(label || "\0").at(-1)!;
  const ms = [
    ...written.matchAll(/(\d+(?:\.\d+)?)\s?(ms|min|s|h|d)\b/g),
  ].reduce((sum, [, value, unit]) => sum + Number(value) * UNIT_MS[unit], 0);
  expect(Math.abs(ms / DAY_MS / days - 1), written).toBeLessThan(0.03);
}

/** The link of a tab of Overview. */
const overviewTab = (
  page: Page,
  name: "Overview" | "Latency" | "Context" | "Pipelines & data",
) =>
  page
    .getByRole("navigation", { name: "Overview" })
    .getByRole("link", { name, exact: true });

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

test("every block that Health showed is in a tab of Overview", async ({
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

  const expectTiles = async () => {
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
      [
        "never-retrieved",
        "documents",
        { tab: "never-retrieved", level: "chunks" },
      ],
      ["failed-tools", "conversations", { issue: "failed-tool" }],
    ] as const;
    for (const [id, segment, query] of lists) {
      await expectOpens(
        page.getByTestId(`tile-${id}`).getByTestId("card-drilldown"),
        view(segment),
        { query, ranged: true },
      );
    }
  };

  await test.step("the four tiles, their (i) and their links", expectTiles);

  await test.step("the Never retrieved link opens the list by chunks", async () => {
    const tile = page.getByTestId("tile-never-retrieved");
    await expect(tile).toContainText(/\d+ of \d+ chunks/);
    const [, never, live] = /(\d+) of (\d+) chunks/.exec(
      await tile.innerText(),
    )!;
    await tile.getByTestId("card-drilldown").click();
    await expect(page).toHaveURL(/[?&]level=chunks/);
    await expect(page.getByTestId("never-chunks")).toBeVisible();
    await expect(page.getByTestId("figure-never")).toContainText(
      new RegExp(`${never}\\s*/\\s*${live}`),
    );
  });

  await test.step("the level of the list is in the URL", async () => {
    await page.goto(`${view("documents")}?tab=never-retrieved`);
    await expect(page.getByTestId("never-documents")).toBeVisible();
    await page.getByTestId("level-chunks").click();
    await expect(page).toHaveURL(/[?&]level=chunks/);
    await page.reload();
    await expect(page.getByTestId("never-chunks")).toBeVisible();
    await page.getByTestId("level-documents").click();
    await expect(page.getByTestId("never-documents")).toBeVisible();
    await expect(page).toHaveURL(/[?&]level=documents/);
    await page.goto(base);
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

  await test.step("the turn count is the Turns tile", async () => {
    // 26 agent turns and 2 traces without one in the recorded agent, and the 7 sent here.
    await expect(
      page.getByTestId("load-turns").getByTestId("card-value"),
    ).toHaveText("35");
    await expect(
      page
        .getByTestId("turns-chart")
        .getByRole("paragraph")
        .filter({ hasText: "in 30 days" }),
    ).toHaveText(/^35\s*in 30 days/);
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

  // The data-side blocks of Health, with the figures and the links of each.
  const groups: Record<
    string,
    [id: string, segment: string, query?: Record<string, string>][]
  > = {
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
  const expectGroup = async (group: string) => {
    await expect(page.getByTestId(`health-group-${group}`)).toBeVisible();
    for (const [id, segment, query] of groups[group]) {
      const kpi = page.getByTestId(`kpi-${id}`);
      await expect(kpi).toBeVisible();
      await expectOpens(kpi, view(segment), { query, ranged: true });
    }
  };
  const moved = ["ingest", "artifacts", "pipelines"];

  await test.step("the moved blocks are gone from Overview", async () => {
    for (const group of [...moved, "freshness"]) {
      await expect(page.getByTestId(`health-group-${group}`)).toHaveCount(0);
    }
    for (const [id] of moved.flatMap((group) => groups[group])) {
      await expect(page.getByTestId(`kpi-${id}`)).toHaveCount(0);
    }
    await expect(page.getByTestId("kpi-stale-turns")).toHaveCount(0);
    await expect(page.getByTestId("health-secondary")).toHaveCount(0);
    for (const id of [
      "turns",
      "failed-retrievals",
      "context-delivered",
      "index-lag",
      "data-received",
    ]) {
      await expect(page.getByTestId(`secondary-${id}`)).toHaveCount(0);
    }
    await expect(page.getByTestId("context-tiles")).toHaveCount(0);
  });

  await test.step("the moved blocks on Context", async () => {
    await overviewTab(page, "Context").click();
    await expect(page).toHaveURL(/[?&]tab=context/);
    await expectTiles();
    const figures = [
      {
        id: "stale-turns",
        value: "0 %",
        name: /^Turns with stale context: 0 % 0 of [1-9]\d* turns$/,
        segment: "conversations",
        options: { query: { issue: "stale" }, ranged: true },
      },
      {
        id: "failed-retrievals",
        value: "0 %",
        name: "Failed retrieval calls: 0 % 0 of 21 calls",
        segment: "conversations",
        options: { query: { issue: "failed-retrieval" }, ranged: true },
      },
      // Its 21 retrieval calls deliver 71 items in 35 turns.
      {
        id: "items-per-turn",
        value: "2.0",
        name: "Items per turn: 2.0 average",
        segment: "usage",
        options: {},
      },
    ];
    for (const { id, value, name, segment, options } of figures) {
      const tile = page.getByTestId(`context-${id}`);
      await expect(tile.getByTestId("card-value")).toHaveText(value);
      await expect(tile.getByTestId("card-drilldown")).toHaveAccessibleName(
        name,
      );
      await expectOpens(
        tile.getByTestId("card-drilldown"),
        view(segment),
        options,
      );
    }
    // No ingestion span says when its source changed.
    const lag = page.getByTestId("context-index-lag");
    await expect(lag).toContainText("Not measured");
    await expect(lag.getByTestId("card-value")).toHaveCount(0);
    await expect(page.getByTestId("context-index-lag-info")).toBeVisible();
    await expect(lag.getByTestId("card-drilldown")).toHaveAccessibleName(
      "Lag from source change: Index",
    );
    await expectOpens(lag.getByTestId("card-drilldown"), view("index-health"));
  });

  await test.step("the moved blocks on Pipelines & data", async () => {
    await overviewTab(page, "Pipelines & data").click();
    await expect(page).toHaveURL(/[?&]tab=pipelines/);
    for (const group of moved) await expectGroup(group);
    await expectSecondary("data-received", "7/8", "data-received");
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
    // A block is in one tab only.
    await expect(page.getByTestId("health-tiles")).toHaveCount(0);
    await expect(page.getByTestId("context-tiles")).toHaveCount(0);
    await overviewTab(page, "Overview").click();
    await expect(page.getByTestId("health-tiles")).toBeVisible();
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

test("the latency charts follow turns and calls, their lines show and hide, and By tool adds up", async ({
  page,
  context,
  seed,
  baseURL,
}) => {
  const tenant = await seed.emptyTenant("e2e-overview-latency");
  // Three days. Turns of 6, 10 and 8 s (average 8 s); model calls of 1, 3 and 2 s (average 2 s).
  // Tool calls: search_kb 100, 200 and 600 ms, lookup 50 and 150 ms (average of the five 220 ms).
  // HTTP and database calls inside the turns: 300, 400 and 800 ms (average 500 ms).
  const days: {
    daysAgo: number;
    turnMs: number;
    callMs: number;
    tools: Record<string, number>;
    app: { name: string; ms: number; attributes: Record<string, string> };
  }[] = [
    {
      daysAgo: 3,
      turnMs: 6000,
      callMs: 1000,
      tools: { search_kb: 100, lookup: 50 },
      app: {
        name: "GET",
        ms: 300,
        attributes: { "http.request.method": "GET" },
      },
    },
    {
      daysAgo: 2,
      turnMs: 10_000,
      callMs: 3000,
      tools: { search_kb: 200, lookup: 150 },
      app: {
        name: "SELECT orders",
        ms: 400,
        attributes: {
          "db.system.name": "postgresql",
          "db.operation.name": "SELECT",
        },
      },
    },
    {
      daysAgo: 1,
      turnMs: 8000,
      callMs: 2000,
      tools: { search_kb: 600 },
      app: {
        name: "POST",
        ms: 800,
        attributes: { "http.request.method": "POST" },
      },
    },
  ];
  await send(
    baseURL!,
    tenant.secret,
    days.flatMap((day) => {
      const startMs = Date.now() - day.daysAgo * DAY_MS;
      const spans = turn({
        startMs,
        durationMs: day.turnMs,
        child: { model: "model-a", durationMs: day.callMs },
      });
      const { traceId, spanId: parent } = spans[0];
      const child = { traceId, parent, startMs };
      const tools = Object.entries(day.tools).map(([tool, durationMs]) =>
        span({
          ...child,
          name: `execute_tool ${tool}`,
          durationMs,
          attributes: {
            "gen_ai.operation.name": "execute_tool",
            "gen_ai.tool.name": tool,
          },
        }),
      );
      const app = span({
        ...child,
        name: day.app.name,
        durationMs: day.app.ms,
        client: true,
        attributes: day.app.attributes,
      });
      return [...spans, ...tools, app];
    }),
  );
  await seed.signIn(context, tenant);
  await page.goto(environmentPath(tenant));

  const chart = page.getByTestId("latency-chart");
  const turnSwitch = page.getByTestId("latency-metric-turn");
  const callSwitch = page.getByTestId("latency-metric-model-call");
  const toolSwitch = page.getByTestId("latency-metric-tool-call");
  // The last column (max) is the longest turn or call of that day.
  const expectDays = async (values: RegExp[], of: Locator = chart) => {
    // The values of each day are read from the table of the chart, never from its axis.
    const rows = of.getByRole("table").getByRole("row");
    const daysWithData = rows.filter({ hasText: /\d\s?m?s/ });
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
  const metrics = {
    turn: {
      name: /turn latency/i,
      average: /average 8(\.0)? s/i,
      days: [/^6(\.0)? s$/, /^10(\.0)? s$/, /^8(\.0)? s$/],
    },
    "model-call": {
      name: /model call latency/i,
      average: /average 2(\.0)? s/i,
      days: [/^1(\.0)? s$/, /^3(\.0)? s$/, /^2(\.0)? s$/],
    },
    "tool-call": {
      name: /tool call latency/i,
      average: /average 220 ms/i,
      days: [/^100 ms$/, /^200 ms$/, /^600 ms$/],
    },
    "app-call": {
      name: /HTTP, DB and MCP call latency/i,
      average: /average 500 ms/i,
      days: [/^300 ms$/, /^400 ms$/, /^800 ms$/],
    },
  };
  // The chart says what it draws: its name sums it up, and its table holds each day.
  const says = async (metric: keyof typeof metrics, of: Locator = chart) => {
    const expected = metrics[metric];
    await expect(of).toHaveAttribute("data-metric", metric);
    await expect(of).toHaveAccessibleName(expected.name);
    await expect(of).toHaveAccessibleName(expected.average);
    await expectDays(expected.days, of);
  };

  await test.step("Turn, Model call and Tool call", async () => {
    await expect(turnSwitch).toHaveAttribute("aria-pressed", "true");
    await says("turn");

    await callSwitch.click();
    await expect(callSwitch).toHaveAttribute("aria-pressed", "true");
    await expect(turnSwitch).toHaveAttribute("aria-pressed", "false");
    await says("model-call");

    await toolSwitch.click();
    await expect(toolSwitch).toHaveAttribute("aria-pressed", "true");
    await expect(callSwitch).toHaveAttribute("aria-pressed", "false");
    await says("tool-call");

    await turnSwitch.click();
    await says("turn");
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

  const charts = (Object.keys(metrics) as (keyof typeof metrics)[]).map(
    (metric) => ({
      metric,
      chart: page.getByTestId(`latency-chart-${metric}`),
    }),
  );

  await test.step("the four charts of the Latency tab", async () => {
    await overviewTab(page, "Latency").click();
    for (const { metric, chart: each } of charts) await says(metric, each);
    // One set of line buttons for the four charts.
    const p95 = page.getByTestId("latency-line-p95");
    await expect(p95).toHaveCount(1);
    await p95.click();
    for (const { chart: each } of charts) {
      await expect(each.getByTestId("latency-series-p95")).toBeVisible();
    }
    await p95.click();
    await expect(page.getByTestId("latency-series-p95")).toHaveCount(0);
  });

  await test.step("the app call note", async () => {
    const note = page.getByTestId("latency-app-call-note");
    await expect(note).toContainText(
      "Includes calls made inside turns. App calls lists only those outside them.",
    );
    await expectOpens(
      note.getByRole("link"),
      `${environmentPath(tenant)}/app-calls`,
      { ranged: true },
    );
  });

  await test.step("By model", async () => {
    // Columns as in By tool: model calls of 1, 2 and 3 s.
    const row = page
      .getByTestId("latency-models")
      .getByRole("row")
      .filter({ hasText: "model-a" });
    await expect(row.locator("th, td")).toHaveText([
      "model-a",
      "3",
      "1 s",
      "2 s",
      "3 s",
      "2.9 s",
      "3 s",
    ]);
  });

  await test.step("By tool", async () => {
    // Most calls first. Columns: Calls, Min, Average, Max, p95, p99 (continuous percentiles).
    const rows = page
      .getByTestId("latency-tools")
      .getByTestId("latency-tools-row");
    await expect(rows).toHaveCount(2);
    const cells = (index: number) => rows.nth(index).locator("th, td");
    await expect(cells(0)).toHaveText([
      "search_kb",
      "3",
      "100 ms",
      "300 ms",
      "600 ms",
      "560 ms",
      "592 ms",
    ]);
    await expect(cells(1)).toHaveText([
      "lookup",
      "2",
      "50 ms",
      "100 ms",
      "150 ms",
      "145 ms",
      "149 ms",
    ]);
    await expect(page.getByTestId("latency-tools-more")).toHaveCount(0);
  });
});

test("the Turns and Tokens charts split by agent and service and keep the choice", async ({
  page,
  context,
  seed,
  baseURL,
}) => {
  const tenant = await seed.emptyTenant("e2e-overview-groups");
  // Turns and tokens, 3, 2 and 1 days ago: 4, 2 and 3 turns (9); 75, 35 and 112 tokens (222).
  // research-agent has the fewest of both, so it is the agent drawn as "Other (1)".
  const trace = (
    daysAgo: number,
    agent: string | undefined,
    model: string,
    tokens: number,
  ) =>
    tokenTurn({
      startMs: Date.now() - daysAgo * DAY_MS,
      agent,
      model,
      tokens,
    });
  const byService: [string | null, ReturnType<typeof span>[][]][] = [
    [
      "api",
      [
        trace(3, "support-agent", "model-a", 10),
        trace(3, "support-agent", "model-a", 20),
        trace(2, "support-agent", "model-a", 30),
        trace(1, "support-agent", "model-a", 60),
        trace(1, "billing-agent", "model-b", 50),
        trace(1, "research-agent", "model-a", 2),
      ],
    ],
    ["worker", [trace(3, "billing-agent", "model-b", 40)]],
    [
      null,
      [trace(3, undefined, "model-a", 5), trace(2, undefined, "model-a", 5)],
    ],
  ];
  for (const [service, traces] of byService) {
    await send(baseURL!, tenant.secret, traces.flat(), service);
  }
  await seed.signIn(context, tenant);
  await page.goto(environmentPath(tenant));

  const turns = page.getByTestId("turns-chart");
  const tokens = page.getByTestId("tokens-chart");
  /** The three days of a chart, from the values of each series. */
  const byDay = (series: Record<string, [number, number, number]>) =>
    [0, 1, 2].map((day) =>
      Object.fromEntries(
        Object.entries(series).map(([name, values]) => [
          name,
          String(values[day]),
        ]),
      ),
    );
  const splits = {
    turns: {
      chart: turns,
      figure: 9,
      totals: [4, 2, 3],
      agent: {
        name: /turns per day by agent.*most from support-agent/i,
        days: byDay({
          "support-agent": [2, 1, 1],
          "billing-agent": [1, 0, 1],
          "No agent": [1, 1, 0],
          "Other (1)": [0, 0, 1],
        }),
      },
      service: {
        name: /turns per day by service.*most from api/i,
        days: byDay({
          api: [2, 1, 3],
          worker: [1, 0, 0],
          "No service": [1, 1, 0],
        }),
      },
    },
    tokens: {
      chart: tokens,
      figure: 222,
      totals: [75, 35, 112],
      model: {
        name: /tokens.*by model.*most from model-a/i,
        days: byDay({ "model-a": [35, 35, 62], "model-b": [40, 0, 50] }),
      },
      agent: {
        name: /tokens.*by agent.*most from support-agent/i,
        days: byDay({
          "support-agent": [30, 30, 60],
          "billing-agent": [40, 0, 50],
          "No agent": [5, 5, 0],
          "Other (1)": [0, 0, 2],
        }),
      },
      service: {
        name: /tokens.*by service.*most from api/i,
        days: byDay({
          api: [30, 30, 112],
          worker: [40, 0, 0],
          "No service": [5, 5, 0],
        }),
      },
    },
  };
  /** The line with the total of a chart, with its coverage text. */
  const figure = (chart: Locator) =>
    chart.getByRole("paragraph").filter({ hasText: "in 30 days" });
  const saysTotal = async (split: { chart: Locator; figure: number }) => {
    await expect(figure(split.chart)).toHaveText(
      new RegExp(`^${split.figure}\\s*in 30 days`),
    );
  };
  const pressed = async (ids: string[], chosen: string) => {
    for (const id of ids) {
      await expect(page.getByTestId(id)).toHaveAttribute(
        "aria-pressed",
        String(id === chosen),
      );
    }
  };
  const turnSwitches = ["turns-by-total", "turns-by-agent", "turns-by-service"];
  const tokenSwitches = [
    "tokens-by-model",
    "tokens-by-agent",
    "tokens-by-service",
  ];
  const says = async (
    chart: Locator,
    expected: { name: RegExp; days: Record<string, string>[] },
  ) => {
    await expect(chart.getByRole("figure")).toHaveAccessibleName(expected.name);
    await expect.poll(() => chartDays(chart)).toEqual(expected.days);
  };
  /** The values of each day without their headers, and what they add up to. */
  const dayTotals = async (chart: Locator) =>
    (await chartDays(chart)).map((day) =>
      Object.values(day).reduce((sum, value) => sum + Number(value), 0),
    );

  await test.step("Turns: Total, Agent and Service", async () => {
    await pressed(turnSwitches, "turns-by-total");
    await saysTotal(splits.turns);
    await expect.poll(() => dayTotals(turns)).toEqual(splits.turns.totals);
    for (const by of ["agent", "service"] as const) {
      await page.getByTestId(`turns-by-${by}`).click();
      await pressed(turnSwitches, `turns-by-${by}`);
      await says(turns, splits.turns[by]);
      await saysTotal(splits.turns);
      expect(await dayTotals(turns)).toEqual(splits.turns.totals);
    }
    await page.getByTestId("turns-by-total").click();
    await saysTotal(splits.turns);
    await expect.poll(() => dayTotals(turns)).toEqual(splits.turns.totals);
  });

  await test.step("Tokens: Model, Agent and Service", async () => {
    await pressed(tokenSwitches, "tokens-by-model");
    await says(tokens, splits.tokens.model);
    await saysTotal(splits.tokens);
    // The total and its coverage text stay as they are with the first option.
    const coverage = await figure(tokens).innerText();
    for (const by of ["agent", "service"] as const) {
      await page.getByTestId(`tokens-by-${by}`).click();
      await pressed(tokenSwitches, `tokens-by-${by}`);
      await says(tokens, splits.tokens[by]);
      await expect(figure(tokens)).toHaveText(coverage, { useInnerText: true });
      expect(await dayTotals(tokens)).toEqual(splits.tokens.totals);
    }
  });

  await test.step("the choice stays after another tab", async () => {
    await page.getByTestId("turns-by-agent").click();
    await overviewTab(page, "Latency").click();
    await expect(page.getByTestId("latency-chart-turn")).toBeVisible();
    await overviewTab(page, "Overview").click();
    await pressed(turnSwitches, "turns-by-agent");
    await says(turns, splits.turns.agent);
    await pressed(tokenSwitches, "tokens-by-service");
    await says(tokens, splits.tokens.service);
  });
});

/** A step of a pipeline run; a run without `pipeline` has no name, a step without `step` only a phase. */
function stepSpan(input: {
  traceId: string;
  run: string;
  pipeline?: string;
  step?: string;
  phase?: string;
  attempt?: number;
  startMs: number;
  durationMs: number;
  failed?: boolean;
}) {
  const optional = {
    "ctxflow.pipeline.name": input.pipeline,
    "ctxflow.step.name": input.step,
    "ctxflow.step.attempt": input.attempt,
    "ctxflow.ingest.operation": input.phase,
  };
  return span({
    ...input,
    name: `step ${input.step ?? input.phase}`,
    attributes: {
      "ctxflow.pipeline.id": input.run,
      ...Object.fromEntries(
        Object.entries(optional).flatMap(([key, value]) =>
          value === undefined ? [] : [[key, value]],
        ),
      ),
    },
  });
}

test("Pipelines & data charts spans, lag and runs per day and sums up each step", async ({
  page,
  context,
  seed,
  baseURL,
}) => {
  const tenant = await seed.emptyTenant("e2e-overview-pipelines");
  // Four runs and one agent turn, received today: 9 spans.
  // The turn started 6 days ago and took all of them but the last minute; its model call, 500 ms.
  // 3 days ago: alpha, extract 50 ms; load fails in 100 ms and its retry takes 200 ms.
  // 2 days ago: alpha, extract 150 ms; load fails in 600 ms, so the run failed.
  // 1 day ago: beta, a parse phase of 2 s with no step name; a run with no name, extract 80 ms.
  const run = (
    id: string,
    daysAgo: number,
    pipeline: string | undefined,
    steps: Pick<
      Parameters<typeof stepSpan>[0],
      "step" | "phase" | "attempt" | "durationMs" | "failed"
    >[],
  ) => {
    const traceId = randomBytes(16).toString("hex");
    const startMs = Date.now() - daysAgo * DAY_MS;
    return steps.map((step) =>
      stepSpan({ ...step, traceId, run: id, pipeline, startMs }),
    );
  };
  await send(baseURL!, tenant.secret, [
    ...run("a1", 3, "alpha", [
      { step: "extract", durationMs: 50 },
      { step: "load", attempt: 1, durationMs: 100, failed: true },
      { step: "load", attempt: 2, durationMs: 200 },
    ]),
    ...run("a2", 2, "alpha", [
      { step: "extract", durationMs: 150 },
      { step: "load", durationMs: 600, failed: true },
    ]),
    ...run("b1", 1, "beta", [{ phase: "parse", durationMs: 2000 }]),
    ...run("u1", 1, undefined, [{ step: "extract", durationMs: 80 }]),
    ...turn({
      startMs: Date.now() - 6 * DAY_MS,
      durationMs: 6 * DAY_MS - 60_000,
      child: { model: "model-a", durationMs: 500 },
    }),
  ]);
  await seed.signIn(context, tenant);
  await page.goto(`${environmentPath(tenant)}?tab=pipelines`);

  await test.step("Spans received", async () => {
    const chart = page.getByTestId("spans-chart");
    await expect(
      chart.getByRole("paragraph").filter({ hasText: "in 30 days" }),
    ).toHaveText(/^9\s*in 30 days/);
    await expect
      .poll(async () => (await chartDays(chart)).map(Object.values))
      .toEqual([["9"]]);
    const more = page.getByTestId("spans-more");
    await expect(more).toHaveText(/^Data received\s*→?$/);
    await expectOpens(more, `${environmentPath(tenant)}/data-received`);
  });

  await test.step("Ingest lag, measured today only", async () => {
    const chart = page.getByTestId("ingest-lag-chart");
    // Lag is from the end of a span to its reception. Without the seconds of the durations, in
    // days: 0 (the turn), 1, 1, 2, 2, 3, 3, 3 and 6 (the model call). Average 21 / 9; p95
    // (continuous) 3 + 0.6 * (6 - 3) = 4.8.
    const average = 21 / 9;
    const figures = chart.getByRole("paragraph");
    await expectDays(figures.filter({ hasText: "average" }), average);
    await expectDays(figures.filter({ hasText: "p95" }), 4.8, "p95");
    // The last row of the table is today, the only day with a lag.
    const today = chart.getByRole("table").getByRole("row").last();
    await expectDays(today.getByRole("cell").last(), average);
    await expect.poll(async () => (await chartDays(chart)).length).toBe(1);
  });

  await test.step("Pipeline runs", async () => {
    const chart = page.getByTestId("runs-chart");
    await expect(
      chart.getByRole("paragraph").filter({ hasText: "failed" }).first(),
    ).toHaveText(/^4\s*1 failed/);
    await expect
      .poll(() => chartDays(chart))
      .toEqual([
        { Runs: "1", Failed: "0" },
        { Runs: "0", Failed: "1" },
        { Runs: "2", Failed: "0" },
      ]);
    const more = page.getByTestId("runs-more");
    await expect(more).toHaveText(/^Pipelines\s*→?$/);
    await expectOpens(more, `${environmentPath(tenant)}/pipelines`, {
      ranged: true,
    });
  });

  await test.step("By step", async () => {
    // By pipeline, the unnamed last, then most executions. Columns: Runs, Min, Average, Max, p95,
    // p99 (continuous percentiles): load is 100, 200 and 600 ms, in two runs.
    const rows = page.getByTestId("steps-table").getByTestId("steps-row");
    const expected = [
      [
        /^alpha\s*\/\s*load$/,
        /^2\s*3 executions$/,
        "100 ms",
        "300 ms",
        "600 ms",
        "560 ms",
        "592 ms",
      ],
      [
        /^alpha\s*\/\s*extract$/,
        "2",
        "50 ms",
        "100 ms",
        "150 ms",
        "145 ms",
        "149 ms",
      ],
      [/^beta\s*\/\s*parse$/, "1", "2 s", "2 s", "2 s", "2 s", "2 s"],
      [
        /^Unnamed pipeline\s*\/\s*extract$/,
        "1",
        "80 ms",
        "80 ms",
        "80 ms",
        "80 ms",
        "80 ms",
      ],
    ];
    await expect(rows).toHaveCount(expected.length);
    for (const [index, cells] of expected.entries()) {
      await expect(rows.nth(index).locator("th, td")).toHaveText(cells);
    }
    await expect(rows.first().getByTestId("steps-executions")).toHaveText(
      "3 executions",
    );
    await expect(page.getByTestId("steps-executions")).toHaveCount(1);
    await expect(page.getByTestId("steps-more")).toHaveCount(0);
    await expect(page.getByTestId("steps-empty")).toHaveCount(0);
  });

  const steps = await seed.emptyTenant("e2e-overview-steps-only");
  const overview = environmentPath(steps);

  await test.step("nothing received waits for the first trace", async () => {
    await context.clearCookies();
    await seed.signIn(context, steps);
    for (const path of [overview, `${overview}?tab=pipelines`]) {
      await page.goto(path);
      await expect(page.getByTestId("waiting-for-data")).toContainText(
        "Waiting for the first trace",
      );
      await expect(
        page.getByRole("navigation", { name: "Overview" }),
      ).toHaveCount(0);
    }
    await page.getByTestId("nav-pipelines").click();
    await expect(page).toHaveURL(/\/pipelines/);
    await expect(page.getByTestId("waiting-for-data")).toContainText(
      "Waiting for the first trace",
    );
  });

  await test.step("only pipeline steps received shows the tabs and the runs", async () => {
    // One run of yesterday, and one that started 40 days ago, before the range, received now.
    await send(baseURL!, steps.secret, [
      ...run("s1", 1, "alpha", [{ step: "load", durationMs: 100 }]),
      ...run("old", 40, "alpha", [{ step: "load", durationMs: 100 }]),
    ]);
    const expectRuns = async () => {
      await expect(
        page
          .getByTestId("runs-chart")
          .getByRole("paragraph")
          .filter({ hasText: "failed" })
          .first(),
      ).toHaveText(/^1\s*0 failed/);
      await expect(
        page.getByTestId("steps-table").getByTestId("steps-row"),
      ).toHaveCount(1);
    };
    await page.goto(overview);
    for (const name of [
      "Overview",
      "Latency",
      "Context",
      "Pipelines & data",
    ] as const) {
      await expect(overviewTab(page, name)).toBeVisible();
    }
    await expect(page.getByTestId("waiting-for-data")).toHaveCount(0);
    // What no pipeline step gives says so, and why.
    const calls = page.getByTestId("load-model-calls");
    await expect(calls).toContainText("Not measured here");
    await expect(calls).toContainText("No model call in this range");
    await expect(page.getByTestId("tile-failed-tools")).toContainText(
      "Not measured here",
    );
    await expect(page.getByTestId("not-measured")).toContainText(
      "Failed tools",
    );
    await overviewTab(page, "Pipelines & data").click();
    await expectRuns();
    await page.goto(`${overview}?tab=pipelines`);
    await expectRuns();
  });

  const waitsOn = async (nav: string, path: RegExp) => {
    await page.getByTestId(nav).click();
    await expect(page).toHaveURL(path);
    await expect(page.getByTestId("waiting-for-data")).toContainText(
      "Waiting for the first trace",
    );
  };

  await test.step("the pages behind the tab show the runs and their traces", async () => {
    await page.goto(`${overview}?tab=pipelines`);
    await page.getByTestId("runs-more").click();
    await expect(page).toHaveURL(/\/pipelines\?/);
    const run = page.locator(
      '[data-testid="pipeline-link"][href$="/pipelines/s1"]',
    );
    await expect(run).toBeVisible();
    await expect(page.getByTestId("waiting-for-data")).toHaveCount(0);
    await run.click();
    await expect(page.getByTestId("pipeline-run")).toBeVisible();
    await expect(page.getByTestId("run-id-value")).toHaveText("s1");
    await expect(
      page.getByTestId("run-graph").getByTestId("graph-node"),
    ).toContainText("load");
    await page.getByTestId("nav-traces").click();
    // One trace for each of the two runs.
    await expect(page.getByTestId("trace-row")).toHaveCount(2);
    await expect(page.getByTestId("trace-row").first()).toContainText(
      "step load",
    );
  });

  await test.step("the other pages still wait for a first signal", async () => {
    await waitsOn("nav-conversations", /\/conversations/);
    await waitsOn("nav-documents", /\/documents/);
    await page.goto(`${overview}?tab=pipelines`);
  });

  await test.step("runs started outside the range are said as turns are", async () => {
    const outside = page.getByTestId("started-outside");
    await expect(outside).toContainText(
      "1 run received in this range started outside it.",
    );
    await send(
      baseURL!,
      steps.secret,
      turn({
        startMs: Date.now() - 40 * DAY_MS,
        durationMs: 1000,
        child: { model: "model-a", durationMs: 500 },
      }),
    );
    await page.goto(`${overview}?tab=latency`);
    await expect(outside.first()).toContainText(
      "1 turn received in this range started outside it.",
    );
  });
});

const sourceHash = (digit: string) => digit.repeat(64);

/** A version of the source `id`, as the ingestion that parsed it declares it. */
function sourceVersion(id: string, version: number, startMs: number) {
  return span({
    traceId: randomBytes(16).toString("hex"),
    name: "ingest.parse",
    startMs,
    durationMs: 1000,
    attributes: {
      "ctxflow.ingest.operation": "parse",
      "ctxflow.source_id": id,
      "ctxflow.source_version": `v${version}`,
      "ctxflow.source_hash": sourceHash(String(version)),
    },
  });
}

/**
 * One agent turn with one span for each of `calls`: a tool call, a retrieval tool call that returned
 * the first version of each source of `items`, or a generic retrieval. The first two are tool calls;
 * only the generic one is a retrieval call of the failed retrievals figure.
 */
function contextTurn(
  startMs: number,
  ...calls: {
    kind: "tool" | "retrieval" | "generic";
    items?: string[];
    failed?: boolean;
  }[]
) {
  const traceId = randomBytes(16).toString("hex");
  const agent = span({
    traceId,
    name: "invoke_agent helper",
    startMs,
    durationMs: 1000,
    attributes: {
      "gen_ai.operation.name": "invoke_agent",
      "gen_ai.agent.name": "helper",
    },
  });
  const attributes = ({
    kind,
    items = [],
  }: (typeof calls)[number]): Record<string, string | string[]> => {
    if (kind === "generic") return { "openinference.span.kind": "RETRIEVER" };
    return {
      // A retrieval with a tool name of its own is a tool call too; a generic one is not.
      "ctxflow.tool.name": kind === "retrieval" ? "search" : "lookup",
      "ctxflow.tool.kind": kind,
      "ctxflow.retrieval.item_ids": items.map((id, i) => `${id}#${i}`),
      "ctxflow.retrieval.item_metadata": items.map((id) =>
        JSON.stringify({
          "ctxflow.source_id": id,
          "ctxflow.source_hash": sourceHash("1"),
        }),
      ),
    };
  };
  const children = calls.map((call) =>
    span({
      traceId,
      parent: agent.spanId,
      name: call.kind === "generic" ? "retrieve" : "agent.tool_call",
      startMs,
      durationMs: 100,
      failed: call.failed,
      attributes: attributes(call),
    }),
  );
  return [agent, ...children];
}

/** The value of each day of the table of `chart`, oldest first. */
const dayValues = (chart: Locator) =>
  chart
    .getByRole("table")
    .getByRole("row")
    .evaluateAll((rows) =>
      rows.slice(1).map((row) => row.lastElementChild?.textContent.trim()),
    );

test("the Context charts give each day, and Stale context is the same on Overview", async ({
  page,
  context,
  seed,
  baseURL,
}) => {
  const tenant = await seed.emptyTenant("e2e-overview-context");
  // Noon UTC, so that every span of a day stays on it.
  const noon = (daysAgo: number) =>
    (Math.floor(Date.now() / DAY_MS) - daysAgo + 0.5) * DAY_MS;
  // "changed" has a second version, so its first one is stale; "kept" has one version.
  await send(
    baseURL!,
    tenant.secret,
    [
      sourceVersion("changed", 1, noon(10)),
      sourceVersion("changed", 2, noon(9)),
      sourceVersion("kept", 1, noon(10)),
    ],
    "corpus",
  );
  // 3 days ago: one stale item of four; one turn of four with neither retrieval nor tool call; one
  // failed tool call of three; one generic retrieval call, not failed.
  // 2 days ago: one stale item of two; one turn of four without retrieval; one failed tool call of
  // two; two failed generic retrieval calls of three.
  // 1 day ago: two turns with nothing, so no item, no tool call and no retrieval. Today: nothing.
  await send(baseURL!, tenant.secret, [
    ...contextTurn(
      noon(3),
      { kind: "retrieval", items: ["changed", "kept", "kept", "kept"] },
      { kind: "generic" },
    ),
    ...contextTurn(noon(3)),
    ...contextTurn(noon(3), { kind: "tool" }),
    ...contextTurn(noon(3), { kind: "tool", failed: true }),
    ...contextTurn(noon(2), { kind: "retrieval", items: ["changed", "kept"] }),
    ...contextTurn(noon(2), { kind: "retrieval", failed: true }),
    ...contextTurn(
      noon(2),
      { kind: "generic", failed: true },
      { kind: "generic", failed: true },
      { kind: "generic" },
    ),
    ...contextTurn(noon(2)),
    ...contextTurn(noon(1)),
    ...contextTurn(noon(1)),
  ]);
  await seed.signIn(context, tenant);
  await page.goto(`${environmentPath(tenant)}?tab=context`);

  const none = /^no data$/;
  const charts = [
    {
      id: "stale-context",
      total: /^33(\.3)? %\s*2 of 6 items$/,
      days: [/^25 %$/, /^50 %$/, none, none],
      issue: "stale",
    },
    {
      id: "missing-retrieval",
      total: /^40 %\s*4 of 10 turns$/,
      days: [/^25 %$/, /^25 %$/, /^100 %$/, none],
      issue: "missing-retrieval",
    },
    {
      id: "failed-tools",
      total: /^40 %\s*2 of 5 calls$/,
      days: [/^33(\.3)? %$/, /^50 %$/, none, none],
      issue: "failed-tool",
    },
    {
      id: "failed-retrievals",
      total: /^50 %\s*2 of 4 calls$/,
      days: [/^0 %$/, /^(67|66\.7) %$/, none, none],
      issue: "failed-retrieval",
    },
  ];
  /** The last four rows are the three days with turns and today; every day before has no data. */
  const saysDays = async (chart: Locator, days: RegExp[]) => {
    await expect(chart.getByRole("table")).toBeAttached();
    const values = await dayValues(chart);
    expect(values.length).toBeGreaterThanOrEqual(30);
    expect(values.slice(0, -4).filter((value) => value !== "no data")).toEqual(
      [],
    );
    for (const [index, value] of values.slice(-4).entries()) {
      expect(value, `day ${index} of the last four`).toMatch(days[index]);
    }
  };

  await test.step("the four charts of Context", async () => {
    for (const { id, total, days, issue } of charts) {
      const chart = page.getByTestId(`${id}-chart`);
      await expect(
        chart.getByRole("paragraph").filter({ hasText: " of " }),
      ).toHaveText(total);
      await saysDays(chart, days);
      await expectOpens(
        chart.getByTestId(`${id}-more`),
        `${environmentPath(tenant)}/conversations`,
        { query: { issue }, ranged: true },
      );
    }
    await expect(page.getByTestId("stale-cut-note")).toHaveCount(0);
  });

  await test.step("Stale context by items, the same on Overview", async () => {
    // By turns it would differ: both turns with items hold a stale one.
    await expect(
      page.getByTestId("context-stale-turns").getByTestId("card-drilldown"),
    ).toHaveText(/^2 of \d+ turns$/);
    const chart = page.getByTestId("stale-context-chart");
    const name = await chart
      .getByRole("figure")
      .first()
      .getAttribute("aria-label");
    const values = await dayValues(chart);
    await overviewTab(page, "Overview").click();
    await expect(page.getByTestId("context-tiles")).toHaveCount(0);
    await expect(chart).toContainText(
      /33(\.3)? %\s*of items with a known source state/,
    );
    await expect(chart.getByRole("figure").first()).toHaveAccessibleName(name!);
    expect(await dayValues(chart)).toEqual(values);
    await expect(page.getByTestId("tile-stale")).toContainText(
      "2 of 6 items with a known source state",
    );
  });
});

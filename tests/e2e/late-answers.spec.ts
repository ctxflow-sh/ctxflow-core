import { randomBytes } from "node:crypto";
import type { Page, Request } from "@playwright/test";
import { postTraces } from "./support/harness.ts";
import type { Tenant } from "./support/seed.ts";
import { environmentPath } from "./support/turns.ts";
import { expect, test } from "./fixtures.ts";

/** Groups in one page of the list. */
const PAGE_SIZE = 200;
/** Groups of the last 7 days: one full page and a short second one. */
const RECENT = PAGE_SIZE + 10;
/** Groups received 15 days ago: only the 30-day range has them, after every recent one. */
const OLDER = 20;

const text = (value: string) => ({ stringValue: value });

/** Sends `callsEach` HTTP calls of the app, outside any turn, to each of `count` hosts. */
async function sendCalls(
  baseUrl: string,
  tenant: Tenant,
  prefix: string,
  count: number,
  callsEach: number,
) {
  const at = String(BigInt(Date.now() - 60_000) * 1_000_000n);
  const spans = Array.from({ length: count * callsEach }, (_, i) => ({
    traceId: randomBytes(16).toString("hex"),
    spanId: randomBytes(8).toString("hex"),
    name: "GET",
    kind: 3,
    startTimeUnixNano: at,
    endTimeUnixNano: at,
    attributes: [
      { key: "http.request.method", value: text("GET") },
      {
        key: "server.address",
        value: text(`${prefix}-${i % count}.example.test`),
      },
    ],
  }));
  const response = await postTraces({ baseUrl }, tenant.secret, {
    resourceSpans: [
      {
        resource: {
          attributes: [{ key: "service.name", value: text("shop") }],
        },
        scopeSpans: [{ scope: { name: "late-answers.e2e" }, spans }],
      },
    ],
  });
  expect(response.status).toBe(200);
}

/** One agent turn: the view shows no list before the environment has one. */
async function sendAgentTurn(baseUrl: string, tenant: Tenant) {
  const at = String(BigInt(Date.now() - 60_000) * 1_000_000n);
  const response = await postTraces({ baseUrl }, tenant.secret, {
    resourceSpans: [
      {
        scopeSpans: [
          {
            scope: { name: "late-answers.e2e" },
            spans: [
              {
                traceId: randomBytes(16).toString("hex"),
                spanId: randomBytes(8).toString("hex"),
                name: "invoke_agent helper",
                kind: 1,
                startTimeUnixNano: at,
                endTimeUnixNano: at,
                attributes: [
                  {
                    key: "gen_ai.operation.name",
                    value: text("invoke_agent"),
                  },
                  { key: "gen_ai.agent.name", value: text("helper") },
                ],
              },
            ],
          },
        ],
      },
    ],
  });
  expect(response.status).toBe(200);
}

/** Holds the next request of a later page of groups until `release`, which sends it to the server. */
async function holdNextPage(page: Page) {
  const pattern = /\/data\/app-calls\?.*\boffset=/;
  let release = () => {};
  const released = new Promise<void>((resolve) => (release = resolve));
  let held: (request: Request) => void = () => {};
  const request = new Promise<Request>((resolve) => (held = resolve));
  const done = new Set<Request>();
  page.on("requestfinished", (r) => done.add(r));
  page.on("requestfailed", (r) => done.add(r));
  await page.route(
    pattern,
    async (route) => {
      held(route.request());
      await released;
      await route.continue();
    },
    { times: 1 },
  );
  return {
    request,
    /** Lets the request go on and waits until the browser is done with it and has drawn again. */
    async release() {
      const late = await request;
      release();
      await expect.poll(() => done.has(late)).toBe(true);
      await page.evaluate(
        () =>
          new Promise((resolve) =>
            requestAnimationFrame(() => setTimeout(resolve, 250)),
          ),
      );
    },
  };
}

const hosts = (page: Page) =>
  page
    .getByTestId("app-call-group")
    .evaluateAll((rows) => rows.map((row) => row.getAttribute("data-host")));

test("App calls: a late 'show more' of the range left behind adds nothing to the new one", async ({
  page,
  context,
  seed,
  admin,
  baseURL,
}) => {
  test.setTimeout(120_000);
  const tenant = await seed.emptyTenant("late-answers");
  await sendCalls(baseURL!, tenant, "older", OLDER, 1);
  await admin`update span set received_at = now() - interval '15 days'
    where environment_id = ${tenant.environmentId}`;
  await sendCalls(baseURL!, tenant, "recent", RECENT, 2);
  await sendAgentTurn(baseURL!, tenant);
  await seed.signIn(context, tenant);

  const rows = page.getByTestId("app-call-group");
  const cut = page.getByTestId("app-calls-cut");
  const more = page.getByTestId("app-calls-more");
  const pickRange = async (preset: "7d" | "30d") => {
    await page.getByTestId("range-picker").click();
    await page.getByTestId(`range-${preset}`).click();
  };

  await page.goto(`${environmentPath(tenant)}/app-calls`);
  await pickRange("30d");
  await expect(cut).toContainText(`${PAGE_SIZE} of ${RECENT + OLDER} groups`);

  const late = await holdNextPage(page);
  await more.click();
  await late.request;
  await expect(more).toBeDisabled();

  await pickRange("7d");
  await expect(cut).toContainText(`${PAGE_SIZE} of ${RECENT} groups`);
  await late.release();

  // Only rows of the new range, no error, and nothing left loading.
  await expect(rows).toHaveCount(PAGE_SIZE);
  await expect(cut).toContainText(`${PAGE_SIZE} of ${RECENT} groups`);
  expect((await hosts(page)).filter((h) => h?.startsWith("older-"))).toEqual(
    [],
  );
  await expect(page.getByTestId("app-calls-more-error")).toHaveCount(0);
  await expect(more).toBeEnabled();

  // The next "show more" pages the new range.
  await more.click();
  await expect(rows).toHaveCount(RECENT);
  const all = await hosts(page);
  expect(new Set(all).size).toBe(RECENT);
  expect(all.filter((h) => !h?.startsWith("recent-"))).toEqual([]);
  await expect(more).toHaveCount(0);
  await expect(page.getByTestId("app-calls-more-error")).toHaveCount(0);
});

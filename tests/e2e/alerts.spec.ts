import { randomBytes } from "node:crypto";
import { once } from "node:events";
import { createServer, type Server } from "node:http";
import type { Page } from "@playwright/test";
import { postTraces } from "./support/harness.ts";
import { startBuiltServer, type RunningServer } from "./support/server.ts";
import type { Tenant } from "./support/seed.ts";
import { expect, test } from "./fixtures.ts";
import { E2E_ENV } from "./global-setup.ts";

/** Latency of every turn the spec sends, and the threshold (in seconds, as the dialog takes it) it is over. */
const TURN_MS = 2_000;
const THRESHOLD_SECONDS = "1";

/**
 * A server of its own: it accepts a webhook on loopback, and it allows one alert rule per organization, so a test
 * reaches the limit with the rule it creates. The shared server gets no request from this spec, so its activity jobs
 * do not take these rules or deliveries.
 */
let server: RunningServer;

test.beforeAll(async () => {
  const appUrl = process.env[E2E_ENV.appUrl];
  const authSecret = process.env[E2E_ENV.authSecret];
  if (appUrl === undefined || authSecret === undefined) {
    throw new Error("the e2e stack is not set up");
  }
  server = await startBuiltServer(appUrl, authSecret, {
    CTXFLOW_ALLOW_PRIVATE_WEBHOOKS: "1",
    CTXFLOW_LIMITS_ALERT_RULES_MAX: "1",
    CTXFLOW_VERSION_CHECK: "off",
  });
});

test.afterAll(async () => {
  const child = server?.process;
  if (child?.exitCode !== null || child.signalCode !== null) return;
  // Wait for the exit: open connections would block a later copy of the template database.
  const exited = once(child, "exit", { signal: AbortSignal.timeout(10_000) });
  child.kill("SIGTERM");
  await exited;
});

/** A webhook endpoint on loopback that accepts every request and counts them. */
async function startReceiver(): Promise<{
  url: string;
  received: () => number;
  server: Server;
}> {
  let count = 0;
  const receiver = createServer((request, response) => {
    request.resume();
    request.on("end", () => {
      count++;
      response.writeHead(204).end();
    });
  });
  await new Promise<void>((resolve) =>
    receiver.listen(0, "127.0.0.1", resolve),
  );
  const address = receiver.address();
  if (address === null || typeof address === "string") {
    throw new Error("the receiver has no port");
  }
  return {
    url: `http://127.0.0.1:${address.port}/hook`,
    received: () => count,
    server: receiver,
  };
}

/** Sends `count` agent turns of {@link TURN_MS} that end now. */
async function sendTurns(tenant: Tenant, count: number): Promise<void> {
  const end = BigInt(Date.now()) * 1_000_000n;
  const spans = Array.from({ length: count }, () => ({
    traceId: randomBytes(16).toString("hex"),
    spanId: randomBytes(8).toString("hex"),
    name: "invoke_agent helper",
    kind: 1,
    startTimeUnixNano: String(end - BigInt(TURN_MS) * 1_000_000n),
    endTimeUnixNano: String(end),
    attributes: [
      {
        key: "gen_ai.operation.name",
        value: { stringValue: "invoke_agent" },
      },
    ],
  }));
  const response = await postTraces(server, tenant.secret, {
    resourceSpans: [{ scopeSpans: [{ scope: { name: "alerts.e2e" }, spans }] }],
  });
  expect(response.status).toBe(200);
}

/** The JSON of a call of the public API with the session of `page`; fails on any status but 2xx. */
async function api<T>(page: Page, path: string, data?: unknown): Promise<T> {
  const response = await page.request.fetch(`${server.baseUrl}/api/v1${path}`, {
    method: data === undefined ? "GET" : "POST",
    headers: { origin: server.baseUrl },
    ...(data === undefined ? {} : { data }),
  });
  expect(response.ok(), `${path} -> ${response.status()}`).toBe(true);
  return (await response.json()) as T;
}

/** Runs a background job of the test build to its end. */
async function runJob(kind: string): Promise<void> {
  const response = await fetch(`${server.baseUrl}/api/_test/runs/${kind}`, {
    method: "POST",
    headers: { origin: server.baseUrl, "content-type": "application/json" },
    body: "{}",
  });
  expect(response.status, kind).toBe(200);
}

const alertsUrl = (tenant: Tenant, tab: string): string =>
  `${server.baseUrl}/projects/${tenant.projectId}/alerts/${tab}?environment=${tenant.environmentId}`;

test("a webhook rule is created, fires, reaches the bell and the history, and is silenced", async ({
  page,
  context,
  seed,
  admin,
}) => {
  // Readings leave out the current minute: the test waits for the minute of the spans to end.
  test.setTimeout(180_000);
  const tenant = await seed.emptyTenant("e2e-alerts");
  await seed.signIn(context, tenant);
  const receiver = await startReceiver();
  try {
    // B8: the webhook is created in the UI and its signing secret is shown once.
    await page.goto(alertsUrl(tenant, "channels"));
    await page.getByTestId("alert-channel-new").click();
    await page.getByTestId("alert-channel-type-webhook").click();
    await page.getByTestId("alert-channel-name").fill("e2e hook");
    await page.getByTestId("alert-channel-url").fill(receiver.url);
    await page.getByTestId("alert-channel-submit").click();
    const secret = page.getByTestId("alert-channel-secret");
    await expect(
      page.getByTestId("alert-channel-secret-value"),
    ).not.toBeEmpty();
    await page.getByTestId("alert-channel-secret-done").click();
    await expect(secret).toHaveCount(0);

    const channels = await api<{ id: string }[]>(
      page,
      `/projects/${tenant.projectId}/alert-channels`,
    );
    const channelId = channels[0]?.id ?? "";
    await expect(
      page.getByTestId(`alert-channel-row-${channelId}`),
    ).toBeVisible();
    await page.reload();
    await expect(
      page.getByTestId(`alert-channel-row-${channelId}`),
    ).toBeVisible();
    await expect(secret).toHaveCount(0);

    // B5: the rule is created in the dialog, with the verdict and the chart of the preview.
    await page.getByTestId("alerts-tab-rules").click();
    await page.getByTestId("alert-rule-new").click();
    await expect(page.getByTestId("alert-rule-dialog")).toBeVisible();
    await page.getByTestId("alert-rule-name-input").fill("e2e slow turns");
    await page.getByTestId("alert-rule-metric").click();
    await page.getByTestId("alert-rule-metric-turns.latency").click();
    await page.getByTestId("alert-rule-threshold").fill(THRESHOLD_SECONDS);
    await page.getByTestId("alert-rule-min-samples").fill("1");
    await page.getByTestId(`alert-rule-channel-${channelId}`).click();
    // B5: no span yet, so the preview answers with no value: "unknown", neither pending nor error.
    const verdict = page.getByTestId("alert-rule-preview-verdict");
    await expect(verdict).toHaveAttribute("data-would-fire", "unknown");
    await expect(verdict).toBeVisible();
    await expect(verdict).not.toHaveAttribute("aria-busy", "true");
    await expect(page.getByTestId("alert-rule-preview-chart")).toBeVisible();
    await page.getByTestId("alert-rule-submit").click();
    await expect(page.getByTestId("alert-rule-dialog")).toHaveCount(0);

    const rules = await api<
      {
        id: string;
        metric: string;
        threshold: number;
        windowSeconds: number;
        comparator: string;
        stat: string;
        channelIds: string[];
      }[]
    >(page, `/projects/${tenant.projectId}/alert-rules`);
    const rule = rules[0];
    if (rule === undefined) throw new Error("the rule was not created");
    // B5: the threshold is typed in seconds for a metric in milliseconds.
    expect(rule).toMatchObject({
      metric: "turns.latency",
      threshold: 1000,
      channelIds: [channelId],
    });
    const row = page.getByTestId(`alert-rule-row-${rule.id}`);
    await expect(row).toBeVisible();

    await sendTurns(tenant, 3);
    await expect
      .poll(
        async () => {
          const preview = await api<{ wouldFire: boolean }>(
            page,
            `/projects/${tenant.projectId}/alert-rules/preview`,
            {
              environmentId: tenant.environmentId,
              metric: rule.metric,
              stat: rule.stat,
              comparator: rule.comparator,
              threshold: rule.threshold,
              windowSeconds: rule.windowSeconds,
              minSamples: 1,
            },
          );
          return preview.wouldFire;
        },
        { timeout: 90_000, intervals: [2_000] },
      )
      .toBe(true);

    // The evaluation run (a rule is evaluated only when due), then the run that sends its messages.
    // Forces time, not the evaluation: the rule is due now.
    await admin`update alert_rule set next_eval_at = now() where id = ${rule.id}`;
    await runJob("alerts.evaluate");
    await runJob("alerts.deliver");
    const episodesPath = `/projects/${tenant.projectId}/alert-episodes?environmentId=${tenant.environmentId}`;
    let episodeId = "";
    await expect
      .poll(
        async () => {
          const episodes = await api<{
            items: { id: string; deliveries: { status: string }[] }[];
          }>(page, episodesPath);
          episodeId = episodes.items[0]?.id ?? "";
          return episodes.items[0]?.deliveries.map((d) => d.status);
        },
        { timeout: 30_000 },
      )
      .toEqual(["sent"]);
    expect(receiver.received()).toBeGreaterThan(0);

    // B9, A3: the bell shows the alert, and its action opens the sheet of the rule.
    await page.reload();
    await page.getByTestId("notification-bell").click();
    await page
      .getByTestId("notification-panel")
      .getByTestId("notification-item-alert.fired")
      .getByTestId("notification-action")
      .click();
    await expect(page).toHaveURL(
      (url) =>
        url.pathname.startsWith(`/projects/${tenant.projectId}/alerts`) &&
        url.searchParams.get("rule") === rule.id &&
        url.searchParams.get("environment") === tenant.environmentId,
    );
    await expect(page.getByTestId("alert-rule-sheet")).toBeVisible();

    // B7: the history has the open episode with the delivery of the webhook.
    await page.goto(alertsUrl(tenant, "history"));
    const episode = page.getByTestId(`alert-episode-row-${episodeId}`);
    await expect(episode.getByTestId("alert-episode-state")).toHaveAttribute(
      "data-state",
      "open",
    );
    await expect(
      episode.getByTestId(`alert-episode-delivery-${channelId}`),
    ).toHaveAttribute("data-status", "sent");

    // B3: silence from the row of the rule.
    await page.getByTestId("alerts-tab-rules").click();
    await expect(row.getByTestId("alert-rule-state")).toHaveAttribute(
      "data-state",
      "firing",
    );
    await row.getByTestId("alert-rule-silence").click();
    await page.getByTestId("alert-rule-silence-1h").click();
    await expect(row.getByTestId("alert-rule-state")).toHaveAttribute(
      "data-state",
      "silenced",
    );
    await expect(page.getByTestId("alert-rule-notice")).toBeVisible();
  } finally {
    receiver.server.closeAllConnections();
    receiver.server.close();
  }
});

test("at the rule limit the page shows the gate and New rule is disabled", async ({
  page,
  context,
  seed,
}) => {
  const tenant = await seed.emptyTenant("e2e-alerts-limit");
  await seed.signIn(context, tenant);
  await page.goto(alertsUrl(tenant, "rules"));
  const create = page.getByTestId("alert-rule-new");
  await expect(create).toBeVisible();
  await expect(create).not.toHaveAttribute("aria-disabled", "true");
  await expect(page.getByTestId("feature-gate-limit_reached")).toHaveCount(0);

  const rule = await api<{ id: string }>(
    page,
    `/projects/${tenant.projectId}/alert-rules`,
    {
      name: "e2e only rule",
      severity: "warning",
      environmentId: tenant.environmentId,
      metric: "turns.latency",
      stat: "p95",
      comparator: ">",
      threshold: 1000,
      windowSeconds: 900,
    },
  );

  // B4: the counter, the gate above the list and the disabled button.
  await page.reload();
  await expect(page.getByTestId(`alert-rule-row-${rule.id}`)).toBeVisible();
  await expect(page.getByTestId("alert-rules-count")).toBeVisible();
  await expect(page.getByTestId("feature-gate-limit_reached")).toBeVisible();
  await expect(create).toHaveAttribute("aria-disabled", "true");
});

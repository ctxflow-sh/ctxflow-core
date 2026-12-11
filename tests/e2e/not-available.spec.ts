import type { Page } from "@playwright/test";
import { z } from "zod";
import { DOCS } from "../../shared/docs.ts";
import { LINEAGE_REASON_TEXT } from "../../shared/lineage.ts";
import type { Tenant } from "../integration/seed.ts";
import { expect, test } from "./fixtures.ts";

const VIEWS = ["conversations", "tools", "documents", "usage"] as const;

/** Path of a view of the environment of `tenant`. */
function viewPath(tenant: Tenant, segment: string): string {
  return `/projects/${tenant.projectId}/environments/${tenant.environmentId}/${segment}`;
}

/**
 * The coding-agent prompt block on screen: it names the guide and the header variable, holds no
 * secret and no key prefix, and the copy button puts exactly the shown text on the clipboard.
 */
async function expectAgentPrompt(page: Page, secrets: string[]): Promise<void> {
  const prompt = page.getByTestId("agent-prompt");
  await expect(prompt).toContainText(DOCS.quickstart);
  await expect(prompt).toContainText("OTEL_EXPORTER_OTLP_TRACES_HEADERS");
  const text = await prompt.innerText();
  for (const secret of ["ctx_", ...secrets]) expect(text).not.toContain(secret);
  await page.getByTestId("agent-prompt-copy").click();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(text);
}

/** A trace of one agent span and nothing else: the environment gets S1 (turns) and no other signal. */
const AGENT_ONLY_TRACE = {
  resourceSpans: [
    {
      resource: {
        attributes: [
          { key: "service.name", value: { stringValue: "partial-agent" } },
        ],
      },
      scopeSpans: [
        {
          scope: { name: "openinference.instrumentation.langchain" },
          spans: [
            {
              traceId: "a1000000000000000000000000000001",
              spanId: "a100000000000001",
              parentSpanId: "",
              name: "agent",
              kind: 1,
              startTimeUnixNano: "1767261600000000000",
              endTimeUnixNano: "1767261610000000000",
              attributes: [
                {
                  key: "openinference.span.kind",
                  value: { stringValue: "AGENT" },
                },
              ],
              status: { code: 0 },
            },
          ],
        },
      ],
    },
  ],
};

/** What a figure of the API says unlocks it (`unlockedBy`), read from the route, never written in the test. */
async function figureUnlockedBy<T>(
  page: Page,
  url: string,
  schema: z.ZodType<T>,
  pick: (body: T) => string | null,
): Promise<string> {
  const res = await page.request.get(url);
  expect(res.status()).toBe(200);
  const text = pick(schema.parse(await res.json()));
  if (text === null || text === "") {
    throw new Error(`${url} gives no unlockedBy`);
  }
  return text;
}

const figure = z.object({ unlockedBy: z.string().nullable() });
const capabilitiesBody = z.object({
  signals: z.array(
    z.object({ signal: z.string(), unlockedBy: z.string().nullable() }),
  ),
});

/** Integration that unlocks each signal of the environment, as the API says it (never written in the test). */
async function unlockedByApi(
  page: Page,
  tenant: Tenant,
): Promise<(signal: string) => string> {
  const res = await page.request.get(
    `/api/environments/${tenant.environmentId}/capabilities`,
  );
  expect(res.status()).toBe(200);
  const body = capabilitiesBody.parse(await res.json());
  const byId = new Map(body.signals.map((s) => [s.signal, s.unlockedBy]));
  return (signal) => {
    const text = byId.get(signal);
    if (text === undefined || text === null || text === "") {
      throw new Error(`the API gives no unlockedBy for ${signal}`);
    }
    return text;
  };
}

/** The UI names a signal in words; the API text may still lead with its code (`S9 Index writes: ...`). */
const withoutSignalCodes = (text: string): string =>
  text.replace(/\bS\d+ (?=[A-Z])/g, "");

const CODE = {
  stale: "stale_context",
  "missing-retrieval": "no_retrieval",
  "failed-tool": "tool_failed",
} as const;

test("views say what is not available and which integration unlocks it, never a fake zero", async ({
  page,
  context,
  seed,
  admin,
  baseURL,
}) => {
  test.setTimeout(300_000);

  await test.step("an environment without a live key shows the empty-project instructions", async () => {
    const base = await seed.emptyTenant("e2e-states");
    const empty = await seed.emptyEnvironment(base, "dev");
    await admin`update api_key set revoked_at = now() where environment_id = ${empty.environmentId}`;
    await seed.signIn(context, base);
    for (const view of VIEWS) {
      await page.goto(viewPath(empty, view));
      await expect(page.getByTestId("empty-project")).toBeVisible();
      await expect(page.getByTestId("empty-create-key")).toBeVisible();
      await expect(page.getByTestId("stat-tile")).toHaveCount(0);
      await expect(page.getByTestId("conversation-row")).toHaveCount(0);
    }
  });

  await test.step("an environment with a key and no spans waits for the first ones", async () => {
    const base = await seed.emptyTenant("e2e-waiting");
    const [{ prefix: keyPrefix }] = await admin<{ prefix: string }[]>`
      select prefix from api_key where environment_id = ${base.environmentId}`;
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    await seed.signIn(context, base);
    for (const view of VIEWS) {
      await page.goto(viewPath(base, view));
      await expect(page.getByTestId("waiting-for-data")).toBeVisible();
      await expect(page.getByTestId("waiting-S1")).toContainText("waiting");
      // The how-to and the "check again" action sit behind the (i).
      await page.getByTestId("waiting-info").click();
      await expect(page.getByTestId("waiting-check")).toBeVisible();
      await expectAgentPrompt(page, [base.secret, keyPrefix]);
      await page.keyboard.press("Escape");
      await expect(page.getByTestId("card-m3")).toHaveCount(0);
    }
    // The same block in the dialog of a new key; the shown secret is not in the prompt.
    await page.goto(viewPath(base, "keys"));
    await page.getByTestId("key-create").click();
    await page.getByTestId("key-create-name").fill("agent-prompt");
    await page.getByTestId("key-create-submit").click();
    const secret = await page.getByTestId("key-secret-prod").innerText();
    expect(secret).toMatch(/^ctx_/);
    await expectAgentPrompt(page, [secret]);
  });

  await test.step("an environment with turns only (S1) marks every other part as not available", async () => {
    const tenant = await seed.emptyTenant("e2e-s1-only");
    const res = await fetch(`${baseURL}/v1/traces`, {
      method: "POST",
      headers: {
        "content-type": "application/json",
        authorization: `Bearer ${tenant.secret}`,
      },
      body: JSON.stringify(AGENT_ONLY_TRACE),
    });
    expect(res.status).toBe(200);
    await seed.signIn(context, tenant);
    await page.goto("/");
    const unlockedBy = await unlockedByApi(page, tenant);
    const [turn] = await admin<{ id: string }[]>`
      select distinct trace_id || '-' || span_id as id from span
      where environment_id = ${tenant.environmentId} and turn_kind = 'agent'`;
    expect(turn).toBeDefined();

    // Conversations: S2 is missing, so the list says so instead of "No conversations yet".
    await page.goto(viewPath(tenant, "conversations"));
    const conversations = page.getByTestId("unavailable-conversations");
    await expect(conversations).toBeVisible();
    // What unlocks it, with its signal, is behind the (i).
    await page.getByTestId("unavailable-conversations-info").click();
    await expect(page.getByTestId("unlock-S2")).toContainText(unlockedBy("S2"));
    await expect(page.getByTestId("conversations-none")).toHaveCount(0);
    await expect(page.getByTestId("conversation-row")).toHaveCount(0);

    // Actions: S3 is missing, so no totals and no empty list.
    await page.goto(viewPath(tenant, "tools"));
    const actions = page.getByTestId("unavailable-actions");
    await expect(actions).toBeVisible();
    await expect(actions.getByTestId("unlock-S3")).toContainText(
      unlockedBy("S3"),
    );
    await expect(page.getByTestId("actions-summary")).toHaveCount(0);
    await expect(page.getByTestId("actions-empty")).toHaveCount(0);

    // Catalog: S4 is missing, so no "No retrievals" fact.
    await page.goto(viewPath(tenant, "documents"));
    const catalog = page.getByTestId("unavailable-catalog");
    await expect(catalog).toBeVisible();
    await expect(catalog.getByTestId("unlock-S4")).toContainText(
      unlockedBy("S4"),
    );
    await expect(page.getByTestId("catalog-empty")).toHaveCount(0);
    await expect(page.getByTestId("catalog-table")).toHaveCount(0);

    // Usage: every figure is unavailable with the reason of the server, no value and no link.
    await page.goto(viewPath(tenant, "usage"));
    for (const id of ["stale", "delivered", "m3", "m4", "m5"]) {
      const card = page.getByTestId(`card-${id}`);
      await expect(card).toHaveAttribute("data-status", "unavailable");
      await expect(card.getByTestId(`card-${id}-unavailable`)).toBeVisible();
      // The reason of the server (with the signal it needs) is behind the (i).
      await card.getByTestId(`card-${id}-info`).click();
      await expect(page.getByTestId("unavailable-reason").last()).toContainText(
        "Needs",
      );
      await page.keyboard.press("Escape");
      await expect(card.getByTestId("card-value")).toHaveCount(0);
      await expect(card.getByTestId("card-drilldown")).toHaveCount(0);
      await expect(card).not.toContainText(/\b0 ?%/);
    }
    // Failed retrieval needs only S1: it is measured (a row, no count of failures). The other kinds
    // fold into one line per missing signal, each "n/a" with what unlocks it.
    await expect(
      page.getByTestId("issue-row-failed-retrieval"),
    ).toHaveAttribute("data-status", "available");
    for (const [signal, codes] of [
      ["S3", ["missing-retrieval", "failed-tool"]],
      ["S4", ["stale"]],
    ] as const) {
      const group = page.getByTestId(`group-usage-omissions-${signal}`);
      await group.locator("summary").click();
      for (const code of codes) {
        await expect(
          group.locator(`[data-code="${CODE[code]}"]`),
        ).toContainText("n/a");
        await expect(page.getByTestId(`issue-row-${code}`)).toHaveCount(0);
      }
      await expect(group).toContainText(unlockedBy(signal));
    }

    // Turn: tools and retrieval each name their integration; no chunk, no user.
    await page.goto(viewPath(tenant, `turns/${turn?.id}`));
    for (const [testid, signal] of [
      ["unavailable-tools", "S3"],
      ["unavailable-retrieval", "S4"],
    ] as const) {
      const line = page.getByTestId(testid);
      await expect(line).toBeVisible();
      await line.getByTestId(`${testid}-info`).click();
      await expect(page.getByTestId(`unlock-${signal}`)).toContainText(
        unlockedBy(signal),
      );
      await page.keyboard.press("Escape");
    }
    await expect(page.getByTestId("chunk-row")).toHaveCount(0);
    await expect(page.getByTestId("conversation-user-missing")).toBeVisible();
    // No summary line: it would read "no retrieval" about a part nobody measures.
    await expect(page.getByTestId("turn-summary")).toHaveCount(0);
  });

  await test.step("an environment that lost item metadata keeps what it has and names the rest", async () => {
    const tenant = await seed.ingestedTenant("ctxobs");
    // S5, S9 and S10 are lost: the items keep no declared keys and no span is a step.
    await admin`update span_document set declared = null
      where environment_id = ${tenant.environmentId}`;
    await admin`update span set step_kind = null
      where environment_id = ${tenant.environmentId} and step_kind is not null`;
    await seed.signIn(context, tenant);
    await page.goto("/");
    const unlockedBy = await unlockedByApi(page, tenant);
    const [turn] = await admin<{ id: string }[]>`
      select a.trace_id || '-' || a.span_id as id from span a
      where a.environment_id = ${tenant.environmentId} and a.turn_kind = 'agent'
        and exists (select 1 from span_document d join span s on s.id = d.span_id
          where s.environment_id = a.environment_id and s.trace_id = a.trace_id)
      order by a.trace_id, a.span_id limit 1`;

    await page.goto(viewPath(tenant, "usage"));
    // Usage: M3 and the delivered chunks are still figures; C6 (needs S10) folds into one collapsed
    // line per missing signal, never a card with a 0 %: opened, each item is "n/a" with what unlocks it.
    await expect(page.getByTestId("card-m3")).toHaveAttribute(
      "data-status",
      "available",
    );
    await expect(
      page.getByTestId("card-m3").getByTestId("card-value"),
    ).toBeVisible();
    await expect(page.getByTestId("card-m3")).toContainText(
      /\d+ of \d+ retrieval calls/,
    );
    await expect(page.getByTestId("card-delivered")).toHaveAttribute(
      "data-status",
      "available",
    );
    await expect(page.getByTestId("card-stale")).toHaveCount(0);
    const s10 = page.getByTestId("group-usage-metrics-S10");
    await s10.locator("summary").click();
    await expect(s10.locator('[data-code="C6"]')).toContainText("n/a");
    await expect(s10).toContainText(unlockedBy("S10"));
    await expect(s10).not.toContainText(/\b0 ?%/);
    const staleGroup = page.getByTestId("group-usage-omissions-S10");
    await staleGroup.locator("summary").click();
    await expect(
      staleGroup.locator('[data-code="stale_context"]'),
    ).toContainText("n/a");
    await expect(page.getByTestId("issue-row-stale")).toHaveCount(0);

    // Catalog: documents stay, the document names are flagged.
    await page.goto(viewPath(tenant, "documents"));
    await expect(page.getByTestId("catalog-table")).toBeVisible();
    await expect(
      page.getByTestId("unavailable-catalog-metadata").getByTestId("unlock-S5"),
    ).toContainText(unlockedBy("S5"));

    // Turn: the chunks stay, and the page names S5.
    await page.goto(viewPath(tenant, `turns/${turn?.id}`));
    await expect(page.getByTestId("chunk-row").first()).toBeVisible();
    // Lineage: every chunk is unknown (the items declare no source id), with the key and S9 as what unlocks it.
    const rows = await page.getByTestId("chunk-row").all();
    for (const row of rows) {
      await expect(row).toHaveAttribute("data-state", "unknown");
      await expect(row.getByTestId("chunk-flag")).toHaveAttribute(
        "data-tone",
        "neutral",
      );
      await row.getByTestId("chunk-toggle").click();
      await expect(row.getByTestId("chunk-reason")).toHaveAttribute(
        "data-reason",
        "no_source_id",
      );
      await expect(row.getByTestId("chunk-reason")).toContainText(
        LINEAGE_REASON_TEXT.no_source_id,
      );
      await expect(row.getByTestId("chunk-unlocked-by")).toContainText(
        "ctxflow.source_id",
      );
      await expect(row.getByTestId("chunk-index-unlocked-by")).toContainText(
        unlockedBy("S9"),
      );
      await expect(row.getByTestId("chunk-detail")).not.toContainText(/\b0 ?%/);
    }
    // Metadata is a plain line that names what unlocks it.
    for (const [testid, signal] of [["unavailable-metadata", "S5"]] as const) {
      await page.getByTestId(`${testid}-info`).click();
      await expect(page.getByTestId(`unlock-${signal}`)).toContainText(
        unlockedBy(signal),
      );
      await page.keyboard.press("Escape");
    }
  });
});

test("Signals and Never retrieved show n/a with what unlocks them, never a 0", async ({
  page,
  context,
  seed,
  baseURL,
}) => {
  const tenant = await seed.emptyTenant("e2e-data-views");
  const res = await fetch(`${baseURL}/v1/traces`, {
    method: "POST",
    headers: {
      "content-type": "application/json",
      authorization: `Bearer ${tenant.secret}`,
    },
    body: JSON.stringify(AGENT_ONLY_TRACE),
  });
  expect(res.status).toBe(200);
  await seed.signIn(context, tenant);
  await page.goto("/");
  const unlockedBy = await unlockedByApi(page, tenant);
  const api = `/api/environments/${tenant.environmentId}`;

  // Never retrieved (tab of Catalog): n/a, and the popover says what unlocks it.
  const neverUnlock = await figureUnlockedBy(
    page,
    `${api}/data/never-retrieved`,
    z.object({ result: figure }),
    (body) => body.result.unlockedBy,
  );
  await page.goto(`${viewPath(tenant, "documents")}?tab=never-retrieved`);
  const never = page.getByTestId("figure-never");
  await expect(never).toHaveAttribute("data-status", "unavailable");
  await expect(never.getByTestId("figure-na")).toBeVisible();
  await expect(never.getByTestId("never-ratio")).toHaveCount(0);
  await expect(page.getByTestId("never-documents")).toHaveCount(0);
  await expect(page.getByTestId("never-empty")).toHaveCount(0);
  await expect(never).not.toContainText(/\b0 ?%/);
  await never.getByTestId("info").click();
  await expect(page.getByTestId("figure-unlocked-by")).toContainText(
    withoutSignalCodes(neverUnlock),
  );
  await page.keyboard.press("Escape");

  // Data received: S1 active, the others never seen, S7, S8 and S11 not collected by this version.
  await page.goto(viewPath(tenant, "data-received"));
  await expect(page.getByTestId("received-row-S1")).toHaveAttribute(
    "data-state",
    "active",
  );
  for (const id of ["S2", "S3", "S4", "S5", "S6", "S9", "S10"]) {
    const row = page.getByTestId(`received-row-${id}`);
    await expect(row).toHaveAttribute("data-state", "never_seen");
    await row.getByTestId(`received-info-${id}`).click();
    await expect(page.getByTestId("received-coverage")).toHaveCount(0);
    await expect(page.getByTestId("figure-unlocked-by")).toContainText(
      unlockedBy(id),
    );
    await page.keyboard.press("Escape");
    await expect(page.getByTestId("figure-unlocked-by")).toHaveCount(0);
  }
  // S7, S8 and S11 are one line under the groups, with each reason behind its (i).
  await page.getByTestId("not-collected-info").click();
  for (const id of ["S7", "S8", "S11"]) {
    await expect(
      page.locator(`[data-testid="signal-not-collected"][data-signal="${id}"]`),
    ).toContainText(unlockedBy(id));
  }
  await page.keyboard.press("Escape");
  await expect(page.getByTestId("signal-not-collected")).toHaveCount(0);
  await expect(page.getByTestId("signals-view")).not.toContainText(/\b0 ?%/);
});

test("Index and Sources show n/a with what unlocks them, never a 0", async ({
  page,
  context,
  seed,
  baseURL,
}) => {
  const tenant = await seed.emptyTenant("e2e-index-sources");
  const res = await fetch(`${baseURL}/v1/traces`, {
    method: "POST",
    headers: {
      "content-type": "application/json",
      authorization: `Bearer ${tenant.secret}`,
    },
    body: JSON.stringify(AGENT_ONLY_TRACE),
  });
  expect(res.status).toBe(200);
  await seed.signIn(context, tenant);
  await page.goto("/");
  const api = `/api/environments/${tenant.environmentId}`;

  const indexUnlock = await figureUnlockedBy(
    page,
    `${api}/data/index-health`,
    z.object({ coverage: z.object({ total: figure }) }),
    (body) => body.coverage.total.unlockedBy,
  );
  await page.goto(viewPath(tenant, "index-health"));
  const coverage = page.getByTestId("figure-coverage");
  await expect(coverage).toHaveAttribute("data-status", "unavailable");
  await expect(coverage.getByTestId("figure-na")).toBeVisible();
  await expect(page.getByTestId("coverage-total-ratio")).toHaveCount(0);
  await expect(page.getByTestId("daily-bar")).toHaveCount(0);
  await expect(page.getByTestId("lag-median")).toHaveCount(0);
  await expect(page.getByTestId("index-health")).not.toContainText(/\b0 ?%/);
  await coverage.getByTestId("info").click();
  await expect(page.getByTestId("figure-unlocked-by")).toContainText(
    withoutSignalCodes(indexUnlock),
  );
  await page.keyboard.press("Escape");

  const sourcesUnlock = await figureUnlockedBy(
    page,
    `${api}/data/sources`,
    z.object({ totals: z.object({ observed: figure }) }),
    (body) => body.totals.observed.unlockedBy,
  );
  await page.goto(viewPath(tenant, "sources"));
  const sourcesNa = page.getByTestId("sources-na");
  await expect(sourcesNa).toBeVisible();
  await expect(page.getByTestId("source-row")).toHaveCount(0);
  await expect(page.getByTestId("sources-empty")).toHaveCount(0);
  await expect(page.getByTestId("total-value")).toHaveCount(0);
  await sourcesNa.getByTestId("info").click();
  await expect(page.getByTestId("figure-unlocked-by")).toContainText(
    withoutSignalCodes(sourcesUnlock),
  );
});

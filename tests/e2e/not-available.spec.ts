import type { Page } from "@playwright/test";
import { z } from "zod";
import { DOCS } from "../../shared/docs.ts";
import { LINEAGE_REASON_TEXT } from "./lineage-reason-text.ts";
import {
  postTraces,
  shiftFixtureToNow,
  spanNanos,
  WINDOW,
} from "./support/harness.ts";
import type { Tenant } from "./support/seed.ts";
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

/** A trace of one agent span and nothing else: the environment gets agent turns and no other signal. */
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
              startTimeUnixNano: spanNanos(0),
              endTimeUnixNano: spanNanos(10_000),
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
    `/api/v1/environments/${tenant.environmentId}/capabilities`,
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
      await expect(page.getByTestId("waiting-agent-turns")).toContainText(
        "waiting",
      );
      // The how-to and the "check again" action sit behind the (i).
      await page.getByTestId("waiting-info").click();
      await expect(page.getByTestId("waiting-check")).toBeVisible();
      await expectAgentPrompt(page, [base.secret, keyPrefix]);
      await page.keyboard.press("Escape");
      await expect(page.getByTestId("card-retrievals-with-ids")).toHaveCount(0);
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

  await test.step("an environment with agent turns only marks every other part as not available", async () => {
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

    // Conversations: identity is missing, so the list says so instead of "No conversations yet".
    await page.goto(viewPath(tenant, "conversations"));
    const conversations = page.getByTestId("unavailable-conversations");
    await expect(conversations).toBeVisible();
    // What unlocks it, with its signal, is behind the (i).
    await page.getByTestId("unavailable-conversations-info").click();
    await expect(page.getByTestId("unlock-identity")).toContainText(
      unlockedBy("identity"),
    );
    await expect(page.getByTestId("conversations-none")).toHaveCount(0);
    await expect(page.getByTestId("conversation-row")).toHaveCount(0);

    // Actions: tools are missing, so no totals and no empty list.
    await page.goto(viewPath(tenant, "tools"));
    const actions = page.getByTestId("unavailable-actions");
    await expect(actions).toBeVisible();
    await expect(actions.getByTestId("unlock-tools")).toContainText(
      unlockedBy("tools"),
    );
    await expect(page.getByTestId("actions-summary")).toHaveCount(0);
    await expect(page.getByTestId("actions-empty")).toHaveCount(0);

    // Catalog: retrieval ids is missing, so no "No retrievals" fact.
    await page.goto(viewPath(tenant, "documents"));
    const catalog = page.getByTestId("unavailable-catalog");
    await expect(catalog).toBeVisible();
    await expect(catalog.getByTestId("unlock-retrieval-ids")).toContainText(
      unlockedBy("retrieval-ids"),
    );
    await expect(page.getByTestId("catalog-empty")).toHaveCount(0);
    await expect(page.getByTestId("catalog-table")).toHaveCount(0);

    // Usage: every figure is unavailable with the reason of the server, no value and no link.
    await page.goto(viewPath(tenant, "usage"));
    for (const id of [
      "stale",
      "delivered",
      "retrievals-with-ids",
      "tool-calls-linked",
      "turns-rebuilt",
    ]) {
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
    // Failed retrieval needs only agent turns: it is measured (a row, no count of failures). The other kinds
    // fold into one line per missing signal, each "n/a" with what unlocks it.
    await expect(
      page.getByTestId("issue-row-failed-retrieval"),
    ).toHaveAttribute("data-status", "available");
    for (const [signal, codes] of [
      ["tools", ["missing-retrieval", "failed-tool"]],
      ["retrieval-ids", ["stale"]],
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
      ["unavailable-tools", "tools"],
      ["unavailable-retrieval", "retrieval-ids"],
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
    const tenant = await seed.ingestedTenant("ctxobs", {
      transform: shiftFixtureToNow,
    });
    // item metadata, index writes and source reads are lost: the items keep no declared keys and no span is a step.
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
    // Usage: retrievals with ids and the delivered chunks are still figures; stale context (needs source reads) folds into one collapsed
    // line per missing signal, never a card with a 0 %: opened, each item is "n/a" with what unlocks it.
    await expect(page.getByTestId("card-retrievals-with-ids")).toHaveAttribute(
      "data-status",
      "available",
    );
    await expect(
      page.getByTestId("card-retrievals-with-ids").getByTestId("card-value"),
    ).toBeVisible();
    await expect(page.getByTestId("card-retrievals-with-ids")).toContainText(
      /\d+ of \d+ retrieval calls/,
    );
    await expect(page.getByTestId("card-delivered")).toHaveAttribute(
      "data-status",
      "available",
    );
    await expect(page.getByTestId("card-stale")).toHaveCount(0);
    const sourceReadsGroup = page.getByTestId(
      "group-usage-metrics-source-reads",
    );
    await sourceReadsGroup.locator("summary").click();
    await expect(
      sourceReadsGroup.locator('[data-code="stale-context"]'),
    ).toContainText("n/a");
    await expect(sourceReadsGroup).toContainText(unlockedBy("source-reads"));
    await expect(sourceReadsGroup).not.toContainText(/\b0 ?%/);
    const staleGroup = page.getByTestId("group-usage-omissions-source-reads");
    await staleGroup.locator("summary").click();
    await expect(
      staleGroup.locator('[data-code="stale_context"]'),
    ).toContainText("n/a");
    await expect(page.getByTestId("issue-row-stale")).toHaveCount(0);

    // Catalog: documents stay, the document names are flagged.
    await page.goto(viewPath(tenant, "documents"));
    await expect(page.getByTestId("catalog-table")).toBeVisible();
    await expect(
      page
        .getByTestId("unavailable-catalog-metadata")
        .getByTestId("unlock-item-metadata"),
    ).toContainText(unlockedBy("item-metadata"));

    // Turn: the chunks stay, and the page names item metadata.
    await page.goto(viewPath(tenant, `turns/${turn?.id}`));
    await expect(page.getByTestId("chunk-row").first()).toBeVisible();
    // Lineage: every chunk is unknown (the items declare no source id), with the key and index writes as what unlocks it.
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
        unlockedBy("index-writes"),
      );
      await expect(row.getByTestId("chunk-detail")).not.toContainText(/\b0 ?%/);
    }
    // Metadata is a plain line that names what unlocks it.
    for (const [testid, signal] of [
      ["unavailable-metadata", "item-metadata"],
    ] as const) {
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
  const api = `/api/v1/environments/${tenant.environmentId}`;

  // Never retrieved (tab of Catalog): n/a, and the popover says what unlocks it.
  const neverUnlock = await figureUnlockedBy(
    page,
    `${api}/data/never-retrieved?${WINDOW}`,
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
    neverUnlock,
  );
  await page.keyboard.press("Escape");

  // Data received: agent turns active, the others never seen, usage, ingestion and target system not collected by this version.
  await page.goto(viewPath(tenant, "data-received"));
  await expect(page.getByTestId("received-row-agent-turns")).toHaveAttribute(
    "data-state",
    "active",
  );
  for (const id of [
    "identity",
    "tools",
    "retrieval-ids",
    "item-metadata",
    "item-hash",
    "index-writes",
    "source-reads",
  ]) {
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
  // usage, ingestion and target system are one line under the groups, with each reason behind its (i).
  await page.getByTestId("not-collected-info").click();
  for (const id of ["usage", "ingestion", "target-system"]) {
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
  const api = `/api/v1/environments/${tenant.environmentId}`;

  const indexUnlock = await figureUnlockedBy(
    page,
    `${api}/data/index-health?${WINDOW}`,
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
  await expect(page.getByTestId("lag-read-median")).toHaveCount(0);
  await expect(page.getByTestId("index-health")).not.toContainText(/\b0 ?%/);

  // ID stability: not available, with its reason and no share.
  const stability = page.getByTestId("figure-stability");
  await expect(stability).toHaveAttribute("data-status", "unavailable");
  await expect(stability.getByTestId("unavailable-reason")).not.toBeEmpty();
  await expect(page.getByTestId("stability-row")).toHaveCount(0);
  // Nothing written or read: one card for the whole lag, with one reason and no number.
  const lag = page.getByTestId("figure-lag");
  await expect(lag).toHaveAttribute("data-status", "unavailable");
  await expect(lag.getByTestId("unavailable-reason")).not.toBeEmpty();
  await expect(page.getByTestId("lag-from-change")).toHaveCount(0);
  await expect(page.getByTestId("lag-from-read")).toHaveCount(0);
  await coverage.getByTestId("info").click();
  await expect(page.getByTestId("figure-unlocked-by")).toContainText(
    indexUnlock,
  );
  await page.keyboard.press("Escape");

  const sourcesUnlock = await figureUnlockedBy(
    page,
    `${api}/data/sources?${WINDOW}`,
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
    sourcesUnlock,
  );
});

/** Chunk ids of the three index writes of {@link sourceHistory}: the last one is version 2 written again. */
const FIRST_LOAD_IDS = ["a1", "a2", "a3", "a4"];
const NEW_VERSION_IDS = ["b1", "b2", "b3", "b4"];
const REWRITE_IDS = ["b1", "b2", "b3", "x4"];

/**
 * The OTLP/JSON requests of one source, in seconds from two hours ago: version 1 is read at 0 and
 * first written at 1320, version 2 is read at 1800 and first written at 1920, and version 2 is
 * written again unchanged at 2200 with one new chunk id. From the read: 1320 s and 120 s (median
 * 12 min, p95 21 min). With `withChangeTime`, version 1 changed before the index existed (initial
 * load) and version 2 changed at 1560: 360 s from the change.
 */
function sourceHistory(withChangeTime: boolean): unknown[] {
  const start = Math.floor(Date.now() / 1000) - 7200;
  const nanos = (second: number) => `${start + second}000000000`;
  const text = (value: string) => ({ stringValue: value });
  const list = (values: string[]) => ({
    arrayValue: { values: values.map(text) },
  });
  const write = (run: {
    traceId: string;
    version: string;
    ids: string[];
    readAt: number;
    writtenAt: number;
    changedAt: number;
  }) => {
    const span = (
      index: number,
      operation: string,
      [from, to]: [number, number],
      attributes: Record<string, unknown> = {},
    ) => ({
      traceId: run.traceId,
      spanId: `${run.traceId.slice(0, 15)}${index}`,
      parentSpanId: index === 1 ? "" : `${run.traceId.slice(0, 15)}1`,
      name: `ingest.${operation}`,
      kind: 1,
      startTimeUnixNano: nanos(from),
      endTimeUnixNano: nanos(to),
      attributes: Object.entries({
        "ctxflow.ingest.operation": text(operation),
        "ctxflow.source_id": text("handbook/leave"),
        "ctxflow.source_version": text(run.version),
        "ctxflow.source_hash": text(`hash-${run.version}`),
        "ctxflow.id_mode": text("default"),
        ...attributes,
      }).map(([key, value]) => ({ key, value })),
      status: { code: 0 },
    });
    // The text of a chunk is the same in every write of its version: only its id may change.
    const chunks = {
      "ctxflow.chunks.ids": list(run.ids),
      "ctxflow.chunks.count": { intValue: String(run.ids.length) },
      "ctxflow.chunks.text_hashes": list(
        run.ids.map((_, i) => `${run.version}-text-${i}`),
      ),
    };
    const changed = new Date((start + run.changedAt) * 1000).toISOString();
    return {
      resourceSpans: [
        {
          resource: {
            attributes: [{ key: "service.name", value: text("kb-ingest") }],
          },
          scopeSpans: [
            {
              spans: [
                span(1, "document", [run.readAt, run.writtenAt]),
                // The read lasts 20 s: the lag counts from its start.
                span(
                  2,
                  "parse",
                  [run.readAt, run.readAt + 20],
                  withChangeTime
                    ? { "ctxflow.source_modified_at": text(changed) }
                    : {},
                ),
                span(3, "chunk", [run.readAt + 30, run.readAt + 40], chunks),
                span(4, "upsert", [run.writtenAt, run.writtenAt], chunks),
              ],
            },
          ],
        },
      ],
    };
  };
  return [
    write({
      traceId: "b1".repeat(16),
      version: "v1",
      ids: FIRST_LOAD_IDS,
      readAt: 0,
      writtenAt: 1320,
      changedAt: -1000,
    }),
    write({
      traceId: "b2".repeat(16),
      version: "v2",
      ids: NEW_VERSION_IDS,
      readAt: 1800,
      writtenAt: 1920,
      changedAt: 1560,
    }),
    write({
      traceId: "b3".repeat(16),
      version: "v2",
      ids: REWRITE_IDS,
      readAt: 2100,
      writtenAt: 2200,
      changedAt: 1560,
    }),
  ];
}

for (const withChangeTime of [true, false]) {
  const name = withChangeTime ? "with" : "without";
  test(`Index shows ID stability and the two lags, ${name} the source change time`, async ({
    page,
    context,
    seed,
    baseURL,
  }) => {
    const tenant = await seed.emptyTenant(`e2e-lag-${name}`);
    for (const body of sourceHistory(withChangeTime)) {
      const res = await postTraces({ baseUrl: baseURL! }, tenant.secret, body);
      expect(res.status).toBe(200);
    }
    await seed.signIn(context, tenant);
    await page.goto(viewPath(tenant, "index-health"));

    // 3 of the 4 chunks of version 2 kept their id when it was written again.
    const stability = page.getByTestId("stability-row");
    await expect(
      stability.and(page.locator('[data-id-mode="default"]')),
    ).toContainText("75 %");
    await expect(
      stability.and(page.locator('[data-id-mode="deterministic"]')),
    ).toHaveAttribute("data-status", "unavailable");

    const fromChange = page.getByTestId("lag-from-change");
    if (withChangeTime) {
      await expect(fromChange.getByTestId("lag-median")).toHaveText("6 min");
      await expect(fromChange.getByTestId("lag-p95")).toHaveText("6 min");
      await expect(fromChange.getByTestId("lag-measured")).toHaveText("1");
    } else {
      await expect(fromChange).toHaveAttribute("data-status", "unavailable");
      await expect(fromChange.getByTestId("lag-none")).toContainText(
        "ctxflow.source_modified_at",
      );
      await expect(fromChange.getByTestId("lag-median")).toHaveCount(0);
      await expect(fromChange.getByTestId("lag-p95")).toHaveCount(0);
    }

    // From first read is the fallback: it measures only the changes that do not say when their
    // source changed, so no change is in both figures.
    const fromRead = page.getByTestId("lag-from-read");
    const readValues = [
      ["lag-read-median", "12 min"],
      ["lag-read-p95", "21 min"],
      ["lag-read-measured", "2"],
    ] as const;
    if (withChangeTime) {
      await expect(fromRead).toHaveAttribute("data-status", "unavailable");
      await expect(fromRead.getByTestId("lag-read-none")).not.toBeEmpty();
      for (const [id] of readValues) {
        await expect(fromRead.getByTestId(id)).toHaveCount(0);
      }
    } else {
      await expect(fromRead).toHaveAttribute("data-status", "available");
      for (const [id, value] of readValues) {
        await expect(fromRead.getByTestId(id)).toHaveText(value);
      }
    }

    // The initial load counts the changes that say when their source changed and are older than
    // the index; when no change says it, the count is not known and has no element.
    const initialLoad = page.getByTestId("lag-initial-load");
    const initialCount = initialLoad.getByTestId("lag-initial-load-count");
    if (withChangeTime) {
      await expect(initialCount).toHaveText("1");
    } else {
      await expect(initialLoad).toContainText("Not known");
      await expect(initialCount).toHaveCount(0);
    }
  });
}

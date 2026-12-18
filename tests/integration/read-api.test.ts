import postgres from "postgres";
import { stableRef } from "../support/ref.ts";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  WINDOW,
  getJson,
  getRaw,
  ingestFixture,
  postTraces,
  startServer,
  type RunningServer,
} from "./harness.ts";
import {
  seedEnvironment,
  seedSession,
  seedTenant,
  type Tenant,
} from "./seed.ts";
import { pipelineBody } from "./pipeline-spans.ts";
import * as fx from "./reads-fixtures.ts";
import {
  api as callApi,
  seedWorld,
  snapshotTenant,
  type World,
} from "./world.ts";
import { turnSummarySchema } from "../../shared/agent-read";
import { z } from "zod";
import type {
  ConversationSummary,
  Page,
  TurnDetail,
  TurnSummary,
} from "../../shared/agent-read";
import type { CatalogPage } from "../../shared/catalog";
import type {
  AnalyticsEnvironmentMetricsBody as EnvironmentMetrics,
  AnalyticsOmissionPageBody as OmissionPage,
  AnalyticsOmissionSummaryBody as OmissionSummary,
  AnalyticsCatalogChunk as CatalogChunk,
  AnalyticsCatalogDocumentsBody as DocumentsPage,
} from "../../app/src/generated/api/types.gen";

/** A conversation or turn as the tests read it: the id and the stable ref (the same string). */
interface Row {
  id: string;
  ref: string;
}

let admin: postgres.Sql;
let server: RunningServer;

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

describe("read API tenant isolation (HTTP, signed-in user of org A)", () => {
  let a: Tenant;
  let b: Tenant;
  let cookieA: string;
  let convB: Row;
  let turnB: Row;
  let convA: Row;
  let turnA: Row;

  /** First conversation or turn of the environment of the tenant (seeded by the real ingest), read from `span`. */
  async function firstId(
    kind: "conversation" | "turn",
    t: Tenant,
  ): Promise<Row> {
    const rows =
      kind === "conversation"
        ? await admin<{ ref: string }[]>`
            select conversation_key as ref from span
            where environment_id = ${t.environmentId} and conversation_key is not null
            order by started_at, seq limit 1`
        : await admin<{ ref: string }[]>`
            select trace_id || '-' || span_id as ref from span
            where environment_id = ${t.environmentId} and turn_kind = 'agent'
            order by started_at, seq limit 1`;
    const row = rows[0];
    if (row === undefined) throw new Error(`no ${kind} for ${t.tenantId}`);
    const ref =
      kind === "conversation" ? stableRef(t.environmentId, row.ref) : row.ref;
    return { id: ref, ref };
  }

  beforeAll(async () => {
    a = await ingestFixture(admin, server, "ctxobs");
    // Another fixture: the turn ref is the natural key, so the same trace would exist in both.
    b = await ingestFixture(admin, server, "ctxobs_sql");
    cookieA = await seedSession(admin, a);
    [convA, turnA, convB, turnB] = await Promise.all([
      firstId("conversation", a),
      firstId("turn", a),
      firstId("conversation", b),
      firstId("turn", b),
    ]);
  }, 300_000);

  it("answers 404 for a conversation and a turn of org B asked through the environment of org A", async () => {
    for (const path of [
      `/api/v1/environments/${a.environmentId}/conversations/${convB.ref}/turns`,
      `/api/v1/environments/${a.environmentId}/turns/${turnB.ref}`,
    ]) {
      const res = await getRaw(server, cookieA, path);
      expect([path, res.status]).toEqual([path, 404]);
    }
  });

  it("returns the data of org A on the same endpoints", async () => {
    const base = `/api/v1/environments/${a.environmentId}`;
    const conversations = await getJson<Page<ConversationSummary>>(
      server,
      cookieA,
      `${base}/conversations?${WINDOW}&limit=100`,
    );
    expect(conversations.items.length).toBeGreaterThan(0);
    expect(conversations.items.map((c) => c.id)).toContain(convA.id);
    expect(conversations.items.map((c) => c.id)).not.toContain(convB.id);

    const turns = await getJson<Page<TurnSummary>>(
      server,
      cookieA,
      `${base}/conversations/${convA.ref}/turns`,
    );
    expect(turns.items.length).toBeGreaterThan(0);
    expect(turns.items.every((t) => t.conversationRef === convA.ref)).toBe(
      true,
    );

    const detail = await getJson<TurnDetail>(
      server,
      cookieA,
      `${base}/turns/${turnA.ref}`,
    );
    expect(detail.id).toBe(turnA.id);

    const capabilities = await getRaw(server, cookieA, `${base}/capabilities`);
    expect(capabilities.status).toBe(200);

    const metrics = await getJson<EnvironmentMetrics>(
      server,
      cookieA,
      `${base}/metrics?${WINDOW}`,
    );
    expect(metrics.environmentId).toBe(a.environmentId);
    expect(metrics.metrics.some((m) => m.status === "available")).toBe(true);

    const omissions = await getJson<OmissionPage>(
      server,
      cookieA,
      `${base}/omissions?${WINDOW}&limit=100`,
    );
    expect(omissions.items.length).toBeGreaterThan(0);
    const summary = await getJson<OmissionSummary>(
      server,
      cookieA,
      `${base}/omissions/summary?${WINDOW}`,
    );
    expect(summary.kinds.some((k) => (k.count ?? 0) > 0)).toBe(true);

    const documents = await getJson<DocumentsPage>(
      server,
      cookieA,
      `/api/v1/projects/${a.projectId}/catalog/documents`,
    );
    expect(documents.items.length).toBeGreaterThan(0);
    const first = documents.items[0];
    const chunks = await getJson<CatalogPage<CatalogChunk>>(
      server,
      cookieA,
      `/api/v1/projects/${a.projectId}/catalog/chunks?${
        first?.sourceId == null
          ? "unknownSource=true"
          : `source=${encodeURIComponent(first.sourceId)}`
      }`,
    );
    expect(chunks.items.length).toBeGreaterThan(0);
  });
});

/** Ids of the seeded catalog: documents `doc://a`, `doc://b` and the unknown source. */
interface CatalogSeed {
  tenant: Tenant;
}

/** A chunk a retrieval returns: its id and the source it declares (none: no `ctxflow.source_id`). */
interface Delivered {
  id: string;
  source: string | null;
}

/**
 * A turn of the OTLP ingest: agent turn, tool call and one `retrieval` span per entry of
 * `retrievals`, each returning its chunks with their declared source.
 */
function catalogTurn(n: number, retrievals: Delivered[][]) {
  const trace = `9${n.toString().padStart(31, "0")}`;
  const now = Date.now();
  const nano = (plusMs: number) => String(BigInt(now + plusMs) * 1_000_000n);
  const text = (key: string, value: string) => ({
    key,
    value: { stringValue: value },
  });
  const list = (key: string, values: string[]) => ({
    key,
    value: {
      arrayValue: { values: values.map((stringValue) => ({ stringValue })) },
    },
  });
  const span = (
    id: string,
    name: string,
    plusMs: number,
    attributes: (ReturnType<typeof text> | ReturnType<typeof list>)[],
    parent = "",
  ) => ({
    traceId: trace,
    spanId: id,
    parentSpanId: parent,
    name,
    kind: 1,
    startTimeUnixNano: nano(plusMs),
    endTimeUnixNano: nano(plusMs + 100),
    attributes,
    status: { code: 0 },
  });
  const turn = `a${n.toString().padStart(15, "0")}`;
  const spans = [
    span(turn, "agent.turn", 0, [
      text("ctxflow.agent.operation", "invoke"),
      text("ctxflow.conversation.id", `s-${n}`),
    ]),
    ...retrievals.map((docs, i) =>
      span(
        `${i}${n.toString().padStart(15, "0")}`,
        "agent.tool_call",
        20 + i,
        [
          text("ctxflow.tool.name", "search"),
          text("ctxflow.tool.kind", "retrieval"),
          text("ctxflow.tool.status", "OK"),
          list(
            "ctxflow.retrieval.item_ids",
            docs.map((d) => d.id),
          ),
          list(
            "ctxflow.retrieval.item_metadata",
            docs.map((d) =>
              d.source === null
                ? ""
                : JSON.stringify({ "ctxflow.source_id": d.source }),
            ),
          ),
        ],
        turn,
      ),
    ),
  ];
  return {
    resourceSpans: [
      {
        resource: { attributes: [text("service.name", "catalog-agent")] },
        scopeSpans: [{ scope: { name: "ctxflow-otel" }, spans }],
      },
    ],
  };
}

/** Seeds, through the OTLP ingest, a catalog with known counters (see the table below). */
async function seedCatalog(label = "catalog"): Promise<CatalogSeed> {
  const tenant = await seedTenant(admin, label);
  const a = (id: string): Delivered => ({ id, source: "doc://a" });
  const b = (id: string): Delivered => ({ id, source: "doc://b" });
  const bodies = [
    // T1: one retrieval returns a1, a2, b1; a second one in the same turn returns a1 again.
    catalogTurn(1, [[a("a1"), a("a2"), b("b1")], [a("a1")]]),
    // T2: a1 and b1.
    catalogTurn(2, [[a("a1"), b("b1")]]),
    // T3: a1 and an item with no source.
    catalogTurn(3, [[a("a1"), { id: "x1", source: null }]]),
  ];
  for (const body of bodies) {
    expect((await postTraces(server, tenant.secret, body)).status).toBe(200);
  }
  return { tenant };
}

describe("catalog endpoints (HTTP): counters and cursor pagination over a seeded catalog", () => {
  let seed: CatalogSeed;
  let cookie: string;

  let other: CatalogSeed;

  beforeAll(async () => {
    seed = await seedCatalog();
    cookie = await seedSession(admin, seed.tenant);
    // A second tenant with a catalog of its own: its project must stay invisible to the first.
    other = await seedCatalog("catalog-other");
  });

  const documentsPath = (query = "") =>
    `/api/v1/projects/${seed.tenant.projectId}/catalog/documents${query}`;
  const chunksPath = (query: string) =>
    `/api/v1/projects/${seed.tenant.projectId}/catalog/chunks?${query}`;

  /** Reads every page of `path` with `limit=1`; returns the items in order. */
  async function readAll<T>(
    path: (query: string) => string,
    extra: string,
  ): Promise<T[]> {
    const items: T[] = [];
    let cursor: string | null = null;
    for (let pages = 0; pages < 20; pages++) {
      const page: CatalogPage<T> = await getJson<CatalogPage<T>>(
        server,
        cookie,
        path(
          `limit=1${extra}${cursor === null ? "" : `&cursor=${encodeURIComponent(cursor)}`}`,
        ),
      );
      expect(page.items.length).toBeLessThanOrEqual(1);
      items.push(...page.items);
      cursor = page.nextCursor;
      if (cursor === null) return items;
    }
    throw new Error("pagination did not end");
  }

  const counts = (c: { retrieved: number; turns: number }) => ({
    retrieved: c.retrieved,
    turns: c.turns,
  });

  it("answers 404 for the catalog of the project of another org, and never counts its items", async () => {
    const base = `/api/v1/projects/${other.tenant.projectId}/catalog`;
    for (const path of [
      `${base}/documents`,
      `${base}/chunks?unknownSource=true`,
      `${base}/chunks?source=anything`,
      `${documentsPath()}${documentsPath().includes("?") ? "&" : "?"}environment=${other.tenant.environmentId}`,
    ]) {
      const res = await getRaw(server, cookie, path);
      expect([path, res.status]).toEqual([path, 404]);
    }
    // The other tenant has the same item ids and sources: the counters of this one do not change.
    const own = await getJson<DocumentsPage>(server, cookie, documentsPath());
    expect(own.coverage).toEqual({ retrieved: 7, withoutSource: 1 });
  });

  it("counts retrieved per document", async () => {
    const res = await getJson<DocumentsPage>(server, cookie, documentsPath());
    expect(res.nextCursor).toBeNull();
    expect(res.coverage).toEqual({ retrieved: 7, withoutSource: 1 });
    expect(
      res.items.map((d) => ({
        sourceId: d.sourceId,
        chunks: d.chunks,
        ...counts(d),
      })),
    ).toEqual([
      {
        sourceId: "doc://a",
        chunks: 2,
        retrieved: 4,
        turns: 3,
      },
      {
        sourceId: "doc://b",
        chunks: 1,
        retrieved: 2,
        turns: 2,
      },
      {
        sourceId: null,
        chunks: 1,
        retrieved: 1,
        turns: 1,
      },
    ]);
  });

  it("counts retrieved per chunk", async () => {
    const own = async (query: string) =>
      (
        await getJson<CatalogPage<CatalogChunk>>(
          server,
          cookie,
          chunksPath(query),
        )
      ).items.map((c) => ({ itemRef: c.itemRef, ...counts(c) }));
    expect(await own("source=doc%3A%2F%2Fa")).toEqual([
      { itemRef: "a1", retrieved: 3, turns: 3 },
      { itemRef: "a2", retrieved: 1, turns: 1 },
    ]);
    expect(await own("source=doc%3A%2F%2Fb")).toEqual([
      { itemRef: "b1", retrieved: 2, turns: 2 },
    ]);
    expect(await own("unknownSource=true")).toEqual([
      { itemRef: "x1", retrieved: 1, turns: 1 },
    ]);
  });

  it("pages documents with a cursor: every row once, no duplicates", async () => {
    const whole = await getJson<DocumentsPage>(server, cookie, documentsPath());
    const paged = await readAll<DocumentsPage["items"][number]>(
      (q) => documentsPath(`?${q}`),
      "",
    );
    const keys = paged.map((d) => d.sourceId);
    expect(new Set(keys).size).toBe(keys.length);
    expect(keys).toEqual(whole.items.map((d) => d.sourceId));
    expect(keys).toHaveLength(3);
  });

  it("pages chunks with a cursor: every row once, no duplicates", async () => {
    const paged = await readAll<CatalogChunk>(
      chunksPath,
      "&source=doc%3A%2F%2Fa",
    );
    expect(paged.map((c) => c.itemRef)).toEqual(["a1", "a2"]);
  });
});

describe("lineage tenant isolation (HTTP): ingest events of another environment or tenant are never used", () => {
  let a: Tenant;
  let cookieA: string;
  let turnRef: string;
  let item: { ref: string; sourceId: string; retrievedAt: number };

  /**
   * Posts the pipeline events of a deleted source and of its deleted chunk to the environment of `t`,
   * dated one millisecond before the retrieval of `item` (after the ingest events of its source): an `ingest.delete` of the chunk and
   * one of the source.
   */
  async function postDeleteEvents(
    t: Tenant,
    chunk: string,
    sourceId: string,
    retrievedAt: number,
  ) {
    const body = pipelineBody(
      {
        name: "ingest.delete",
        service: "corpus",
        trace: 901,
        span: 1,
        at: "08:00:00",
        sourceId,
      },
      {
        name: "ingest.delete",
        service: "idx",
        trace: 902,
        span: 2,
        at: "08:00:00",
        ids: [chunk],
        sourceId,
      },
    );
    const deletedAt = String((retrievedAt - 1) * 1_000_000);
    for (const rs of body.resourceSpans) {
      for (const ss of rs.scopeSpans) {
        for (const sp of ss.spans) {
          sp.startTimeUnixNano = deletedAt;
          sp.endTimeUnixNano = deletedAt;
        }
      }
    }
    expect((await postTraces(server, t.secret, body)).status).toBe(200);
  }

  async function lineage() {
    const result = await getJson<TurnDetail>(
      server,
      cookieA,
      `/api/v1/environments/${a.environmentId}/turns/${turnRef}`,
    );
    const found = result.toolCalls
      .flatMap((c) => c.contextItems)
      .find((i) => i.ref === item.ref);
    if (found === undefined) throw new Error("item not in the turn detail");
    return found.lineage;
  }

  beforeAll(async () => {
    a = await ingestFixture(admin, server, "ctxobs");
    cookieA = await seedSession(admin, a);
    const rows = await admin<
      { turn_ref: string; item_ref: string; source_id: string; at_ms: string }[]
    >`select t.trace_id || '-' || t.span_id as turn_ref, d.item_ref, d.declared ->> 'ctxflow.source_id' as source_id,
        floor(extract(epoch from c.started_at) * 1000)::text as at_ms
      from span_document d join span c on c.id = d.span_id
        join span t on t.trace_id = c.trace_id and t.environment_id = c.environment_id and t.turn_kind = 'agent'
      where c.environment_id = ${a.environmentId} and d.kind = 'chunk'
        and nullif(d.declared ->> 'ctxflow.source_id', '') is not null
      order by d.id limit 1`;
    const row = rows[0];
    if (row === undefined) throw new Error("no chunk with a source id");
    turnRef = row.turn_ref;
    item = {
      ref: row.item_ref,
      sourceId: row.source_id,
      retrievedAt: Number(row.at_ms),
    };
  }, 300_000);

  it("ignores events of another environment of the same project and of another tenant", async () => {
    // The corpus items have ingest events of their own: the baseline is what they give before any
    // foreign event is posted, and it must not change.
    const before = await lineage();
    const otherEnvironment = await seedEnvironment(admin, a, "lineage-other");
    const otherTenant = await seedTenant(admin, "lineage-foreign");
    await postDeleteEvents(
      otherEnvironment,
      item.ref,
      item.sourceId,
      item.retrievedAt,
    );
    await postDeleteEvents(
      otherTenant,
      item.ref,
      item.sourceId,
      item.retrievedAt,
    );
    expect(await lineage()).toEqual(before);
  });

  it("uses the events of its own environment (control: the same events, in A, are seen)", async () => {
    const before = await lineage();
    await postDeleteEvents(a, item.ref, item.sourceId, item.retrievedAt);
    const after = await lineage();
    // A deletion between the last ingest event and the retrieval makes the item stale.
    expect(before.sourceState).toBe("current");
    expect(after).toMatchObject({
      sourceState: "stale",
      sourceReasonCode: "source_deleted",
    });
  });
});

describe("turns.neighbours (GET .../turns/{turnRef}/neighbours): the turn and up to `radius` turns on each side", () => {
  let world: World;
  let env: string;
  const ref = (n: number) => `${fx.tid(n)}-${fx.sid(n, 1)}`;
  const T = fx.CHUNK_TURNS;
  const list = z.array(turnSummarySchema);

  beforeAll(async () => {
    world = await seedWorld(admin, server);
    env = world.A.tenant.environmentId;
    // the LLM call of T1 exists twice: tokens 999/999 first, then 100/20
    await fx.ingestVersions(
      server,
      world.A.tenant.secret,
      fx.chunkDrafts(),
      fx.chunkScenario(),
    );
    await fx.alignReceived(admin, env);
  }, 300_000);

  const neighbours = async (n: number, radius?: number) =>
    (
      await fx.readOk(
        server,
        { cookie: world.A.cookies.viewer },
        `/api/v1/environments/${env}/turns/${ref(n)}/neighbours${fx.query({ radius })}`,
        list,
      )
    ).map((t) => t.ref);

  it.each([
    ["T2 with radius 1", T.T2.n, 1, [T.T1.n, T.T2.n, T.T3.n]],
    ["T1 with radius 20", T.T1.n, 20, [T.T1.n, T.T2.n, T.T3.n]],
    ["T3 with radius 1", T.T3.n, 1, [T.T2.n, T.T3.n]],
    ["T1 with radius 1", T.T1.n, 1, [T.T1.n, T.T2.n]],
    ["T2 with the default radius", T.T2.n, undefined, [T.T1.n, T.T2.n, T.T3.n]],
    ["T4, alone in its conversation", T.T4.n, 5, [T.T4.n]],
  ])(
    "returns the exact turns, in conversation order, for %s",
    async (_name, n, radius, expected) => {
      const before = await snapshotTenant(admin, world.A.tenant.tenantId);
      expect(await neighbours(n, radius)).toEqual(expected.map(ref));
      expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
        before,
      );
    },
  );

  it("gives each turn its position, tokens (latest version of the LLM call), model and status", async () => {
    const out = await fx.readOk(
      server,
      { cookie: world.A.cookies.viewer },
      `/api/v1/environments/${env}/turns/${ref(T.T2.n)}/neighbours?radius=1`,
      list,
    );
    expect(
      out.map((t) => [
        t.ref,
        t.seq,
        t.traceId,
        t.tokensIn,
        t.tokensOut,
        t.model,
        t.status,
      ]),
    ).toEqual([
      [ref(T.T1.n), 1, fx.tid(T.T1.n), 100, 20, "gpt-4o", "ok"],
      [ref(T.T2.n), 2, fx.tid(T.T2.n), 50, 10, "gpt-4o", "ok"],
      [ref(T.T3.n), 3, fx.tid(T.T3.n), 30, 5, "gpt-4o", "ok"],
    ]);
  });

  it("is 404 for a turn that is not in the environment, and 400 for a radius out of 1..20", async () => {
    const owner = { cookie: world.A.cookies.owner };
    const missing = await callApi(
      server,
      owner,
      "GET",
      `/api/v1/environments/${env}/turns/${ref(fx.ACTION_TURNS.A1.n)}/neighbours`,
    );
    expect(missing.status).toBe(404);
    for (const radius of [0, 21]) {
      const res = await callApi(
        server,
        owner,
        "GET",
        `/api/v1/environments/${env}/turns/${ref(T.T2.n)}/neighbours?radius=${radius}`,
      );
      expect([radius, res.status]).toEqual([radius, 400]);
    }
  });
});

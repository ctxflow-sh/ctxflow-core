import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  getJson,
  getRaw,
  ingestFixture,
  startServer,
  type RunningServer,
} from "./harness.ts";
import {
  seedEnvironment,
  seedSession,
  seedTenant,
  type Tenant,
} from "./seed.ts";
import type {
  ConversationSummary,
  Page,
  TurnDetail,
  TurnSummary,
} from "../../shared/agent-read";
import type { TurnLineage } from "../../shared/lineage";
import type { EnvironmentMetrics } from "../../shared/metrics";
import type { OmissionPage, OmissionSummary } from "../../shared/omissions";
import type {
  CatalogChunk,
  CatalogPage,
  DocumentsPage,
} from "../../shared/catalog";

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
  let convB: number;
  let turnB: number;
  let convA: number;
  let turnA: number;

  /** First id of `table` in the environment of the tenant (seeded by the real ingest). */
  async function firstId(table: "conversation" | "turn", t: Tenant) {
    const rows = await admin<{ id: number }[]>`
      select id::int as id from ${admin(table)} where environment_id = ${t.environmentId} order by id limit 1`;
    const id = rows[0]?.id;
    if (id === undefined) throw new Error(`no ${table} for ${t.tenantId}`);
    return id;
  }

  beforeAll(async () => {
    a = await ingestFixture(admin, server, "ctxobs");
    b = await ingestFixture(admin, server, "ctxobs");
    cookieA = await seedSession(admin, a);
    [convA, turnA, convB, turnB] = await Promise.all([
      firstId("conversation", a),
      firstId("turn", a),
      firstId("conversation", b),
      firstId("turn", b),
    ]);
  }, 300_000);

  /** Environment reads, as paths for the environment `e` with a conversation and a turn of it. */
  const envPaths = (e: Tenant, conv: number, turn: number) => [
    `/api/environments/${e.environmentId}/conversations`,
    `/api/environments/${e.environmentId}/conversations/${conv}/turns`,
    `/api/environments/${e.environmentId}/turns/${turn}`,
    `/api/environments/${e.environmentId}/capabilities`,
    `/api/environments/${e.environmentId}/metrics`,
    `/api/environments/${e.environmentId}/omissions`,
    `/api/environments/${e.environmentId}/omissions/summary`,
  ];

  it("answers 404 for every environment read of org B", async () => {
    for (const path of envPaths(b, convB, turnB)) {
      const res = await getRaw(server, cookieA, path);
      expect([path, res.status]).toEqual([path, 404]);
    }
  });

  it("answers 404 for a conversation and a turn of org B asked through the environment of org A", async () => {
    for (const path of [
      `/api/environments/${a.environmentId}/conversations/${convB}/turns`,
      `/api/environments/${a.environmentId}/turns/${turnB}`,
    ]) {
      const res = await getRaw(server, cookieA, path);
      expect([path, res.status]).toEqual([path, 404]);
    }
  });

  it("answers 404 for the catalog of the project of org B", async () => {
    const base = `/api/projects/${b.projectId}/catalog`;
    for (const path of [
      `${base}/documents`,
      `${base}/chunks?unknownSource=true`,
      `${base}/chunks?source=anything`,
      `/api/projects/${a.projectId}/catalog/documents?environment=${b.environmentId}`,
    ]) {
      const res = await getRaw(server, cookieA, path);
      expect([path, res.status]).toEqual([path, 404]);
    }
  });

  it("returns the data of org A on the same endpoints", async () => {
    const base = `/api/environments/${a.environmentId}`;
    const conversations = await getJson<Page<ConversationSummary>>(
      server,
      cookieA,
      `${base}/conversations?limit=100`,
    );
    expect(conversations.items.length).toBeGreaterThan(0);
    expect(conversations.items.map((c) => c.id)).toContain(convA);
    expect(conversations.items.map((c) => c.id)).not.toContain(convB);

    const turns = await getJson<Page<TurnSummary>>(
      server,
      cookieA,
      `${base}/conversations/${convA}/turns`,
    );
    expect(turns.items.length).toBeGreaterThan(0);
    expect(turns.items.every((t) => t.conversationId === convA)).toBe(true);

    const detail = await getJson<TurnDetail>(
      server,
      cookieA,
      `${base}/turns/${turnA}`,
    );
    expect(detail.id).toBe(turnA);

    const capabilities = await getRaw(server, cookieA, `${base}/capabilities`);
    expect(capabilities.status).toBe(200);

    const metrics = await getJson<EnvironmentMetrics>(
      server,
      cookieA,
      `${base}/metrics`,
    );
    expect(metrics.environmentId).toBe(a.environmentId);
    expect(metrics.metrics.some((m) => m.status === "available")).toBe(true);

    const omissions = await getJson<OmissionPage>(
      server,
      cookieA,
      `${base}/omissions?limit=100`,
    );
    expect(omissions.items.length).toBeGreaterThan(0);
    const summary = await getJson<OmissionSummary>(
      server,
      cookieA,
      `${base}/omissions/summary`,
    );
    expect(summary.kinds.some((k) => (k.count ?? 0) > 0)).toBe(true);

    const documents = await getJson<DocumentsPage>(
      server,
      cookieA,
      `/api/projects/${a.projectId}/catalog/documents`,
    );
    expect(documents.items.length).toBeGreaterThan(0);
    const first = documents.items[0];
    const chunks = await getJson<CatalogPage<CatalogChunk>>(
      server,
      cookieA,
      `/api/projects/${a.projectId}/catalog/chunks?${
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

const derived = {
  confidence: "observed",
  method: "it",
  adapter: "it",
  adapter_version: "1",
};

/** Seeds, as the superuser, canonical rows with known catalog counters (see the table below). */
async function seedCatalog(): Promise<CatalogSeed> {
  const tenant = await seedTenant(admin, "catalog");
  const chain = {
    tenant_id: tenant.tenantId,
    project_id: tenant.projectId,
    environment_id: tenant.environmentId,
  };
  const startedAt = new Date("2026-01-01T10:00:00Z");

  async function turn(n: number): Promise<number> {
    const [row] = await admin<{ id: number }[]>`
      insert into turn ${admin({ ...chain, ...derived, trace_id: `trace-${n}`, root_span_id: `root-${n}`, started_at: startedAt })}
      returning id`;
    if (row === undefined) throw new Error("turn");
    return row.id;
  }
  async function call(turnId: number, span: string, kind: string) {
    const [row] = await admin<{ id: number }[]>`
      insert into tool_call ${admin({ ...chain, ...derived, turn_id: turnId, tool_name: "search", side: "server", kind, span_ref: span })}
      returning id`;
    if (row === undefined) throw new Error("tool_call");
    return row.id;
  }
  async function item(
    callId: number,
    rank: number,
    itemRef: string,
    source: string | null,
  ) {
    const [row] = await admin<{ id: number }[]>`
      insert into context_item ${admin({
        ...chain,
        ...derived,
        tool_call_id: callId,
        rank,
        kind: source === null ? "record" : "chunk",
        item_ref: itemRef,
        declared_c1:
          source === null ? null : admin.json({ "ctxflow.source_id": source }),
      })}
      returning id`;
    if (row === undefined) throw new Error("context_item");
    return row.id;
  }
  async function assess(
    turnId: number,
    n: number,
    itemRef: string,
    itemId: number,
    used: boolean,
    method = "lexical-overlap-v1",
  ) {
    await admin`
      insert into usage_assessment ${admin({
        ...chain,
        ...derived,
        turn_id: turnId,
        context_item_id: itemId,
        turn_trace_id: `trace-${n}`,
        item_ref: itemRef,
        scoring_method: method,
        score: used ? 0.9 : 0.1,
        threshold: 0.5,
        used,
        complete: true,
        source_trace_id: `trace-${n}`,
        source_span_ref: `usage-${n}-${itemRef}-${method}`,
        source_started_at: startedAt,
      })}`;
  }

  const [t1, t2, t3] = [await turn(1), await turn(2), await turn(3)];
  // T1: one retrieval returns a1, a2, b1; a rerank in the same turn returns a1 again.
  const t1Search = await call(t1, "s1", "retrieval");
  const a1 = await item(t1Search, 0, "a1", "doc://a");
  const a2 = await item(t1Search, 1, "a2", "doc://a");
  const b1 = await item(t1Search, 2, "b1", "doc://b");
  await item(await call(t1, "s2", "rerank"), 0, "a1", "doc://a");
  // T2: a1 and b1.
  const t2Search = await call(t2, "s1", "retrieval");
  const a1t2 = await item(t2Search, 0, "a1", "doc://a");
  const b1t2 = await item(t2Search, 1, "b1", "doc://b");
  // T3: a1 and a record with no source.
  const t3Search = await call(t3, "s1", "retrieval");
  await item(t3Search, 0, "a1", "doc://a");
  await item(t3Search, 1, "x1", null);

  await assess(t1, 1, "a1", a1, true);
  await assess(t1, 1, "a2", a2, false);
  await assess(t1, 1, "b1", b1, false);
  await assess(t2, 2, "a1", a1t2, false);
  // Another scoring method is ignored; b1 of T2 stays not assessed.
  await assess(t2, 2, "b1", b1t2, true, "other-method-v1");
  return { tenant };
}

describe("catalog endpoints (HTTP): counters and cursor pagination over a seeded catalog", () => {
  let seed: CatalogSeed;
  let cookie: string;

  beforeAll(async () => {
    seed = await seedCatalog();
    cookie = await seedSession(admin, seed.tenant);
  });

  const documentsPath = (query = "") =>
    `/api/projects/${seed.tenant.projectId}/catalog/documents${query}`;
  const chunksPath = (query: string) =>
    `/api/projects/${seed.tenant.projectId}/catalog/chunks?${query}`;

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

  const counts = (c: {
    retrieved: number;
    turns: number;
    used: number;
    assessed: number;
  }) => ({
    retrieved: c.retrieved,
    turns: c.turns,
    used: c.used,
    assessed: c.assessed,
  });

  it("counts retrieved, used and assessed per document", async () => {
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
        used: 1,
        assessed: 3,
      },
      {
        sourceId: "doc://b",
        chunks: 1,
        retrieved: 2,
        turns: 2,
        used: 0,
        assessed: 1,
      },
      {
        sourceId: null,
        chunks: 1,
        retrieved: 1,
        turns: 1,
        used: 0,
        assessed: 0,
      },
    ]);
  });

  it("counts retrieved, used and assessed per chunk", async () => {
    const own = async (query: string) =>
      (
        await getJson<CatalogPage<CatalogChunk>>(
          server,
          cookie,
          chunksPath(query),
        )
      ).items.map((c) => ({ itemRef: c.itemRef, ...counts(c) }));
    expect(await own("source=doc%3A%2F%2Fa")).toEqual([
      { itemRef: "a1", retrieved: 3, turns: 3, used: 1, assessed: 2 },
      { itemRef: "a2", retrieved: 1, turns: 1, used: 0, assessed: 1 },
    ]);
    expect(await own("source=doc%3A%2F%2Fb")).toEqual([
      { itemRef: "b1", retrieved: 2, turns: 2, used: 0, assessed: 1 },
    ]);
    expect(await own("unknownSource=true")).toEqual([
      { itemRef: "x1", retrieved: 1, turns: 1, used: 0, assessed: 0 },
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

describe("lineage tenant isolation (HTTP): observer events of another environment or tenant are never used", () => {
  let a: Tenant;
  let cookieA: string;
  let turnId: number;
  let item: { ref: string; sourceId: string };

  /** Inserts an index event and a source event of the given environment (as the superuser). */
  async function observe(
    t: Tenant,
    sourceOp: "insert" | "delete",
    chunk: string,
    sourceId: string,
  ) {
    const key = `${t.tenantId}/${t.environmentId}/${sourceOp}`;
    await admin`insert into index_event (tenant_id, project_id, environment_id, index_name, chunk_id,
        op, level, observed_at, event_id, confidence, method, adapter, adapter_version)
      values (${t.tenantId}, ${t.projectId}, ${t.environmentId}, 'idx', ${chunk}, 'insert', 'N2',
        '2000-01-01T00:00:00Z', ${`i-${key}`}, 'observed', 'span', 'it', '1')`;
    await admin`insert into source_event (tenant_id, project_id, environment_id, source_name, source_id,
        op, level, observed_at, source_hash, event_id, confidence, method, adapter, adapter_version)
      values (${t.tenantId}, ${t.projectId}, ${t.environmentId}, 'corpus', ${sourceId}, ${sourceOp}, 'N2',
        '2000-01-01T00:00:00Z', ${sourceOp === "delete" ? null : "ab".repeat(32)}, ${`s-${key}`},
        'observed', 'span', 'it', '1')`;
  }

  async function lineage() {
    const result = await getJson<TurnLineage>(
      server,
      cookieA,
      `/api/environments/${a.environmentId}/turns/${turnId}/lineage`,
    );
    const found = result.items.find((i) => i.ref === item.ref);
    if (found === undefined) throw new Error("item not in the lineage");
    return found;
  }

  beforeAll(async () => {
    a = await ingestFixture(admin, server, "ctxobs");
    cookieA = await seedSession(admin, a);
    const rows = await admin<
      { turn_id: number; item_ref: string; source_id: string }[]
    >`select tc.turn_id::int as turn_id, ci.item_ref, ci.declared_c1 ->> 'ctxflow.source_id' as source_id
      from context_item ci join tool_call tc on tc.id = ci.tool_call_id
      where ci.environment_id = ${a.environmentId} and ci.kind = 'chunk'
        and nullif(ci.declared_c1 ->> 'ctxflow.source_id', '') is not null
      order by ci.id limit 1`;
    const row = rows[0];
    if (row === undefined) throw new Error("no chunk with a source id");
    turnId = row.turn_id;
    item = { ref: row.item_ref, sourceId: row.source_id };
    // S9 and S10 present in A: without them the answer would be "no signal", which proves nothing.
    for (const signal of ["S9", "S10"]) {
      await admin`insert into environment_signal (tenant_id, project_id, environment_id, signal,
          confidence, method, adapter, adapter_version, first_seq, last_seq, evidence_count)
        values (${a.tenantId}, ${a.projectId}, ${a.environmentId}, ${signal}, 'observed', 'span',
          'it', '1', 1, 1, 1)`;
    }
  }, 300_000);

  it("ignores events of another environment of the same project and of another tenant", async () => {
    const otherEnvironment = await seedEnvironment(admin, a, "lineage-other");
    const otherTenant = await seedTenant(admin, "lineage-foreign");
    await observe(otherEnvironment, "delete", item.ref, item.sourceId);
    await observe(otherTenant, "delete", item.ref, item.sourceId);
    expect(await lineage()).toMatchObject({
      validity: "unknown",
      validityReasonCode: "never_observed",
      sourceState: "unknown",
      sourceReasonCode: "source_not_observed",
      indexEventIds: [],
      sourceEventIds: [],
    });
  });

  it("uses the events of its own environment (control: the same events, in A, are seen)", async () => {
    await observe(a, "delete", item.ref, item.sourceId);
    expect(await lineage()).toMatchObject({
      validity: "valid",
      validityReasonCode: "in_interval",
      sourceState: "stale",
      sourceReasonCode: "source_deleted",
    });
  });
});

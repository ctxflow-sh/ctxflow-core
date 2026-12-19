import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  WINDOW,
  getJson,
  getRaw,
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
import {
  pipelineBody,
  stringList,
  type KeyValue,
  type PipelineSpan,
} from "./pipeline-spans.ts";
import type {
  AnalyticsEnvironmentCapabilitiesBody,
  AnalyticsNeverChunkRow,
  AnalyticsNeverDocumentRow,
  AnalyticsNeverRetrievedBody,
  AnalyticsSignalCapabilityBody,
} from "../../app/src/generated/api/types.gen";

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

type Attr = string | number | boolean;

function attribute(key: string, value: Attr) {
  if (typeof value === "string") return { key, value: { stringValue: value } };
  if (typeof value === "boolean") return { key, value: { boolValue: value } };
  return Number.isInteger(value)
    ? { key, value: { intValue: String(value) } }
    : { key, value: { doubleValue: value } };
}

const DAY = "2027-01-15";
const at = (time: string, day = DAY) => `${day}T${time}.000000Z`;
const nano = (day: string, time: string, plusMs = 0) =>
  String(BigInt(Date.parse(`${day}T${time}Z`) + plusMs) * 1_000_000n);

let counter = 0;
/** A unique 16-hex id. */
const uniqueId = () => (++counter).toString(16).padStart(16, "0");

/** One chunk write or delete of an ingestion (`ingest.upsert` / `ingest.delete`): the chunk and its declared source. */
interface IndexChange {
  index: string;
  chunk: string;
  op: "insert" | "update" | "delete";
  /** ISO 8601 of the end of the span (`YYYY-MM-DDTHH:MM:SS.000000Z`, on the fixture day). */
  observedAt: string;
  sourceId?: string;
  sourceVersion?: string;
}

/** OTLP request with one ingestion span per entry of `events`: an upsert (insert, update) or a delete of one chunk. */
function indexBody(events: IndexChange[]) {
  return pipelineBody(
    ...events.map((e): PipelineSpan => ({
      name: e.op === "delete" ? "ingest.delete" : "ingest.upsert",
      service: e.index,
      trace: ++counter,
      span: counter,
      at: e.observedAt,
      ids: [e.chunk],
      ...(e.sourceId === undefined ? {} : { sourceId: e.sourceId }),
      ...(e.sourceVersion === undefined
        ? {}
        : { sourceVersion: e.sourceVersion }),
    })),
  );
}

/** A turn that searches and gets one scored chunk; the turn starts one second before `time`. */
function retrievalBody(
  chunk: string,
  time: string,
  day = DAY,
  sourceId?: string,
) {
  const trace = `7${(++counter).toString().padStart(31, "0")}`;
  const identity = [
    attribute("ctxflow.conversation.id", `s-${trace}`),
    attribute("ctxflow.end_user.id", "u-1"),
  ];
  const span = (
    id: string,
    name: string,
    from: number,
    to: number,
    attributes: KeyValue[],
    parent = "",
  ) => ({
    traceId: trace,
    spanId: id,
    parentSpanId: parent,
    name,
    kind: 1,
    startTimeUnixNano: nano(day, time, from),
    endTimeUnixNano: nano(day, time, to),
    attributes,
    status: { code: 0 },
  });
  const turn = `a${trace.slice(1, 16)}`;
  const call = `b${trace.slice(1, 16)}`;
  return {
    resourceSpans: [
      {
        resource: { attributes: [attribute("service.name", "golden-agent")] },
        scopeSpans: [
          {
            scope: { name: "ctxflow-otel" },
            spans: [
              span(turn, "agent.turn", -1000, 3000, [
                ...identity,
                attribute("ctxflow.agent.operation", "invoke"),
              ]),
              span(
                call,
                "agent.tool_call",
                0,
                2000,
                [
                  ...identity,
                  attribute("ctxflow.tool.name", "search"),
                  attribute("ctxflow.tool.kind", "retrieval"),
                  attribute("ctxflow.tool.status", "OK"),
                  stringList("ctxflow.retrieval.item_ids", [chunk]),
                  ...(sourceId === undefined
                    ? []
                    : [
                        stringList("ctxflow.retrieval.item_metadata", [
                          JSON.stringify({ "ctxflow.source_id": sourceId }),
                        ]),
                      ]),
                ],
                turn,
              ),
            ],
          },
        ],
      },
    ],
  };
}

/** A turn with an agent span only: no identity, no tool, no retrieval. */
function agentOnlyBody(time: string, day = DAY) {
  const id = uniqueId();
  return {
    resourceSpans: [
      {
        resource: { attributes: [attribute("service.name", "bare-agent")] },
        scopeSpans: [
          {
            scope: { name: "ctxflow-otel" },
            spans: [
              {
                traceId: id.padStart(32, "e"),
                spanId: id,
                parentSpanId: "",
                name: "agent.turn",
                kind: 1,
                startTimeUnixNano: nano(day, time),
                endTimeUnixNano: nano(day, time, 3000),
                attributes: [attribute("ctxflow.agent.operation", "invoke")],
                status: { code: 0 },
              },
            ],
          },
        ],
      },
    ],
  };
}

/** Posts the bodies one by one. */
async function ingest(tenant: Tenant, bodies: unknown[]): Promise<void> {
  for (const body of bodies) {
    expect((await postTraces(server, tenant.secret, body)).status).toBe(200);
  }
}

/** `GET .../data/never-retrieved?${query}` as the signed-in user; the window is `from`/`to` of the query. */
function neverRetrieved(
  tenant: Tenant,
  cookie: string,
  query = WINDOW,
): Promise<AnalyticsNeverRetrievedBody> {
  return getJson<AnalyticsNeverRetrievedBody>(
    server,
    cookie,
    `/api/v1/environments/${tenant.environmentId}/data/never-retrieved?${query}`,
  );
}

function capabilities(
  tenant: Tenant,
  cookie: string,
): Promise<AnalyticsEnvironmentCapabilitiesBody> {
  return getJson<AnalyticsEnvironmentCapabilitiesBody>(
    server,
    cookie,
    `/api/v1/environments/${tenant.environmentId}/capabilities`,
  );
}

function signalOf(
  caps: AnalyticsEnvironmentCapabilitiesBody,
  signal: string,
): AnalyticsSignalCapabilityBody {
  const found = caps.signals.find((s) => s.signal === signal);
  if (found === undefined) throw new Error(`no ${signal} in the capabilities`);
  return found;
}

/**
 * Index "kb" (c1, c2 of doc-a; c3 and c5 of doc-b; c4 with no source; c5 deleted at 08:30) and index
 * "faq" (f1 of doc-c), all inserted at 08:00. Retrievals: c1 at 10:00, c3 at 11:00 and an id that
 * is no chunk of the index ("ghost") at 11:30.
 */
const INDEX_EVENTS: IndexChange[] = [
  {
    index: "kb",
    chunk: "c1",
    op: "insert",
    observedAt: at("08:00:00"),
    sourceId: "doc-a",
    sourceVersion: "a1",
  },
  {
    index: "kb",
    chunk: "c2",
    op: "insert",
    observedAt: at("08:00:00"),
    sourceId: "doc-a",
    sourceVersion: "a1",
  },
  {
    index: "kb",
    chunk: "c3",
    op: "insert",
    observedAt: at("08:00:00"),
    sourceId: "doc-b",
    sourceVersion: "b1",
  },
  { index: "kb", chunk: "c4", op: "insert", observedAt: at("08:00:00") },
  {
    index: "kb",
    chunk: "c5",
    op: "insert",
    observedAt: at("08:00:00"),
    sourceId: "doc-b",
    sourceVersion: "b1",
  },
  {
    index: "kb",
    chunk: "c5",
    op: "delete",
    observedAt: at("08:30:00"),
    sourceId: "doc-b",
    sourceVersion: "b1",
  },
  {
    index: "faq",
    chunk: "f1",
    op: "insert",
    observedAt: at("08:00:00"),
    sourceId: "doc-c",
    sourceVersion: "c1",
  },
];

const bySource = (a: AnalyticsNeverDocumentRow, b: AnalyticsNeverDocumentRow) =>
  `${a.sourceId}`.localeCompare(`${b.sourceId}`);

describe("never-retrieved (POST /v1/traces, GET .../data/never-retrieved)", () => {
  let a: Tenant;
  let cookieA: string;
  beforeAll(async () => {
    a = await seedTenant(admin, "never-a");
    cookieA = await seedSession(admin, a);
    await ingest(a, [
      indexBody(INDEX_EVENTS),
      retrievalBody("c1", "10:00:00"),
      retrievalBody("c3", "11:00:00"),
      retrievalBody("ghost", "11:30:00"),
    ]);
  });

  it("lists documents and chunks nobody retrieved, partial because one retrieved id is not in the index", async () => {
    const docs = await neverRetrieved(a, cookieA);
    expect(docs.environmentId).toBe(a.environmentId);
    expect(docs.range).toEqual({
      from: "1970-01-01T00:00:00.000Z",
      to: "2100-01-01T00:00:00.000Z",
      defaulted: false,
      label: "1970-01-01 to 2100-01-01",
    });
    // Live in the range: c1 c2 c3 c4 c5 f1 (6). Retrieved: c1, c3. Never: c2 c4 c5 f1 (4).
    // Retrieved ids: c1, c3, ghost; 2 of 3 are chunk ids of the index. Retrieval id coverage: 3 of 3 retrievals.
    expect(docs.result.status).toBe("partial");
    const content = docs.result.value;
    if (content === null) throw new Error("no value");
    expect(content.total).toEqual({
      numerator: 4,
      denominator: 6,
      ratio: 4 / 6,
    });
    expect(content.guard.matchRate).toEqual({
      numerator: 2,
      denominator: 3,
      ratio: 2 / 3,
    });
    expect(content.guard.retrievalIdCoverage).toEqual({
      numerator: 3,
      denominator: 3,
      ratio: 1,
    });
    expect(content.guard.complete).toBe(false);
    if (content.page.level !== "documents") throw new Error("no document page");
    expect(content.page.nextCursor).toBeNull();
    const since = "2027-01-15T08:00:00.000Z";
    expect([...content.page.items].sort(bySource)).toEqual(
      [
        {
          sourceId: "doc-c",
          sourceTitle: null,
          indexCount: 1,
          liveChunks: 1,
          neverRetrievedChunks: 1,
          fullyNeverRetrieved: true,
          inIndexSince: since,
        },
        {
          sourceId: "doc-a",
          sourceTitle: null,
          indexCount: 1,
          liveChunks: 2,
          neverRetrievedChunks: 1,
          fullyNeverRetrieved: false,
          inIndexSince: since,
        },
        {
          sourceId: "doc-b",
          sourceTitle: null,
          indexCount: 1,
          liveChunks: 2,
          neverRetrievedChunks: 1,
          fullyNeverRetrieved: false,
          inIndexSince: since,
        },
        {
          sourceId: null,
          sourceTitle: null,
          indexCount: 1,
          liveChunks: 1,
          neverRetrievedChunks: 1,
          fullyNeverRetrieved: true,
          inIndexSince: since,
        },
      ].sort(bySource),
    );

    const chunks = await neverRetrieved(a, cookieA, `${WINDOW}&level=chunks`);
    const page = chunks.result.value?.page;
    if (page?.level !== "chunks") throw new Error("no chunk page");
    const rows: AnalyticsNeverChunkRow[] = [...page.items].sort((x, y) =>
      x.chunkId.localeCompare(y.chunkId),
    );
    expect(rows).toEqual([
      {
        chunkId: "c2",
        indexName: "kb",
        sourceId: "doc-a",
        sourceTitle: null,
        version: "a1",
        inIndexSince: since,
      },
      {
        chunkId: "c4",
        indexName: "kb",
        sourceId: null,
        sourceTitle: null,
        version: null,
        inIndexSince: since,
      },
      {
        chunkId: "c5",
        indexName: "kb",
        sourceId: "doc-b",
        sourceTitle: null,
        version: "b1",
        inIndexSince: since,
      },
      {
        chunkId: "f1",
        indexName: "faq",
        sourceId: "doc-c",
        sourceTitle: null,
        version: "c1",
        inIndexSince: since,
      },
    ]);
  });

  it("pages with a cursor and rejects a cursor it did not issue", async () => {
    const seen: string[] = [];
    let cursor: string | null = null;
    let pages = 0;
    do {
      const query: string =
        cursor === null
          ? `${WINDOW}&level=chunks&limit=3`
          : `${WINDOW}&level=chunks&limit=3&cursor=${cursor}`;
      const res = await neverRetrieved(a, cookieA, query);
      const page = res.result.value?.page;
      if (page?.level !== "chunks") throw new Error("no chunk page");
      seen.push(...page.items.map((c) => c.chunkId));
      cursor = page.nextCursor;
      pages += 1;
    } while (cursor !== null);
    expect(pages).toBe(2);
    expect(seen.sort()).toEqual(["c2", "c4", "c5", "f1"]);

    const docsFirst = await neverRetrieved(a, cookieA, `${WINDOW}&limit=3`);
    expect(docsFirst.result.value?.page.items).toHaveLength(3);
    const next = docsFirst.result.value?.page.nextCursor;
    if (next === null || next === undefined) throw new Error("no cursor");
    const docsSecond = await neverRetrieved(
      a,
      cookieA,
      `${WINDOW}&limit=3&cursor=${next}`,
    );
    expect(docsSecond.result.value?.page.items).toHaveLength(1);
    expect(docsSecond.result.value?.page.nextCursor).toBeNull();

    const bad = await getRaw(
      server,
      cookieA,
      `/api/v1/environments/${a.environmentId}/data/never-retrieved?${WINDOW}&cursor=nope`,
    );
    expect(bad.status).toBe(400);
    const badRange = await getRaw(
      server,
      cookieA,
      `/api/v1/environments/${a.environmentId}/data/never-retrieved?from=${at("10:00:00")}&to=${at("09:00:00")}`,
    );
    expect(badRange.status).toBe(400);
  });

  it("never reads another environment or tenant, and answers 404 / 401 for a stranger", async () => {
    // Same tenant, other environment: its c2 is retrieved there, not in `a`.
    const other = await seedEnvironment(admin, a, "other");
    await ingest(other, [
      indexBody([
        {
          index: "kb",
          chunk: "c2",
          op: "insert",
          observedAt: at("08:00:00"),
          sourceId: "doc-a",
        },
      ]),
      retrievalBody("c2", "10:00:00"),
    ]);
    // Other tenant, same ids, everything retrieved.
    const b = await seedTenant(admin, "never-b");
    const cookieB = await seedSession(admin, b);
    await ingest(b, [
      indexBody(INDEX_EVENTS),
      ...["c1", "c2", "c3", "c4", "c5", "f1"].map((c) =>
        retrievalBody(c, "10:00:00"),
      ),
    ]);

    const same = await neverRetrieved(a, cookieA);
    expect(same.result.value?.total).toEqual({
      numerator: 4,
      denominator: 6,
      ratio: 4 / 6,
    });
    const known = await neverRetrieved(other, cookieA);
    expect(known.result.status).toBe("available");
    expect(known.result.value?.total).toEqual({
      numerator: 0,
      denominator: 1,
      ratio: 0,
    });
    // A known zero: an empty list, not an unavailable figure.
    expect(known.result.value?.page.items).toEqual([]);
    const allB = await neverRetrieved(b, cookieB);
    expect(allB.result.value?.total).toEqual({
      numerator: 0,
      denominator: 6,
      ratio: 0,
    });

    const crossTenant = await getRaw(
      server,
      cookieB,
      `/api/v1/environments/${a.environmentId}/data/never-retrieved?${WINDOW}`,
    );
    expect(crossTenant.status).toBe(404);
    const anonymous = await fetch(
      `${server.baseUrl}/api/v1/environments/${a.environmentId}/data/never-retrieved?${WINDOW}`,
    );
    expect(anonymous.status).toBe(401);
  });

  it("treats a document as retrieved when a retrieved item declares its source_id, and starts a live stretch at the re-insert", async () => {
    const t = await seedTenant(admin, "never-doc");
    const cookie = await seedSession(admin, t);
    const row = (
      chunk: string,
      op: IndexChange["op"],
      time: string,
      sourceId: string,
    ): IndexChange => ({
      index: "kb",
      chunk,
      op,
      observedAt: at(time),
      sourceId,
    });
    await ingest(t, [
      indexBody([
        row("x1", "insert", "08:00:00", "doc-x"),
        row("x2", "insert", "08:00:00", "doc-x"),
        row("y1", "insert", "07:30:00", "doc-y"),
        row("z1", "insert", "08:00:00", "doc-z"),
        row("z2", "insert", "08:00:00", "doc-z"),
        // Deleted and inserted again: live since 08:00, not since 07:00.
        row("r1", "insert", "07:00:00", "doc-y"),
        row("r1", "delete", "07:30:00", "doc-y"),
        row("r1", "insert", "08:00:00", "doc-y"),
        // Inserted and deleted at the same instant: never live.
        row("e1", "insert", "08:00:00", "doc-e"),
        row("e1", "delete", "08:00:00", "doc-e"),
      ]),
      // x1 by its id (the item declares doc-x); an id that is no chunk of the index declares doc-z.
      retrievalBody("x1", "10:00:00", DAY, "doc-x"),
      retrievalBody("other", "11:00:00", DAY, "doc-z"),
    ]);
    // Live: x1 x2 y1 z1 z2 r1 (6). Documents: doc-x and doc-z are retrieved by source_id, so only
    // doc-y (y1, r1) is listed: 2 never of 6. Retrieved ids: x1, other; 1 of 2 is an index chunk id.
    const docs = await neverRetrieved(t, cookie);
    expect(docs.result.status).toBe("partial");
    expect(docs.result.value?.total).toEqual({
      numerator: 2,
      denominator: 6,
      ratio: 2 / 6,
    });
    expect(docs.result.value?.guard.matchRate).toEqual({
      numerator: 1,
      denominator: 2,
      ratio: 1 / 2,
    });
    expect(docs.result.value?.page.items).toEqual([
      {
        sourceId: "doc-y",
        sourceTitle: null,
        indexCount: 1,
        liveChunks: 2,
        neverRetrievedChunks: 2,
        fullyNeverRetrieved: true,
        inIndexSince: "2027-01-15T07:30:00.000Z",
      },
    ]);
    // Chunks keep the chunk-id rule: never = x2 y1 z1 z2 r1 (5 of 6), oldest first (y1 07:30, then 08:00).
    const chunks = await neverRetrieved(t, cookie, `${WINDOW}&level=chunks`);
    expect(chunks.result.value?.total).toEqual({
      numerator: 5,
      denominator: 6,
      ratio: 5 / 6,
    });
    const page = chunks.result.value?.page;
    if (page?.level !== "chunks") throw new Error("no chunk page");
    expect(page.items.map((c) => [c.chunkId, c.inIndexSince])).toEqual([
      ["y1", "2027-01-15T07:30:00.000Z"],
      ...page.items
        .slice(1)
        .map((c) => [c.chunkId, "2027-01-15T08:00:00.000Z"]),
    ]);
    expect(page.items.map((c) => c.chunkId).sort()).toEqual([
      "r1",
      "x2",
      "y1",
      "z1",
      "z2",
    ]);
  });

  it("is unavailable when the retrieved ids are not chunk ids of the index", async () => {
    const t = await seedTenant(admin, "never-zero");
    const cookie = await seedSession(admin, t);
    await ingest(t, [
      indexBody([
        {
          index: "kb",
          chunk: "chunk-1",
          op: "insert",
          observedAt: at("08:00:00"),
        },
      ]),
      retrievalBody("some-other-id", "10:00:00"),
    ]);
    const res = await neverRetrieved(t, cookie);
    expect(res.result.status).toBe("unavailable");
    expect(res.result.value).toBeNull();
    expect(res.result.reason).toContain("do not match the index chunk ids");
    expect(res.result.unlockedBy).toContain("document.id");
  });

  it("is unavailable, with null figures and what unlocks it, without retrieval ids or index writes", async () => {
    // Agent turns only: both signals are missing.
    const bare = await seedTenant(admin, "never-s1");
    const cookieBare = await seedSession(admin, bare);
    await ingest(bare, [agentOnlyBody("10:00:00")]);
    const none = await neverRetrieved(bare, cookieBare);
    expect(none.result.status).toBe("unavailable");
    expect(none.result.value).toBeNull();
    expect(none.result.unlockedBy).toContain("Retrieval with IDs");
    expect(none.result.unlockedBy).toContain("Index writes");
    // The guide section of the first missing signal (retrieval ids).
    expect(none.result.docsPath).toBe(
      "https://docs.ctxflow.sh/instrument/retrieval/#a-complete-rag-turn",
    );

    // Retrieval with ids but no index writes: only index writes is missing.
    const noIndex = await seedTenant(admin, "never-no-index-writes");
    const cookieNoIndex = await seedSession(admin, noIndex);
    await ingest(noIndex, [retrievalBody("c1", "10:00:00")]);
    const indexWrites = await neverRetrieved(noIndex, cookieNoIndex);
    expect(indexWrites.result.status).toBe("unavailable");
    expect(indexWrites.result.value).toBeNull();
    expect(indexWrites.result.unlockedBy).toContain("Index writes");
    expect(indexWrites.result.unlockedBy).not.toContain("Retrieval with IDs");
    expect(indexWrites.result.docsPath).toBe(
      "https://docs.ctxflow.sh/instrument/ingestion/",
    );

    // Index events but no retrieval with ids: only retrieval ids is missing.
    const noRetrieval = await seedTenant(admin, "never-no-retrieval-ids");
    const cookieNoRetrieval = await seedSession(admin, noRetrieval);
    await ingest(noRetrieval, [indexBody(INDEX_EVENTS)]);
    const retrievalIds = await neverRetrieved(noRetrieval, cookieNoRetrieval);
    expect(retrievalIds.result.status).toBe("unavailable");
    expect(retrievalIds.result.value).toBeNull();
    expect(retrievalIds.result.unlockedBy).toContain("Retrieval with IDs");
    expect(retrievalIds.result.unlockedBy).not.toContain("Index writes");
  });
});

describe("capabilities (GET .../capabilities): collected, state, unlocks, docsPath", () => {
  it("says what each signal is, whether this version collects it and what it unlocks", async () => {
    const t = await seedTenant(admin, "caps-a");
    const cookie = await seedSession(admin, t);
    await ingest(t, [indexBody(INDEX_EVENTS), retrievalBody("c1", "10:00:00")]);
    const caps = await capabilities(t, cookie);
    expect(caps.signals.map((s) => s.signal)).toEqual([
      "agent-turns",
      "identity",
      "tools",
      "retrieval-ids",
      "item-metadata",
      "item-hash",
      "usage",
      "ingestion",
      "index-writes",
      "source-reads",
      "target-system",
    ]);

    // The fields that were already there keep their meaning.
    const s1 = signalOf(caps, "agent-turns");
    expect(s1.present).toBe(true);
    expect(s1.lastSeen).toBe("2027-01-15T09:59:59.000Z");
    expect(s1.unlockedBy).toBeNull();
    expect(s1.state).toBe("active");
    expect(s1.collected).toBe(true);
    expect(s1.docsPath).toBeNull();
    expect(s1.stoppedDaysAgo).toBeNull();

    const indexWrites = signalOf(caps, "index-writes");
    expect(indexWrites).toMatchObject({
      present: true,
      state: "active",
      collected: true,
      emitsOnChange: true,
      unlockedBy: null,
      stoppedDaysAgo: null,
    });
    expect(indexWrites.unlocks).toContainEqual({
      kind: "view",
      id: "never-retrieved",
      label: "Never retrieved",
    });

    const retrievalIds = signalOf(caps, "retrieval-ids");
    expect(retrievalIds.unlocks).toContainEqual({
      kind: "view",
      id: "never-retrieved",
      label: "Never retrieved",
    });
    expect(retrievalIds.unlocks.map((u) => u.id)).toContain("stale-context");

    // Collected but never seen: the integration and the guide section.
    const sourceReads = signalOf(caps, "source-reads");
    expect(sourceReads).toMatchObject({
      present: false,
      state: "never_seen",
      collected: true,
      firstSeen: null,
      lastSeen: null,
      emitsOnChange: true,
      docsPath: "https://docs.ctxflow.sh/instrument/ingestion/",
    });
    expect(sourceReads.unlockedBy).toContain("ingest.parse");
    expect(sourceReads.unlocks.map((u) => u.id)).toContain("stale-context");

    // usage, ingestion and target system are never recorded by this version: no unlock that cannot happen.
    for (const id of ["usage", "ingestion", "target-system"]) {
      const s = signalOf(caps, id);
      expect(s).toMatchObject({
        present: false,
        state: "not_collected",
        collected: false,
        docsPath: null,
        stoppedDaysAgo: null,
      });
      expect(s.unlockedBy).toContain("Not collected by this version");
    }
  });

  it("marks identity to item content hash as stopped when they were last seen over 7 days before the last turn", async () => {
    const t = await seedTenant(admin, "caps-stopped");
    const cookie = await seedSession(admin, t);
    // Turn 1 (2027-01-01) has identity, a tool call and a retrieval; turn 2 (2027-01-15) is an agent span only.
    await ingest(t, [
      retrievalBody("c1", "10:00:00", "2027-01-01"),
      agentOnlyBody("10:00:00", "2027-01-15"),
    ]);
    const caps = await capabilities(t, cookie);
    expect(signalOf(caps, "agent-turns")).toMatchObject({
      state: "active",
      stoppedDaysAgo: null,
    });
    for (const id of ["identity", "tools", "retrieval-ids"]) {
      const s = signalOf(caps, id);
      // Turn 2 starts 14 days and 1 s after turn 1: 14 whole days.
      expect(s).toMatchObject({
        present: true,
        state: "stopped",
        lastSeen: "2027-01-01T09:59:59.000Z",
        collected: true,
      });
      expect(s.stoppedDaysAgo).toBe(14);
      // Still present (the metrics keep their availability): unlockedBy stays null, as before.
      expect(s.unlockedBy).toBeNull();
    }
    expect(signalOf(caps, "tools").docsPath).toBe(
      "https://docs.ctxflow.sh/instrument/retrieval/#a-complete-rag-turn",
    );
    // Never sent: not stopped.
    expect(signalOf(caps, "item-metadata")).toMatchObject({
      present: false,
      state: "never_seen",
      stoppedDaysAgo: null,
    });
  });

  it("keeps a signal active when its last event is within 7 days of the last turn", async () => {
    const t = await seedTenant(admin, "caps-recent");
    const cookie = await seedSession(admin, t);
    await ingest(t, [
      retrievalBody("c1", "10:00:00", "2027-01-10"),
      agentOnlyBody("10:00:00", "2027-01-15"),
    ]);
    const caps = await capabilities(t, cookie);
    for (const id of ["identity", "tools", "retrieval-ids"]) {
      expect(signalOf(caps, id)).toMatchObject({
        state: "active",
        stoppedDaysAgo: null,
        unlockedBy: null,
      });
    }
  });

  it("never marks index writes or source reads as stopped: index and source events arrive only on changes", async () => {
    const t = await seedTenant(admin, "caps-events");
    const cookie = await seedSession(admin, t);
    await ingest(t, [
      indexBody(INDEX_EVENTS),
      agentOnlyBody("10:00:00", "2027-02-20"),
    ]);
    const indexWrites = signalOf(await capabilities(t, cookie), "index-writes");
    // Its last event is 36 days before the last turn.
    expect(indexWrites).toMatchObject({
      state: "active",
      stoppedDaysAgo: null,
    });
  });
});

describe("never-retrieved range (POST /v1/traces, GET .../data/never-retrieved?from&to)", () => {
  let t: Tenant;
  let cookie: string;
  /** The ledger stamps `received_at` on its own clock: the fixture is built on it, not on `DAY`. */
  let tStart: string;
  let tMid: string;
  let beforeIndex: string;
  const pause = () => new Promise((resolve) => setTimeout(resolve, 50));

  beforeAll(async () => {
    t = await seedTenant(admin, "never-range");
    cookie = await seedSession(admin, t);
    const base = Date.now();
    // The events of `INDEX_EVENTS` moved to the hours before now: 08:00 -> base - 3 h, 08:30 -> base - 2.5 h.
    const shift = (iso: string) =>
      new Date(
        base - 3 * 3_600_000 + (Date.parse(iso) - Date.parse(at("08:00:00"))),
      ).toISOString();
    beforeIndex = new Date(base - 4 * 3_600_000).toISOString();
    await ingest(t, [
      indexBody(
        INDEX_EVENTS.map((e) => ({ ...e, observedAt: shift(e.observedAt) })),
      ),
    ]);
    await pause();
    tStart = new Date().toISOString();
    await pause();
    await ingest(t, [retrievalBody("c1", "10:00:00")]);
    await pause();
    tMid = new Date().toISOString();
    await pause();
    await ingest(t, [
      retrievalBody("c3", "11:00:00"),
      retrievalBody("ghost", "11:30:00"),
    ]);
  });

  it("applies the range: a chunk deleted before `from` is not live in it, and retrievals received outside it do not count", async () => {
    // From `tStart` (after the index events and before every retrieval): c5 was deleted before it,
    // so live = c1 c2 c3 c4 f1 (5). Retrieved in range: c1, c3, ghost. Never: c2 c4 f1 (3).
    const farTo = "2100-01-01T00:00:00.000Z";
    const from = await neverRetrieved(t, cookie, `from=${tStart}&to=${farTo}`);
    expect(from.range.from).toBe(tStart);
    expect(from.range.to).toBe(farTo);
    expect(from.range.label).toBe(
      `${tStart.slice(0, 10)} ${tStart.slice(11, 16)} UTC to 2100-01-01`,
    );
    // A half window is not a range: both bounds are required.
    for (const half of [`from=${tStart}`, `to=${tMid}`]) {
      const res = await getRaw(
        server,
        cookie,
        `/api/v1/environments/${t.environmentId}/data/never-retrieved?${half}`,
      );
      expect([half, res.status]).toEqual([half, 400]);
    }
    expect(from.result.value?.total).toEqual({
      numerator: 3,
      denominator: 5,
      ratio: 3 / 5,
    });

    // To `tMid` (exclusive): only c1 was retrieved, and its id is in the index (1 of 1), so the
    // figure is available. Live before it: c1 c2 c3 c4 c5 f1 (6); never: c2 c3 c4 c5 f1 (5).
    const to = await neverRetrieved(
      t,
      cookie,
      `from=1970-01-01T00:00:00Z&to=${tMid}`,
    );
    expect(to.result.status).toBe("available");
    expect(to.result.reason).toBeNull();
    expect(to.result.value?.guard.complete).toBe(true);
    expect(to.result.value?.guard.matchRate).toEqual({
      numerator: 1,
      denominator: 1,
      ratio: 1,
    });
    expect(to.result.value?.total).toEqual({
      numerator: 5,
      denominator: 6,
      ratio: 5 / 6,
    });
  });

  it("is unavailable, with no figure, when no chunk is live in the range", async () => {
    const res = await neverRetrieved(
      t,
      cookie,
      `from=1970-01-01T00:00:00Z&to=${beforeIndex}`,
    );
    expect(res.result.status).toBe("unavailable");
    expect(res.result.value).toBeNull();
    expect(res.result.reason).toContain("No live chunks");
    expect(res.result.unlockedBy).toBeNull();
  });
});

import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  getJson,
  getRaw,
  postTraces,
  startServer,
  waitNormalized,
  type RunningServer,
} from "./harness.ts";
import {
  seedEnvironment,
  seedSession,
  seedTenant,
  type Tenant,
} from "./seed.ts";
import type {
  EnvironmentCapabilities,
  SignalCapability,
} from "../../shared/capabilities";
import type {
  NeverChunkRow,
  NeverDocumentRow,
  NeverRetrieved,
} from "../../shared/data-views";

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

/** One `index.change` event of the index observer: the chunk and its C1. */
interface IndexChange {
  index: string;
  chunk: string;
  op: "insert" | "update" | "delete";
  observedAt: string;
  sourceId?: string;
  sourceVersion?: string;
}

/** OTLP request with the `index.change` spans of `events` (baseline `resync`, level N2). */
function indexBody(events: IndexChange[]) {
  return {
    resourceSpans: [
      {
        resource: {
          attributes: [attribute("service.name", "ctxflow-edge-worker")],
        },
        scopeSpans: [
          {
            scope: { name: "ctxflow.edge.observe" },
            spans: events.map((e) => {
              const id = uniqueId();
              const attrs: Record<string, Attr> = {
                "ctxflow.observe.level": "N2",
                "ctxflow.observe.op": e.op,
                "ctxflow.observe.observed_at": e.observedAt,
                "ctxflow.observe.poll_interval_s": 10,
                "ctxflow.observe.event_id": `ev-${id}`,
                "ctxflow.observe.resync": true,
                "ctxflow.observe.index": e.index,
                "ctxflow.observe.chunk_id": e.chunk,
                ...(e.sourceId === undefined
                  ? {}
                  : { "ctxflow.source_id": e.sourceId }),
                ...(e.sourceVersion === undefined
                  ? {}
                  : { "ctxflow.source_version": e.sourceVersion }),
              };
              return {
                traceId: id.padStart(32, "b"),
                spanId: id,
                parentSpanId: "",
                name: "index.change",
                kind: 1,
                startTimeUnixNano: nano(DAY, "09:00:00"),
                endTimeUnixNano: nano(DAY, "09:00:00"),
                attributes: Object.entries(attrs).map(([k, v]) =>
                  attribute(k, v),
                ),
                status: { code: 0 },
              };
            }),
          },
        ],
      },
    ],
  };
}

/** A turn that searches and gets one scored chunk; the turn starts one second before `time`. */
function retrievalBody(
  chunk: string,
  time: string,
  day = DAY,
  sourceId?: string,
) {
  const trace = `7${(++counter).toString().padStart(31, "0")}`;
  const identity = { "session.id": `s-${trace}`, "user.id": "u-1" };
  const span = (
    id: string,
    name: string,
    kind: number,
    from: number,
    to: number,
    attrs: Record<string, Attr>,
    parent = "",
  ) => ({
    traceId: trace,
    spanId: id,
    parentSpanId: parent,
    name,
    kind,
    startTimeUnixNano: nano(day, time, from),
    endTimeUnixNano: nano(day, time, to),
    attributes: Object.entries(attrs).map(([k, v]) => attribute(k, v)),
    status: { code: 0 },
  });
  const turn = `a${trace.slice(1, 16)}`;
  const call = `b${trace.slice(1, 16)}`;
  const mcp = `c${trace.slice(1, 16)}`;
  const retrieval = `d${trace.slice(1, 16)}`;
  return {
    resourceSpans: [
      {
        resource: { attributes: [attribute("service.name", "golden-agent")] },
        scopeSpans: [
          {
            scope: { name: "ctxflow-otel" },
            spans: [
              span(turn, "agent.turn", 1, -1000, 3000, identity),
              span(
                call,
                "agent.tool_call",
                1,
                0,
                2000,
                {
                  ...identity,
                  "tool.name": "search",
                  "ctxflow.tool.status": "OK",
                },
                turn,
              ),
              span(
                mcp,
                "mcp.tool search",
                2,
                100,
                1900,
                { "tool.name": "search", "ctxflow.action.status": "OK" },
                call,
              ),
              span(
                retrieval,
                "retrieval",
                1,
                200,
                1800,
                {
                  "retrieval.documents.0.document.id": chunk,
                  "retrieval.documents.0.document.score": 0.9,
                  ...(sourceId === undefined
                    ? {}
                    : {
                        "retrieval.documents.0.document.metadata":
                          JSON.stringify({ "ctxflow.source_id": sourceId }),
                      }),
                },
                mcp,
              ),
            ],
          },
        ],
      },
    ],
  };
}

/** A turn with an agent span only (S1): no identity, no tool, no retrieval. */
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
                attributes: [],
                status: { code: 0 },
              },
            ],
          },
        ],
      },
    ],
  };
}

/** Posts the bodies one by one and waits for the normalizer. */
async function ingest(tenant: Tenant, bodies: unknown[]): Promise<void> {
  for (const body of bodies) {
    expect((await postTraces(server, tenant.secret, body)).status).toBe(200);
  }
  await waitNormalized(admin, tenant);
}

/** `GET .../data/never-retrieved` as the signed-in user. */
function neverRetrieved(
  tenant: Tenant,
  cookie: string,
  query = "",
): Promise<NeverRetrieved> {
  return getJson<NeverRetrieved>(
    server,
    cookie,
    `/api/environments/${tenant.environmentId}/data/never-retrieved${query}`,
  );
}

function capabilities(
  tenant: Tenant,
  cookie: string,
): Promise<EnvironmentCapabilities> {
  return getJson<EnvironmentCapabilities>(
    server,
    cookie,
    `/api/environments/${tenant.environmentId}/capabilities`,
  );
}

function signalOf(
  caps: EnvironmentCapabilities,
  signal: string,
): SignalCapability {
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

const bySource = (a: NeverDocumentRow, b: NeverDocumentRow) =>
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
      from: null,
      to: null,
      defaulted: false,
      label: "All time",
    });
    // Live in the range: c1 c2 c3 c4 c5 f1 (6). Retrieved: c1, c3. Never: c2 c4 c5 f1 (4).
    // Retrieved ids: c1, c3, ghost; 2 of 3 are chunk ids of the index. S4: 3 of 3 retrievals.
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
    expect(content.guard.s4Coverage).toEqual({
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

    const chunks = await neverRetrieved(a, cookieA, "?level=chunks");
    const page = chunks.result.value?.page;
    if (page?.level !== "chunks") throw new Error("no chunk page");
    const rows: NeverChunkRow[] = [...page.items].sort((x, y) =>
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
          ? "?level=chunks&limit=3"
          : `?level=chunks&limit=3&cursor=${cursor}`;
      const res = await neverRetrieved(a, cookieA, query);
      const page = res.result.value?.page;
      if (page?.level !== "chunks") throw new Error("no chunk page");
      seen.push(...page.items.map((c) => c.chunkId));
      cursor = page.nextCursor;
      pages += 1;
    } while (cursor !== null);
    expect(pages).toBe(2);
    expect(seen.sort()).toEqual(["c2", "c4", "c5", "f1"]);

    const docsFirst = await neverRetrieved(a, cookieA, "?limit=3");
    expect(docsFirst.result.value?.page.items).toHaveLength(3);
    const next = docsFirst.result.value?.page.nextCursor;
    if (next === null || next === undefined) throw new Error("no cursor");
    const docsSecond = await neverRetrieved(
      a,
      cookieA,
      `?limit=3&cursor=${next}`,
    );
    expect(docsSecond.result.value?.page.items).toHaveLength(1);
    expect(docsSecond.result.value?.page.nextCursor).toBeNull();

    const bad = await getRaw(
      server,
      cookieA,
      `/api/environments/${a.environmentId}/data/never-retrieved?cursor=nope`,
    );
    expect(bad.status).toBe(400);
    const badRange = await getRaw(
      server,
      cookieA,
      `/api/environments/${a.environmentId}/data/never-retrieved?from=${at("10:00:00")}&to=${at("09:00:00")}`,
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
      `/api/environments/${a.environmentId}/data/never-retrieved`,
    );
    expect(crossTenant.status).toBe(404);
    const anonymous = await fetch(
      `${server.baseUrl}/api/environments/${a.environmentId}/data/never-retrieved`,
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
    const chunks = await neverRetrieved(t, cookie, "?level=chunks");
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

  it("is unavailable, with null figures and what unlocks it, without S4 or S9", async () => {
    // S1 only: both signals are missing.
    const bare = await seedTenant(admin, "never-s1");
    const cookieBare = await seedSession(admin, bare);
    await ingest(bare, [agentOnlyBody("10:00:00")]);
    const none = await neverRetrieved(bare, cookieBare);
    expect(none.result.status).toBe("unavailable");
    expect(none.result.value).toBeNull();
    expect(none.result.unlockedBy).toContain("S4 Retrieval with ids");
    expect(none.result.unlockedBy).toContain("S9 Index writes");
    // The guide section of the first missing signal (S4).
    expect(none.result.docsPath).toBe(
      "https://docs.ctxflow.sh/instrument/retrieval/#a-complete-rag-turn",
    );

    // Retrieval with ids but no index writes: only S9 is missing.
    const noIndex = await seedTenant(admin, "never-no-s9");
    const cookieNoIndex = await seedSession(admin, noIndex);
    await ingest(noIndex, [retrievalBody("c1", "10:00:00")]);
    const s9 = await neverRetrieved(noIndex, cookieNoIndex);
    expect(s9.result.status).toBe("unavailable");
    expect(s9.result.value).toBeNull();
    expect(s9.result.unlockedBy).toContain("S9 Index writes");
    expect(s9.result.unlockedBy).not.toContain("S4");
    expect(s9.result.docsPath).toBe(
      "https://docs.ctxflow.sh/instrument/ingestion/",
    );

    // Index observer but no retrieval with ids: only S4 is missing.
    const noRetrieval = await seedTenant(admin, "never-no-s4");
    const cookieNoRetrieval = await seedSession(admin, noRetrieval);
    await ingest(noRetrieval, [indexBody(INDEX_EVENTS)]);
    const s4 = await neverRetrieved(noRetrieval, cookieNoRetrieval);
    expect(s4.result.status).toBe("unavailable");
    expect(s4.result.value).toBeNull();
    expect(s4.result.unlockedBy).toContain("S4 Retrieval with ids");
    expect(s4.result.unlockedBy).not.toContain("S9");
  });
});

describe("capabilities (GET .../capabilities): collected, state, unlocks, docsPath", () => {
  it("says what each signal is, whether this version collects it and what it unlocks", async () => {
    const t = await seedTenant(admin, "caps-a");
    const cookie = await seedSession(admin, t);
    await ingest(t, [indexBody(INDEX_EVENTS), retrievalBody("c1", "10:00:00")]);
    const caps = await capabilities(t, cookie);
    expect(caps.signals.map((s) => s.signal)).toEqual([
      "S1",
      "S2",
      "S3",
      "S4",
      "S5",
      "S6",
      "S7",
      "S8",
      "S9",
      "S10",
      "S11",
    ]);

    // The fields that were already there keep their meaning.
    const s1 = signalOf(caps, "S1");
    expect(s1.present).toBe(true);
    expect(s1.lastSeen).toBe("2027-01-15T09:59:59.000Z");
    expect(s1.unlockedBy).toBeNull();
    expect(s1.state).toBe("active");
    expect(s1.collected).toBe(true);
    expect(s1.docsPath).toBeNull();
    expect(s1.stoppedDaysAgo).toBeNull();

    const s9 = signalOf(caps, "S9");
    expect(s9).toMatchObject({
      present: true,
      state: "active",
      collected: true,
      emitsOnChange: true,
      unlockedBy: null,
      stoppedDaysAgo: null,
    });
    expect(s9.unlocks).toContainEqual({
      kind: "view",
      id: "never-retrieved",
      label: "Never retrieved",
    });

    const s4 = signalOf(caps, "S4");
    expect(s4.unlocks).toContainEqual({
      kind: "view",
      id: "never-retrieved",
      label: "Never retrieved",
    });
    expect(s4.unlocks.map((u) => u.id)).toContain("C6");

    // Collected but never seen: the integration and the guide section.
    const s10 = signalOf(caps, "S10");
    expect(s10).toMatchObject({
      present: false,
      state: "never_seen",
      collected: true,
      firstSeen: null,
      lastSeen: null,
      emitsOnChange: true,
      docsPath: "https://docs.ctxflow.sh/instrument/ingestion/",
    });
    expect(s10.unlockedBy).toContain("ingest.parse");
    expect(s10.unlocks.map((u) => u.id)).toContain("C6");

    // S7, S8 and S11 are never recorded by this version: no unlock that cannot happen.
    for (const id of ["S7", "S8", "S11"]) {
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

  it("marks S2-S6 as stopped when they were last seen over 7 days before the last turn", async () => {
    const t = await seedTenant(admin, "caps-stopped");
    const cookie = await seedSession(admin, t);
    // Turn 1 (2027-01-01) has identity, a tool call and a retrieval; turn 2 (2027-01-15) is an agent span only.
    await ingest(t, [
      retrievalBody("c1", "10:00:00", "2027-01-01"),
      agentOnlyBody("10:00:00", "2027-01-15"),
    ]);
    const caps = await capabilities(t, cookie);
    expect(signalOf(caps, "S1")).toMatchObject({
      state: "active",
      stoppedDaysAgo: null,
    });
    for (const id of ["S2", "S3", "S4"]) {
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
    expect(signalOf(caps, "S3").docsPath).toBe(
      "https://docs.ctxflow.sh/instrument/retrieval/#a-complete-rag-turn",
    );
    // Never sent: not stopped.
    expect(signalOf(caps, "S5")).toMatchObject({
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
    for (const id of ["S2", "S3", "S4"]) {
      expect(signalOf(caps, id)).toMatchObject({
        state: "active",
        stoppedDaysAgo: null,
        unlockedBy: null,
      });
    }
  });

  it("never marks S9 or S10 as stopped: an observer sends events only on changes", async () => {
    const t = await seedTenant(admin, "caps-observer");
    const cookie = await seedSession(admin, t);
    await ingest(t, [
      indexBody(INDEX_EVENTS),
      agentOnlyBody("10:00:00", "2027-02-20"),
    ]);
    const s9 = signalOf(await capabilities(t, cookie), "S9");
    // Its last event is 36 days before the last turn.
    expect(s9).toMatchObject({ state: "active", stoppedDaysAgo: null });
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
    const from = await neverRetrieved(t, cookie, `?from=${tStart}`);
    expect(from.range.from).toBe(tStart);
    expect(from.range.to).toBeNull();
    expect(from.range.label).toBe(
      `${tStart.slice(0, 10)} ${tStart.slice(11, 16)} UTC to now`,
    );
    expect(from.result.value?.total).toEqual({
      numerator: 3,
      denominator: 5,
      ratio: 3 / 5,
    });

    // To `tMid` (exclusive): only c1 was retrieved, and its id is in the index (1 of 1), so the
    // figure is available. Live before it: c1 c2 c3 c4 c5 f1 (6); never: c2 c3 c4 c5 f1 (5).
    const to = await neverRetrieved(t, cookie, `?to=${tMid}`);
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
    const res = await neverRetrieved(t, cookie, `?to=${beforeIndex}`);
    expect(res.result.status).toBe("unavailable");
    expect(res.result.value).toBeNull();
    expect(res.result.reason).toContain("No live chunks");
    expect(res.result.unlockedBy).toBeNull();
  });
});

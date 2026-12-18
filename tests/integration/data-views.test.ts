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
import { stringList } from "./pipeline-spans.ts";
import * as fx from "./reads-fixtures.ts";
import { seedWorld, snapshotTenant, type World } from "./world.ts";
import type { z } from "zod";
import { signalGuidePath } from "../../shared/docs";
import { RETRIEVAL_IDS_UNLOCK } from "../../shared/data-views";
import {
  zAnalyticsDeliveredBody,
  zAnalyticsIndexHealthBody,
  zAnalyticsNeverRetrievedBody,
  zAnalyticsRecordVersionsPage,
  zAnalyticsRecordsRead,
  zAnalyticsSourceFreshnessBody,
} from "../../app/src/generated/api/zod.gen";
import type {
  AnalyticsIndexHealthBody,
  AnalyticsSourceFreshnessBody,
  AnalyticsSourceRowBody,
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

// ---------------------------------------------------------------------------------------------
// Fixture helpers (shared by the data view tests of this file)
// ---------------------------------------------------------------------------------------------

type Attr = string | number | boolean;

function attribute(key: string, value: Attr) {
  if (typeof value === "string") return { key, value: { stringValue: value } };
  if (typeof value === "boolean") return { key, value: { boolValue: value } };
  return Number.isInteger(value)
    ? { key, value: { intValue: String(value) } }
    : { key, value: { doubleValue: value } };
}

/** Day of the fixture (in the past: "now" figures are read at the `to` of the query). */
const DAY = "2026-10-20";
const NEXT_DAY = "2026-10-21";
/** The range every read of the main scenario uses: both days, `to` exclusive. */
const RANGE = "from=2026-10-20T00:00:00.000Z&to=2026-10-22T00:00:00.000Z";
const TO = "2026-10-22T00:00:00.000Z";

/** An index or source event; `kind` picks the span name (`index.change` or `source.version`). */
interface Observed {
  kind: "index" | "source";
  /** `index.change`: index name; `source.version`: source name. */
  name: string;
  /** Chunk id (index) or source id (source). */
  key: string;
  op: "insert" | "update" | "delete";
  /** `HH:MM:SS` of `day`. */
  at: string;
  day?: string;
  level?: "N1" | "N2";
  resync?: boolean;
  /** `ctxflow.source_hash`: the declared source hash of a chunk, or the hash of a source (`content-hashes`). */
  hash?: string;
  /** Index events: declared source `source_id`, `source_version`, `id_mode` and the chunk `text_hash`. */
  sourceId?: string;
  sourceVersion?: string;
  idMode?: "default" | "deterministic";
  textHash?: string;
  /** `ctxflow.observe.version` (ETag or mtime of a versions-only source). */
  version?: string;
}

let spanCounter = 0;
/** A unique 16-hex span id. */
const spanId = () => (++spanCounter).toString(16).padStart(16, "0");

/**
 * OTLP request with the ingestion spans of `events`: an index write is `ingest.upsert` (or
 * `ingest.delete`) with its chunk id; a source read is `ingest.parse`; a source delete is an
 * `ingest.delete` with no chunk ids. The span ends at the event time.
 */
function ingestionBody(events: Observed[]) {
  const services = [...new Set(events.map((e) => e.name))];
  return {
    resourceSpans: services.map((service) => ({
      resource: { attributes: [attribute("service.name", service)] },
      scopeSpans: [
        {
          scope: { name: "ctxflow-otel" },
          spans: events
            .filter((e) => e.name === service)
            .map((e) => {
              const id = spanId();
              const when = `${e.day ?? DAY}T${e.at}.000000Z`;
              const operation =
                e.op === "delete"
                  ? "delete"
                  : e.kind === "index"
                    ? "upsert"
                    : "parse";
              const nano = String(BigInt(Date.parse(when)) * 1_000_000n);
              return {
                traceId: id.padStart(32, "b"),
                spanId: id,
                parentSpanId: "",
                name: `ingest.${operation}`,
                kind: 1,
                startTimeUnixNano: String(BigInt(nano) - 1_000_000_000n),
                endTimeUnixNano: nano,
                attributes: [
                  attribute("ctxflow.ingest.operation", operation),
                  ...(e.kind === "index"
                    ? [
                        ...(e.sourceId === undefined
                          ? []
                          : [attribute("ctxflow.source_id", e.sourceId)]),
                        ...(e.sourceVersion === undefined
                          ? []
                          : [
                              attribute(
                                "ctxflow.source_version",
                                e.sourceVersion,
                              ),
                            ]),
                        ...(e.hash === undefined || e.op === "delete"
                          ? []
                          : [attribute("ctxflow.source_hash", e.hash)]),
                        ...(e.idMode === undefined
                          ? []
                          : [attribute("ctxflow.id_mode", e.idMode)]),
                        stringList("ctxflow.chunks.ids", [e.key]),
                        ...(e.textHash === undefined
                          ? []
                          : [
                              stringList("ctxflow.chunks.text_hashes", [
                                e.textHash,
                              ]),
                            ]),
                      ]
                    : [
                        attribute("ctxflow.source_id", e.key),
                        ...(e.hash === undefined
                          ? []
                          : [attribute("ctxflow.source_hash", e.hash)]),
                        ...(e.version === undefined
                          ? []
                          : [attribute("ctxflow.source_version", e.version)]),
                      ]),
                ],
                status: { code: 0 },
              };
            }),
        },
      ],
    })),
  };
}

/** Posts the index and source `events` of an environment. */
async function ingestEvents(tenant: Tenant, events: Observed[]): Promise<void> {
  const res = await postTraces(server, tenant.secret, ingestionBody(events));
  expect(res.status).toBe(200);
}

/** An index event of the main scenario (index `kb-main` unless `name` says otherwise). */
function idx(
  key: string,
  op: Observed["op"],
  at: string,
  rest: Partial<Observed> = {},
): Observed {
  return { kind: "index", name: "kb-main", key, op, at, ...rest };
}

/** A source event of the main scenario (source `kb-git` unless `name` says otherwise). */
function src(
  key: string,
  op: Observed["op"],
  at: string,
  rest: Partial<Observed> = {},
): Observed {
  return { kind: "source", name: "kb-git", key, op, at, ...rest };
}

/** Declared source of a chunk of the main scenario. */
function declaredSource(
  doc: string,
  hash: string,
  text: string,
  idMode: "default" | "deterministic" = "default",
  version = "v1",
): Partial<Observed> {
  return {
    sourceId: doc,
    sourceVersion: version,
    hash,
    textHash: text,
    idMode,
  };
}

/** A sha256-looking hash from a short label. */
const h = (label: string): string => label.padEnd(64, "0").slice(0, 64);

const HA1 = h("a1");
const HB1 = h("b1");
const HB2 = h("b2");
const HC1 = h("c1");
const HC2 = h("c2");
const HD1 = h("d1");
const HE1 = h("e1");
const HG1 = h("91");
const HH1 = h("81");

/**
 * The main scenario, every time at 2026-10-20 (UTC) unless a `day` is set, polls every 10 s. The
 * snapshot poller (observer) diffs snapshots: a chunk that keeps its id through a re-ingestion emits no event, only
 * a chunk whose id changes shows up (a delete and an insert).
 *
 * Index writes, `kb-main` and `faq`:
 *   08:00:00 inserts c1, c2, c14 (doc/a), c3 (doc/b), c4 (no declared source), c5, c11 (doc/c, id_mode
 *     deterministic), c7 (doc/e), c9 (doc/g), c10 (doc/h, a resync baseline); `faq`: c6 (doc/d)
 *   09:00:00 re-ingestion of doc/a and doc/c: deletes c1 and c5 (no declared source: it comes from their
 *     previous event); 09:00:10 inserts c1x and c5b (same text, new ids). c2, c14 and c11 keep
 *     their ids and emit nothing.
 *   10:00:00 update c4; 11:00:40 delete c7; next day 08:00:00 update c3 (doc/b, version 2)
 * Source reads, `kb-git` (and `wiki` for the versions-only one), all content-hashes unless said:
 *   a insert 07:59:00; b insert 07:59:30, update next day 07:58:00; c insert 07:59:50, update
 *   09:30:00 (the index never gets it); d insert 08:00:30; e insert 07:59:00, delete 11:00:00;
 *   f insert 08:00:00 at versions-only (no hash); g insert 07:59:00, delete 12:00:00 (chunk c9 stays);
 *   h insert 08:00:00 as a resync baseline.
 */
const INDEX_EVENTS: Observed[] = [
  idx("c1", "insert", "08:00:00", declaredSource("doc/a", HA1, "t1")),
  idx("c2", "insert", "08:00:00", declaredSource("doc/a", HA1, "t2")),
  idx("c14", "insert", "08:00:00", declaredSource("doc/a", HA1, "t14")),
  idx("c3", "insert", "08:00:00", declaredSource("doc/b", HB1, "t3")),
  idx("c4", "insert", "08:00:00", { textHash: "t4" }),
  idx(
    "c5",
    "insert",
    "08:00:00",
    declaredSource("doc/c", HC1, "t5", "deterministic"),
  ),
  idx(
    "c11",
    "insert",
    "08:00:00",
    declaredSource("doc/c", HC1, "t11", "deterministic"),
  ),
  idx("c7", "insert", "08:00:00", declaredSource("doc/e", HE1, "t7")),
  idx("c9", "insert", "08:00:00", declaredSource("doc/g", HG1, "t9")),
  idx("c10", "insert", "08:00:00", {
    ...declaredSource("doc/h", HH1, "t10"),
    resync: true,
  }),
  idx("c6", "insert", "08:00:00", {
    name: "faq",
    ...declaredSource("doc/d", HD1, "t6"),
  }),
  idx("c1", "delete", "09:00:00"),
  idx("c5", "delete", "09:00:00"),
  idx("c1x", "insert", "09:00:10", declaredSource("doc/a", HA1, "t1")),
  idx(
    "c5b",
    "insert",
    "09:00:10",
    declaredSource("doc/c", HC1, "t5", "deterministic"),
  ),
  idx("c4", "update", "10:00:00", { textHash: "t4b" }),
  idx("c7", "delete", "11:00:40"),
  idx("c3", "update", "08:00:00", {
    day: NEXT_DAY,
    ...declaredSource("doc/b", HB2, "t3b", "default", "v2"),
  }),
];
const SOURCE_EVENTS: Observed[] = [
  src("doc/a", "insert", "07:59:00", { hash: HA1 }),
  src("doc/b", "insert", "07:59:30", { hash: HB1 }),
  src("doc/b", "update", "07:58:00", { day: NEXT_DAY, hash: HB2 }),
  src("doc/c", "insert", "07:59:50", { hash: HC1 }),
  src("doc/c", "update", "09:30:00", { hash: HC2 }),
  src("doc/d", "insert", "08:00:30", { hash: HD1 }),
  src("doc/e", "insert", "07:59:00", { hash: HE1 }),
  src("doc/e", "delete", "11:00:00"),
  src("doc/f", "insert", "08:00:00", {
    name: "wiki",
    level: "N1",
    version: "1731923400123456789:48211",
  }),
  src("doc/g", "insert", "07:59:00", { hash: HG1 }),
  src("doc/g", "delete", "12:00:00"),
  src("doc/h", "insert", "08:00:00", { hash: HH1, resync: true }),
];

/** A tenant with its signed-in session. */
interface Account {
  tenant: Tenant;
  cookie: string;
}

async function account(label: string): Promise<Account> {
  const tenant = await seedTenant(admin, label);
  return { tenant, cookie: await seedSession(admin, tenant) };
}

const indexHealthPath = (a: Account, query = RANGE): string =>
  `/api/v1/environments/${a.tenant.environmentId}/data/index-health?${query}`;
const sourcesPath = (a: Account, query = RANGE): string =>
  `/api/v1/environments/${a.tenant.environmentId}/data/sources?${query}`;

const readIndexHealth = (a: Account, query?: string) =>
  getJson<AnalyticsIndexHealthBody>(
    server,
    a.cookie,
    indexHealthPath(a, query),
  );
const readSources = (a: Account, query?: string) =>
  getJson<AnalyticsSourceFreshnessBody>(
    server,
    a.cookie,
    sourcesPath(a, query),
  );

/** Account that has the events of the main scenario, plus a second environment and a second tenant with others. */
let main: Account;
let otherEnv: Account;
let otherTenant: Account;
/** The figures of `main` read before any event of another scope was ingested. */
let beforeNoise: {
  health: AnalyticsIndexHealthBody;
  sources: AnalyticsSourceFreshnessBody;
};

beforeAll(async () => {
  main = await account("dv-main");
  await ingestEvents(main.tenant, INDEX_EVENTS);
  await ingestEvents(main.tenant, SOURCE_EVENTS);
  beforeNoise = {
    health: await readIndexHealth(main),
    sources: await readSources(main),
  };
  // Events of another environment of the same project and of another tenant, on the same ids:
  // they must not change one figure of `main`.
  const env2 = await seedEnvironment(admin, main.tenant, "dv-env2");
  otherEnv = { tenant: env2, cookie: main.cookie };
  const noise: Observed[] = [
    idx("c1", "insert", "08:30:00", declaredSource("doc/a", h("ff"), "tz")),
    idx("zz", "insert", "08:30:00", declaredSource("doc/z", h("fe"), "tz2")),
    idx("c2", "delete", "08:31:00"),
    src("doc/a", "delete", "08:40:00"),
    src("doc/z", "insert", "08:20:00", { hash: h("fe") }),
  ];
  await ingestEvents(otherEnv.tenant, noise);
  otherTenant = await account("dv-other");
  await ingestEvents(otherTenant.tenant, noise);
});

// ---------------------------------------------------------------------------------------------
// index-health
// ---------------------------------------------------------------------------------------------

describe("GET /api/v1/environments/:id/data/index-health", () => {
  it("returns the figures of the fixture", async () => {
    const view = await readIndexHealth(main);
    expect(view.environmentId).toBe(main.tenant.environmentId);
    expect(view.asOf).toBe(TO);
    expect(view.range).toEqual({
      from: "2026-10-20T00:00:00.000Z",
      to: TO,
      defaulted: false,
      label: "2026-10-20 to 2026-10-22",
    });

    // declared-source coverage: live chunks at `to` that declare source_id and source_version.
    expect(view.coverage.total).toEqual({
      status: "available",
      value: { numerator: 9, denominator: 10, ratio: 0.9 },
      reason: null,
      unlockedBy: null,
      docsPath: null,
    });
    expect(
      view.coverage.indexes.map((i) => [
        i.indexName,
        i.level,
        i.liveChunks,
        i.coverage.value,
      ]),
    ).toEqual([
      ["faq", "content-hashes", 1, { numerator: 1, denominator: 1, ratio: 1 }],
      [
        "kb-main",
        "content-hashes",
        9,
        { numerator: 8, denominator: 9, ratio: 8 / 9 },
      ],
    ]);

    // ID stability needs the history of an observer, which is not read from the spans: unavailable, never 0 %.
    expect(view.idStability.status).toBe("unavailable");
    expect(view.idStability.value).toBeNull();
    expect(view.idStability.reason).toContain("observer");

    // Changes per day: a pipeline write has no baseline mark, so c10 is an ordinary insert.
    expect(view.daily.status).toBe("available");
    expect(view.daily.value).toEqual({
      range: {
        from: "2026-10-20T00:00:00.000Z",
        to: TO,
        defaulted: false,
        label: "2026-10-20 to 2026-10-22",
      },
      total: 18,
      peak: 17,
      days: [
        {
          day: "2026-10-20",
          inserts: 13,
          updates: 1,
          deletes: 3,
          total: 17,
          baselines: 0,
        },
        {
          day: "2026-10-21",
          inserts: 0,
          updates: 1,
          deletes: 0,
          total: 1,
          baselines: 0,
        },
      ],
    });

    // Lag needs the polls of an observer, which are not read from the spans: unavailable.
    expect(view.lag.status).toBe("unavailable");
    expect(view.lag.value).toBeNull();
    expect(view.lag.reason).toContain("Not measured from the pipeline");
  });

  it("is not changed by another environment or another tenant", async () => {
    // `beforeNoise` was read before the events of the other scopes were ingested.
    expect(await readIndexHealth(main)).toEqual(beforeNoise.health);
    const env2 = await readIndexHealth(otherEnv);
    const tenant2 = await readIndexHealth(otherTenant);
    expect(env2.coverage.total.value).toEqual({
      numerator: 2,
      denominator: 2,
      ratio: 1,
    });
    expect(env2.coverage.indexes.map((i) => i.liveChunks)).toEqual([2]);
    expect(tenant2.coverage.indexes.map((i) => i.liveChunks)).toEqual([2]);
    expect(env2.daily.value?.total).toBe(3);
    // Another tenant's environment is not found, never an empty view.
    const res = await getRaw(
      server,
      main.cookie,
      `/api/v1/environments/${otherTenant.tenant.environmentId}/data/index-health?${WINDOW}`,
    );
    expect(res.status).toBe(404);
  });

  it("is n/a without index events, with the integration that unlocks it", async () => {
    const a = await account("dv-source-reads-only");
    await ingestEvents(a.tenant, [
      src("doc/a", "insert", "08:00:00", { hash: HA1 }),
    ]);
    const view = await readIndexHealth(a);
    expect(view.coverage.indexes).toEqual([]);
    for (const figure of [
      view.coverage.total,
      view.idStability,
      view.daily,
      view.lag,
    ]) {
      expect(figure.status).toBe("unavailable");
      expect(figure.value).toBeNull();
      expect(figure.unlockedBy).toContain("Index writes");
    }
  });

  it("is n/a without source events for the lag only", async () => {
    const a = await account("dv-index-writes-only");
    await ingestEvents(a.tenant, [
      idx("c1", "insert", "08:00:00", declaredSource("doc/a", HA1, "t1")),
    ]);
    const view = await readIndexHealth(a);
    expect(view.coverage.total.status).toBe("available");
    expect(view.coverage.total.value).toEqual({
      numerator: 1,
      denominator: 1,
      ratio: 1,
    });
    expect(view.lag.status).toBe("unavailable");
    expect(view.lag.value).toBeNull();
    expect(view.lag.unlockedBy).toContain("Source reads");
    // The stability is not read from the spans: unavailable, never 0 % or 100 %.
    expect(view.idStability.status).toBe("unavailable");
    expect(view.idStability.value).toBeNull();
  });

  it("is n/a in an environment with no index or source events at all", async () => {
    const a = await account("dv-none");
    const view = await readIndexHealth(a);
    expect(view.coverage.total.status).toBe("unavailable");
    expect(view.lag.unlockedBy).toContain("Index writes");
    expect(view.lag.unlockedBy).toContain("Source reads");
  });
});

// ---------------------------------------------------------------------------------------------
// sources
// ---------------------------------------------------------------------------------------------

describe("GET /api/v1/environments/:id/data/sources", () => {
  /** The compact view of a row the assertions compare. */
  const brief = (r: AnalyticsSourceRowBody) => [
    r.sourceId,
    r.sourceName,
    r.op,
    r.level,
    r.liveChunks.value,
    r.indexUpToDate.value,
    r.deletedStillIndexed.value,
  ];

  it("returns the totals, the rows and the order of the fixture", async () => {
    const view = await readSources(main, `${RANGE}&limit=5`);
    expect(view.sort).toBe("deleted_indexed_first");
    expect(view.range.label).toBe("2026-10-20 to 2026-10-22");
    expect(view.totals.observed.value).toBe(8);
    expect(view.totals.changedInRange.value).toBe(8);
    expect(view.totals.deletedStillIndexed.value).toBe(1);
    expect(view.totals.indexBehind.value).toBe(1);
    // Deleted with live chunks (g), index behind (c), then the newest change first.
    expect(view.items.map(brief)).toEqual([
      ["doc/g", "kb-git", "delete", "versions-only", 1, false, true],
      ["doc/c", "kb-git", "update", "content-hashes", 2, false, false],
      ["doc/b", "kb-git", "update", "content-hashes", 1, true, false],
      ["doc/e", "kb-git", "delete", "versions-only", 0, true, false],
      // A source read of an ingestion is always an update (it reads on every run).
      ["doc/d", "kb-git", "update", "content-hashes", 1, true, false],
    ]);
    expect(view.nextCursor).not.toBeNull();
    const [g] = view.items;
    expect(g?.hash).toBeNull();
    expect(g?.lastChangedAt).toBe(`${DAY}T12:00:00.000000Z`);

    const page2 = await readSources(
      main,
      `${RANGE}&limit=5&cursor=${view.nextCursor ?? ""}`,
    );
    expect(page2.items.map(brief)).toEqual([
      // versions-only: the version has no hash, so "index up to date" is unknown (null), not false.
      ["doc/h", "kb-git", "update", "content-hashes", 1, true, false],
      ["doc/f", "wiki", "update", "versions-only", 0, null, false],
      ["doc/a", "kb-git", "update", "content-hashes", 3, true, false],
    ]);
    expect(page2.nextCursor).toBeNull();
    expect(page2.totals).toEqual(view.totals);
    const [hRow, f] = page2.items;
    expect(f?.indexUpToDate.status).toBe("unavailable");
    expect(f?.indexUpToDate.unlockedBy).toContain("ctxflow.source_hash");
    expect(hRow?.lastChangedAt).toBe(`${DAY}T08:00:00.000000Z`);
    expect(hRow?.firstObservedAt).toBe(`${DAY}T08:00:00.000000Z`);
  });

  it("counts a source as changed only inside the range", async () => {
    const view = await readSources(
      main,
      `from=${NEXT_DAY}T00:00:00.000Z&to=${TO}`,
    );
    // Only doc/b changed on the second day; the state ("now") is still the one at `to`.
    expect(view.totals.observed.value).toBe(8);
    expect(view.totals.changedInRange.value).toBe(1);
  });

  it("is not changed by another environment or another tenant", async () => {
    const view = await readSources(main);
    expect(view).toEqual(beforeNoise.sources);
    expect(view.totals.observed.value).toBe(8);
    expect(view.items.map((r) => r.sourceId)).not.toContain("doc/z");
    const env2 = await readSources(otherEnv);
    expect(env2.items.map((r) => r.sourceId).sort()).toEqual([
      "doc/a",
      "doc/z",
    ]);
    const res = await getRaw(
      server,
      main.cookie,
      `/api/v1/environments/${otherTenant.tenant.environmentId}/data/sources?${WINDOW}`,
    );
    expect(res.status).toBe(404);
  });

  it("is n/a in the index columns without index events", async () => {
    const a = await account("dv-src-source-reads");
    await ingestEvents(a.tenant, [
      src("doc/a", "insert", "08:00:00", { hash: HA1 }),
    ]);
    const view = await readSources(a);
    expect(view.totals.observed.value).toBe(1);
    for (const total of [
      view.totals.deletedStillIndexed,
      view.totals.indexBehind,
    ]) {
      expect(total.status).toBe("unavailable");
      expect(total.value).toBeNull();
      expect(total.unlockedBy).toContain("Index writes");
    }
    const [row] = view.items;
    for (const figure of [
      row?.liveChunks,
      row?.indexUpToDate,
      row?.deletedStillIndexed,
    ]) {
      expect(figure?.status).toBe("unavailable");
      expect(figure?.value).toBeNull();
      expect(figure?.unlockedBy).toContain("Index writes");
    }
  });

  it("is n/a without source events", async () => {
    const a = await account("dv-src-index-writes");
    await ingestEvents(a.tenant, [
      idx("c1", "insert", "08:00:00", declaredSource("doc/a", HA1, "t1")),
    ]);
    const view = await readSources(a);
    expect(view.items).toEqual([]);
    expect(view.nextCursor).toBeNull();
    for (const total of Object.values(view.totals)) {
      expect(total.status).toBe("unavailable");
      expect(total.value).toBeNull();
      expect(total.unlockedBy).toContain("Source reads");
    }
  });

  it("is n/a, never behind or pending, when the index declares no source_hash", async () => {
    const a = await account("dv-no-index-hash");
    await ingestEvents(a.tenant, [
      idx("c1", "insert", "08:00:00", {
        sourceId: "doc/a",
        sourceVersion: "v1",
        textHash: "t1",
      }),
      src("doc/a", "insert", "07:59:00", { hash: HA1 }),
    ]);
    const sources = await readSources(a);
    expect(sources.totals.indexBehind).toMatchObject({
      status: "available",
      value: 0,
    });
    const [row] = sources.items;
    expect(row?.liveChunks.value).toBe(1);
    expect(row?.indexUpToDate.status).toBe("unavailable");
    expect(row?.indexUpToDate.value).toBeNull();
    expect(row?.indexUpToDate.unlockedBy).toContain("ctxflow.source_hash");
    const health = await readIndexHealth(a);
    expect(health.lag.status).toBe("unavailable");
    expect(health.lag.value).toBeNull();
    expect(health.lag.reason).toContain("Not measured from the pipeline");
  });
});

// ---------------------------------------------------------------------------------------------
// Read-API block: delivered, never retrieved, index health, sources, records and record versions
// over the shared read scenarios (`reads-fixtures.ts`). Errors and access of these routes are
// in `reads-access.test.ts`.
// ---------------------------------------------------------------------------------------------

describe("data views over the read scenarios (HTTP, viewer)", () => {
  let world: World;
  let chunkEnv: Tenant;
  let recordEnv: Tenant;
  let emptyEnv: Tenant;

  beforeAll(async () => {
    world = await seedWorld(admin, server);
    chunkEnv = world.A.tenant;
    recordEnv = await seedEnvironment(admin, world.A.tenant, "records");
    emptyEnv = await seedEnvironment(admin, world.A.tenant, "empty");
    // every span of these scenarios exists twice: a wrong first version, then the final one
    await fx.ingestVersions(server, chunkEnv.secret, fx.chunkDrafts(), [
      ...fx.chunkScenario(),
      ...fx.indexScenario(),
    ]);
    await fx.ingestVersions(
      server,
      recordEnv.secret,
      fx.recordDrafts(),
      fx.recordScenario(),
    );
    await fx.alignReceived(admin, chunkEnv.environmentId);
    await fx.alignReceived(admin, recordEnv.environmentId);
  }, 300_000);

  const viewer = () => ({ cookie: world.A.cookies.viewer });
  const data = (t: Tenant) => `/api/v1/environments/${t.environmentId}/data`;
  const url = (
    t: Tenant,
    route: string,
    extra: Record<string, string | number | undefined>,
  ) => `${data(t)}/${route}${fx.query(extra)}`;
  const read = <S extends z.ZodType>(path: string, schema: S) =>
    fx.readOk(server, viewer(), path, schema);

  describe("delivered (GET .../data/delivered)", () => {
    it("counts distinct (turn, item) pairs on the latest version of each span, buckets the turns and ranks documents", async () => {
      const before = await snapshotTenant(admin, world.A.tenant.tenantId);
      const out = await read(
        url(chunkEnv, "delivered", fx.RANGE_ALL),
        zAnalyticsDeliveredBody,
      );
      expect(out.environmentId).toBe(chunkEnv.environmentId);
      expect(out.range).toMatchObject(fx.RANGE_ALL);
      expect(out.result.status).toBe("available");
      // T1 a1 a2 b1 (a1 twice, and the first version of the retrieval named zz1..zz3), T2 a1 b1, T3 a1 x1, T4 none.
      expect(out.result.value).toEqual({
        chunks: 7,
        turns: 4,
        perTurn: 1.75,
        distribution: [
          { label: "0", turns: 1 },
          { label: "1", turns: 0 },
          { label: "2-3", turns: 3 },
          { label: "4-6", turns: 0 },
          { label: "7+", turns: 0 },
        ],
        topDocuments: [
          { sourceId: "doc://a", sourceTitle: null, delivered: 4, turns: 3 },
          { sourceId: "doc://b", sourceTitle: null, delivered: 2, turns: 2 },
        ],
      });
      expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
        before,
      );
    });

    it.each([
      ["day 1", fx.RANGE_D1, 7, 3],
      ["day 2", fx.RANGE_D2, 0, 1],
    ])("keeps the turns of %s only", async (_name, range, chunks, turns) => {
      const out = await read(
        url(chunkEnv, "delivered", range),
        zAnalyticsDeliveredBody,
      );
      expect(out.result.value).toMatchObject({ chunks, turns });
    });

    it("has no turn and no per-turn figure in a window with no data", async () => {
      const out = await read(
        url(chunkEnv, "delivered", fx.RANGE_NONE),
        zAnalyticsDeliveredBody,
      );
      expect(out.result.value).toMatchObject({
        chunks: 0,
        turns: 0,
        perTurn: null,
        topDocuments: [],
      });
    });

    it("says unavailable, with the signal that unlocks it and no value, in an environment without retrievals", async () => {
      const out = await read(
        url(emptyEnv, "delivered", fx.RANGE_ALL),
        zAnalyticsDeliveredBody,
      );
      expect(out.result.status).toBe("unavailable");
      expect(out.result.value).toBeNull();
      expect(out.result.unlockedBy).toBe(RETRIEVAL_IDS_UNLOCK);
      expect(out.result.docsPath).toBe(signalGuidePath("retrieval-ids"));
    });
  });

  describe("never retrieved (GET .../data/never-retrieved) over an index with chunks no turn retrieved", () => {
    it("lists by document the live chunks that no agent retrieved, with the guard that the ids match", async () => {
      const out = await read(
        url(chunkEnv, "never-retrieved", fx.RANGE_ALL),
        zAnalyticsNeverRetrievedBody,
      );
      expect(out.result.status).toBe("available");
      const value = out.result.value;
      if (value === null) throw new Error("no value");
      // 6 live chunks (a1 a2 a3 b1 d1 x1); the turns retrieved a1 a2 b1 x1.
      expect(value.guard).toEqual({
        matchRate: { numerator: 4, denominator: 4, ratio: 1 },
        retrievalIdCoverage: { numerator: 4, denominator: 4, ratio: 1 },
        complete: true,
      });
      expect(value.page.level).toBe("documents");
      // a document that a retrieved item declares by source_id is retrieved and is not listed:
      // doc://a (a1 a2 retrieved, a3 not) is out, doc://d is listed whole
      expect(value.page.items).toEqual([
        {
          sourceId: "doc://d",
          sourceTitle: null,
          indexCount: 1,
          liveChunks: 1,
          neverRetrievedChunks: 1,
          fullyNeverRetrieved: true,
          inIndexSince: "2026-11-20T08:30:00.000Z",
        },
      ]);
      expect(value.page.nextCursor).toBeNull();
    });

    it("lists the chunks and pages them with a cursor", async () => {
      const first = await read(
        url(chunkEnv, "never-retrieved", {
          ...fx.RANGE_ALL,
          level: "chunks",
          limit: 1,
        }),
        zAnalyticsNeverRetrievedBody,
      );
      const second = await read(
        url(chunkEnv, "never-retrieved", {
          ...fx.RANGE_ALL,
          level: "chunks",
          limit: 1,
          cursor: first.result.value?.page.nextCursor ?? undefined,
        }),
        zAnalyticsNeverRetrievedBody,
      );
      const ids = [first, second].flatMap((o) =>
        (o.result.value?.page.items ?? []).map((i) =>
          "chunkId" in i ? i.chunkId : "",
        ),
      );
      expect(ids.sort()).toEqual(["a3", "d1"]);
      // never retrieved live chunks over live chunks: a3 and d1 of 6
      expect(first.result.value?.total).toEqual({
        numerator: 2,
        denominator: 6,
        ratio: 1 / 3,
      });
      expect(first.result.value?.page.nextCursor).not.toBeNull();
      expect(second.result.value?.page.nextCursor).toBeNull();
    });

    it("is unavailable in an environment with no index", async () => {
      const out = await read(
        url(emptyEnv, "never-retrieved", fx.RANGE_ALL),
        zAnalyticsNeverRetrievedBody,
      );
      expect(out.result.status).toBe("unavailable");
      expect(out.result.value).toBeNull();
    });
  });

  describe("index health and sources over the observer events", () => {
    it("measures the declared source coverage and the changes per day of the index", async () => {
      const out = await read(
        url(chunkEnv, "index-health", fx.RANGE_ALL),
        zAnalyticsIndexHealthBody,
      );
      expect(out.coverage.indexes).toMatchObject([
        { indexName: "kb-main", liveChunks: 6 },
      ]);
      // five of the six chunks declare source_id and source_version (x1 declares none)
      expect(out.coverage.total.value).toEqual({
        numerator: 5,
        denominator: 6,
        ratio: 5 / 6,
      });
      const daily = out.daily.value;
      if (daily === null) throw new Error("no daily series");
      expect(daily.total).toBe(6);
      expect(daily.days.find((d) => d.day === fx.D1)).toEqual({
        day: fx.D1,
        inserts: 6,
        updates: 0,
        deletes: 0,
        total: 6,
        baselines: 0,
      });
    });

    it("lists the sources, deleted-still-indexed and index-behind first, then the latest change first", async () => {
      const out = await read(
        url(chunkEnv, "sources", fx.RANGE_ALL),
        zAnalyticsSourceFreshnessBody,
      );
      expect(
        out.items.map((i) => [
          i.sourceName,
          i.sourceId,
          i.version,
          i.op,
          i.lastChangedAt,
        ]),
      ).toEqual([
        // a source read of an ingestion is always an update (it reads on every run)
        ["kb-git", "doc://d", "v1", "update", "2026-11-20T08:20:00.000000Z"],
        ["kb-git", "doc://b", "v1", "update", "2026-11-20T08:10:00.000000Z"],
        ["kb-git", "doc://a", "v1", "update", "2026-11-20T08:00:00.000000Z"],
      ]);
      expect(out.items.map((i) => i.liveChunks.value)).toEqual([1, 1, 3]);
      expect(out.items.map((i) => i.indexUpToDate.value)).toEqual([
        true,
        true,
        true,
      ]);
      expect(out.totals.observed.value).toBe(3);
      expect(out.totals.deletedStillIndexed.value).toBe(0);
      expect(out.totals.indexBehind.value).toBe(0);
      expect(out.nextCursor).toBeNull();
    });
  });

  describe("records (GET .../data/records)", () => {
    it("counts distinct records read and written per data source on the latest versions, most records first", async () => {
      const before = await snapshotTenant(admin, world.A.tenant.tenantId);
      const out = await read(
        url(recordEnv, "records", fx.RANGE_ALL),
        zAnalyticsRecordsRead,
      );
      expect(out.environmentId).toBe(recordEnv.environmentId);
      // the first versions named cz (a read) and cX, kX (writes): none of them is a record
      expect(out.items).toEqual([
        { dataSource: "crm", records: 3, written: 2 },
        { dataSource: "kv", records: 1, written: 1 },
      ]);
      expect(out.nextCursor).toBeNull();
      expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
        before,
      );
    });

    it("keeps the activity of the window only", async () => {
      const d1 = await read(
        url(recordEnv, "records", fx.RANGE_D1),
        zAnalyticsRecordsRead,
      );
      expect(d1.items).toEqual([{ dataSource: "crm", records: 2, written: 1 }]);
      const d2 = await read(
        url(recordEnv, "records", fx.RANGE_D2),
        zAnalyticsRecordsRead,
      );
      expect(d2.items).toEqual([
        { dataSource: "crm", records: 1, written: 1 },
        { dataSource: "kv", records: 1, written: 1 },
      ]);
    });

    it("pages with a cursor: one source per page, none repeated", async () => {
      const first = await read(
        url(recordEnv, "records", { ...fx.RANGE_ALL, limit: 1 }),
        zAnalyticsRecordsRead,
      );
      expect(first.items.map((i) => i.dataSource)).toEqual(["crm"]);
      expect(first.nextCursor).not.toBeNull();
      const second = await read(
        url(recordEnv, "records", {
          ...fx.RANGE_ALL,
          limit: 1,
          cursor: first.nextCursor ?? undefined,
        }),
        zAnalyticsRecordsRead,
      );
      expect(second.items.map((i) => i.dataSource)).toEqual(["kv"]);
      expect(second.nextCursor).toBeNull();
    });

    it("is empty for an environment with no records", async () => {
      const empty = await read(
        url(emptyEnv, "records", fx.RANGE_ALL),
        zAnalyticsRecordsRead,
      );
      expect(empty.items).toEqual([]);
      expect(empty.nextCursor).toBeNull();
    });
  });

  describe("record versions (GET .../data/record-versions)", () => {
    const ORDER = ["crm/c3", "kv/k1", "kv/k7", "crm/c9", "crm/c1", "crm/c2"];

    it("lists the records one by one: latest activity first, then the source id", async () => {
      const before = await snapshotTenant(admin, world.A.tenant.tenantId);
      const out = await read(
        url(recordEnv, "record-versions", fx.RANGE_ALL),
        zAnalyticsRecordVersionsPage,
      );
      expect(out.window).toMatchObject(fx.RANGE_ALL);
      expect(out.items.map((i) => i.sourceId)).toEqual(ORDER);
      expect(out.nextCursor).toBeNull();
      expect(
        out.items.map((i) => [
          i.sourceId,
          i.lastReadAt,
          i.reads,
          i.lastWrittenVersion,
          i.lastWrittenAt,
          i.writer,
          i.writes,
        ]),
      ).toEqual([
        ["crm/c3", "2026-11-21T10:00:00.100Z", 1, null, null, null, 0],
        ["kv/k1", "2026-11-21T10:00:00.100Z", 1, null, null, null, 0],
        ["kv/k7", null, 0, "1", "2026-11-21T08:30:00.000Z", "kv-sync", 1],
        ["crm/c9", null, 0, "1", "2026-11-21T08:00:00.000Z", "crm-sync", 1],
        [
          "crm/c1",
          "2026-11-20T09:10:00.100Z",
          2,
          "2",
          "2026-11-20T12:00:00.000Z",
          "crm-sync",
          1,
        ],
        ["crm/c2", "2026-11-20T09:00:00.100Z", 1, null, null, null, 0],
      ]);
      expect(out.items.find((i) => i.sourceId === "crm/c1")).toMatchObject({
        source: "crm",
        id: "c1",
      });
      expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
        before,
      );
    });

    it("filters by source and by window", async () => {
      const kv = await read(
        url(recordEnv, "record-versions", { ...fx.RANGE_ALL, source: "kv" }),
        zAnalyticsRecordVersionsPage,
      );
      expect(kv.items.map((i) => i.sourceId)).toEqual(["kv/k1", "kv/k7"]);
      const d2 = await read(
        url(recordEnv, "record-versions", fx.RANGE_D2),
        zAnalyticsRecordVersionsPage,
      );
      expect(d2.items.map((i) => i.sourceId)).toEqual(ORDER.slice(0, 4));
      const none = await read(
        url(recordEnv, "record-versions", fx.RANGE_NONE),
        zAnalyticsRecordVersionsPage,
      );
      expect(none.items).toEqual([]);
    });

    it("pages through every record with a cursor: none skipped, none repeated", async () => {
      const seen: string[] = [];
      let cursor: string | undefined;
      let pages = 0;
      do {
        const page = await read(
          url(recordEnv, "record-versions", {
            ...fx.RANGE_ALL,
            limit: 2,
            cursor,
          }),
          zAnalyticsRecordVersionsPage,
        );
        expect(page.items.length).toBeLessThanOrEqual(2);
        seen.push(...page.items.map((i) => i.sourceId));
        cursor = page.nextCursor ?? undefined;
        pages += 1;
      } while (cursor !== undefined && pages < 10);
      expect(pages).toBe(3);
      expect(seen).toEqual(ORDER);
    });

    it("is empty in an environment with no records", async () => {
      const empty = await read(
        url(emptyEnv, "record-versions", fx.RANGE_ALL),
        zAnalyticsRecordVersionsPage,
      );
      expect(empty.items).toEqual([]);
    });
  });
});

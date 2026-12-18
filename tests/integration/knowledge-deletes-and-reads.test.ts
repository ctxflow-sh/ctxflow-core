import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  WINDOW,
  getJson,
  postTraces,
  startServer,
  type RunningServer,
} from "./harness.ts";
import {
  agentSpan,
  attribute,
  chunkReadBody,
  pipelineBody,
  requestBody,
  stringList,
  toolSpan,
  type PipelineSpan,
} from "./pipeline-spans.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";
import type { Page } from "../../shared/agent-read";
import type {
  AnalyticsConversationSummaryBody,
  AnalyticsSourceFreshnessBody,
  AnalyticsTurnDetailBody,
  AnalyticsTurnSummary,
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

const hex = (c: string) => c.repeat(64);

async function send(tenant: Tenant, body: unknown): Promise<void> {
  expect((await postTraces(server, tenant.secret, body)).status).toBe(200);
}

const api = (t: Tenant) => `/api/v1/environments/${t.environmentId}`;

async function turnOf(tenant: Tenant, cookie: string, label: string) {
  const conversations = await getJson<Page<AnalyticsConversationSummaryBody>>(
    server,
    cookie,
    `${api(tenant)}/conversations?${WINDOW}&limit=100`,
  );
  const c = conversations.items.find((x) => x.key === `s-${label}`);
  if (c === undefined) throw new Error(`no conversation s-${label}`);
  const turns = await getJson<Page<AnalyticsTurnSummary>>(
    server,
    cookie,
    `${api(tenant)}/conversations/${c.ref}/turns`,
  );
  return getJson<AnalyticsTurnDetailBody>(
    server,
    cookie,
    `${api(tenant)}/turns/${turns.items[0]!.ref}`,
  );
}

let nextSpan = 100;

/** A parse, chunk and upsert of one source version, in one trace. */
function ingest(
  trace: number,
  source: string,
  version: string,
  hash: string,
  ids: string[],
  hashes: string[],
  at: [string, string, string],
): PipelineSpan[] {
  const key = { service: "kb", trace, sourceId: source };
  const named = { ...key, sourceVersion: version, sourceHash: hash };
  return [
    { name: "ingest.parse", span: nextSpan++, at: at[0], ...named },
    {
      name: "ingest.chunk",
      span: nextSpan++,
      at: at[1],
      ids,
      hashes,
      ...named,
    },
    {
      name: "ingest.upsert",
      span: nextSpan++,
      at: at[2],
      ids,
      hashes,
      ...named,
    },
  ];
}

describe("deleted chunks and sources, direct writes and record reads", () => {
  it("flags a read of a deleted chunk, keeps a re-ingestion cleanup current, lists direct sources and compares a record read only with earlier writes", async () => {
    const tenant = await seedTenant(admin, "rt-know");
    const cookie = await seedSession(admin, tenant);
    const [H1, H2, H3, H9] = ["1", "2", "3", "9"].map(hex);
    const times: [string, string, string] = [
      "08:00:00",
      "08:01:00",
      "08:02:00",
    ];
    const post = (...spans: PipelineSpan[]) =>
      send(tenant, pipelineBody(...spans));

    // doc-a: the shape of the SDK delete: the source and its chunk ids, in a trace of its own.
    await post(
      ...ingest(1, "doc-a", "v1", hex("a"), ["c-1", "c-2"], [H1, H2], times),
    );
    await post({
      name: "ingest.delete",
      service: "kb",
      trace: 4,
      span: 8,
      at: "08:30:00",
      sourceId: "doc-a",
      sourceVersion: "v3",
      ids: ["c-1", "c-2"],
    });
    // doc-b: a live control.
    await post(...ingest(2, "doc-b", "v1", hex("b"), ["c-3"], [H3], times));
    // doc-c: re-ingested without deleting the v1 chunks (3 live chunks, 1 of the current version).
    await post(
      ...ingest(8, "doc-c", "v1", hex("d"), ["c-5", "c-6"], [H1, H2], times),
    );
    await post(
      ...ingest(
        9,
        "doc-c",
        "v2",
        hex("e"),
        ["c-7"],
        [H3],
        ["08:04:00", "08:05:00", "08:06:00"],
      ),
    );
    // doc-e: a re-ingestion cleanup: the delete of the v1 chunks is in the trace of the v2 parse.
    await post(
      ...ingest(10, "doc-e", "v1", hex("f"), ["c-10", "c-11"], [H1, H2], times),
    );
    await post(
      ...ingest(
        11,
        "doc-e",
        "v2",
        hex("1"),
        ["c-12"],
        [H3],
        ["08:04:00", "08:05:00", "08:06:00"],
      ),
      {
        name: "ingest.delete",
        service: "kb",
        trace: 11,
        span: 90,
        at: "08:07:00",
        sourceId: "doc-e",
        sourceVersion: "v2",
        ids: ["c-10", "c-11"],
      },
    );
    // doc-f: a chunk deleted and written again under the same id.
    await post(...ingest(12, "doc-f", "v1", hex("2"), ["c-20"], [H1], times));
    await post({
      name: "ingest.delete",
      service: "kb",
      trace: 13,
      span: 91,
      at: "08:10:00",
      sourceId: "doc-f",
      ids: ["c-20"],
    });
    await post({
      name: "ingest.upsert",
      service: "kb",
      trace: 14,
      span: 92,
      at: "08:20:00",
      sourceId: "doc-f",
      sourceVersion: "v1",
      sourceHash: hex("2"),
      ids: ["c-20"],
      hashes: [H1],
    });
    // A direct write: no chunk step.
    await post({
      name: "ingest.upsert",
      service: "faq-loader",
      trace: 3,
      span: 7,
      at: "08:03:00",
      sourceId: "faq/manual.md",
      sourceVersion: "m1",
      sourceHash: hex("c"),
      ids: ["c-9"],
      hashes: [H9],
    });

    await send(tenant, chunkReadBody("1", "09:00:00", ["c-1"], [H1]));
    await send(tenant, chunkReadBody("2", "09:01:00", ["c-3"], [H3]));
    await send(tenant, chunkReadBody("3", "08:20:00", ["c-2"], [H2]));
    await send(tenant, chunkReadBody("4", "09:02:00", ["c-12"], [H3]));
    await send(tenant, chunkReadBody("5", "09:03:00", ["c-20"], [H1]));

    // Records: v1 written, read, then v2 written.
    await post({
      name: "data.write",
      service: "crm-sync",
      trace: 5,
      span: 9,
      at: "08:10:00",
      record: { source: "crm", ids: ["c1"], versions: ["1"] },
    });
    const readRecord = (label: string, at: string, v: string) =>
      send(
        tenant,
        requestBody(
          "crm-agent",
          agentSpan({
            agent: "crm",
            trace: 20 + Number(label),
            span: 1,
            at,
            attributes: [attribute("gen_ai.conversation.id", `s-${label}`)],
          }),
          toolSpan({
            tool: "lookup",
            trace: 20 + Number(label),
            span: 2,
            parent: 1,
            at,
            from: 100,
            to: 500,
            attributes: [
              attribute("ctxflow.data.source", "crm"),
              stringList("ctxflow.data.record_ids", ["c1"]),
              stringList("ctxflow.data.record_versions", [v]),
            ],
          }),
        ),
      );
    await readRecord("6", "08:20:00", "1");
    await post({
      name: "data.write",
      service: "crm-sync",
      trace: 6,
      span: 10,
      at: "08:40:00",
      record: { source: "crm", ids: ["c1"], versions: ["2"] },
    });
    await readRecord("7", "08:50:00", "1");

    // Sources: a deleted chunk list leaves its document as a document (0 live chunks); the
    // cleanup and the direct write are documents with their live chunks.
    const sources = await getJson<AnalyticsSourceFreshnessBody>(
      server,
      cookie,
      `${api(tenant)}/data/sources?from=2027-01-01T00:00:00Z&to=2027-02-01T00:00:00Z`,
    );
    const rows = Object.fromEntries(
      sources.items.map((i) => [
        i.sourceId,
        [
          i.op,
          i.liveChunks.value,
          i.indexUpToDate.value,
          i.deletedStillIndexed.value,
        ],
      ]),
    );
    expect(rows).toEqual({
      "doc-a": ["update", 0, false, false],
      "doc-b": ["update", 1, true, false],
      "doc-c": ["update", 1, true, false],
      "doc-e": ["update", 1, true, false],
      "doc-f": ["update", 1, true, false],
      "faq/manual.md": ["update", 1, true, false],
    });

    const state = async (l: string) => {
      const t = await turnOf(tenant, cookie, l);
      return [
        t.omissions.map((o) => o.kind),
        t.toolCalls
          .flatMap((c) => c.contextItems)
          .map((i) => [
            i.ref,
            i.lineage.sourceState,
            i.lineage.sourceReasonCode,
          ]),
      ];
    };
    // Read after the chunk delete: stale. Before it: not stale.
    expect(await state("1")).toEqual([
      ["stale_context"],
      [["c-1", "stale", "chunk_deleted"]],
    ]);
    expect(await state("3")).toEqual([[], [["c-2", "current", "hash_match"]]]);
    expect(await state("2")).toEqual([[], [["c-3", "current", "hash_match"]]]);
    // Cleanup delete: v2 stays current. Deleted then written again: current.
    expect(await state("4")).toEqual([[], [["c-12", "current", "hash_match"]]]);
    expect(await state("5")).toEqual([[], [["c-20", "current", "hash_match"]]]);
    // Records: a read is compared only with the writes that were already there.
    expect(await state("6")).toEqual([
      [],
      [["crm/c1", "current", "version_match"]],
    ]);
    expect(await state("7")).toEqual([
      ["stale_context"],
      [["crm/c1", "stale", "version_mismatch"]],
    ]);
  }, 300_000);
});

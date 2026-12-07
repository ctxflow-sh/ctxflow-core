import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  isNormalized,
  postTraces,
  resetDerived,
  runTaskUntil,
  startServer,
  waitNormalized,
  type RunningServer,
} from "./harness.ts";
import {
  chunkReadBody,
  pipelineBody,
  traceOf,
  type PipelineSpan,
} from "./pipeline-spans.ts";
import { seedTenant, type Tenant } from "./seed.ts";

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
const [H1, H2, H3, H4, H5, H7, H8] = ["1", "2", "3", "4", "5", "7", "8"].map(
  hex,
);
const [S1, S2, S3] = ["a", "b", "c"].map(hex);
/** A chunk id the normalizer stores as `sha256:<hex>` (longer than 256 characters). */
const LONG = "L".repeat(300);

/** Posts one OTLP request and waits for the normalizer to reach it. */
async function send(tenant: Tenant, body: unknown): Promise<void> {
  expect((await postTraces(server, tenant.secret, body)).status).toBe(200);
  await waitNormalized(admin, tenant);
}

/** Posts every span in its own request (a job each), in order. */
async function sendEach(tenant: Tenant, spans: PipelineSpan[]): Promise<void> {
  for (const span of spans) await send(tenant, pipelineBody(span));
}

/** Edge of the graph with the artifacts at its ends (null where the end is absent). */
async function edgesOf(tenant: Tenant) {
  return admin<
    {
      trace_ref: string;
      step_name: string | null;
      step_status: string | null;
      link: string;
      input: string | null;
      output: string | null;
    }[]
  >`
    select e.trace_ref, s.name as step_name, s.status as step_status,
      e.link_confidence as link,
      ia.artifact_ref || '@' || iv.version_key as input,
      oa.artifact_ref || '@' || ov.version_key as output
    from artifact_edge e
    left join step s on s.id = e.step_id
    left join artifact_version iv on iv.id = e.input_version_id
    left join artifact ia on ia.id = iv.artifact_id
    left join artifact_version ov on ov.id = e.output_version_id
    left join artifact oa on oa.id = ov.artifact_id
    where e.tenant_id = ${tenant.tenantId} and e.project_id = ${tenant.projectId} and e.environment_id = ${tenant.environmentId}
    order by e.trace_ref, e.span_ref, input nulls first, output nulls first`;
}

/** Writer namespaces of an artifact. */
async function namespacesOf(tenant: Tenant, kind: string, ref: string) {
  const rows = await admin<{ namespaces: string[] }[]>`
    select namespaces from artifact
    where tenant_id = ${tenant.tenantId} and project_id = ${tenant.projectId}
      and environment_id = ${tenant.environmentId} and kind = ${kind} and artifact_ref = ${ref}`;
  return rows.map((r) => r.namespaces);
}

/** Live-version rows of one chunk, oldest first. */
async function liveOf(tenant: Tenant, ref: string) {
  return admin<
    {
      namespace: string;
      hash: string | null;
      valid_from: Date;
      valid_to: Date | null;
    }[]
  >`
    select namespace, hash, valid_from, valid_to from artifact_version_live
    where tenant_id = ${tenant.tenantId} and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId} and kind = 'chunk' and artifact_ref = ${ref}
    order by valid_from, namespace`;
}

describe("provenance graph from the ingest spans (POST /v1/traces)", () => {
  it("UC1: joins a chunk step and an upsert step of two traces by the artifact version; unobserved link; a delete without ids", async () => {
    const tenant = await seedTenant(admin, "art-uc1");
    // Job 1 (trace 1): parse and chunk the document. Job 2 (trace 2): upsert, no C1.
    await send(
      tenant,
      pipelineBody(
        {
          name: "ingest.parse",
          service: "chunker",
          trace: 1,
          span: 1,
          at: "08:00:00",
          sourceId: "doc-1",
          sourceVersion: "v1",
          sourceHash: S1,
        },
        {
          name: "ingest.chunk",
          service: "chunker",
          trace: 1,
          span: 2,
          at: "08:00:01",
          sourceId: "doc-1",
          sourceVersion: "v1",
          ids: ["c-1", "c-2"],
          hashes: [H1, H2],
        },
      ),
    );
    await send(
      tenant,
      pipelineBody({
        name: "ingest.upsert",
        service: "indexer",
        trace: 2,
        span: 3,
        at: "08:00:05",
        ids: ["c-1", "c-2"],
        hashes: [H1, H2],
      }),
    );
    // One version row for the chunk, shared by both traces.
    const versions = await admin<{ version_key: string }[]>`
      select v.version_key from artifact_version v join artifact a on a.id = v.artifact_id
      where a.tenant_id = ${tenant.tenantId} and a.project_id = ${tenant.projectId} and a.environment_id = ${tenant.environmentId} and a.kind = 'chunk' and a.artifact_ref = 'c-1'`;
    expect(versions).toEqual([{ version_key: `h:${H1}` }]);
    // Backwards from the output of the upsert to the document, through the chunk step.
    const origin = await admin<{ chunk: string; document: string }[]>`
      select oa.artifact_ref as chunk, da.artifact_ref || '@' || dv.version_key as document
      from step up
      join artifact_edge pair on pair.step_id = up.id
        and pair.input_version_id is not null and pair.output_version_id is not null
      join artifact_version ov on ov.id = pair.output_version_id
      join artifact oa on oa.id = ov.artifact_id
      join artifact_edge made on made.output_version_id = ov.id and made.input_version_id is null
      join artifact_edge took on took.step_id = made.step_id and took.output_version_id is null
      join artifact_version dv on dv.id = took.input_version_id
      join artifact da on da.id = dv.artifact_id
      where up.tenant_id = ${tenant.tenantId} and up.project_id = ${tenant.projectId} and up.environment_id = ${tenant.environmentId} and up.trace_ref = ${traceOf(2)}
        and up.name = 'ingest.upsert' and made.step_id <> up.id
      order by 1`;
    expect(origin).toEqual([
      { chunk: "c-1", document: "doc-1@v:v1" },
      { chunk: "c-2", document: "doc-1@v:v1" },
    ]);
    // An upsert gives input -> step, step -> output and the pair, for each of its two chunks.
    const upsertRows = (await edgesOf(tenant)).filter(
      (e) => e.trace_ref === traceOf(2) && e.step_name === "ingest.upsert",
    );
    expect(
      upsertRows.map((e) => ({
        input: e.input,
        output: e.output,
        link: e.link,
      })),
    ).toEqual([
      { input: null, output: `c-1@h:${H1}`, link: "declared" },
      { input: null, output: `c-2@h:${H2}`, link: "declared" },
      { input: `c-1@h:${H1}`, output: null, link: "declared" },
      { input: `c-1@h:${H1}`, output: `c-1@h:${H1}`, link: "declared" },
      { input: `c-2@h:${H2}`, output: null, link: "declared" },
      { input: `c-2@h:${H2}`, output: `c-2@h:${H2}`, link: "declared" },
    ]);
    // Namespaces are the writers: the indexer wrote the chunks, the parser the document; the
    // chunker only derived the chunks.
    expect(await namespacesOf(tenant, "chunk", "c-1")).toEqual([["indexer"]]);
    expect(await namespacesOf(tenant, "document", "doc-1")).toEqual([
      ["chunker"],
    ]);

    // Without an `ingest.chunk` in its trace, the upsert's C1 is a link no step observed. With
    // one (trace 4), it is not. An id over 256 characters is the key `index_event` stores.
    await send(
      tenant,
      pipelineBody({
        name: "ingest.upsert",
        service: "indexer",
        trace: 3,
        span: 4,
        at: "08:10:00",
        sourceId: "doc-2",
        sourceVersion: "v1",
        ids: ["c-3", LONG],
        hashes: [H3, H3],
      }),
    );
    await send(
      tenant,
      pipelineBody(
        {
          name: "ingest.chunk",
          service: "chunker",
          trace: 4,
          span: 5,
          at: "08:15:00",
          sourceId: "doc-3",
          ids: ["c-4"],
          hashes: [H4],
        },
        {
          name: "ingest.upsert",
          service: "indexer",
          trace: 4,
          span: 6,
          at: "08:15:01",
          sourceId: "doc-3",
          ids: ["c-4"],
          hashes: [H4],
        },
      ),
    );
    const edges = await edgesOf(tenant);
    const [longRef] = await admin<{ chunk_id: string }[]>`
      select chunk_id from index_event
      where tenant_id = ${tenant.tenantId} and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId} and chunk_id like 'sha256:%'`;
    expect(longRef).toBeDefined();
    expect(
      edges
        .filter((e) => e.link === "unobserved")
        .map((e) => ({ trace: e.trace_ref, input: e.input, output: e.output })),
    ).toEqual([
      { trace: traceOf(3), input: "doc-2@v:v1", output: `c-3@h:${H3}` },
      {
        trace: traceOf(3),
        input: "doc-2@v:v1",
        output: `${longRef?.chunk_id}@h:${H3}`,
      },
    ]);

    // Deleting a whole document from another service does not expand to the chunks of the other
    // service's index (N15 is not part of 7-1): the chunk stays live and the step is recorded.
    await send(
      tenant,
      pipelineBody({
        name: "ingest.delete",
        service: "cleaner",
        trace: 5,
        span: 7,
        at: "08:20:00",
        sourceId: "doc-2",
      }),
    );
    expect(await liveOf(tenant, "c-3")).toMatchObject([
      { namespace: "indexer", hash: H3, valid_to: null },
    ]);
    const [deletes] = await admin<{ n: number }[]>`
      select count(*)::int as n from index_event
      where tenant_id = ${tenant.tenantId} and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId} and op = 'delete'`;
    expect(deletes?.n).toBe(0);
    const deleted = await admin<{ name: string; status: string }[]>`
      select name, status from step
      where tenant_id = ${tenant.tenantId} and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId} and trace_ref = ${traceOf(5)}`;
    expect(deleted).toEqual([{ name: "ingest.delete", status: "ok" }]);
  }, 180_000);

  it("UC2: a failed ingest span is a failed step with its inputs and no outputs, and changes no state", async () => {
    const tenant = await seedTenant(admin, "art-uc2");
    await sendEach(tenant, [
      // A failed chunk still completes the C1 of the upsert of its trace (as before 7-1).
      {
        name: "ingest.chunk",
        service: "indexer",
        trace: 10,
        span: 10,
        at: "08:00:00",
        failed: true,
        sourceId: "doc-9",
        sourceVersion: "v1",
        ids: ["c-f1"],
        hashes: [H1],
      },
      {
        name: "ingest.upsert",
        service: "indexer",
        trace: 10,
        span: 11,
        at: "08:00:01",
        ids: ["c-f1"],
        hashes: [H1],
      },
      {
        name: "ingest.upsert",
        service: "indexer",
        trace: 11,
        span: 12,
        at: "08:10:00",
        failed: true,
        ids: ["c-g1"],
        hashes: [H2],
      },
      {
        name: "ingest.parse",
        service: "chunker",
        trace: 12,
        span: 13,
        at: "08:20:00",
        failed: true,
        sourceId: "doc-8",
        sourceVersion: "v1",
        sourceHash: S1,
      },
      {
        name: "data.write",
        service: "orders-pipeline",
        trace: 13,
        span: 14,
        at: "08:30:00",
        failed: true,
        record: { source: "crm", ids: ["1003"], versions: ["8"] },
      },
      {
        name: "ingest.delete",
        service: "indexer",
        trace: 14,
        span: 15,
        at: "08:40:00",
        failed: true,
        ids: ["c-f1"],
      },
    ]);
    const steps = await admin<{ name: string; status: string }[]>`
      select name, status from step where tenant_id = ${tenant.tenantId} and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId}
      order by name, status`;
    expect(steps).toEqual([
      { name: "data.write", status: "failed" },
      { name: "ingest.chunk", status: "failed" },
      { name: "ingest.delete", status: "failed" },
      { name: "ingest.parse", status: "failed" },
      { name: "ingest.upsert", status: "failed" },
      { name: "ingest.upsert", status: "ok" },
    ]);
    const edges = await edgesOf(tenant);
    const failed = edges.filter((e) => e.step_status === "failed");
    // No outputs; the inputs the span declared are edges into the step.
    expect(failed.filter((e) => e.output !== null)).toEqual([]);
    expect(failed.map((e) => `${e.step_name}:${e.input}`).sort()).toEqual([
      "ingest.chunk:doc-9@v:v1",
      // The delete names no hash: the version is unknown.
      "ingest.delete:c-f1@",
      `ingest.upsert:c-g1@h:${H2}`,
    ]);
    // A failed write is no writer, a worked one is; a failed parse names no document.
    expect(await namespacesOf(tenant, "chunk", "c-g1")).toEqual([[]]);
    expect(await namespacesOf(tenant, "chunk", "c-f1")).toEqual([["indexer"]]);
    expect(await namespacesOf(tenant, "document", "doc-8")).toEqual([]);
    // State: only the write that worked.
    const events = await admin<
      { chunk_id: string; op: string; source_id: string | null }[]
    >`select chunk_id, op, source_id from index_event where tenant_id = ${tenant.tenantId} and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId}`;
    expect(events).toEqual([
      { chunk_id: "c-f1", op: "insert", source_id: "doc-9" },
    ]);
    const [sources] = await admin<{ n: number }[]>`
      select count(*)::int as n from source_event where tenant_id = ${tenant.tenantId} and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId}`;
    expect(sources?.n).toBe(0);
  }, 180_000);

  it("UC3: one chunk id live with two hashes in two indexes is two live versions; with the item hash, one", async () => {
    const tenant = await seedTenant(admin, "art-uc3");
    const keyed = `k:key1:${"ab".repeat(32)}`;
    await sendEach(tenant, [
      {
        name: "ingest.upsert",
        service: "idx-a",
        trace: 20,
        span: 20,
        at: "08:00:00",
        ids: ["c-9"],
        hashes: [H1],
      },
      {
        name: "ingest.upsert",
        service: "idx-b",
        trace: 21,
        span: 21,
        at: "08:05:00",
        ids: ["c-9"],
        hashes: [H2],
      },
      // The same index rewrites a chunk: a succession, not a collision.
      {
        name: "ingest.upsert",
        service: "idx-a",
        trace: 22,
        span: 22,
        at: "08:00:00",
        ids: ["c-10"],
        hashes: [H1],
      },
      {
        name: "ingest.upsert",
        service: "idx-a",
        trace: 23,
        span: 23,
        at: "08:06:00",
        ids: ["c-10"],
        hashes: [H2],
      },
      // A keyed hash and a plain one are never the same version.
      {
        name: "ingest.upsert",
        service: "idx-a",
        trace: 24,
        span: 24,
        at: "08:00:00",
        ids: ["c-11"],
        hashes: [keyed],
      },
      {
        name: "ingest.upsert",
        service: "idx-b",
        trace: 25,
        span: 25,
        at: "08:07:00",
        ids: ["c-11"],
        hashes: [H1],
      },
    ]);
    expect(await liveOf(tenant, "c-9")).toMatchObject([
      { namespace: "idx-a", hash: H1, valid_to: null },
      { namespace: "idx-b", hash: H2, valid_to: null },
    ]);
    const succession = await liveOf(tenant, "c-10");
    expect(succession).toHaveLength(2);
    expect(succession[0]?.hash).toBe(H1);
    expect(succession[0]?.valid_to).toEqual(succession[1]?.valid_from);
    expect(succession[1]?.valid_to).toBeNull();
    const keys = await admin<{ version_key: string }[]>`
      select v.version_key from artifact_version v join artifact a on a.id = v.artifact_id
      where a.tenant_id = ${tenant.tenantId} and a.project_id = ${tenant.projectId} and a.environment_id = ${tenant.environmentId} and a.artifact_ref = 'c-11'
      order by 1`;
    expect(keys).toEqual([
      { version_key: `h:${H1}` },
      { version_key: `h:${keyed}` },
    ]);

    // The item of a turn, by id: its candidates are the versions live when the tool call started;
    // the text hash of the item narrows them.
    await send(tenant, chunkReadBody("1", "09:00:00", ["c-9"], [""]));
    await send(tenant, chunkReadBody("2", "09:10:00", ["c-9"], [H2]));
    const candidates = await admin<
      { text_hash: string | null; hash: string }[]
    >`
      select i.text_hash, l.hash
      from context_item i
      join tool_call c on c.id = i.tool_call_id
      join artifact a on a.tenant_id = i.tenant_id and a.project_id = i.project_id and a.environment_id = i.environment_id and a.kind = 'chunk'
        and a.artifact_ref = i.item_ref
      join artifact_version_live l on l.tenant_id = a.tenant_id and l.project_id = a.project_id and l.environment_id = a.environment_id
        and l.artifact_id = a.id and l.valid_from <= c.started_at
        and (l.valid_to is null or l.valid_to > c.started_at)
      where i.tenant_id = ${tenant.tenantId} and i.project_id = ${tenant.projectId} and i.environment_id = ${tenant.environmentId}
        and (i.text_hash is null or l.hash = i.text_hash)
      order by i.text_hash nulls first, l.hash`;
    expect(candidates).toEqual([
      { text_hash: null, hash: H1 },
      { text_hash: null, hash: H2 },
      { text_hash: H2, hash: H2 },
    ]);
  }, 180_000);

  it("UC4: an item with only a text hash is the chunk with that hash; two chunks with it are ambiguous", async () => {
    const tenant = await seedTenant(admin, "art-uc4");
    await send(
      tenant,
      pipelineBody({
        name: "ingest.upsert",
        service: "indexer",
        trace: 30,
        span: 30,
        at: "08:00:00",
        ids: ["c-h4", "c-h5a", "c-h5b"],
        hashes: [H4, H5, H5],
      }),
    );
    await send(tenant, chunkReadBody("1", "09:00:00", ["", ""], [H4, H5]));
    const resolved = await admin<{ item_ref: string; chunk: string }[]>`
      select i.item_ref, a.artifact_ref as chunk
      from context_item i
      join artifact_version v on v.tenant_id = i.tenant_id and v.project_id = i.project_id and v.environment_id = i.environment_id and v.hash = i.text_hash
      join artifact a on a.id = v.artifact_id and a.kind = 'chunk'
      where i.tenant_id = ${tenant.tenantId} and i.project_id = ${tenant.projectId} and i.environment_id = ${tenant.environmentId}
      order by 1, 2`;
    expect(resolved).toEqual([
      { item_ref: `hash:${H4}`, chunk: "c-h4" },
      { item_ref: `hash:${H5}`, chunk: "c-h5a" },
      { item_ref: `hash:${H5}`, chunk: "c-h5b" },
    ]);
  }, 180_000);

  it("UC5: a document v1 -> v2 -> v3 gives versions that succeed each other, edges between versions and a delete that closes a chunk", async () => {
    const tenant = await seedTenant(admin, "art-uc5");
    const job = (
      trace: number,
      first: number,
      at: string,
      version: string,
      hash: string,
      chunk: string,
      chunkHash: string,
    ): PipelineSpan[] => [
      {
        name: "ingest.parse",
        service: "chunker",
        trace,
        span: first,
        at: `${at}:00`,
        sourceId: "doc-5",
        sourceVersion: version,
        sourceHash: hash,
      },
      {
        name: "ingest.chunk",
        service: "chunker",
        trace,
        span: first + 1,
        at: `${at}:01`,
        sourceId: "doc-5",
        sourceVersion: version,
        ids: [chunk],
        hashes: [chunkHash],
      },
      {
        name: "ingest.upsert",
        service: "indexer",
        trace,
        span: first + 2,
        at: `${at}:02`,
        ids: [chunk],
        hashes: [chunkHash],
      },
    ];
    await sendEach(tenant, [
      // The chunk id is stable: v2 rewrites `c-1`.
      ...job(40, 1, "08:00", "v1", S1, "c-1", H1),
      ...job(41, 4, "09:00", "v2", S2, "c-1", H7),
      // v3 chunks to a new id and the pipeline deletes the old chunk.
      ...job(42, 7, "10:00", "v3", S3, "c-2", H8),
      {
        name: "ingest.delete",
        service: "indexer",
        trace: 42,
        span: 10,
        at: "10:00:03",
        ids: ["c-1"],
      },
    ]);
    const versions = await admin<{ version_key: string; hash: string }[]>`
      select v.version_key, v.hash from artifact_version v join artifact a on a.id = v.artifact_id
      where a.tenant_id = ${tenant.tenantId} and a.project_id = ${tenant.projectId} and a.environment_id = ${tenant.environmentId} and a.kind = 'document' and a.artifact_ref = 'doc-5'
      order by 1`;
    expect(versions).toEqual([
      { version_key: "v:v1", hash: S1 },
      { version_key: "v:v2", hash: S2 },
      { version_key: "v:v3", hash: S3 },
    ]);
    // Version to version: each document version goes into its own chunk version.
    const made = await admin<{ document: string; chunk: string }[]>`
      select ia.artifact_ref || '@' || iv.version_key as document,
        oa.artifact_ref || '@' || ov.version_key as chunk
      from artifact_edge took
      join artifact_edge made on made.step_id = took.step_id and made.input_version_id is null
      join step s on s.id = took.step_id and s.name = 'ingest.chunk'
      join artifact_version iv on iv.id = took.input_version_id
      join artifact ia on ia.id = iv.artifact_id
      join artifact_version ov on ov.id = made.output_version_id
      join artifact oa on oa.id = ov.artifact_id
      where took.tenant_id = ${tenant.tenantId} and took.project_id = ${tenant.projectId} and took.environment_id = ${tenant.environmentId} and took.output_version_id is null
      order by 1`;
    expect(made).toEqual([
      { document: "doc-5@v:v1", chunk: `c-1@h:${H1}` },
      { document: "doc-5@v:v2", chunk: `c-1@h:${H7}` },
      { document: "doc-5@v:v3", chunk: `c-2@h:${H8}` },
    ]);
    const c1 = await liveOf(tenant, "c-1");
    expect(c1.map((r) => r.hash)).toEqual([H1, H7]);
    expect(c1[0]?.valid_to).toEqual(c1[1]?.valid_from);
    // The delete closes the last version of `c-1`; `c-2` is live.
    const [closedAt] = await admin<{ at: Date }[]>`
      select observed_at as at from index_event
      where tenant_id = ${tenant.tenantId} and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId} and op = 'delete'`;
    expect(c1[1]?.valid_to).toEqual(closedAt?.at);
    expect(await liveOf(tenant, "c-2")).toMatchObject([
      { namespace: "indexer", hash: H8, valid_to: null },
    ]);
  }, 240_000);

  it("UC7: incremental ingestion in either order and a rebuild give the same rows by natural key, links between traces included", async () => {
    const chunkJob = pipelineBody(
      {
        name: "ingest.parse",
        service: "chunker",
        trace: 50,
        span: 50,
        at: "08:00:00",
        sourceId: "doc-7",
        sourceVersion: "v1",
        sourceHash: S1,
      },
      {
        name: "ingest.chunk",
        service: "chunker",
        trace: 50,
        span: 51,
        at: "08:00:01",
        sourceId: "doc-7",
        sourceVersion: "v1",
        ids: ["c-1", "c-2"],
        hashes: [H1, H2],
      },
    );
    // The upsert carries C1 as well: its link is `unobserved` next to the declared one.
    const upsertJob = pipelineBody({
      name: "ingest.upsert",
      service: "indexer",
      trace: 51,
      span: 52,
      at: "08:00:05",
      sourceId: "doc-7",
      sourceVersion: "v1",
      ids: ["c-1", "c-2"],
      hashes: [H1, H2],
    });
    // Same trace, two batches: the upsert is the only span with the document hash (the chunk step
    // names the same label without it), and the chunk step names every chunk, so no unobserved link.
    const lateUpsert = pipelineBody({
      name: "ingest.upsert",
      service: "indexer",
      trace: 52,
      span: 53,
      at: "08:10:05",
      sourceId: "doc-7b",
      sourceVersion: "v1",
      sourceHash: S3,
      ids: ["c-3"],
      hashes: [H3],
    });
    const lateChunk = pipelineBody({
      name: "ingest.chunk",
      service: "chunker",
      trace: 52,
      span: 54,
      at: "08:10:01",
      sourceId: "doc-7b",
      sourceVersion: "v1",
      ids: ["c-3"],
      hashes: [H3],
    });
    const chunkFirst = await seedTenant(admin, "art-uc7-a");
    await send(chunkFirst, chunkJob);
    await send(chunkFirst, upsertJob);
    await send(chunkFirst, lateUpsert);
    await send(chunkFirst, lateChunk);
    const upsertFirst = await seedTenant(admin, "art-uc7-b");
    await send(upsertFirst, lateChunk);
    await send(upsertFirst, upsertJob);
    await send(upsertFirst, chunkJob);
    await send(upsertFirst, lateUpsert);

    const reference = await naturalRows(chunkFirst);
    expect(reference.steps).toHaveLength(5);
    expect(
      reference.versions.filter((v) => v.artifact_ref === "doc-7b"),
    ).toEqual([
      {
        kind: "document",
        artifact_ref: "doc-7b",
        version_key: "v:v1",
        hash: S3,
        version_label: "v1",
      },
    ]);
    expect(reference.edges.some((e) => e.link === "unobserved")).toBe(true);
    expect(reference.edges.some((e) => e.link === "declared")).toBe(true);
    expect(await naturalRows(upsertFirst)).toEqual(reference);

    await resetDerived(admin, chunkFirst);
    await runTaskUntil(server, "normalize:sweep", () =>
      isNormalized(admin, chunkFirst),
    );
    expect(await naturalRows(chunkFirst)).toEqual(reference);
  }, 300_000);

  it("embed: a step with ids gives 3 input -> step, 3 step -> output and 3 pair rows, and writes no namespace", async () => {
    const tenant = await seedTenant(admin, "art-embed");
    await send(
      tenant,
      pipelineBody({
        name: "ingest.embed",
        service: "embedder",
        trace: 60,
        span: 60,
        at: "08:00:00",
        ids: ["e-1", "e-2", "e-3"],
        hashes: [H1, H2, H3],
      }),
    );
    const rows = await edgesOf(tenant);
    expect(rows).toHaveLength(9);
    expect(rows.every((e) => e.step_name === "ingest.embed")).toBe(true);
    const shape = (e: { input: string | null; output: string | null }) =>
      `${e.input === null ? "-" : "in"}${e.output === null ? "-" : "out"}`;
    expect(rows.map(shape).sort()).toEqual([
      ...["-out", "-out", "-out"],
      ...["in-", "in-", "in-"],
      ...["inout", "inout", "inout"],
    ]);
    expect(await namespacesOf(tenant, "chunk", "e-1")).toEqual([[]]);
  }, 120_000);

  it("a body posted twice gives one step and one set of edges (a resent span)", async () => {
    const tenant = await seedTenant(admin, "art-dup");
    const body = pipelineBody({
      name: "ingest.upsert",
      service: "indexer",
      trace: 70,
      span: 70,
      at: "08:00:00",
      sourceId: "doc-d",
      ids: ["c-d1", "c-d2"],
      hashes: [H1, H2],
    });
    await send(tenant, body);
    const once = await naturalRows(tenant);
    await send(tenant, body);
    const twice = await naturalRows(tenant);
    expect(twice.steps).toHaveLength(1);
    expect(twice).toEqual(once);
    // 2 + 2 + 2 declared rows and the 2 unobserved links of its document.
    expect(twice.edges).toHaveLength(8);
  }, 120_000);
});

/** The rows of the four tables of an environment by natural key (no ids, no `created_at`), in a fixed order. */
async function naturalRows(tenant: Tenant) {
  const { tenantId, projectId, environmentId } = tenant;
  const artifacts = await admin`
    select kind, artifact_ref, namespaces from artifact
    where tenant_id = ${tenantId} and project_id = ${projectId} and environment_id = ${environmentId} order by kind, artifact_ref`;
  const versions = await admin`
    select a.kind, a.artifact_ref, v.version_key, v.hash, v.version_label
    from artifact_version v join artifact a on a.id = v.artifact_id
    where v.tenant_id = ${tenantId} and v.project_id = ${projectId} and v.environment_id = ${environmentId} order by 1, 2, 3`;
  const steps = await admin`
    select trace_ref, span_ref, name, status, attempt, started_at, ended_at, service_name,
      declared from step
    where tenant_id = ${tenantId} and project_id = ${projectId} and environment_id = ${environmentId} order by trace_ref, span_ref`;
  const edges = await admin<{ link: string }[]>`
    select e.trace_ref, e.span_ref, s.span_ref as step_span,
      ia.kind as input_kind, ia.artifact_ref as input_ref, iv.version_key as input_version,
      oa.kind as output_kind, oa.artifact_ref as output_ref, ov.version_key as output_version,
      e.link_confidence as link
    from artifact_edge e
    left join step s on s.id = e.step_id
    left join artifact_version iv on iv.id = e.input_version_id
    left join artifact ia on ia.id = iv.artifact_id
    left join artifact_version ov on ov.id = e.output_version_id
    left join artifact oa on oa.id = ov.artifact_id
    where e.tenant_id = ${tenantId} and e.project_id = ${projectId} and e.environment_id = ${environmentId}
    order by e.trace_ref, e.span_ref, input_ref, input_version, output_ref, output_version`;
  return {
    artifacts: [...artifacts],
    versions: [...versions],
    steps: [...steps],
    edges: [...edges],
  };
}

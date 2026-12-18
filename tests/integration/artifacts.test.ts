import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { postTraces, startServer, type RunningServer } from "./harness.ts";
import { pipelineBody, traceOf, type PipelineSpan } from "./pipeline-spans.ts";
import { seedTenant, type Tenant } from "./seed.ts";
import {
  edgesOf as edgesOfIn,
  shapeOf,
  stepsOf as stepsOfIn,
} from "./span-steps.ts";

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
const [H1, H2, H3] = ["1", "2", "3"].map(hex);
const SOURCE_HASH = hex("a");
/** A chunk id stored as `sha256:<hex>` (longer than 256 characters). */
const LONG = "L".repeat(300);

/** Posts one OTLP request. */
async function send(tenant: Tenant, body: unknown): Promise<void> {
  expect((await postTraces(server, tenant.secret, body)).status).toBe(200);
}

/** Posts every span in its own request (a job each), in order. */
async function sendEach(tenant: Tenant, spans: PipelineSpan[]): Promise<void> {
  for (const span of spans) await send(tenant, pipelineBody(span));
}

const stepsOf = (tenant: Tenant) => stepsOfIn(admin, tenant);
const edgesOf = (tenant: Tenant) => edgesOfIn(admin, tenant);

/** The document an ingest span names by its declared source keys (`direction = 'document'`), by trace. */
async function documentsOf(tenant: Tenant) {
  return admin<{ trace_id: string; document: string }[]>`
    select distinct s.trace_id, r.artifact_ref || '@' || coalesce('v:' || r.version_label, 'h:' || r.version_hash, '') as document
    from span_artifact_ref r join span s on s.id = r.span_id
    where r.tenant_id = ${tenant.tenantId} and r.project_id = ${tenant.projectId}
      and r.environment_id = ${tenant.environmentId} and r.direction = 'document'
    order by 1, 2`;
}

/** The chunk ids of the ingest spans (`span_chunk`), by step name, in list order. */
async function chunksOf(tenant: Tenant) {
  return admin<{ step: string; chunk_id: string; text_hash: string | null }[]>`
    select s.step_name as step, c.chunk_id, c.text_hash
    from span_chunk c join span s on s.id = c.span_id
    where c.tenant_id = ${tenant.tenantId} and c.project_id = ${tenant.projectId}
      and c.environment_id = ${tenant.environmentId}
    order by s.trace_id, s.span_id, c.position`;
}

describe("steps and artifacts of the ingest spans, as the span rows hold them (POST /v1/traces)", () => {
  it("a chunk step and an upsert step of two traces name the same chunks; a document named by declared source only; a delete without ids", async () => {
    const tenant = await seedTenant(admin, "art-uc1");
    // Job 1 (trace 1): parse and chunk the document. Job 2 (trace 2): upsert, no declared source.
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
          sourceHash: SOURCE_HASH,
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
    expect(
      (await stepsOf(tenant)).map((s) => [s.trace_ref, s.name, s.status]),
    ).toEqual([
      [traceOf(1), "ingest.parse", "ok"],
      [traceOf(1), "ingest.chunk", "ok"],
      [traceOf(2), "ingest.upsert", "ok"],
    ]);
    // The chunk step takes the document and makes the chunks; the upsert names the same chunk versions.
    const edges = await edgesOf(tenant);
    expect(
      edges
        .filter((e) => e.step === "ingest.chunk")
        .map((e) => e.input ?? e.output)
        .sort(),
    ).toEqual(
      [`document:doc-1@v:v1`, `chunk:c-1@h:${H1}`, `chunk:c-2@h:${H2}`].sort(),
    );
    // An upsert gives input -> step and step -> output, for each of its two chunks.
    expect(
      edges
        .filter((e) => e.trace_ref === traceOf(2))
        .map((e) => ({ input: e.input, output: e.output })),
    ).toEqual([
      { input: null, output: `chunk:c-1@h:${H1}` },
      { input: null, output: `chunk:c-2@h:${H2}` },
      { input: `chunk:c-1@h:${H1}`, output: null },
      { input: `chunk:c-2@h:${H2}`, output: null },
    ]);

    // An upsert with declared source names its document apart from its lists. An id over 256 characters is
    // stored bounded, as `sha256:<hex>`.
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
    expect(await documentsOf(tenant)).toEqual([
      { trace_id: traceOf(3), document: "doc-2@v:v1" },
    ]);
    const bounded = (await chunksOf(tenant)).filter((c) =>
      c.chunk_id.startsWith("sha256:"),
    );
    expect(bounded).toHaveLength(1);
    expect(bounded[0]?.text_hash).toBe(H3);

    // Deleting a whole document names no chunk: the step is recorded, with no chunk row.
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
    expect(
      (await stepsOf(tenant)).filter((s) => s.trace_ref === traceOf(5)),
    ).toMatchObject([{ name: "ingest.delete", status: "ok" }]);
    expect(
      (await chunksOf(tenant)).filter((c) => c.step === "ingest.delete"),
    ).toEqual([]);
  }, 180_000);

  it("a failed ingest span is a failed step that keeps its inputs", async () => {
    const tenant = await seedTenant(admin, "art-uc2");
    await sendEach(tenant, [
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
        sourceHash: SOURCE_HASH,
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
    expect(
      (await stepsOf(tenant)).map((s) => `${s.name}/${s.status}`).sort(),
    ).toEqual([
      "data.write/failed",
      "ingest.chunk/failed",
      "ingest.delete/failed",
      "ingest.parse/failed",
      "ingest.upsert/failed",
      "ingest.upsert/ok",
    ]);
    const failed = (await edgesOf(tenant)).filter((e) => e.status === "failed");
    // The inputs the span declared are edges into the step.
    expect(
      failed
        .filter((e) => e.input !== null)
        .map((e) => `${e.step}:${e.input}`)
        .sort(),
    ).toEqual([
      "ingest.chunk:document:doc-9@v:v1",
      // The delete names no hash: the version is unknown.
      "ingest.delete:chunk:c-f1",
      `ingest.upsert:chunk:c-g1@h:${H2}`,
    ]);
  }, 180_000);

  it("embed: a step with ids gives 3 inputs and 3 outputs", async () => {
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
    expect(rows).toHaveLength(6);
    expect(shapeOf(rows, "ingest.embed")).toEqual({
      inputs: 3,
      outputs: 3,
      pairs: 0,
    });
  }, 120_000);

  it("a body posted twice gives one step and the same artifacts (a resent span)", async () => {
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
    const once = await edgesOf(tenant);
    await send(tenant, body);
    expect(await stepsOf(tenant)).toHaveLength(1);
    expect(await edgesOf(tenant)).toEqual(once);
    // 2 inputs and 2 outputs.
    expect(once).toHaveLength(4);
  }, 120_000);
});

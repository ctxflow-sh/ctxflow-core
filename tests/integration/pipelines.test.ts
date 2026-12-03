import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  postTraces,
  startServer,
  waitNormalized,
  type RunningServer,
} from "./harness.ts";
import { readGolden, replayGolden } from "./golden.ts";
import {
  agentsInSteps,
  attribute,
  doubleList,
  httpSpan,
  intList,
  llmSpan,
  otlpSpan,
  pipelineBody,
  requestBody,
  spanOf,
  stepSpan,
  stringList,
  traceOf,
  type OtlpSpan,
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

/** Posts one OTLP request, expects it accepted and waits for the normalizer to reach it. */
async function send(tenant: Tenant, body: unknown): Promise<void> {
  expect((await postTraces(server, tenant.secret, body)).status).toBe(200);
  await waitNormalized(admin, tenant);
}

/** Posts the spans as one request of the service `svc`. */
const sendSpans = (tenant: Tenant, ...spans: OtlpSpan[]) =>
  send(tenant, requestBody("svc", ...spans));

/** Steps with their pipeline, by trace and span. */
async function stepsOf(tenant: Tenant) {
  return admin<
    {
      trace_ref: string;
      span_ref: string;
      name: string;
      status: string;
      attempt: number | null;
      parent_span_ref: string | null;
      pipeline_ref: string | null;
      pipeline_name: string | null;
      parent_pipeline_ref: string | null;
      declared: Record<string, unknown> | null;
    }[]
  >`
    select s.trace_ref, s.span_ref, s.name, s.status, s.attempt, s.parent_span_ref,
      p.pipeline_ref, p.name as pipeline_name, p.parent_ref as parent_pipeline_ref, s.declared
    from step s left join pipeline p on p.id = s.pipeline_id
    where s.tenant_id = ${tenant.tenantId} and s.project_id = ${tenant.projectId} and s.environment_id = ${tenant.environmentId}
    order by s.trace_ref, s.started_at, s.span_ref`;
}

/** Label of an artifact version: `kind:ref@version_key`; a plain value has no kind and an unknown version shows no `@`. */
const label = (kind: string, ref: string, versionKey: string) =>
  `${kind === "" ? "plain" : kind}:${ref}${versionKey === "" ? "" : `@${versionKey}`}`;

interface EdgeRow {
  step: string | null;
  trace_ref: string;
  link: string;
  input: string | null;
  output: string | null;
}

/** Edges with the artifacts at their ends, by step name and ends. */
async function edgesOf(tenant: Tenant): Promise<EdgeRow[]> {
  const rows = await admin<
    {
      step: string | null;
      trace_ref: string;
      link: string;
      ik: string | null;
      ir: string | null;
      iv: string | null;
      ok: string | null;
      or_: string | null;
      ov: string | null;
    }[]
  >`
    select s.name as step, e.trace_ref, e.link_confidence as link,
      ia.kind as ik, ia.artifact_ref as ir, iv.version_key as iv,
      oa.kind as ok, oa.artifact_ref as or_, ov.version_key as ov
    from artifact_edge e
    left join step s on s.id = e.step_id
    left join artifact_version iv on iv.id = e.input_version_id
    left join artifact ia on ia.id = iv.artifact_id
    left join artifact_version ov on ov.id = e.output_version_id
    left join artifact oa on oa.id = ov.artifact_id
    where e.tenant_id = ${tenant.tenantId} and e.project_id = ${tenant.projectId} and e.environment_id = ${tenant.environmentId}
    order by s.name, ir nulls first, or_ nulls first`;
  return rows.map((r) => ({
    step: r.step,
    trace_ref: r.trace_ref,
    link: r.link,
    input: r.ir === null ? null : label(r.ik ?? "", r.ir, r.iv ?? ""),
    output: r.or_ === null ? null : label(r.ok ?? "", r.or_, r.ov ?? ""),
  }));
}

/** The edges of one step as `{in, out, pair}` counts. */
function shapeOf(edges: EdgeRow[], step: string) {
  const mine = edges.filter((e) => e.step === step);
  return {
    inputs: mine.filter((e) => e.input !== null && e.output === null).length,
    outputs: mine.filter((e) => e.input === null && e.output !== null).length,
    pairs: mine.filter((e) => e.input !== null && e.output !== null).length,
  };
}

/** Plain-value matches, by plain ref and basis. */
async function plainMatches(tenant: Tenant) {
  return admin<
    {
      artifact_ref: string;
      basis: string;
      match: string;
      candidates: number;
      matched_kind: string | null;
      matched_artifact_id: number | null;
      matched_version_id: number | null;
    }[]
  >`
    select artifact_ref, basis, match, candidates, matched_kind, matched_artifact_id, matched_version_id
    from artifact_plain_match
    where tenant_id = ${tenant.tenantId} and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId}
    order by artifact_ref, basis`;
}

/** Runs of the environment with the pipeline that started them. */
async function runsOf(tenant: Tenant) {
  return admin<
    {
      pipeline_ref: string;
      parent_ref: string | null;
      parent_pipeline_id: number | null;
      status: string;
      open: boolean;
      step_count: number;
      trace_count: number;
      started_at: Date;
      ended_at: Date | null;
    }[]
  >`
    select pipeline_ref, parent_ref, parent_pipeline_id, status, open, step_count::int, trace_count::int, started_at, ended_at
    from pipeline_run
    where tenant_id = ${tenant.tenantId} and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId}
    order by pipeline_ref`;
}

/** Keys the ingest left out, as the environment counts them. */
async function ignoredOf(tenant: Tenant): Promise<string> {
  const [row] = await admin<{ ignored: unknown }[]>`
    select ignored_attributes as ignored from environment where id = ${tenant.environmentId}`;
  return JSON.stringify(row?.ignored ?? {});
}

describe("steps, pipelines and step turns from the 7-2a SDK spans (POST /v1/traces)", () => {
  it("UC8: the golden of the SDK pipeline scenario and the shapes of split, merge and embed, a failed ocr with its retry", async () => {
    const tenant = await seedTenant(admin, "pl-uc8");
    const replay = replayGolden(readGolden("pipeline"));
    await send(tenant, replay.body);

    // AC2: every C8 key reached the ledger; none was counted as unknown.
    const ignored = await ignoredOf(tenant);
    expect(ignored).not.toContain("ctxflow.step");
    expect(ignored).not.toContain("ctxflow.pipeline");
    const [stored] = await admin<{ n: number }[]>`
      select count(*)::int as n from evidence_event
      where environment_id = ${tenant.environmentId} and payload::text like '%ctxflow.step.output_derived_counts%'`;
    expect(stored?.n).toBe(1);

    const steps = await stepsOf(tenant);
    expect(
      steps.map((s) => `${s.name}/${s.attempt}/${s.status}`).sort(),
    ).toEqual(
      [
        "embed/null/ok",
        "fetch/null/ok",
        "lookup/null/ok",
        "merge/null/ok",
        "ocr/1/failed",
        "ocr/2/ok",
        "outside/null/ok",
        "split/null/ok",
      ].sort(),
    );
    // The step outside any pipeline has no pipeline; the child run names the outer one as its parent.
    expect(steps.find((s) => s.name === "outside")?.pipeline_ref).toBeNull();
    const child = steps.find((s) => s.name === "lookup");
    expect(child?.pipeline_ref).toBe("crm-sync-1-enrich");
    expect(child?.parent_pipeline_ref).toBe("crm-sync-1");
    // `fetch` runs inside `lookup`.
    const fetch = steps.find((s) => s.name === "fetch");
    expect(fetch?.parent_span_ref).toBe(replay.spanId("0000000000000008"));

    // Canonical assertion of 7-2a: embed derives by pairs, split by default.
    const edges = await edgesOf(tenant);
    expect(shapeOf(edges, "embed")).toEqual({
      inputs: 3,
      outputs: 3,
      pairs: 3,
    });
    expect(shapeOf(edges, "split")).toEqual({
      inputs: 1,
      outputs: 3,
      pairs: 0,
    });
    expect(shapeOf(edges, "merge")).toEqual({
      inputs: 3,
      outputs: 1,
      pairs: 0,
    });
    expect(
      edges
        .filter(
          (e) => e.step === "embed" && e.input !== null && e.output !== null,
        )
        .map((e) => `${e.input}>${e.output}`)
        .sort(),
    ).toEqual(["chunk:c1>chunk:c1", "chunk:c2>chunk:c2", "chunk:c3>chunk:c3"]);
    // The failed ocr kept its input and the output it declared; its retry worked on the same input.
    const failed = steps.find((s) => s.name === "ocr" && s.attempt === 1);
    const kept = edges.filter(
      (e) => e.trace_ref === failed?.trace_ref && e.step === "ocr",
    );
    expect(kept.map((e) => e.input ?? e.output).sort()).toEqual([
      expect.stringMatching(/^plain:0ccb/),
      "plain:partial text of the first page",
    ]);

    // The agent turn inside `lookup` is a turn of that step, no conversation, not synthetic.
    const turns = await admin<
      {
        step_span_ref: string | null;
        conversation_id: number | null;
        method: string;
      }[]
    >`select step_span_ref, conversation_id, method from turn where environment_id = ${tenant.environmentId}`;
    expect(turns).toEqual([
      {
        step_span_ref: replay.spanId("0000000000000008"),
        conversation_id: null,
        method: expect.not.stringMatching(/^trace-root$/),
      },
    ]);

    // The retried ocr and the child run: the run is ok, `lookup` took `acct-7` from a declared account.
    const runs = await runsOf(tenant);
    expect(runs.find((r) => r.pipeline_ref === "crm-sync-1")?.status).toBe(
      "ok",
    );
    const child2 = runs.find((r) => r.pipeline_ref === "crm-sync-1-enrich");
    expect(child2?.parent_ref).toBe("crm-sync-1");
    expect(child2?.parent_pipeline_id).not.toBeNull();
    const match = (await plainMatches(tenant)).find(
      (m) => m.artifact_ref === "acct-7",
    );
    expect(match).toMatchObject({
      basis: "value",
      match: "kind",
      matched_kind: "account",
    });
  });

  it("UC8: own spans: extract 1 to 3, merge 3 to 1, embed by pairs, an ocr that fails after declaring an output and is retried", async () => {
    const tenant = await seedTenant(admin, "pl-uc8b");
    const pipeline = { id: "pdf-1", name: "pdf" };
    const page = (n: number) => ({
      kind: "page",
      id: `pg-${n}`,
      hash: `h${n}`,
    });
    await sendSpans(
      tenant,
      stepSpan({
        name: "extract",
        trace: 1,
        span: 1,
        pipeline,
        inputs: [{ kind: "pdf", id: "file-1", hash: "f1" }],
        outputs: [page(1), page(2), page(3)],
      }),
      stepSpan({
        name: "ocr",
        trace: 2,
        span: 2,
        attempt: 1,
        failed: true,
        pipeline,
        inputs: [page(1)],
        outputs: [{ kind: "text", id: "t-1", hash: "x1" }],
      }),
      stepSpan({
        name: "ocr",
        trace: 3,
        span: 3,
        attempt: 2,
        from: 2000,
        to: 3000,
        pipeline,
        inputs: [page(1)],
        outputs: [{ kind: "text", id: "t-1", hash: "x2" }],
      }),
      stepSpan({
        name: "merge",
        trace: 4,
        span: 4,
        pipeline,
        inputs: [page(1), page(2), page(3)],
        outputs: [{ kind: "doc", id: "d-1", hash: "m1" }],
      }),
      stepSpan({
        name: "embed",
        trace: 5,
        span: 5,
        pipeline,
        inputs: [page(1), page(2), page(3)],
        outputs: [page(1), page(2), page(3)],
        derived: [[0], [1], [2]],
      }),
    );
    const edges = await edgesOf(tenant);
    expect(shapeOf(edges, "extract")).toEqual({
      inputs: 1,
      outputs: 3,
      pairs: 0,
    });
    expect(shapeOf(edges, "merge")).toEqual({
      inputs: 3,
      outputs: 1,
      pairs: 0,
    });
    expect(shapeOf(edges, "embed")).toEqual({
      inputs: 3,
      outputs: 3,
      pairs: 3,
    });
    // Every row of declared artifacts is `declared`.
    expect(new Set(edges.map((e) => e.link))).toEqual(new Set(["declared"]));

    // AC6: the failed attempt keeps its input and its declared output; two attempts, two steps.
    const ocr = (await stepsOf(tenant)).filter((s) => s.name === "ocr");
    expect(ocr.map((s) => [s.attempt, s.status])).toEqual([
      [1, "failed"],
      [2, "ok"],
    ]);
    expect(
      shapeOf(
        edges.filter((e) => e.trace_ref === traceOf(2)),
        "ocr",
      ),
    ).toEqual({
      inputs: 1,
      outputs: 1,
      pairs: 0,
    });
  });

  it("UC8: a decimal count in the derivation is refused (400), a whole double is read as an integer", async () => {
    const tenant = await seedTenant(admin, "pl-uc8c");
    const lists = (count: number) => [
      stringList("ctxflow.step.input_ids", ["a", "b"]),
      stringList("ctxflow.step.input_kinds", ["page", "page"]),
      stringList("ctxflow.step.input_basis", ["declared", "declared"]),
      stringList("ctxflow.step.output_ids", ["o"]),
      stringList("ctxflow.step.output_kinds", ["chunk"]),
      stringList("ctxflow.step.output_basis", ["declared"]),
      doubleList("ctxflow.step.output_derived_counts", [count]),
      intList("ctxflow.step.output_derived_from", [1]),
    ];
    const span = (count: number) =>
      otlpSpan({
        name: "step derive",
        trace: 1,
        span: 1,
        attributes: [attribute("ctxflow.step.name", "derive"), ...lists(count)],
      });
    const refused = await postTraces(
      server,
      tenant.secret,
      requestBody("svc", span(1.5)),
    );
    expect(refused.status).toBe(400);
    await sendSpans(tenant, span(1.0));
    expect(shapeOf(await edgesOf(tenant), "derive")).toEqual({
      inputs: 2,
      outputs: 1,
      pairs: 1,
    });
  });

  it("UC9: CRM sync: dedup 3 to 2 drops one input; a record declared by a step and written by data.write is one artifact with two versions; a failed step fails the run, a retried one does not", async () => {
    const tenant = await seedTenant(admin, "pl-uc9");
    const pipeline = { id: "crm-sync", name: "crm-sync" };
    const record = (n: number) => ({ kind: "record", id: `crm/100${n}` });
    await send(
      tenant,
      pipelineBody({
        name: "data.write",
        service: "crm",
        trace: 1,
        span: 1,
        at: "08:00:00",
        record: { source: "crm", ids: ["1003"], versions: ["8"] },
      }),
    );
    await sendSpans(
      tenant,
      stepSpan({
        name: "dedup",
        trace: 2,
        span: 2,
        at: "09:00:00",
        from: 0,
        to: 1000,
        pipeline,
        inputs: [record(1), record(2), record(3)],
        outputs: [
          { kind: "golden", id: "g-1", hash: "q1" },
          { kind: "golden", id: "g-2", hash: "q2" },
        ],
        derived: [[0], [1]],
      }),
      stepSpan({
        name: "push",
        trace: 2,
        span: 3,
        at: "09:00:00",
        from: 2000,
        to: 5000,
        failed: true,
        pipeline,
        inputs: [{ kind: "golden", id: "g-1", hash: "q1" }],
      }),
    );
    await send(
      tenant,
      pipelineBody({
        name: "data.write",
        service: "crm",
        trace: 3,
        span: 4,
        at: "10:00:00",
        record: { source: "crm", ids: ["1003"], versions: ["9"] },
      }),
    );

    // AC7: the inputs of dedup that no pair names, when every output derives explicitly.
    const dropped = await admin<{ ref: string }[]>`
      select a.artifact_ref as ref
      from artifact_edge e
      join step s on s.id = e.step_id and s.name = 'dedup'
      join artifact_version v on v.id = e.input_version_id
      join artifact a on a.id = v.artifact_id
      where e.environment_id = ${tenant.environmentId} and e.output_version_id is null
        and e.input_version_id not in (
          select p.input_version_id from artifact_edge p
          where p.step_id = s.id and p.input_version_id is not null and p.output_version_id is not null)
        and not exists (
          select 1 from artifact_edge o
          where o.step_id = s.id and o.input_version_id is null
            and o.output_version_id not in (
              select p.output_version_id from artifact_edge p
              where p.step_id = s.id and p.input_version_id is not null and p.output_version_id is not null))`;
    expect(dropped).toEqual([{ ref: "crm/1003" }]);

    // AC8: one artifact row, two versions of it (the one the step declared has no version).
    const versions = await admin<{ version_key: string }[]>`
      select v.version_key from artifact a join artifact_version v on v.artifact_id = a.id
      where a.environment_id = ${tenant.environmentId} and a.kind = 'record' and a.artifact_ref = 'crm/1003'
      order by v.version_key`;
    expect(versions.map((v) => v.version_key)).toEqual(["", "v:8", "v:9"]);
    const rows = await admin<{ n: number }[]>`
      select count(*)::int as n from artifact
      where environment_id = ${tenant.environmentId} and kind = 'record' and artifact_ref = 'crm/1003'`;
    expect(rows[0]?.n).toBe(1);

    // AC18: times from the steps, failed when a step failed and nothing retried it.
    const [run] = await runsOf(tenant);
    expect(run).toMatchObject({
      pipeline_ref: "crm-sync",
      status: "failed",
      open: false,
      step_count: 2,
    });
    expect(run?.ended_at?.getTime()).toBe(
      (run?.started_at.getTime() ?? 0) + 5000,
    );

    // A retried failure leaves the run ok: attempt 1 failed, attempt 2 ok, same input.
    await sendSpans(
      tenant,
      stepSpan({
        name: "ocr",
        trace: 4,
        span: 5,
        attempt: 1,
        failed: true,
        pipeline: { id: "retry-run" },
        inputs: [{ kind: "page", id: "pg-9" }],
      }),
      stepSpan({
        name: "ocr",
        trace: 4,
        span: 6,
        attempt: 2,
        from: 2000,
        to: 3000,
        pipeline: { id: "retry-run" },
        inputs: [{ kind: "page", id: "pg-9" }],
      }),
    );
    expect(
      (await runsOf(tenant)).find((r) => r.pipeline_ref === "retry-run")
        ?.status,
    ).toBe("ok");
  });

  it("UC10: an input nobody produces has no output row and no step is invented; an LLM call and an HTTP call in a step without an agent belong to the synthesized turn of the trace", async () => {
    const tenant = await seedTenant(admin, "pl-uc10");
    await sendSpans(
      tenant,
      stepSpan({
        name: "summarize",
        trace: 1,
        span: 1,
        pipeline: { id: "audio-1" },
        inputs: [{ kind: "transcript", id: "t-1", hash: "tt" }],
        outputs: [{ kind: "summary", id: "s-1", hash: "ss" }],
      }),
      llmSpan({
        trace: 1,
        span: 2,
        parent: 1,
        from: 100,
        to: 800,
        tokensIn: 5,
        tokensOut: 6,
      }),
      httpSpan({ trace: 1, span: 3, parent: 1, from: 200, to: 300 }),
    );
    const edges = await edgesOf(tenant);
    expect(edges.filter((e) => e.output === "transcript:t-1@h:tt")).toEqual([]);
    expect((await stepsOf(tenant)).map((s) => s.name)).toEqual(["summarize"]);
    // The step has no agent: the trace goes through the rules of today, synthesized turn included.
    const turns = await admin<
      { root_span_id: string; method: string; tokens_in: number | null }[]
    >`select root_span_id, method, tokens_in::int from turn where environment_id = ${tenant.environmentId}`;
    expect(turns).toEqual([
      { root_span_id: spanOf(1), method: "trace-root", tokens_in: 5 },
    ]);
    const ops = await admin<
      {
        span_ref: string;
        root: string | null;
        step_span_ref: string | null;
      }[]
    >`select o.span_ref, t.root_span_id as root, o.step_span_ref
      from call_operation o left join turn t on t.id = o.turn_id
      where o.environment_id = ${tenant.environmentId}`;
    expect(ops).toEqual([
      { span_ref: spanOf(3), root: spanOf(1), step_span_ref: spanOf(1) },
    ]);
  });

  it("UC11: nested pipelines in one trace, across traces in any arrival order, steps in steps, and ingest.run > ingest.document > ingest.chunk", async () => {
    const tenant = await seedTenant(admin, "pl-uc11");
    // Same trace: the inner run names the outer one as its parent.
    await sendSpans(
      tenant,
      stepSpan({
        name: "outer",
        trace: 1,
        span: 1,
        from: 0,
        to: 5000,
        pipeline: { id: "o-1", name: "outer" },
      }),
      stepSpan({
        name: "inner",
        trace: 1,
        span: 2,
        parent: 1,
        from: 100,
        to: 900,
        pipeline: { id: "i-1", name: "inner", parent: "o-1" },
      }),
    );
    // Two traces, two requests: the child first, then the parent; and the other way round.
    await sendSpans(
      tenant,
      stepSpan({
        name: "child",
        trace: 2,
        span: 3,
        pipeline: { id: "c-2", parent: "o-2" },
      }),
    );
    await sendSpans(
      tenant,
      stepSpan({
        name: "parent",
        trace: 3,
        span: 4,
        pipeline: { id: "o-2", name: "late parent" },
      }),
    );
    await sendSpans(
      tenant,
      stepSpan({ name: "parent", trace: 4, span: 5, pipeline: { id: "o-3" } }),
    );
    await sendSpans(
      tenant,
      stepSpan({
        name: "child",
        trace: 5,
        span: 6,
        pipeline: { id: "c-3", parent: "o-3" },
      }),
    );
    const steps = await stepsOf(tenant);
    expect(steps.find((s) => s.name === "inner")?.parent_span_ref).toBe(
      spanOf(1),
    );
    expect(steps.find((s) => s.name === "outer")?.parent_span_ref).toBeNull();
    const runs = await runsOf(tenant);
    const id = (ref: string) => runs.find((r) => r.pipeline_ref === ref);
    for (const [child, parent] of [
      ["i-1", "o-1"],
      ["c-2", "o-2"],
      ["c-3", "o-3"],
    ] as const) {
      expect(id(child)?.parent_ref).toBe(parent);
      expect(id(child)?.parent_pipeline_id).toBe(
        await pipelineIdOf(tenant, parent),
      );
    }
    expect(id("o-1")?.parent_ref).toBeNull();

    // ingest.run > ingest.document > ingest.chunk: two steps without artifacts and one with.
    const hash = hex("e");
    await sendSpans(
      tenant,
      otlpSpan({ name: "ingest.run", trace: 6, span: 10, from: 0, to: 9000 }),
      otlpSpan({
        name: "ingest.document",
        trace: 6,
        span: 11,
        parent: 10,
        from: 100,
        to: 8000,
        attributes: [attribute("ctxflow.source_id", "doc-7")],
      }),
      otlpSpan({
        name: "ingest.chunk",
        trace: 6,
        span: 12,
        parent: 11,
        from: 200,
        to: 900,
        attributes: [
          attribute("ctxflow.source_id", "doc-7"),
          stringList("ctxflow.chunks.ids", ["k-1"]),
          stringList("ctxflow.chunks.text_hashes", [hash]),
        ],
      }),
    );
    const ingest = (await stepsOf(tenant)).filter(
      (s) => s.trace_ref === traceOf(6),
    );
    expect(ingest.map((s) => [s.name, s.parent_span_ref])).toEqual([
      ["ingest.run", null],
      ["ingest.document", spanOf(10)],
      ["ingest.chunk", spanOf(11)],
    ]);
    const edges = (await edgesOf(tenant)).filter(
      (e) => e.trace_ref === traceOf(6),
    );
    expect(edges.filter((e) => e.step !== "ingest.chunk")).toEqual([]);
    expect(shapeOf(edges, "ingest.chunk")).toEqual({
      inputs: 1,
      outputs: 1,
      pairs: 0,
    });
  });

  it("UC12: a turn per agent inside each step, with its step; tool calls, items, tokens and operations on their own turn; no trace-root; no conversation", async () => {
    const tenant = await seedTenant(admin, "pl-uc12");
    await sendSpans(tenant, ...agentsInSteps(1, true));
    const turns = await admin<
      {
        root_span_id: string;
        step_span_ref: string | null;
        conversation_id: number | null;
        method: string;
        tokens_in: number | null;
        tokens_out: number | null;
      }[]
    >`select root_span_id, step_span_ref, conversation_id, method, tokens_in::int, tokens_out::int
      from turn where environment_id = ${tenant.environmentId} order by started_at`;
    expect(turns).toEqual([
      expect.objectContaining({
        root_span_id: spanOf(2),
        step_span_ref: spanOf(1),
        tokens_in: 10,
        tokens_out: 20,
      }),
      expect.objectContaining({
        root_span_id: spanOf(6),
        step_span_ref: spanOf(1),
        tokens_in: 3,
        tokens_out: 4,
      }),
      expect.objectContaining({
        root_span_id: spanOf(11),
        step_span_ref: spanOf(10),
        tokens_in: null,
        tokens_out: null,
      }),
    ]);
    for (const t of turns) {
      expect(t.conversation_id).toBeNull();
      expect(t.method).not.toBe("trace-root");
    }
    const tools = await admin<{ span_ref: string; root: string }[]>`
      select c.span_ref, t.root_span_id as root from tool_call c join turn t on t.id = c.turn_id
      where c.environment_id = ${tenant.environmentId} order by c.span_ref`;
    expect(tools).toEqual([
      { span_ref: spanOf(3), root: spanOf(2) },
      { span_ref: spanOf(7), root: spanOf(6) },
      { span_ref: spanOf(12), root: spanOf(11) },
    ]);
    const items = await admin<{ item_ref: string; root: string }[]>`
      select i.item_ref, t.root_span_id as root from context_item i
      join tool_call c on c.id = i.tool_call_id join turn t on t.id = c.turn_id
      where i.environment_id = ${tenant.environmentId} order by i.item_ref`;
    expect(items).toEqual([
      { item_ref: "c-1", root: spanOf(2) },
      { item_ref: "c-2", root: spanOf(2) },
      { item_ref: "c-3", root: spanOf(11) },
    ]);
    // AC21: an HTTP call under a tool is the tool's and its turn's; one in the step outside the agents has no turn.
    const ops = await admin<
      {
        span_ref: string;
        step_span_ref: string | null;
        tool_span: string | null;
        root: string | null;
      }[]
    >`select o.span_ref, o.step_span_ref, c.span_ref as tool_span, t.root_span_id as root
      from call_operation o left join tool_call c on c.id = o.tool_call_id left join turn t on t.id = o.turn_id
      where o.environment_id = ${tenant.environmentId} order by o.span_ref`;
    expect(ops).toEqual([
      {
        span_ref: spanOf(4),
        step_span_ref: spanOf(1),
        tool_span: spanOf(3),
        root: spanOf(2),
      },
      {
        span_ref: spanOf(9),
        step_span_ref: spanOf(1),
        tool_span: null,
        root: null,
      },
    ]);
  });

  it("UC13: plain values match at read time: one candidate, ambiguous, none, plain bridge, by hash; same result in the reverse order; malformed lists; a list over the limit", async () => {
    const sha = hex("d");
    const dup = hex("f");
    const requests = (): OtlpSpan[][] => [
      [
        stepSpan({
          name: "make",
          trace: 1,
          span: 1,
          pipeline: { id: "pv", name: "plain" },
          outputs: [
            { kind: "doc", id: "ref-1", hash: "r1" },
            { kind: "page", id: "p-7", hash: "pg" },
            { kind: "image", id: "p-7", hash: "im" },
          ],
        }),
      ],
      [
        stepSpan({
          name: "use",
          trace: 2,
          span: 2,
          pipeline: { id: "pv" },
          inputs: [
            { id: "ref-1" },
            { id: "p-7" },
            { id: "bucket" },
            { id: "tmp" },
          ],
        }),
      ],
      [
        stepSpan({
          name: "use2",
          trace: 3,
          span: 3,
          pipeline: { id: "pv" },
          inputs: [{ id: "bucket" }],
          outputs: [{ id: "tmp" }],
        }),
        stepSpan({
          name: "use3",
          trace: 3,
          span: 4,
          from: 2000,
          to: 3000,
          pipeline: { id: "pv" },
          inputs: [{ id: "tmp" }],
        }),
      ],
      [
        otlpSpan({
          name: "ingest.parse",
          trace: 4,
          span: 5,
          attributes: [
            attribute("ctxflow.source_id", "doc-9"),
            attribute("ctxflow.source_version", "v1"),
            attribute("ctxflow.source_hash", sha),
          ],
        }),
        otlpSpan({
          name: "ingest.chunk",
          trace: 4,
          span: 6,
          from: 2000,
          to: 3000,
          attributes: [
            attribute("ctxflow.source_id", "doc-9"),
            stringList("ctxflow.chunks.ids", ["c-a", "c-b"]),
            stringList("ctxflow.chunks.text_hashes", [dup, dup]),
          ],
        }),
      ],
      [
        stepSpan({
          name: "bytes",
          trace: 5,
          span: 7,
          pipeline: { id: "pv" },
          inputs: [
            { id: sha, basis: "value_hash" },
            { id: dup, basis: "value_hash" },
          ],
        }),
      ],
    ];
    const forward = await seedTenant(admin, "pl-uc13a");
    const reverse = await seedTenant(admin, "pl-uc13b");
    for (const spans of requests()) await sendSpans(forward, ...spans);
    for (const spans of requests().reverse())
      await sendSpans(reverse, ...spans);

    const rows = await plainMatches(forward);
    const by = (ref: string) => rows.find((r) => r.artifact_ref === ref);
    // AC13: one artifact with the ref; the version stays unknown for a value (the artifact declared a hash).
    expect(by("ref-1")).toMatchObject({
      basis: "value",
      match: "kind",
      candidates: 1,
      matched_kind: "doc",
      matched_version_id: null,
    });
    expect(by("ref-1")?.matched_artifact_id).not.toBeNull();
    // AC14 and the canonical assertion: `p-7` as a page and an image is one ambiguous row of two candidates.
    expect(rows.filter((r) => r.artifact_ref === "p-7")).toEqual([
      expect.objectContaining({
        match: "ambiguous",
        candidates: 2,
        matched_artifact_id: null,
      }),
    ]);
    // AC15: only an input in every step is none; an output of one step and input of another bridges them.
    expect(by("bucket")).toMatchObject({ match: "none", candidates: 0 });
    expect(by("tmp")).toMatchObject({ match: "plain", candidates: 0 });
    // AC16: the hash of an ingest.parse is the document with its version; the hash of two chunks is ambiguous.
    expect(by(sha)).toMatchObject({
      basis: "value_hash",
      match: "kind",
      matched_kind: "document",
    });
    expect(by(sha)?.matched_version_id).not.toBeNull();
    expect(by(dup)).toMatchObject({
      basis: "value_hash",
      match: "ambiguous",
      candidates: 2,
    });

    // AC17: a row with a plain side is `matched`, the others `declared`; and the arrival order changes nothing.
    const edges = await edgesOf(forward);
    for (const e of edges.filter((x) => x.step === "make"))
      expect(e.link).toBe("declared");
    for (const e of edges.filter((x) => x.step === "use"))
      expect(e.link).toBe("matched");
    const resolved = async (t: Tenant) =>
      (
        await admin<
          {
            input_match: string | null;
            output_match: string | null;
            link: string;
          }[]
        >`
          select input_match, output_match, link_confidence as link from artifact_edge_resolved
          where tenant_id = ${t.tenantId} and project_id = ${t.projectId} and environment_id = ${t.environmentId}
          order by 1 nulls first, 2 nulls first, 3`
      ).map((r) => JSON.stringify(r));
    const view = (t: Tenant) =>
      plainMatches(t).then((r) =>
        r.map((x) => [
          x.artifact_ref,
          x.basis,
          x.match,
          x.candidates,
          x.matched_kind,
        ]),
      );
    expect(await view(reverse)).toEqual(await view(forward));
    expect(await resolved(reverse)).toEqual(await resolved(forward));
    expect(await edgesOf(reverse)).toEqual(await edgesOf(forward));
    const shape = async (t: Tenant) =>
      (await runsOf(t)).map((r) => [
        r.pipeline_ref,
        r.status,
        r.parent_ref,
        r.step_count,
      ]);
    expect(await shape(reverse)).toEqual(await shape(forward));
    // The edge the view resolves points at the artifact that matched.
    const [resolvedUse] = await admin<{ kind: string }[]>`
      select a.kind from artifact_edge_resolved r join artifact a on a.id = r.input_artifact_id
      join step s on s.id = r.step_id and s.name = 'use'
      where r.tenant_id = ${forward.tenantId} and r.environment_id = ${forward.environmentId} and r.input_match = 'kind'`;
    expect(resolvedUse?.kind).toBe("doc");
  });

  it("UC13: malformed lists are left out and listed, attempt 0 is no attempt, a list over the limit is dropped and the truncation is kept", async () => {
    const tenant = await seedTenant(admin, "pl-uc13c");
    await sendSpans(
      tenant,
      otlpSpan({
        name: "step bad",
        trace: 1,
        span: 1,
        attributes: [
          attribute("ctxflow.step.name", "bad"),
          attribute("ctxflow.step.attempt", 0),
          stringList("ctxflow.step.input_ids", ["a", "b"]),
          stringList("ctxflow.step.input_kinds", ["page"]),
          stringList("ctxflow.step.output_ids", ["x", "y"]),
          stringList("ctxflow.step.output_kinds", ["chunk", "chunk"]),
          intList("ctxflow.step.output_derived_counts", [1]),
          intList("ctxflow.step.output_derived_from", [0]),
        ],
      }),
    );
    const [bad] = await stepsOf(tenant);
    expect(bad?.attempt).toBeNull();
    expect(bad?.declared).toEqual({
      ignored: [
        "ctxflow.step.input_kinds",
        "ctxflow.step.output_derived_counts",
        "ctxflow.step.output_derived_from",
      ],
    });
    expect(shapeOf(await edgesOf(tenant), "bad")).toEqual({
      inputs: 2,
      outputs: 2,
      pairs: 0,
    });

    // 10 001 ids: the request is accepted, the list is left out and counted, the truncation stays.
    const many = Array.from({ length: 10_001 }, (_, i) => `o-${i}`);
    await sendSpans(
      tenant,
      otlpSpan({
        name: "step big",
        trace: 2,
        span: 2,
        attributes: [
          attribute("ctxflow.step.name", "big"),
          stringList("ctxflow.step.input_ids", ["in-1"]),
          stringList("ctxflow.step.output_ids", many),
          attribute("ctxflow.step.truncated", true),
        ],
      }),
    );
    const big = (await stepsOf(tenant)).find((s) => s.name === "big");
    expect(big?.declared).toEqual({ truncated: true });
    expect(shapeOf(await edgesOf(tenant), "big")).toEqual({
      inputs: 1,
      outputs: 0,
      pairs: 0,
    });
    await expect
      .poll(() => ignoredOf(tenant), { timeout: 10_000 })
      .toContain("ctxflow.step.output_ids");
  });

  it("UC13: the arrival order changes nothing: a child pipeline resolves its parent and a retry pair supersedes the failed attempt, by natural keys", async () => {
    const requests = (): OtlpSpan[][] => [
      [
        stepSpan({
          name: "load",
          trace: 1,
          span: 1,
          pipeline: { id: "parent-run" },
          outputs: [{ kind: "doc", id: "d-1", hash: "dd" }],
        }),
      ],
      [
        stepSpan({
          name: "split",
          trace: 2,
          span: 2,
          pipeline: { id: "child-run", parent: "parent-run" },
          inputs: [{ kind: "doc", id: "d-1", hash: "dd" }],
        }),
      ],
      [
        stepSpan({
          name: "ocr",
          trace: 3,
          span: 3,
          attempt: 1,
          failed: true,
          pipeline: { id: "child-run", parent: "parent-run" },
          inputs: [{ kind: "page", id: "pg-1" }],
        }),
      ],
      [
        stepSpan({
          name: "ocr",
          trace: 3,
          span: 4,
          attempt: 2,
          from: 2000,
          to: 3000,
          pipeline: { id: "child-run", parent: "parent-run" },
          inputs: [{ kind: "page", id: "pg-1" }],
        }),
      ],
    ];
    const forward = await seedTenant(admin, "pl-rev-a");
    for (const spans of requests()) await sendSpans(forward, ...spans);
    const reverse = await seedTenant(admin, "pl-rev-b");
    for (const spans of requests().reverse())
      await sendSpans(reverse, ...spans);
    const shape = async (t: Tenant) => ({
      runs: await admin`
        select r.pipeline_ref, r.parent_ref, pp.pipeline_ref as resolved_parent, r.status, r.step_count::int
        from pipeline_run r
        left join pipeline pp on pp.id = r.parent_pipeline_id
        where r.tenant_id = ${t.tenantId} and r.environment_id = ${t.environmentId}
        order by r.pipeline_ref`,
      superseded: await admin`
        select s.name, s.attempt, s.status from step_superseded u join step s on s.id = u.step_id
        where u.tenant_id = ${t.tenantId} and u.environment_id = ${t.environmentId}
        order by s.name, s.attempt`,
    });
    const expected = await shape(forward);
    expect(expected.runs).toEqual([
      {
        pipeline_ref: "child-run",
        parent_ref: "parent-run",
        resolved_parent: "parent-run",
        status: "ok",
        step_count: 3,
      },
      {
        pipeline_ref: "parent-run",
        parent_ref: null,
        resolved_parent: null,
        status: "ok",
        step_count: 1,
      },
    ]);
    expect(expected.superseded).toEqual([
      { name: "ocr", attempt: 1, status: "failed" },
    ]);
    expect(await shape(reverse)).toEqual(expected);
  });

  it("an attempt above the integer column range is left out and listed in declared.ignored; the largest one fits", async () => {
    const tenant = await seedTenant(admin, "pl-attempt-max");
    await sendSpans(
      tenant,
      stepSpan({ name: "big", trace: 1, span: 1, attempt: 2_147_483_648 }),
      stepSpan({ name: "max", trace: 2, span: 2, attempt: 2_147_483_647 }),
    );
    const steps = await stepsOf(tenant);
    const by = (name: string) => steps.find((s) => s.name === name);
    expect(by("big")?.attempt).toBeNull();
    expect(by("big")?.declared).toEqual({ ignored: ["ctxflow.step.attempt"] });
    expect(by("max")?.attempt).toBe(2_147_483_647);
  });
});

/** Id of a pipeline row by its ref. */
async function pipelineIdOf(tenant: Tenant, ref: string): Promise<number> {
  const [row] = await admin<{ id: number }[]>`
    select id from pipeline where environment_id = ${tenant.environmentId} and pipeline_ref = ${ref}`;
  if (row === undefined) throw new Error(`no pipeline ${ref}`);
  return row.id;
}

import postgres from "postgres";
import { stableRef } from "../support/ref.ts";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  RECENT_WINDOW,
  WINDOW,
  getJson,
  getRaw,
  postTraces,
  startServer,
  type RunningServer,
} from "./harness.ts";
import {
  edgesOf as edgesOfIn,
  shapeOf,
  stepsOf as stepsOfIn,
} from "./span-steps.ts";
import { readGolden, replayGolden } from "./golden.ts";
import {
  agentSpan,
  agentsInSteps,
  attribute,
  chainSpan,
  chunkReadBody,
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
  toolSpan,
  traceOf,
  type OtlpSpan,
} from "./pipeline-spans.ts";
import {
  seedEnvironment,
  seedSession,
  seedTenant,
  type Tenant,
} from "./seed.ts";
import type { Page } from "../../shared/agent-read";
import type {
  AnalyticsProvenanceGraph,
  AnalyticsAppCallRowsPage as AppCallRowsPage,
  AnalyticsAppCallsPage as AppCallsPage,
  AnalyticsPipelineFacets as PipelineFacets,
  AnalyticsPipelineGroupPage as PipelineGroupPage,
  AnalyticsPipelineRunDetail as PipelineRunDetail,
  AnalyticsProvenanceGraph as ProvenanceGraph,
  AnalyticsHealthBody as HealthSummary,
  AnalyticsConversationSummaryBody,
  AnalyticsPipelineRunPage,
  AnalyticsPipelineRunSummary,
  AnalyticsTurnDetailBody,
  AnalyticsTurnSummary,
  TraceDetail,
} from "../../app/src/generated/api/types.gen";

type ProvenanceNode = AnalyticsProvenanceGraph["nodes"][number];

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

/** Posts one OTLP request, expects it accepted. */
async function send(tenant: Tenant, body: unknown): Promise<void> {
  expect((await postTraces(server, tenant.secret, body)).status).toBe(200);
}

/** Posts the spans as one request of the service `svc`. */
const sendSpans = (tenant: Tenant, ...spans: OtlpSpan[]) =>
  send(tenant, requestBody("svc", ...spans));

const stepsOf = (tenant: Tenant) => stepsOfIn(admin, tenant);
const edgesOf = (tenant: Tenant) => edgesOfIn(admin, tenant);

/** Runs of the environment as the API lists them (`GET .../pipelines?${WINDOW}`), by ref. */
async function runsOf(tenant: Tenant) {
  const cookie = await seedSession(admin, tenant);
  const page = await getJson<AnalyticsPipelineRunPage>(
    server,
    cookie,
    `/api/v1/environments/${tenant.environmentId}/pipelines?${WINDOW}&limit=50`,
  );
  return page.items
    .map((r) => ({
      pipeline_ref: r.ref,
      /** The run that started it, when it is in the environment. */
      parent_ref: r.parentRef,
      status: r.status,
      open: r.open,
      step_count: r.stepCount,
      trace_count: r.traceCount,
      started_at: new Date(r.startedAt),
      ended_at: r.endedAt === null ? null : new Date(r.endedAt),
    }))
    .sort((x, y) => x.pipeline_ref.localeCompare(y.pipeline_ref));
}

/** Keys the ingest left out, as the environment counts them. */
async function ignoredOf(tenant: Tenant): Promise<string> {
  const [row] = await admin<{ ignored: unknown }[]>`
    select ignored_attributes as ignored from environment where id = ${tenant.environmentId}`;
  return JSON.stringify(row?.ignored ?? {});
}

describe("steps, pipelines and step turns from the SDK spans (POST /v1/traces)", () => {
  it("the golden of the SDK pipeline scenario and the shapes of split, merge and embed, a failed ocr with its retry", async () => {
    const tenant = await seedTenant(admin, "pl-uc8");
    const replay = replayGolden(readGolden("pipeline"));
    await send(tenant, replay.body);

    // every C8 key reached the ledger; none was counted as unknown.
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
        "data.write/null/ok",
        "embed/null/ok",
        "fetch/null/ok",
        "lookup/null/ok",
        "merge/null/ok",
        "ocr/1/failed",
        "ocr/2/ok",
        "only-step/null/ok",
        "outside/null/ok",
        "split/null/ok",
      ].sort(),
    );
    // The step outside the crm-sync run names no pipeline; the child run names the outer one as its parent.
    expect(steps.find((s) => s.name === "outside")?.pipeline_ref).toBe(
      "adhoc-1",
    );
    const child = steps.find((s) => s.name === "lookup");
    expect(child?.pipeline_ref).toBe("crm-sync-1-enrich");
    expect(child?.parent_pipeline_ref).toBe("crm-sync-1");
    // `fetch` runs inside `lookup`.
    const fetch = steps.find((s) => s.name === "fetch");
    expect(fetch?.parent_span_ref).toBe(replay.spanId("000000000000000d"));

    // Canonical assertion: embed derives by pairs, split by default.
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
    const kept = edges.filter((e) => e.step === "ocr" && e.attempt === 1);
    expect(kept.map((e) => e.input ?? e.output).sort()).toEqual([
      expect.stringMatching(/^plain:0ccb/),
      "plain:partial text of the first page",
    ]);

    // The agent span inside `lookup` is an agent turn, a child of that step. (SDK spans
    // carry `ctxflow.agent.*` only, so the turn is read from those keys.)
    const agents = await admin<{ parent_span_id: string }[]>`
      select parent_span_id from span
      where environment_id = ${tenant.environmentId} and turn_kind = 'agent'`;
    expect(agents).toEqual([
      { parent_span_id: replay.spanId("000000000000000d") },
    ]);

    // The retried ocr and the child run: the run is ok.
    const runs = await runsOf(tenant);
    expect(runs.find((r) => r.pipeline_ref === "crm-sync-1")?.status).toBe(
      "ok",
    );
    const child2 = runs.find((r) => r.pipeline_ref === "crm-sync-1-enrich");
    expect(child2?.parent_ref).toBe("crm-sync-1");
  });

  it("own spans: extract 1 to 3, merge 3 to 1, embed by pairs, an ocr that fails after declaring an output and is retried", async () => {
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
    // the failed attempt keeps its input and its declared output; two attempts, two steps.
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

  it("a decimal count in the derivation is refused (400), a whole double is read as an integer", async () => {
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

  it("CRM sync: dedup 3 to 2 drops one input; a record declared by a step and written by data.write is one artifact with two versions; a failed step fails the run, a retried one does not", async () => {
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

    // the inputs of dedup that no pair names, when every output derives explicitly.
    const dedup = (await edgesOf(tenant)).filter((e) => e.step === "dedup");
    const paired = new Set(
      dedup.filter((e) => e.output !== null).map((e) => e.input),
    );
    expect(
      dedup
        .filter((e) => e.output === null && e.input !== null)
        .map((e) => e.input)
        .filter((input) => !paired.has(input)),
    ).toEqual(["record:crm/1003"]);

    // two versions of one record (the one the step declared has no version).
    const versions = await admin<{ version_key: string }[]>`
      select distinct case when r.version_label is not null then 'v:' || r.version_label
          when r.version_hash is not null then 'h:' || r.version_hash else '' end as version_key
      from span_artifact_ref r
      where r.environment_id = ${tenant.environmentId} and r.artifact_kind = 'record' and r.artifact_ref = 'crm/1003'
      order by 1`;
    expect(versions.map((v) => v.version_key)).toEqual(["", "v:8", "v:9"]);

    // times from the steps, failed when a step failed and nothing retried it.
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

  it("an input nobody produces has no output row and no step is invented; an LLM call and an HTTP call in a step without an agent belong to the synthesized turn of the trace", async () => {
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
    const cookie = await seedSession(admin, tenant);
    const turn = await getJson<AnalyticsTurnDetailBody>(
      server,
      cookie,
      `${api(tenant)}/turns/${traceOf(1)}-${spanOf(1)}`,
    );
    expect(turn.ref).toBe(`${traceOf(1)}-${spanOf(1)}`);
    expect(turn.tokensIn).toBe(5);
    expect(turn.outsideTool.operations.map((o) => o.protocol)).toEqual([
      "http",
    ]);
  });

  it("nested pipelines in one trace, across traces in any arrival order, steps in steps, and ingest.run > ingest.document > ingest.chunk", async () => {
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
    }
    expect(id("o-1")?.parent_ref).toBeNull();

    // ingest.run > ingest.document > ingest.chunk: two steps without artifacts and one with.
    const hash = hex("e");
    await sendSpans(
      tenant,
      otlpSpan({
        name: "ingest.run",
        trace: 6,
        span: 10,
        from: 0,
        to: 9000,
        attributes: [attribute("ctxflow.ingest.operation", "run")],
      }),
      otlpSpan({
        name: "ingest.document",
        trace: 6,
        span: 11,
        parent: 10,
        from: 100,
        to: 8000,
        attributes: [
          attribute("ctxflow.ingest.operation", "document"),
          attribute("ctxflow.source_id", "doc-7"),
        ],
      }),
      otlpSpan({
        name: "ingest.chunk",
        trace: 6,
        span: 12,
        parent: 11,
        from: 200,
        to: 900,
        attributes: [
          attribute("ctxflow.ingest.operation", "chunk"),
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

  it("a turn per agent inside each step, with its step; tool calls, items, tokens and operations on their own turn", async () => {
    const tenant = await seedTenant(admin, "pl-uc12");
    await sendSpans(tenant, ...agentsInSteps(1, true));
    const cookie = await seedSession(admin, tenant);
    const turnOf = (span: number) =>
      getJson<AnalyticsTurnDetailBody>(
        server,
        cookie,
        `${api(tenant)}/turns/${traceOf(1)}-${spanOf(span)}`,
      );
    const [researcher, writer, checker] = [
      await turnOf(2),
      await turnOf(6),
      await turnOf(11),
    ];
    // Each agent turn runs in its step, with its own tokens.
    expect(
      [researcher, writer, checker].map((t) => [
        t.step?.stepName,
        t.tokensIn,
        t.tokensOut,
      ]),
    ).toEqual([
      ["extract", 10, 20],
      ["extract", 3, 4],
      ["answer", null, null],
    ]);
    // Tool calls and items are on their own turn.
    expect(
      [researcher, writer, checker].map((t) =>
        t.toolCalls.map((c) => [c.toolName, c.contextItems.map((i) => i.ref)]),
      ),
    ).toEqual([
      [["search", ["c-1", "c-2"]]],
      [["lookup", []]],
      [["search", ["c-3"]]],
    ]);
    // an HTTP call under a tool is the tool's and its turn's; one in the step outside the agents has no turn.
    expect(researcher.toolCalls[0]?.activity.operations).toHaveLength(1);
    expect(
      [researcher, writer, checker].flatMap((t) => t.outsideTool.operations),
    ).toEqual([]);
    const run = await getJson<PipelineRunDetail>(
      server,
      cookie,
      `${api(tenant)}/pipelines/p-1`,
    );
    // The step lists the HTTP calls that belong to no turn: the one outside the agents (span 9).
    // The one under the tool of the researcher (span 4) is that turn's.
    expect(
      run.steps
        .find((st) => st.name === "extract")
        ?.calls.map((c) => c.span.spanRef)
        .sort(),
    ).toEqual(
      [9]
        .map((n) => stableRef(tenant.environmentId, traceOf(1), spanOf(n)))
        .sort(),
    );
    // The trace has exactly the three agent turns: no trace-root turn.
    const detail = await getJson<TraceDetail>(
      server,
      cookie,
      `${api(tenant)}/traces/${stableRef(tenant.environmentId, traceOf(1))}`,
    );
    expect(detail.links.turns.map((t) => t.ref).sort()).toEqual(
      [2, 6, 11].map((n) => `${traceOf(1)}-${spanOf(n)}`).sort(),
    );
    // The three agents name the same conversation (`gen_ai.conversation.id`).
    expect(detail.links.turns.map((t) => t.conversationRef)).toEqual(
      Array(3).fill(stableRef(tenant.environmentId, "conv-1")),
    );
  });

  it("an outer agent that contains a step turn sums only its own LLM calls: neither a CHAIN's aggregate nor its own aggregate includes the step's tokens", async () => {
    const tenant = await seedTenant(admin, "pl-uc12-usage");
    const tokens = (n: number) => [
      attribute("gen_ai.usage.input_tokens", n),
      attribute("gen_ai.usage.output_tokens", n),
    ];
    const shape = (
      trace: number,
      outer: { chain: boolean; agentTokens?: number },
    ): OtlpSpan[] => [
      chainSpan({
        trace,
        span: 1,
        from: 0,
        to: 5000,
        tokensIn: outer.chain ? 100 : undefined,
        tokensOut: outer.chain ? 100 : undefined,
      }),
      agentSpan({
        agent: "outer",
        trace,
        span: 2,
        parent: 1,
        from: 100,
        to: 4900,
        attributes:
          outer.agentTokens === undefined ? [] : tokens(outer.agentTokens),
      }),
      llmSpan({
        trace,
        span: 3,
        parent: 2,
        from: 200,
        to: 800,
        tokensIn: 10,
        tokensOut: 10,
      }),
      stepSpan({
        name: "inner",
        trace,
        span: 4,
        parent: 2,
        from: 1000,
        to: 4000,
        pipeline: { id: `p-${trace}`, name: "usage" },
      }),
      agentSpan({
        agent: "inner",
        trace,
        span: 5,
        parent: 4,
        from: 1100,
        to: 3900,
      }),
      llmSpan({
        trace,
        span: 6,
        parent: 5,
        from: 1200,
        to: 3800,
        tokensIn: 7,
        tokensOut: 7,
      }),
    ];
    // Trace 1: a CHAIN above the outer agent donates 100. Trace 2: the outer agent reports 17 itself.
    await sendSpans(tenant, ...shape(1, { chain: true }));
    await sendSpans(tenant, ...shape(2, { chain: false, agentTokens: 17 }));
    const cookie = await seedSession(admin, tenant);
    const turnOf = (trace: number, span: number) =>
      getJson<AnalyticsTurnDetailBody>(
        server,
        cookie,
        `${api(tenant)}/turns/${traceOf(trace)}-${spanOf(span)}`,
      );
    const turns = [
      await turnOf(1, 2),
      await turnOf(1, 5),
      await turnOf(2, 2),
      await turnOf(2, 5),
    ];
    expect(turns.map((t) => [t.ref, t.tokensIn, t.tokensOut])).toEqual([
      [`${traceOf(1)}-${spanOf(2)}`, 10, 10],
      [`${traceOf(1)}-${spanOf(5)}`, 7, 7],
      [`${traceOf(2)}-${spanOf(2)}`, 10, 10],
      [`${traceOf(2)}-${spanOf(5)}`, 7, 7],
    ]);
  }, 120_000);

  it("malformed lists are left out and listed, attempt 0 is no attempt, a list over the limit is dropped and the truncation is kept", async () => {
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

  it("the arrival order changes nothing: a child pipeline resolves its parent and a retry pair supersedes the failed attempt, by natural keys", async () => {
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
      runs: (await runsOf(t)).map((r) => ({
        pipeline_ref: r.pipeline_ref,
        resolved_parent: r.parent_ref,
        status: r.status,
        step_count: r.step_count,
      })),
      // The failed attempt a retry took over: the run is ok and lists no step as failed.
      attempts: (await stepsOf(t))
        .filter((s) => s.name === "ocr")
        .map((s) => [s.attempt, s.status]),
    });
    const expected = await shape(forward);
    expect(expected.runs).toEqual([
      {
        pipeline_ref: "child-run",
        resolved_parent: "parent-run",
        status: "ok",
        step_count: 3,
      },
      {
        pipeline_ref: "parent-run",
        resolved_parent: null,
        status: "ok",
        step_count: 1,
      },
    ]);
    expect(expected.attempts).toEqual([
      [1, "failed"],
      [2, "ok"],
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

// ---------------------------------------------------------------------------------------------
// The reads of the provenance graph and of the runs, over the HTTP API (POST /v1/traces, then GET)
// ---------------------------------------------------------------------------------------------

const api = (tenant: Tenant) => `/api/v1/environments/${tenant.environmentId}`;

/** A node as one line: `kind:ref@version` for an artifact (`*` start, state when known), the name of a step, `turn`, `group:<n> <kind>`. */
function nodeLabel(n: ProvenanceNode): string {
  switch (n.type) {
    case "artifact":
      return `${n.kind}:${n.ref}@${n.versionKey ?? "-"}${n.start ? "*" : ""}${
        n.versionState === "unknown" ? "" : ` (${n.versionState})`
      }`;
    case "step":
      return `step ${n.name}${n.attempt === null ? "" : ` #${n.attempt}`}${n.status === "failed" ? " failed" : ""}${n.superseded ? " superseded" : ""}`;
    case "turn":
      return "turn";
    case "group":
      return `group:${n.count} ${n.kind ?? n.of}`;
  }
}

/** The graph as sorted lines: its nodes and its edges `from > to [confidence | ended | match]`. */
function graphShape(g: ProvenanceGraph) {
  const label = new Map(g.nodes.map((n) => [n.id, nodeLabel(n)]));
  return {
    nodes: g.nodes.map(nodeLabel).sort(),
    edges: g.edges
      .map(
        (e) =>
          `${label.get(e.from)} > ${label.get(e.to)} [${
            e.kind === "consumption" ? e.match : (e.ended ?? e.confidence)
          }]`,
      )
      .sort(),
  };
}

/** The turn of the conversation `s-<label>` that `chunkReadBody` posts, and the span of its tool call, found through the API. */
async function readTurnOf(
  tenant: Tenant,
  cookie: string,
  label: string,
): Promise<{ turnRef: string; call: string }> {
  const conversations = await getJson<Page<AnalyticsConversationSummaryBody>>(
    server,
    cookie,
    `${api(tenant)}/conversations?${WINDOW}&limit=100`,
  );
  const conversation = conversations.items.find((c) => c.key === `s-${label}`);
  if (conversation === undefined) throw new Error(`no conversation s-${label}`);
  const turns = await getJson<Page<AnalyticsTurnSummary>>(
    server,
    cookie,
    `${api(tenant)}/conversations/${conversation.ref}/turns`,
  );
  const first = turns.items[0];
  if (first === undefined) throw new Error("no turn");
  const detail = await getJson<AnalyticsTurnDetailBody>(
    server,
    cookie,
    `${api(tenant)}/turns/${first.ref}`,
  );
  const call = detail.toolCalls[0];
  if (call === undefined) throw new Error("no tool call");
  return { turnRef: first.ref, call: call.spanRef };
}

describe("provenance reads over HTTP: chain of an item, runs and forward walk, App calls", () => {
  it("the chain of a retrieved chunk goes back to its document and step; no ingest.chunk gives an unobserved link; a record; a collision; an item with no id is in no chain", async () => {
    const tenant = await seedTenant(admin, "pv-uc15");
    const cookie = await seedSession(admin, tenant);
    const [H1, H2, H4] = ["1", "2", "4"].map(hex);
    const SOURCE_HASH = hex("a");
    // The chunk is made in trace 1 (parse, chunk) and written in trace 2 (upsert).
    await send(
      tenant,
      pipelineBody({
        name: "ingest.parse",
        service: "parser",
        trace: 1,
        span: 1,
        at: "08:00:00",
        sourceId: "doc-1",
        sourceVersion: "v1",
        sourceHash: SOURCE_HASH,
      }),
    );
    await send(
      tenant,
      pipelineBody({
        name: "ingest.chunk",
        service: "splitter",
        trace: 1,
        span: 2,
        at: "08:01:00",
        sourceId: "doc-1",
        sourceVersion: "v1",
        ids: ["c-1"],
        hashes: [H1],
      }),
    );
    await send(
      tenant,
      pipelineBody({
        name: "ingest.upsert",
        service: "idx-a",
        trace: 2,
        span: 3,
        at: "08:02:00",
        sourceId: "doc-1",
        sourceVersion: "v1",
        ids: ["c-1"],
        hashes: [H1],
      }),
    );
    // A chunk no ingest.chunk names: only the declared source keys of its upsert say where it came from.
    await send(
      tenant,
      pipelineBody({
        name: "ingest.upsert",
        service: "idx-a",
        trace: 3,
        span: 4,
        at: "08:03:00",
        sourceId: "doc-2",
        sourceVersion: "v1",
        ids: ["c-2"],
        hashes: [H2],
      }),
    );
    // A record written by data.write; a chunk id live with two hashes in two indexes.
    await send(
      tenant,
      pipelineBody({
        name: "data.write",
        service: "crm-sync",
        trace: 4,
        span: 5,
        at: "08:04:00",
        record: { source: "crm", ids: ["1003"], versions: ["8"] },
      }),
    );
    await send(
      tenant,
      pipelineBody({
        name: "ingest.upsert",
        service: "idx-a",
        trace: 5,
        span: 6,
        at: "08:05:00",
        ids: ["c-9"],
        hashes: [H1],
      }),
    );
    await send(
      tenant,
      pipelineBody({
        name: "ingest.upsert",
        service: "idx-b",
        trace: 6,
        span: 7,
        at: "08:06:00",
        ids: ["c-9"],
        hashes: [H2],
      }),
    );
    // The reads: c-1 by id and hash, c-2, c-9 with no hash, an item with neither id nor hash, a hash-only item.
    await send(tenant, chunkReadBody("1", "09:00:00", ["c-1"], [H1]));
    await send(tenant, chunkReadBody("2", "09:01:00", ["c-2"], [H2]));
    await send(tenant, chunkReadBody("3", "09:02:00", ["c-9"], [""]));
    await send(tenant, chunkReadBody("4", "09:03:00", [""], [""]));
    await send(tenant, chunkReadBody("5", "09:04:00", [""], [H4]));
    await send(
      tenant,
      requestBody(
        "crm-agent",
        agentSpan({
          agent: "crm",
          trace: 20,
          span: 1,
          at: "09:05:00",
          attributes: [attribute("gen_ai.conversation.id", "s-6")],
        }),
        toolSpan({
          tool: "lookup",
          trace: 20,
          span: 2,
          parent: 1,
          at: "09:05:00",
          from: 100,
          to: 500,
          attributes: [
            attribute("ctxflow.data.source", "crm"),
            stringList("ctxflow.data.record_ids", ["1003"]),
            stringList("ctxflow.data.record_versions", ["8"]),
          ],
        }),
      ),
    );
    const chain = async (label: string, rank = 0, extra = "") => {
      const { turnRef, call } = await readTurnOf(tenant, cookie, label);
      return getJson<ProvenanceGraph>(
        server,
        cookie,
        `${api(tenant)}/provenance?start=item&turn=${turnRef}&call=${call}&rank=${rank}${extra}`,
      );
    };

    // c-1: document@v -> (ingest.chunk) -> chunk@h -> (ingest.upsert) -> chunk@h -> turn, declared. The
    // chunk@h is one node, so the upsert is a 2-cycle on it (the graph contract allows a back edge); the
    // unobserved link the upsert's declared source keys give is hidden because a declared route joins the same versions.
    const c1 = await chain("1");
    expect(c1.start).toEqual({ match: "version" });
    expect(c1.instrumented).toBe(true);
    expect(graphShape(c1)).toEqual({
      nodes: [
        `chunk:c-1@h:${H1}* (current)`,
        `document:doc-1@v:v1 (current)`,
        "step ingest.chunk",
        "step ingest.parse",
        "step ingest.upsert",
        "turn",
      ].sort(),
      edges: [
        `chunk:c-1@h:${H1}* (current) > step ingest.upsert [declared]`,
        `chunk:c-1@h:${H1}* (current) > turn [version]`,
        `document:doc-1@v:v1 (current) > step ingest.chunk [declared]`,
        `step ingest.chunk > chunk:c-1@h:${H1}* (current) [declared]`,
        `step ingest.parse > document:doc-1@v:v1 (current) [declared]`,
        `step ingest.upsert > chunk:c-1@h:${H1}* (current) [declared]`,
      ].sort(),
    });
    expect(c1.bounds).toEqual({
      depth: 6,
      depthReached: false,
      hopsCut: false,
      nodesCut: 0,
    });

    // c-2: no ingest.chunk in any trace: the link document -> chunk is `unobserved` and has no step node.
    const c2 = await chain("2");
    expect(graphShape(c2).edges).toContain(
      `document:doc-2@v:v1 > chunk:c-2@h:${H2}* (current) [unobserved]`,
    );
    expect(c2.nodes.filter((n) => n.type === "step").map(nodeLabel)).toEqual([
      "step ingest.upsert",
    ]);

    // The record the tool read: record@v:8 <- data.write.
    const record = await chain("6");
    expect(record.start).toEqual({ match: "version" });
    expect(graphShape(record)).toEqual({
      nodes: ["record:crm/1003@v:8* (current)", "step data.write", "turn"],
      edges: [
        "record:crm/1003@v:8* (current) > turn [version]",
        "step data.write > record:crm/1003@v:8* (current) [declared]",
      ],
    });

    // c-9 with no hash is live with two hashes in two indexes: both versions are candidates (C-A).
    const c9 = await chain("3");
    expect(c9.start).toEqual({ match: "ambiguous" });
    expect(
      c9.nodes
        .filter((n) => n.type === "artifact" && n.start)
        .map(nodeLabel)
        .sort(),
    ).toEqual([`chunk:c-9@h:${H1}* (current)`, `chunk:c-9@h:${H2}* (current)`]);
    expect(c9.edges.filter((e) => e.kind === "consumption")).toHaveLength(2);
    // each candidate node says how many candidates there are.
    expect(
      c9.nodes.flatMap((n) =>
        n.type === "artifact" && n.start ? [n.ambiguous] : [],
      ),
    ).toEqual([{ candidates: 2 }, { candidates: 2 }]);
    // An item with no id and no hash is in no chain; one with a hash nobody wrote is in none either.
    for (const label of ["4", "5"]) {
      const none = await chain(label);
      expect({
        start: none.start,
        nodes: none.nodes,
        edges: none.edges,
      }).toEqual({
        start: { match: "none" },
        nodes: [],
        edges: [],
      });
    }
    // A turn, call or rank that does not exist is a 404, a malformed query a 400.
    const base = `${api(tenant)}/provenance?start=item`;
    const { turnRef, call } = await readTurnOf(tenant, cookie, "1");
    for (const [path, status] of [
      [`${base}&turn=nope&call=${call}&rank=0`, 404],
      [`${base}&turn=${turnRef}&call=nope&rank=0`, 404],
      [`${base}&turn=${turnRef}&call=${call}&rank=99`, 404],
      [`${base}&turn=${turnRef}&call=${call}`, 400],
      [`${api(tenant)}/provenance?start=artifact&kind=chunk&ref=nope`, 404],
      [
        `${api(tenant)}/provenance?start=artifact&kind=chunk&ref=c-1&version=v:nope`,
        404,
      ],
      [`${api(tenant)}/provenance?start=run&run=nope`, 404],
      [`${api(tenant)}/provenance?start=run&run=x&depth=13`, 400],
      [`${api(tenant)}/pipelines/nope`, 404],
      ...["foo 1", "1", "2026-02-30 10:00:00+00"].map(
        (time) =>
          [
            `${api(tenant)}/pipelines?${WINDOW}&cursor=${Buffer.from(JSON.stringify([time, "a".repeat(22)])).toString("base64url")}`,
            400,
          ] as const,
      ),
      // A run ref is free text (the raw pipeline id): "x y" is a valid ref in a cursor.
      [
        `${api(tenant)}/pipelines?${WINDOW}&cursor=${Buffer.from(JSON.stringify(["2026-11-18 18:24:05.729+00", "x y"])).toString("base64url")}`,
        200,
      ],
    ] as const) {
      expect([path, (await getRaw(server, cookie, path)).status]).toEqual([
        path,
        status,
      ]);
    }
  }, 240_000);

  it("runs of a pipeline with a retried step, a child, a failed run and a run of a trace; the run graph forward, groups and limits; a replaced version", async () => {
    const tenant = await seedTenant(admin, "pv-uc16");
    const cookie = await seedSession(admin, tenant);
    const hash = (i: number) => i.toString(16).padStart(64, "0");
    const chunks = Array.from({ length: 50 }, (_, i) => ({
      kind: "chunk",
      id: `c-${i + 1}`,
      hash: hash(i + 1),
    }));
    const pdf = { id: "pdf", name: "pdf-ingest" };
    await sendSpans(
      tenant,
      stepSpan({
        name: "ocr",
        trace: 1,
        span: 1,
        from: 0,
        to: 1000,
        attempt: 1,
        failed: true,
        pipeline: pdf,
        inputs: [{ kind: "page", id: "pg-1" }],
      }),
      stepSpan({
        name: "ocr",
        trace: 1,
        span: 2,
        from: 2000,
        to: 3000,
        attempt: 2,
        pipeline: pdf,
        inputs: [{ kind: "page", id: "pg-1" }],
        outputs: [{ kind: "text", id: "t-1", hash: hash(900) }],
      }),
      stepSpan({
        name: "split",
        trace: 1,
        span: 3,
        from: 3100,
        to: 4000,
        pipeline: pdf,
        inputs: [{ kind: "text", id: "t-1", hash: hash(900) }],
        outputs: chunks,
      }),
      stepSpan({
        name: "embed",
        trace: 1,
        span: 4,
        parent: 3,
        from: 3200,
        to: 3900,
        pipeline: pdf,
        inputs: chunks.slice(0, 2),
        outputs: [
          { kind: "vector", id: "v-1" },
          { kind: "vector", id: "v-2" },
        ],
        derived: [[0], [1]],
      }),
    );
    // The dedup step is written by another worker: the run is in two worker groups.
    await send(
      tenant,
      requestBody(
        "dedup-worker",
        // Three chunks in, two out by pairs: the third is dropped.
        stepSpan({
          name: "dedup",
          trace: 1,
          span: 5,
          from: 4100,
          to: 4500,
          pipeline: pdf,
          inputs: chunks.slice(2, 5),
          outputs: [
            { kind: "unique", id: "u-3" },
            { kind: "unique", id: "u-4" },
          ],
          derived: [[0], [1]],
        }),
      ),
    );
    await sendSpans(
      tenant,
      stepSpan({
        name: "ocr-page",
        trace: 2,
        span: 6,
        pipeline: { id: "pdf-page-7", name: "page", parent: "pdf" },
      }),
    );
    await sendSpans(
      tenant,
      stepSpan({
        name: "fetch",
        trace: 3,
        span: 7,
        failed: true,
        pipeline: { id: "broken", name: "broken" },
      }),
    );
    // A small pipeline whose chunk a turn retrieves, written by an ingest.upsert with no pipeline (a run of a trace).
    const mini = { id: "mini", name: "mini" };
    const small = ["m-1", "m-2", "m-3"].map((id, i) => ({
      kind: "chunk",
      id,
      hash: hash(100 + i),
    }));
    await sendSpans(
      tenant,
      stepSpan({
        name: "split",
        trace: 4,
        span: 8,
        pipeline: mini,
        inputs: [{ kind: "text", id: "mt-1", hash: hash(901) }],
        outputs: small,
      }),
    );
    await send(
      tenant,
      pipelineBody({
        name: "ingest.upsert",
        service: "idx-a",
        trace: 5,
        span: 9,
        at: "08:40:00",
        ids: ["m-1"],
        hashes: [hash(100)],
      }),
    );
    await send(tenant, chunkReadBody("1", "09:00:00", ["m-1"], [hash(100)]));
    // c-1 is written at v1, read, then rewritten: the read version is replaced.
    await send(
      tenant,
      pipelineBody({
        name: "ingest.upsert",
        service: "idx-a",
        trace: 6,
        span: 10,
        at: "08:30:00",
        ids: ["c-1"],
        hashes: [hash(1)],
      }),
    );
    await send(tenant, chunkReadBody("2", "09:10:00", ["c-1"], [hash(1)]));
    // A turn that reads the rewritten version: it must not hang on the version of the first write.
    await send(tenant, chunkReadBody("3", "10:30:00", ["c-1"], [hash(777)]));
    await send(
      tenant,
      pipelineBody({
        name: "ingest.upsert",
        service: "idx-a",
        trace: 6,
        span: 11,
        at: "10:00:00",
        ids: ["c-1"],
        hashes: [hash(777)],
      }),
    );

    const list = await getJson<AnalyticsPipelineRunPage>(
      server,
      cookie,
      `${api(tenant)}/pipelines?${WINDOW}&limit=50`,
    );
    expect(list.instrumented).toBe(true);
    const byName = new Map(
      list.items.map((r) => [r.name ?? r.stepNames.join(","), r]),
    );
    expect([...byName.keys()].sort()).toEqual(
      ["broken", "mini", "page", "pdf-ingest"].sort(),
    );
    // The retried ocr does not fail the run; a failed step nobody retried does.
    expect(byName.get("pdf-ingest")).toMatchObject({
      status: "ok",
      stepCount: 5,
      failedSteps: 0,
      traceCount: 1,
      parentRef: null,
    });
    expect(byName.get("broken")).toMatchObject({
      status: "failed",
      failedSteps: 1,
    });
    // An `ingest.upsert` with no pipeline id is no run.
    expect(byName.has("ingest.upsert")).toBe(false);
    const pdfRun = byName.get("pdf-ingest");
    const child = byName.get("page");
    if (pdfRun === undefined || child === undefined) throw new Error("runs");
    expect(child).toMatchObject({
      parentRef: pdfRun.ref,
      parentName: "pdf-ingest",
    });
    const failed = await getJson<AnalyticsPipelineRunPage>(
      server,
      cookie,
      `${api(tenant)}/pipelines?${WINDOW}&status=failed`,
    );
    expect(failed.items.map((r) => r.name)).toEqual(["broken"]);

    // Search, filters, groups: the same dataset. A run of a trace is named by its step.
    const runName = (r: AnalyticsPipelineRunSummary) =>
      r.name ?? r.stepNames[0];
    const names = async (query: string) =>
      (
        await getJson<AnalyticsPipelineRunPage>(
          server,
          cookie,
          `${api(tenant)}/pipelines?${WINDOW}&limit=50&${query}`,
        )
      ).items
        .map(runName)
        .sort();
    const miniRef = byName.get("mini")?.ref ?? "";
    expect(list.items).toHaveLength(4);
    // Text on the pipeline name (any case) and the run ref; `%` is a plain character.
    // The run ref is the raw pipeline id (`pdf-page-7`), so it matches too.
    expect(await names("q=pdf")).toEqual(["page", "pdf-ingest"]);
    expect(await names("q=PDF-ING")).toEqual(["pdf-ingest"]);
    expect(await names(`q=${miniRef.slice(0, 10)}`)).toEqual(["mini"]);
    expect(await names("q=%25")).toEqual([]);
    expect(await names("q=nothing-like-it")).toEqual([]);
    // Exact pipeline name, worker of any step (a run of a trace too), step name, artifact as input or output.
    expect(await names("name=pdf-ingest")).toEqual(["pdf-ingest"]);
    expect(await names("name=pdf")).toEqual([]);
    expect(await names("worker=dedup-worker")).toEqual(["pdf-ingest"]);
    expect(await names("worker=svc")).toEqual([
      "broken",
      "mini",
      "page",
      "pdf-ingest",
    ]);
    // The `ingest.upsert` spans have no pipeline id: they are in no run.
    expect(await names("worker=idx-a")).toEqual([]);
    expect(await names("step=ocr")).toEqual(["pdf-ingest"]);
    expect(await names("step=ocr-page")).toEqual(["page"]);
    expect(await names("step=oc")).toEqual([]);
    expect(await names("artifactKind=page&artifactRef=pg-1")).toEqual([
      "pdf-ingest",
    ]);
    expect(await names("artifactKind=chunk&artifactRef=m-1")).toEqual(["mini"]);
    expect(await names("artifactKind=document&artifactRef=m-1")).toEqual([]);
    // Combined with each other, with status and with paging.
    expect(await names("worker=svc&status=failed")).toEqual(["broken"]);
    expect(await names("q=pdf&step=dedup&worker=dedup-worker")).toEqual([
      "pdf-ingest",
    ]);
    expect(await names("worker=svc&step=ingest.upsert")).toEqual([]);
    expect(
      await names("worker=idx-a&artifactKind=chunk&artifactRef=m-1"),
    ).toEqual([]);
    const svcFirst = await getJson<AnalyticsPipelineRunPage>(
      server,
      cookie,
      `${api(tenant)}/pipelines?${WINDOW}&worker=svc&limit=3`,
    );
    const svcSecond = await getJson<AnalyticsPipelineRunPage>(
      server,
      cookie,
      `${api(tenant)}/pipelines?${WINDOW}&worker=svc&limit=3&cursor=${svcFirst.nextCursor}`,
    );
    expect(svcFirst.items).toHaveLength(3);
    expect(svcSecond.items).toHaveLength(1);
    expect(svcSecond.nextCursor).toBeNull();
    for (const bad of [
      "artifactKind=chunk",
      "artifactRef=c-1",
      "group=x",
      "q=",
      "groupBy=status&group=bogus",
      "groupBy=day&group=2027-02-30",
      "groupBy=colour",
    ]) {
      expect(
        (
          await getRaw(
            server,
            cookie,
            `${api(tenant)}/pipelines?${WINDOW}&${bad}`,
          )
        ).status,
      ).toBe(400);
    }
    // The pickers come from the data.
    const facets = await getJson<PipelineFacets>(
      server,
      cookie,
      `${api(tenant)}/pipelines/facets`,
    );
    expect(facets.names).toEqual(["broken", "mini", "page", "pdf-ingest"]);
    // `idx-a` only wrote spans with no pipeline id: it is the worker of no run.
    expect(facets.workers).toEqual(["dedup-worker", "svc"]);
    expect(facets.steps).toEqual(
      expect.arrayContaining(["dedup", "ocr", "ocr-page", "split"]),
    );
    expect(facets.artifactKinds).toEqual(
      expect.arrayContaining(["chunk", "page", "text", "unique", "vector"]),
    );
    expect(facets.truncated).toBe(false);
    // Groups: counts of runs, failed runs and runs with inputs not through.
    const groups = async (query: string) =>
      Object.fromEntries(
        (
          await getJson<PipelineGroupPage>(
            server,
            cookie,
            `${api(tenant)}/pipelines?${WINDOW}&${query}`,
          )
        ).groups.map((g) => [g.key, [g.runs, g.failedRuns, g.notThroughRuns]]),
      );
    // No run without a pipeline id: the two `ingest.upsert` traces are in no group.
    expect(await groups("groupBy=name")).toEqual({
      broken: [1, 1, 0],
      mini: [1, 0, 0],
      page: [1, 0, 0],
      "pdf-ingest": [1, 0, 0],
    });
    // The pdf run has a step of each of two workers: it is in both groups.
    expect(await groups("groupBy=worker")).toEqual({
      svc: [4, 1, 0],
      "dedup-worker": [1, 0, 0],
    });
    expect(await names("groupBy=worker&group=dedup-worker")).toEqual([
      "pdf-ingest",
    ]);
    expect(await names("groupBy=worker&group=svc")).toContain("pdf-ingest");
    expect(await groups("groupBy=status")).toEqual({
      failed: [1, 1, 0],
      ok: [3, 0, 0],
    });
    expect(await names("groupBy=status&group=failed")).toEqual(["broken"]);
    expect(await names("groupBy=status&group=ok")).toHaveLength(3);
    expect(await names("groupBy=status&group=notThrough")).toEqual([]);
    expect(await groups("groupBy=day")).toEqual({ "2027-01-15": [4, 1, 0] });
    expect(await names("groupBy=day&group=2027-01-15")).toHaveLength(4);
    expect(await names("groupBy=day&group=2027-01-16")).toEqual([]);
    // `q=pdf` also matches the run ref `pdf-page-7` of the child run.
    expect(await groups("groupBy=worker&q=pdf")).toEqual({
      svc: [2, 0, 0],
      "dedup-worker": [1, 0, 0],
    });
    const groupPaged = await getJson<AnalyticsPipelineRunPage>(
      server,
      cookie,
      `${api(tenant)}/pipelines?${WINDOW}&groupBy=day&group=2027-01-15&limit=2`,
    );
    expect(groupPaged.items).toHaveLength(2);
    expect(groupPaged.nextCursor).not.toBeNull();
    // Another environment with the same names: its runs and values never cross.
    const other = await seedTenant(admin, "pv-uc16-other");
    const otherCookie = await seedSession(admin, other);
    await send(
      other,
      requestBody(
        "svc",
        stepSpan({
          name: "ocr",
          trace: 1,
          span: 1,
          pipeline: { id: "pdf", name: "pdf-ingest" },
          outputs: [{ kind: "chunk", id: "m-1", hash: hex("1") }],
        }),
      ),
    );
    for (const query of [
      "q=pdf",
      "name=pdf-ingest",
      "worker=svc",
      "step=ocr",
      "artifactKind=chunk&artifactRef=m-1",
    ]) {
      const theirs = await getJson<AnalyticsPipelineRunPage>(
        server,
        otherCookie,
        `${api(other)}/pipelines?${WINDOW}&${query}`,
      );
      expect(theirs.items).toHaveLength(1);
      // The run ref is the raw pipeline id, so both environments have a run `pdf`: this one is its own
      // run of one step, not the five steps of the first environment.
      expect(theirs.items[0]).toMatchObject({ ref: pdfRun.ref, stepCount: 1 });
    }
    expect(
      await getJson<PipelineGroupPage>(
        server,
        otherCookie,
        `${api(other)}/pipelines?${WINDOW}&groupBy=worker`,
      ),
    ).toMatchObject({ groups: [{ key: "svc", runs: 1 }] });
    expect(
      await getJson<PipelineFacets>(
        server,
        otherCookie,
        `${api(other)}/pipelines/facets`,
      ),
    ).toMatchObject({
      names: ["pdf-ingest"],
      workers: ["svc"],
      steps: ["ocr"],
    });
    expect(
      (await getRaw(server, otherCookie, `${api(tenant)}/pipelines/facets`))
        .status,
    ).not.toBe(200);
    // Another environment of the SAME tenant with the same names, worker and chunk, and names of its
    // own: the chain key keeps it out of every search, filter, group and picker of this one.
    const envB = await seedEnvironment(admin, tenant, "pv-uc22-env-b");
    await send(
      envB,
      requestBody(
        "svc",
        stepSpan({
          name: "ocr",
          trace: 1,
          span: 1,
          pipeline: { id: "pdf", name: "pdf-ingest" },
          outputs: [{ kind: "chunk", id: "m-1", hash: hex("1") }],
        }),
        stepSpan({
          name: "b-only-step",
          trace: 1,
          span: 2,
          pipeline: { id: "pdf", name: "pdf-ingest" },
          inputs: [{ kind: "chunk", id: "m-1", hash: hex("1") }],
        }),
      ),
    );
    await send(
      envB,
      requestBody(
        "b-worker",
        stepSpan({
          name: "b-only-run",
          trace: 2,
          span: 1,
          pipeline: { id: "b-only", name: "b-only" },
        }),
      ),
    );
    // The run ref is the raw pipeline id (`pdf-page-7`), so it matches too.
    expect(await names("q=pdf")).toEqual(["page", "pdf-ingest"]);
    expect(await names("q=b-only")).toEqual([]);
    expect(await names("worker=b-worker")).toEqual([]);
    expect(await names("step=b-only-step")).toEqual([]);
    expect(await names("name=b-only")).toEqual([]);
    expect(await names("artifactKind=chunk&artifactRef=m-1")).toEqual(["mini"]);
    expect(await names("worker=svc")).toHaveLength(4);
    expect(await groups("groupBy=worker")).toEqual({
      svc: [4, 1, 0],
      "dedup-worker": [1, 0, 0],
    });
    expect(await groups("groupBy=name")).not.toHaveProperty("b-only");
    expect(await groups("groupBy=status")).toEqual({
      failed: [1, 1, 0],
      ok: [3, 0, 0],
    });
    const factsA = await getJson<PipelineFacets>(
      server,
      cookie,
      `${api(tenant)}/pipelines/facets`,
    );
    expect(factsA.names).toEqual(["broken", "mini", "page", "pdf-ingest"]);
    // `idx-a` only wrote spans with no pipeline id: it is the worker of no run.
    expect(factsA.workers).toEqual(["dedup-worker", "svc"]);
    expect(factsA.steps).not.toContain("b-only-step");
    expect(factsA.steps).not.toContain("b-only-run");
    // And the other way: B sees only its own rows.
    const namesB = async (query: string) =>
      (
        await getJson<AnalyticsPipelineRunPage>(
          server,
          cookie,
          `${api(envB)}/pipelines?${WINDOW}&limit=50&${query}`,
        )
      ).items
        .map(runName)
        .sort();
    expect(await namesB("worker=svc")).toEqual(["pdf-ingest"]);
    expect(await namesB("worker=idx-a")).toEqual([]);
    expect(await namesB("name=broken")).toEqual([]);
    expect(
      (
        await getJson<PipelineFacets>(
          server,
          cookie,
          `${api(envB)}/pipelines/facets`,
        )
      ).workers,
    ).toEqual(["b-worker", "svc"]);
    // Paging by keyset: two pages of two give the same rows as one.
    const first = await getJson<AnalyticsPipelineRunPage>(
      server,
      cookie,
      `${api(tenant)}/pipelines?${WINDOW}&limit=2`,
    );
    const second = await getJson<AnalyticsPipelineRunPage>(
      server,
      cookie,
      `${api(tenant)}/pipelines?${WINDOW}&limit=2&cursor=${first.nextCursor}`,
    );
    expect([...first.items, ...second.items].map((r) => r.ref)).toEqual(
      list.items.slice(0, 4).map((r) => r.ref),
    );

    // The detail: steps in order, the retried attempt superseded, counts by kind, the dropped input, the child.
    const detail = await getJson<PipelineRunDetail>(
      server,
      cookie,
      `${api(tenant)}/pipelines/${pdfRun.ref}`,
    );
    expect(detail.children.map((c) => c.name)).toEqual(["page"]);
    expect(
      detail.steps.map((s) => [s.name, s.attempt, s.status, s.superseded]),
    ).toEqual([
      ["ocr", 1, "failed", true],
      ["ocr", 2, "ok", false],
      ["split", null, "ok", false],
      ["embed", null, "ok", false],
      ["dedup", null, "ok", false],
    ]);
    const step = (name: string) => detail.steps.find((s) => s.name === name);
    expect(step("split")).toMatchObject({
      inputs: [{ kind: "text", count: 1 }],
      outputs: [{ kind: "chunk", count: 50 }],
      discarded: 0,
    });
    expect(step("embed")).toMatchObject({
      parentSpanRef: spanOf(3),
      inputs: [{ kind: "chunk", count: 2 }],
      outputs: [{ kind: "vector", count: 2 }],
      discarded: 0,
    });
    expect(step("dedup")).toMatchObject({ discarded: 1 });
    // The run graph, forward: the split of 50 chunks is one group; `depth=1` stops at its first step.
    const forward = (query: string) =>
      getJson<ProvenanceGraph>(
        server,
        cookie,
        `${api(tenant)}/provenance?start=run&run=${pdfRun.ref}${query}`,
      );
    const grouped = await forward("");
    expect(grouped.direction).toBe("forward");
    expect(
      grouped.nodes.filter((n) => n.type === "group").map(nodeLabel),
    ).toContain("group:50 chunk");
    expect(grouped.nodes.length).toBeLessThanOrEqual(40);
    // C2: the group is a node of passage: what comes after the 50 chunks stays in the graph.
    expect(
      grouped.nodes.filter((n) => n.type === "step").map((n) => n.name),
    ).toEqual(expect.arrayContaining(["split", "embed", "dedup"]));
    expect(
      grouped.nodes
        .filter((n) => n.type === "artifact")
        .map((n) => n.kind)
        .sort(),
    ).toEqual(expect.arrayContaining(["vector", "vector", "unique", "unique"]));
    const groupId = grouped.nodes.find((n) => n.type === "group")?.id;
    expect(
      grouped.edges.some(
        (e) =>
          e.kind === "consumption" &&
          e.from === groupId &&
          grouped.nodes.some((n) => n.id === e.to && n.type === "turn"),
      ),
    ).toBe(true);
    expect(grouped.bounds.nodesCut).toBe(0);
    // The failed attempt is an input that ended in failure; the retry went on.
    expect(
      grouped.edges.filter((e) => e.ended !== null).map((e) => e.ended),
    ).toContain("failed");
    expect((await forward("&depth=1")).bounds.depthReached).toBe(true);
    const splitNode = grouped.nodes.find(
      (n) => n.type === "step" && n.name === "split",
    );
    const groupNode = grouped.nodes.find((n) => n.type === "group");
    if (splitNode === undefined || groupNode?.type !== "group")
      throw new Error("split");
    const expanded = await forward(
      `&expand=${encodeURIComponent(groupNode.groupKey)}`,
    );
    expect(expanded.nodes.length).toBeLessThanOrEqual(40);
    expect(expanded.bounds.nodesCut).toBeGreaterThan(0);
    // C3: the members that do not fit stay in a remainder group; the steps after them are not lost.
    const remainder = expanded.nodes.find(
      (n) => n.type === "group" && n.groupKey === groupNode.groupKey,
    );
    expect(remainder?.type === "group" ? remainder.count : 0).toBeGreaterThan(
      0,
    );
    expect(
      expanded.nodes.filter((n) => n.type === "step").map((n) => n.name),
    ).toEqual(expect.arrayContaining(["split", "embed", "dedup"]));
    expect(
      expanded.nodes.filter((n) => n.type === "turn").length,
    ).toBeGreaterThan(0);
    const shownChunks = expanded.nodes.filter(
      (n) => n.type === "artifact" && n.kind === "chunk",
    ).length;
    expect(shownChunks).toBeGreaterThan(0);
    expect(
      shownChunks + (remainder?.type === "group" ? remainder.count : 0),
    ).toBe(groupNode.count);

    // A small run ends at the turn that retrieved its chunk, with the version it read.
    const miniRun = byName.get("mini");
    if (miniRun === undefined) throw new Error("mini");
    const miniGraph = await getJson<ProvenanceGraph>(
      server,
      cookie,
      `${api(tenant)}/provenance?start=run&run=${miniRun.ref}`,
    );
    expect(graphShape(miniGraph).edges).toContain(
      `chunk:m-1@h:${hash(100)} (current) > turn [version]`,
    );

    // A chunk rewritten after a turn read it: the node the turn read is `replaced`.
    const { turnRef, call } = await readTurnOf(tenant, cookie, "2");
    const replaced = await getJson<ProvenanceGraph>(
      server,
      cookie,
      `${api(tenant)}/provenance?start=item&turn=${turnRef}&call=${call}&rank=0`,
    );
    expect(replaced.start).toEqual({ match: "version" });
    expect(
      replaced.nodes
        .filter((n) => n.type === "artifact" && n.start)
        .map(nodeLabel),
    ).toEqual([`chunk:c-1@h:${hash(1)}* (replaced)`]);
    const [read] = replaced.nodes.filter(
      (n) => n.type === "artifact" && n.start,
    );
    expect(read?.type === "artifact" && read.nowVersionLabel).toBeNull();
    // Forward from the artifact reaches that turn too.
    const artifact = await getJson<ProvenanceGraph>(
      server,
      cookie,
      `${api(tenant)}/provenance?start=artifact&kind=chunk&ref=c-1&version=${encodeURIComponent(`h:${hash(1)}`)}&direction=forward`,
    );
    // C3: only the turn that read this version hangs on it, not the one that read h:777.
    expect(artifact.nodes.filter((n) => n.type === "turn")).toHaveLength(1);
    // c-5 went into `dedup`, which kept two of three by pairs: the edge into the step says it was dropped.
    const dropped = await getJson<ProvenanceGraph>(
      server,
      cookie,
      `${api(tenant)}/provenance?start=artifact&kind=chunk&ref=c-5&direction=forward`,
    );
    expect(graphShape(dropped).edges).toContain(
      `chunk:c-5@h:${hash(5)}* > step dedup [discarded]`,
    );
    // Health, data side: each figure agrees with the view it links to or with the tables.
    await admin`update api_key set last_rejected_at = now(), last_rejection_reason = 'revoked'
      where id = ${tenant.keyId}`;
    const health = await getJson<HealthSummary>(
      server,
      cookie,
      `${api(tenant)}/health?${RECENT_WINDOW}`,
    );
    const [ledger] = await admin<{ spans: number; traces: number }[]>`
      select count(*)::int as spans, count(distinct trace_id)::int as traces from evidence_event
      where tenant_id = ${tenant.tenantId} and project_id = ${tenant.projectId}
        and environment_id = ${tenant.environmentId} and kind = 'span'`;
    const received = health.data.ingest.received.value;
    expect({ spans: received?.spans, traces: received?.traces }).toEqual(
      ledger,
    );
    expect(received?.byDay.reduce((n, d) => n + d.spans, 0)).toBe(
      ledger?.spans,
    );
    expect(health.data.ingest.lastReceived.agent).not.toBeNull();
    expect(health.data.ingest.rejections.value).toEqual([
      expect.objectContaining({ keyId: tenant.keyId, reason: "revoked" }),
    ]);
    // Runs and failed runs are the ones of the list and of its failed filter.
    expect(health.data.pipelines.runs.value?.total).toBe(list.items.length);
    expect(health.data.pipelines.failedRuns.value).toMatchObject({
      numerator: failed.items.length,
      denominator: list.items.length,
    });
    expect(health.data.pipelines.notThrough).toMatchObject({
      status: "available",
      value: 0,
    });
    expect(health.data.pipelines.duration.status).toBe("available");
    expect(
      health.data.pipelines.lastRuns.value?.runs
        .map((r) => r.name ?? "(no name)")
        .sort(),
    ).toEqual(["broken", "mini", "page", "pdf-ingest"]);
    // Artifacts: one artifact per declared id, by kind; no document was declared; the three index writes.
    const kinds = Object.fromEntries(
      (health.data.artifacts.created.value?.byKind ?? []).map((k) => [
        k.kind,
        k.artifacts,
      ]),
    );
    expect(kinds.chunk).toBeGreaterThanOrEqual(50);
    expect(kinds.page).toBe(1);
    expect(health.data.artifacts.documentsUpdated).toMatchObject({
      status: "unavailable",
      value: null,
    });
    expect(health.data.artifacts.chunks.value).toEqual({
      written: 3,
      deleted: 0,
    });
    // Stale context cannot be judged here (no retrieval ids): unavailable with the reason, never 0.
    expect(health.data.freshness.value).toBeNull();
    expect(health.data.freshness.reason).not.toBe("");
    // An environment with no step is not instrumented.
    const plain = await seedTenant(admin, "pv-uc16-plain");
    const plainCookie = await seedSession(admin, plain);
    await send(plain, chunkReadBody("1", "09:00:00", ["x-1"], [hash(5)]));
    const none = await getJson<AnalyticsPipelineRunPage>(
      server,
      plainCookie,
      `${api(plain)}/pipelines?${WINDOW}`,
    );
    expect({ items: none.items, instrumented: none.instrumented }).toEqual({
      items: [],
      instrumented: false,
    });
    // The same environment in Health: spans arrive, but pipelines and artifacts are unavailable, never 0.
    const plainHealth = await getJson<HealthSummary>(
      server,
      plainCookie,
      `${api(plain)}/health?${RECENT_WINDOW}`,
    );
    expect(plainHealth.data.ingest.received.status).toBe("available");
    expect(plainHealth.data.ingest.lastReceived.ingestion).toBeNull();
    for (const figure of [
      plainHealth.data.pipelines.runs,
      plainHealth.data.pipelines.failedRuns,
      plainHealth.data.pipelines.notThrough,
      plainHealth.data.pipelines.duration,
      plainHealth.data.pipelines.lastRuns,
      plainHealth.data.artifacts.created,
      plainHealth.data.artifacts.documentsUpdated,
      plainHealth.data.artifacts.chunks,
    ]) {
      expect(figure).toMatchObject({ status: "unavailable", value: null });
      expect(figure.reason).not.toBe("");
    }
    expect(plainHealth.data.ingest.rejections.value).toEqual([]);
    // A run of another environment is a 404.
    expect(
      (
        await getRaw(
          server,
          plainCookie,
          `${api(plain)}/pipelines/${pdfRun.ref}`,
        )
      ).status,
    ).toBe(404);
  }, 300_000);

  it("a plain value between two steps joins them: the walk goes on in both directions and the bounds report no cut", async () => {
    const tenant = await seedTenant(admin, "pv-uc15-plain");
    const cookie = await seedSession(admin, tenant);
    await sendSpans(
      tenant,
      stepSpan({
        name: "make",
        trace: 1,
        span: 1,
        from: 0,
        to: 1000,
        pipeline: { id: "flow", name: "flow" },
        inputs: [{ kind: "source", id: "s-1" }],
        outputs: [{ kind: "document", id: "ref-1", hash: hex("1") }],
      }),
      // The next step names the document by its id only (a plain value).
      stepSpan({
        name: "use",
        trace: 1,
        span: 2,
        from: 2000,
        to: 3000,
        pipeline: { id: "flow", name: "flow" },
        inputs: [{ id: "ref-1" }],
        outputs: [{ kind: "vector", id: "v-1" }],
      }),
    );
    const walk = (query: string) =>
      getJson<ProvenanceGraph>(
        server,
        cookie,
        `${api(tenant)}/provenance?${query}`,
      );
    // A plain value names no artifact (no matching by value): each walk stops at the step that holds it.
    for (const [graph, steps, artifacts] of [
      [
        await walk("start=artifact&kind=vector&ref=v-1&direction=backward"),
        ["use"],
        [":ref-1", "vector:v-1"],
      ],
      [
        await walk("start=artifact&kind=source&ref=s-1&direction=forward"),
        ["make"],
        ["document:ref-1", "source:s-1"],
      ],
    ] as const) {
      expect(
        graph.nodes
          .filter((n) => n.type === "step")
          .map((n) => n.name)
          .sort(),
      ).toEqual(steps);
      expect(
        graph.nodes
          .filter((n) => n.type === "artifact")
          .map((n) => `${n.kind}:${n.ref}`)
          .sort(),
      ).toEqual(artifacts);
      expect(graph.bounds).toEqual({
        depth: 6,
        depthReached: false,
        hopsCut: false,
        nodesCut: 0,
      });
    }
  }, 120_000);

  it("a call inside a step is no App call; one in a trace with no step is; the step lists its own", async () => {
    const tenant = await seedTenant(admin, "pv-uc17");
    const cookie = await seedSession(admin, tenant);
    await sendSpans(
      tenant,
      stepSpan({
        name: "embed",
        trace: 1,
        span: 1,
        from: 0,
        to: 2000,
        pipeline: { id: "emb", name: "emb" },
      }),
      httpSpan({
        trace: 1,
        span: 2,
        parent: 1,
        from: 100,
        to: 300,
        url: "/v1/in-step",
      }),
    );
    await sendSpans(
      tenant,
      httpSpan({ trace: 2, span: 3, from: 100, to: 300, url: "/v1/loose" }),
    );
    // Windows read the arrival of a span: make it the event time, as for spans that arrive as they end.
    await admin`update span set received_at = coalesce(started_at, received_at) where environment_id = ${tenant.environmentId}`;
    const window = "from=2027-01-15T00:00:00.000Z&to=2027-01-16T00:00:00.000Z";
    const groups = await getJson<AppCallsPage>(
      server,
      cookie,
      `${api(tenant)}/data/app-calls?${window}`,
    );
    expect(groups.items.map((g) => g.targetTemplate)).toEqual(["/v1/loose"]);
    for (const [template, found] of [
      ["/v1/loose", 1],
      ["/v1/in-step", 0],
    ] as const) {
      const rows = await getJson<AppCallRowsPage>(
        server,
        cookie,
        `${api(tenant)}/data/app-calls/calls?${window}&protocol=http&serviceName=svc&host=api.example.test&targetTemplate=${encodeURIComponent(template)}`,
      );
      expect([template, rows.items.length]).toEqual([template, found]);
    }
    const list = await getJson<AnalyticsPipelineRunPage>(
      server,
      cookie,
      `${api(tenant)}/pipelines?${WINDOW}`,
    );
    const run = list.items[0];
    if (run === undefined) throw new Error("run");
    const detail = await getJson<PipelineRunDetail>(
      server,
      cookie,
      `${api(tenant)}/pipelines/${run.ref}`,
    );
    expect(
      detail.steps.map((s) => s.calls.map((c) => c.targetTemplate)),
    ).toEqual([["/v1/in-step"]]);
    expect(detail.steps[0]?.callsTruncated).toBe(false);
  }, 120_000);

  it("the calls of an App call group page through rows that arrive in the same millisecond with no row skipped or repeated", async () => {
    const tenant = await seedTenant(admin, "pv-calls-us");
    const cookie = await seedSession(admin, tenant);
    const total = 9;
    for (let n = 1; n <= total; n++) {
      await sendSpans(
        tenant,
        httpSpan({ trace: n, span: n, from: 100, to: 300, url: "/v1/same-ms" }),
      );
    }
    // Every row arrives in the same millisecond and differs only in microseconds.
    await admin`update span set received_at = '2027-01-15 12:00:00.123000+00'::timestamptz + (id % 100) * interval '1 microsecond' where environment_id = ${tenant.environmentId}`;
    const expected =
      await admin`select trace_id from span where environment_id = ${tenant.environmentId}`;
    expect(expected.length).toBe(total);
    const window = "from=2027-01-15T00:00:00.000Z&to=2027-01-16T00:00:00.000Z";
    const base = `${api(tenant)}/data/app-calls/calls?${window}&protocol=http&serviceName=svc&host=api.example.test&targetTemplate=${encodeURIComponent("/v1/same-ms")}&limit=2`;
    const seen: string[] = [];
    let cursor: string | null = null;
    for (let guard = 0; guard < 2 * total; guard++) {
      const page: AppCallRowsPage = await getJson<AppCallRowsPage>(
        server,
        cookie,
        cursor === null ? base : `${base}&cursor=${encodeURIComponent(cursor)}`,
      );
      seen.push(...page.items.map((i) => i.traceId));
      cursor = page.nextCursor;
      if (cursor === null) break;
    }
    expect(new Set(seen).size).toBe(seen.length);
    expect([...seen].sort()).toEqual(
      expected.map((r) => String(r.trace_id)).sort(),
    );
  }, 120_000);

  it("the turn of an agent inside a step names its step and run; a tool call carries its span", async () => {
    const tenant = await seedTenant(admin, "pv-turn-step");
    const cookie = await seedSession(admin, tenant);
    await sendSpans(tenant, ...agentsInSteps(1, true));
    const list = await getJson<AnalyticsPipelineRunPage>(
      server,
      cookie,
      `${api(tenant)}/pipelines?${WINDOW}`,
    );
    const run = list.items[0];
    if (run === undefined) throw new Error("run");
    const detail = await getJson<PipelineRunDetail>(
      server,
      cookie,
      `${api(tenant)}/pipelines/${run.ref}`,
    );
    const extract = detail.steps.find((s) => s.name === "extract");
    expect(extract?.turns.map((t) => t.agentName)).toEqual([
      "researcher",
      "writer",
    ]);
    const turnRef = extract?.turns[0]?.ref;
    if (turnRef === undefined) throw new Error("turn");
    const turn = await getJson<AnalyticsTurnDetailBody>(
      server,
      cookie,
      `${api(tenant)}/turns/${turnRef}`,
    );
    expect(turn.step).toEqual({
      runRef: run.ref,
      runName: "agents",
      stepName: "extract",
      stepStatus: "ok",
      attempt: null,
    });
    expect(turn.toolCalls.map((c) => c.id)).toEqual([spanOf(3)]);
    // A turn outside any step has none.
    const outside = await seedTenant(admin, "pv-turn-outside");
    const outsideCookie = await seedSession(admin, outside);
    await send(outside, chunkReadBody("1", "09:00:00", ["c-1"], [hex("1")]));
    const { turnRef: plainRef } = await readTurnOf(outside, outsideCookie, "1");
    const plain = await getJson<AnalyticsTurnDetailBody>(
      server,
      outsideCookie,
      `${api(outside)}/turns/${plainRef}`,
    );
    expect(plain.step).toBeNull();
  }, 120_000);
});

describe("freshness of the chain at the read and inputs that did not get through", () => {
  const H1 = hex("1");
  const pipeline = { id: "pdf", name: "pdf" };
  const doc = { kind: "document", id: "d-1", hash: "D1" };
  const text = { kind: "text", id: "t-1", hash: "T1" };
  const chunk = { kind: "chunk", id: "c-1", hash: H1 };

  /** fetch -> d-1, extract -> p-1, ocr -> t-1@T1, split -> c-1@H1 (all before 08:01), written to the index at 08:00:08. */
  const pdfSteps = (plain = false): OtlpSpan[] => {
    const page = plain
      ? { id: "p-1" }
      : { kind: "page", id: "p-1", hash: "P1" };
    return [
      stepSpan({
        name: "fetch",
        trace: 1,
        span: 1,
        at: "08:00:00",
        pipeline,
        outputs: [doc],
      }),
      stepSpan({
        name: "extract",
        trace: 1,
        span: 2,
        at: "08:00:02",
        pipeline,
        inputs: [doc],
        outputs: [page],
      }),
      stepSpan({
        name: "ocr",
        trace: 1,
        span: 3,
        at: "08:00:04",
        pipeline,
        inputs: [page],
        outputs: [text],
      }),
      stepSpan({
        name: "split",
        trace: 1,
        span: 4,
        at: "08:00:06",
        pipeline,
        inputs: [text],
        outputs: [chunk],
      }),
    ];
  };
  const upsert = (id = "c-1", hash = H1, service = "idx", span = 5) =>
    pipelineBody({
      name: "ingest.upsert",
      service,
      trace: 2,
      span,
      at: "08:00:08",
      ids: [id],
      hashes: [hash],
    });
  /** Another `ocr` of the same page that writes t-1@`hash` and ends at `at` plus `to` ms; `n` tells the runs apart. */
  const ocrAgain = (at: string, from: number, to: number, hash = "T2", n = 0) =>
    stepSpan({
      name: "ocr",
      trace: 3 + n,
      span: 6 + n,
      at,
      from,
      to,
      pipeline,
      inputs: [{ kind: "page", id: "p-1", hash: "P1" }],
      outputs: [{ kind: "text", id: "t-1", hash }],
    });

  /** A tenant with the pdf pipeline, the index write and one read of c-1 at 09:00:00; `more` is posted before the read. */
  async function scenario(label: string, more: unknown[] = [], plain = false) {
    const tenant = await seedTenant(admin, label);
    const cookie = await seedSession(admin, tenant);
    await send(tenant, requestBody("svc", ...pdfSteps(plain)));
    await send(tenant, upsert());
    for (const body of more) await send(tenant, body);
    await send(tenant, chunkReadBody("1", "09:00:00", ["c-1"], [H1]));
    return { tenant, cookie };
  }
  /** The graph from the item `rank` of the read `label`. */
  async function chainOf(
    tenant: Tenant,
    cookie: string,
    extra = "",
    label = "1",
  ) {
    const { turnRef, call } = await readTurnOf(tenant, cookie, label);
    return getJson<ProvenanceGraph>(
      server,
      cookie,
      `${api(tenant)}/provenance?start=item&turn=${turnRef}&call=${call}&rank=0${extra}`,
    );
  }
  /** Chunk validity and stale context of the item of the read `label`, as the turn page gives them. */
  async function lineageOf(tenant: Tenant, cookie: string) {
    const { turnRef } = await readTurnOf(tenant, cookie, "1");
    const turn = await getJson<AnalyticsTurnDetailBody>(
      server,
      cookie,
      `${api(tenant)}/turns/${turnRef}`,
    );
    const l = turn.toolCalls[0]?.contextItems[0]?.lineage;
    if (l === undefined) throw new Error("no lineage");
    return {
      validity: l.validity,
      validityReasonCode: l.validityReasonCode,
      sourceState: l.sourceState,
      sourceReasonCode: l.sourceReasonCode,
    };
  }
  const nodeNamed = (g: ProvenanceGraph, ref: string) => {
    const n = g.nodes.find((x) => x.type === "artifact" && x.ref === ref);
    if (n === undefined || n.type !== "artifact")
      throw new Error(`no node ${ref}`);
    return n;
  };

  it("stale when a newer version of a link was written before the read, current when after; same ms, deleted, plain value, not comparable, cut, ambiguous and no item", async () => {
    // The base: nothing newer anywhere.
    const base = await scenario("pv-uc19-base");
    const g0 = await chainOf(base.tenant, base.cookie);
    expect(g0.chain).toEqual({
      state: "current",
      reason: "judged_current",
      at: "2027-01-15T09:00:00.000Z",
      staleNodeIds: [],
      unjudged: 0,
      gaps: [],
    });
    expect(nodeNamed(g0, "c-1").atRead).toEqual({
      state: "current",
      reason: "latest_at_read",
      newerVersionLabel: null,
      newerAt: null,
      newerStepId: null,
    });
    const lineage0 = await lineageOf(base.tenant, base.cookie);

    // A second ocr wrote t-1@T2 before the read: the text link is stale, the row of the turn is the same.
    const before = await scenario("pv-uc19-before", [
      requestBody("svc", ocrAgain("08:30:00", 0, 1000)),
    ]);
    const g1 = await chainOf(before.tenant, before.cookie);
    const t1 = nodeNamed(g1, "t-1");
    expect(g1.chain).toMatchObject({
      state: "stale",
      reason: "newer_version",
      staleNodeIds: [t1.id],
      unjudged: 0,
    });
    expect(t1.atRead).toMatchObject({
      state: "stale",
      reason: "newer_version",
      newerAt: "2027-01-15T08:30:01.000Z",
    });
    // The newer version names the step that wrote it, by the id of a step node.
    expect(t1.atRead?.newerStepId).toBe(
      `step:${await stepIdOf(before.tenant, spanOf(6))}`,
    );
    expect(await lineageOf(before.tenant, before.cookie)).toEqual(lineage0);
    // `start=artifact` has no chain and no `atRead`.
    const art = await getJson<ProvenanceGraph>(
      server,
      before.cookie,
      `${api(before.tenant)}/provenance?start=artifact&kind=chunk&ref=c-1`,
    );
    expect(art.chain).toBeNull();
    expect(
      art.nodes.flatMap((n) => (n.type === "artifact" ? [n.atRead] : [])),
    ).toSatisfy((all: unknown[]) => all.every((a) => a === null));

    // After the read: current. In the same ms as the read: the write counts before it.
    const after = await scenario("pv-uc19-after", [
      requestBody("svc", ocrAgain("09:30:00", 0, 1000)),
    ]);
    expect((await chainOf(after.tenant, after.cookie)).chain).toMatchObject({
      state: "current",
    });
    // A write of d-1 0.5 ms after the read start (a span that ends at 09:00:00.0005): only the 1 ms floor
    // counts it before the read.
    const same = await scenario("pv-uc19-same", [
      pipelineBody({
        name: "ingest.parse",
        service: "corpus",
        trace: 9,
        span: 12,
        at: "09:00:00",
        atMicros: 500,
        sourceId: "d-1",
        sourceHash: hex("d"),
      }),
    ]);
    expect((await chainOf(same.tenant, same.cookie)).chain).toMatchObject({
      state: "stale",
      reason: "newer_version",
    });

    // v1, v2, v1 again before the read: the last write of the version is the latest, so it is current.
    const back = await scenario("pv-uc19-back", [
      requestBody("svc", ocrAgain("08:30:00", 0, 1000)),
      requestBody("svc", ocrAgain("08:45:00", 0, 1000, "T1", 1)),
    ]);
    const gBack = await chainOf(back.tenant, back.cookie);
    expect(gBack.chain).toMatchObject({
      state: "current",
      reason: "judged_current",
    });
    expect(nodeNamed(gBack, "t-1").atRead).toMatchObject({
      state: "current",
      reason: "latest_at_read",
    });

    // Forward from the item holds its descendants, not what the agent read: no chain.
    expect(
      (await chainOf(before.tenant, before.cookie, "&direction=forward")).chain,
    ).toBeNull();

    // The document deleted by another service before the read: deleted.
    const del = await scenario("pv-uc19-del", [
      pipelineBody({
        name: "ingest.delete",
        service: "cleaner",
        trace: 7,
        span: 9,
        at: "08:40:00",
        sourceId: "d-1",
      }),
    ]);
    const g2 = await chainOf(del.tenant, del.cookie);
    expect(g2.chain).toMatchObject({
      state: "stale",
      reason: "deleted",
      staleNodeIds: [nodeNamed(g2, "d-1").id],
    });
    expect(nodeNamed(g2, "d-1").atRead).toMatchObject({
      state: "stale",
      reason: "deleted",
      newerVersionLabel: null,
      newerStepId: null,
    });

    // A delete at the same instant as the last write of the version wins.
    const delSame = await scenario("pv-uc19-delsame", [
      pipelineBody({
        name: "ingest.delete",
        service: "cleaner",
        trace: 7,
        span: 9,
        at: "08:00:01",
        sourceId: "d-1",
      }),
    ]);
    expect((await chainOf(delSame.tenant, delSame.cookie)).chain).toMatchObject(
      { state: "stale", reason: "deleted" },
    );

    // A label written after a hash cannot be ordered against it: unknown, not stale (I3).
    const mixed = await scenario("pv-uc19-mixed", [
      pipelineBody({
        name: "ingest.parse",
        service: "parser",
        trace: 8,
        span: 10,
        at: "08:35:00",
        sourceId: "d-1",
        sourceVersion: "v1",
      }),
    ]);
    const g3 = await chainOf(mixed.tenant, mixed.cookie);
    expect(nodeNamed(g3, "d-1").atRead).toMatchObject({
      state: "unknown",
      reason: "unclear_later_write",
    });
    expect(g3.chain).toMatchObject({ state: "unknown", reason: "unclear" });

    // A plain value between two steps has no version: it does not block `current`, it is counted.
    const plain = await scenario("pv-uc19-plain", [], true);
    expect((await chainOf(plain.tenant, plain.cookie)).chain).toMatchObject({
      state: "current",
      reason: "judged_current",
      unjudged: 1,
    });

    // The walk cut at depth 1: unknown, `chain_cut`.
    expect(
      (await chainOf(base.tenant, base.cookie, "&depth=1")).chain,
    ).toMatchObject({
      state: "unknown",
      reason: "chain_cut",
    });

    // An item that matches two artifacts is `ambiguous_item`; one with no id is in no graph.
    const amb = await scenario("pv-uc19-amb");
    await send(amb.tenant, upsert("c-9", H1, "idx-a", 11));
    await send(amb.tenant, upsert("c-9", hex("2"), "idx-b", 12));
    await send(amb.tenant, chunkReadBody("3", "09:02:00", ["c-9"], [""]));
    await send(amb.tenant, chunkReadBody("4", "09:03:00", [""], [""]));
    expect(
      (await chainOf(amb.tenant, amb.cookie, "", "3")).chain,
    ).toMatchObject({
      state: "unknown",
      reason: "ambiguous_item",
      gaps: [],
    });
    expect((await chainOf(amb.tenant, amb.cookie, "", "4")).chain).toBeNull();
  }, 600_000);

  it("the two-hop chain agrees with stale context, and an environment with no steps has no chain", async () => {
    const run = async (label: string, parseAgain: boolean) => {
      const tenant = await seedTenant(admin, label);
      const cookie = await seedSession(admin, tenant);
      const parse = (span: number, at: string, version: string) =>
        pipelineBody({
          name: "ingest.parse",
          service: "parser",
          trace: 1,
          span,
          at,
          sourceId: "doc-1",
          sourceVersion: version,
          sourceHash: hex("a"),
        });
      await send(tenant, parse(1, "08:00:00", "v1"));
      await send(
        tenant,
        pipelineBody({
          name: "ingest.chunk",
          service: "splitter",
          trace: 1,
          span: 2,
          at: "08:01:00",
          sourceId: "doc-1",
          sourceVersion: "v1",
          ids: ["c-1"],
          hashes: [H1],
        }),
      );
      await send(
        tenant,
        pipelineBody({
          name: "ingest.upsert",
          service: "idx-a",
          trace: 2,
          span: 3,
          at: "08:02:00",
          sourceId: "doc-1",
          sourceVersion: "v1",
          ids: ["c-1"],
          hashes: [H1],
        }),
      );
      if (parseAgain) await send(tenant, parse(4, "08:30:00", "v2"));
      await send(tenant, chunkReadBody("1", "09:00:00", ["c-1"], [H1]));
      return { tenant, cookie };
    };
    const stale = await run("pv-uc20-v2", true);
    const g = await chainOf(stale.tenant, stale.cookie);
    expect(await lineageOf(stale.tenant, stale.cookie)).toMatchObject({
      sourceState: "stale",
      sourceReasonCode: "version_mismatch",
    });
    expect(g.chain).toMatchObject({
      state: "stale",
      reason: "newer_version",
      staleNodeIds: [nodeNamed(g, "doc-1").id],
    });
    const fresh = await run("pv-uc20-v1", false);
    expect(await lineageOf(fresh.tenant, fresh.cookie)).toMatchObject({
      sourceState: "current",
      sourceReasonCode: "version_match",
    });
    expect((await chainOf(fresh.tenant, fresh.cookie)).chain).toMatchObject({
      state: "current",
    });
    // No step in the environment: not instrumented, no chain.
    const empty = await seedTenant(admin, "pv-uc20-empty");
    const emptyCookie = await seedSession(admin, empty);
    await send(empty, chunkReadBody("1", "09:00:00", ["c-1"], [H1]));
    const none = await chainOf(empty, emptyCookie);
    expect({ instrumented: none.instrumented, chain: none.chain }).toEqual({
      instrumented: false,
      chain: null,
    });
  }, 600_000);

  /** pdf2: extract d-2 -> p-1..p-3, ocr of each page in its own trace (p-3 fails), merge t-1 t-2 -> m-1, split -> c-5, upsert, read c-5. */
  async function pdf2(label: string, more: OtlpSpan[] = []) {
    const tenant = await seedTenant(admin, label);
    const cookie = await seedSession(admin, tenant);
    const pl = { id: "pdf2", name: "pdf2" };
    const page = (n: number) => ({ kind: "page", id: `p-${n}`, hash: `P${n}` });
    const t = (n: number) => ({ kind: "text", id: `t-${n}`, hash: `T${n}` });
    await send(
      tenant,
      requestBody(
        "svc",
        stepSpan({
          name: "extract",
          trace: 11,
          span: 1,
          at: "08:00:00",
          pipeline: pl,
          inputs: [{ kind: "document", id: "d-2", hash: "D2" }],
          outputs: [page(1), page(2), page(3)],
        }),
        stepSpan({
          name: "ocr",
          trace: 12,
          span: 2,
          at: "08:01:00",
          pipeline: pl,
          inputs: [page(1)],
          outputs: [t(1)],
        }),
        stepSpan({
          name: "ocr",
          trace: 13,
          span: 3,
          at: "08:01:10",
          pipeline: pl,
          inputs: [page(2)],
          outputs: [t(2)],
        }),
        stepSpan({
          name: "ocr",
          trace: 14,
          span: 4,
          at: "08:01:20",
          pipeline: pl,
          inputs: [page(3)],
          failed: true,
        }),
        stepSpan({
          name: "merge",
          trace: 15,
          span: 5,
          at: "08:02:00",
          pipeline: pl,
          inputs: [t(1), t(2)],
          outputs: [{ kind: "doc", id: "m-1", hash: "M1" }],
        }),
        stepSpan({
          name: "split",
          trace: 15,
          span: 6,
          at: "08:02:10",
          pipeline: pl,
          inputs: [{ kind: "doc", id: "m-1", hash: "M1" }],
          outputs: [{ kind: "chunk", id: "c-5", hash: hex("5") }],
        }),
        ...more,
      ),
    );
    await send(
      tenant,
      pipelineBody({
        name: "ingest.upsert",
        service: "idx",
        trace: 16,
        span: 7,
        at: "08:03:00",
        ids: ["c-5"],
        hashes: [hex("5")],
      }),
    );
    await send(tenant, chunkReadBody("1", "09:00:00", ["c-5"], [hex("5")]));
    return { tenant, cookie };
  }
  const runsOfApi = (tenant: Tenant, cookie: string) =>
    getJson<AnalyticsPipelineRunPage>(
      server,
      cookie,
      `${api(tenant)}/pipelines?${WINDOW}`,
    );

  it("a failed ocr with no retry leaves p-3 not through, in the list, the run and a gap of the chain; a retry or a partial retry changes it", async () => {
    const open = await pdf2("pv-uc21-open");
    const list = await runsOfApi(open.tenant, open.cookie);
    const run = list.items.find((r) => r.name === "pdf2");
    expect(run).toMatchObject({ status: "failed", notThrough: 1 });
    // The group of runs with inputs not through holds the run.
    const ntGroup = (query: string) =>
      getJson<AnalyticsPipelineRunPage>(
        server,
        open.cookie,
        `${api(open.tenant)}/pipelines?${WINDOW}&groupBy=status&group=notThrough${query}`,
      );
    expect((await ntGroup("")).items.map((r) => r.name)).toEqual(["pdf2"]);
    expect(
      (
        await getJson<PipelineGroupPage>(
          server,
          open.cookie,
          `${api(open.tenant)}/pipelines?${WINDOW}&groupBy=status`,
        )
      ).groups.find((g) => g.key === "notThrough"),
    ).toMatchObject({ runs: 1, failedRuns: 1, notThroughRuns: 1 });
    // Health counts the input once, as the list does.
    const openHealth = await getJson<HealthSummary>(
      server,
      open.cookie,
      `${api(open.tenant)}/health?${RECENT_WINDOW}`,
    );
    expect(openHealth.data.pipelines.notThrough).toMatchObject({
      status: "available",
      value: 1,
    });
    const detail = await getJson<PipelineRunDetail>(
      server,
      open.cookie,
      `${api(open.tenant)}/pipelines/${run?.ref}`,
    );
    expect(detail.notThrough).toBe(1);
    const failed = detail.steps.find((s) => s.status === "failed");
    expect(failed?.notThroughCount).toBe(1);
    expect(failed?.notThrough).toEqual([
      { kind: "page", ref: "p-3", versionLabel: null, versionKey: "h:P3" },
    ]);
    expect(
      detail.steps
        .filter((s) => s !== failed)
        .every((s) => s.notThroughCount === 0 && s.notThrough.length === 0),
    ).toBe(true);
    // The chain of c-5 does not pass through ocr(p-3), but the run does: a gap that names it.
    const g = await chainOf(open.tenant, open.cookie);
    const failedNode = g.nodes.find(
      (n) => n.type === "step" && n.status === "failed",
    );
    expect(g.chain?.gaps).toEqual([
      {
        stepId: `step:${failed === undefined ? "" : await stepIdOf(open.tenant, failed.spanId)}`,
        name: "ocr",
        notThrough: 1,
      },
    ]);
    expect(failedNode).toBeUndefined();

    // A retry that ends ok takes p-3 over: nothing is left.
    const retried = await pdf2("pv-uc21-retry", [
      stepSpan({
        name: "ocr",
        trace: 17,
        span: 8,
        at: "08:05:00",
        pipeline: { id: "pdf2", name: "pdf2" },
        inputs: [{ kind: "page", id: "p-3", hash: "P3" }],
        outputs: [{ kind: "text", id: "t-3", hash: "T3" }],
      }),
    ]);
    const rr = (await runsOfApi(retried.tenant, retried.cookie)).items.find(
      (r) => r.name === "pdf2",
    );
    expect(rr).toMatchObject({ status: "ok", notThrough: 0 });
    expect((await chainOf(retried.tenant, retried.cookie)).chain?.gaps).toEqual(
      [],
    );

    // A failed ocr that took p-1 p-2 p-3 and a later ok one that took p-1 p-2: p-3 is still not through.
    const pl = { id: "pdf2", name: "pdf2" };
    const pages = [1, 2, 3].map((n) => ({
      kind: "page",
      id: `p-${n}`,
      hash: `P${n}`,
    }));
    const partial = await pdf2("pv-uc21-partial", [
      stepSpan({
        name: "ocr-batch",
        trace: 18,
        span: 9,
        at: "08:06:00",
        pipeline: pl,
        inputs: pages,
        failed: true,
      }),
      stepSpan({
        name: "ocr-batch",
        trace: 19,
        span: 10,
        at: "08:07:00",
        pipeline: pl,
        inputs: pages.slice(0, 2),
        outputs: [{ kind: "text", id: "t-9", hash: "T9" }],
      }),
      // The first failed ocr of p-3 is retried, so only the batch is left.
      stepSpan({
        name: "ocr",
        trace: 20,
        span: 11,
        at: "08:05:00",
        pipeline: pl,
        inputs: [pages[2] ?? { id: "x" }],
        outputs: [{ kind: "text", id: "t-3", hash: "T3" }],
      }),
    ]);
    const pr = (await runsOfApi(partial.tenant, partial.cookie)).items.find(
      (r) => r.name === "pdf2",
    );
    expect(pr).toMatchObject({ status: "failed", notThrough: 1 });
    const pd = await getJson<PipelineRunDetail>(
      server,
      partial.cookie,
      `${api(partial.tenant)}/pipelines/${pr?.ref}`,
    );
    expect(
      pd.steps
        .filter((s) => s.notThroughCount > 0)
        .map((s) => [s.name, s.notThrough]),
    ).toEqual([
      [
        "ocr-batch",
        [{ kind: "page", ref: "p-3", versionLabel: null, versionKey: "h:P3" }],
      ],
    ]);

    // A failed step with pair rows that passed p-1 on to t-8: only p-2 is not through.
    const paired = await pdf2("pv-uc21-pairs", [
      stepSpan({
        name: "ocr-pair",
        trace: 21,
        span: 12,
        at: "08:08:00",
        pipeline: pl,
        inputs: pages.slice(0, 2),
        outputs: [{ kind: "text", id: "t-8", hash: "T8" }],
        derived: [[0]],
        failed: true,
      }),
    ]);
    const pairedRun = (
      await runsOfApi(paired.tenant, paired.cookie)
    ).items.find((r) => r.name === "pdf2");
    expect(pairedRun).toMatchObject({ status: "failed", notThrough: 2 });
    const pairedDetail = await getJson<PipelineRunDetail>(
      server,
      paired.cookie,
      `${api(paired.tenant)}/pipelines/${pairedRun?.ref}`,
    );
    expect(
      pairedDetail.steps.find((s) => s.name === "ocr-pair")?.notThrough,
    ).toEqual([
      { kind: "page", ref: "p-2", versionLabel: null, versionKey: "h:P2" },
    ]);

    // An upsert that failed with no pipeline and was done again in another trace: no omission; with no retry: one.
    const loose = await seedTenant(admin, "pv-uc21-loose");
    const looseCookie = await seedSession(admin, loose);
    await send(
      loose,
      pipelineBody({
        name: "ingest.upsert",
        service: "idx",
        trace: 31,
        span: 31,
        at: "08:00:00",
        ids: ["c-6"],
        hashes: [hex("6")],
        failed: true,
      }),
    );
    await send(
      loose,
      pipelineBody({
        name: "ingest.upsert",
        service: "idx",
        trace: 32,
        span: 32,
        at: "08:10:00",
        ids: ["c-6"],
        hashes: [hex("6")],
      }),
    );
    await send(
      loose,
      pipelineBody({
        name: "ingest.upsert",
        service: "idx",
        trace: 33,
        span: 33,
        at: "08:20:00",
        ids: ["c-7"],
        hashes: [hex("7")],
        failed: true,
      }),
    );
    // Two upserts of one trace, no pipeline: c-8 is read, c-9 failed and was not done again. The gap joins by trace.
    await send(
      loose,
      pipelineBody({
        name: "ingest.upsert",
        service: "idx",
        trace: 34,
        span: 34,
        at: "08:30:00",
        ids: ["c-8"],
        hashes: [hex("8")],
      }),
    );
    await send(
      loose,
      pipelineBody({
        name: "ingest.upsert",
        service: "idx",
        trace: 34,
        span: 35,
        at: "08:30:05",
        ids: ["c-9"],
        hashes: [hex("9")],
        failed: true,
      }),
    );
    await send(loose, chunkReadBody("2", "09:00:00", ["c-8"], [hex("8")]));
    expect(
      (await chainOf(loose, looseCookie, "", "2")).chain?.gaps,
    ).toMatchObject([
      { stepId: `step:${await stepIdOf(loose, spanOf(35))}`, notThrough: 1 },
    ]);
    const byTrace = new Map(
      (await runsOfApi(loose, looseCookie)).items.map(
        (r) => [r.ref, r] as const,
      ),
    );
    // A trace with no pipeline id is no run: the gap above is the only place its failed span shows.
    expect(byTrace.size).toBe(0);
  }, 900_000);

  /** The id of a step node (a step or an `ingest.*` span): its `span_ref`. */
  async function stepIdOf(tenant: Tenant, spanId: string): Promise<string> {
    const [row] = await admin<{ span_ref: string }[]>`
      select span_ref from span where environment_id = ${tenant.environmentId} and span_id = ${spanId} and (step_name is not null or step_kind is not null)`;
    if (row === undefined) throw new Error("no step");
    return row.span_ref;
  }
});

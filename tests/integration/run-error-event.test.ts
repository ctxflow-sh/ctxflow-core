import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  RECENT_WINDOW,
  WINDOW,
  getJson,
  postTraces,
  startServer,
  type RunningServer,
} from "./harness.ts";
import {
  agentSpan,
  attribute,
  otlpSpan,
  requestBody,
  stepSpan,
  nano,
  spanOf,
  traceOf,
  type OtlpSpan,
} from "./pipeline-spans.ts";
import { seedSession, seedTenant } from "./seed.ts";
import type { Page } from "../../shared/agent-read";
import type {
  AnalyticsPipelineGroupPage as PipelineGroupPage,
  AnalyticsPipelineRunDetail as PipelineRunDetail,
  AnalyticsHealthBody as HealthSummary,
  AnalyticsConversationSummaryBody,
  AnalyticsPipelineRunPage,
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

/** The span that was active when `pipeline(run)` opened, with the exception event the SDK puts the run on. */
function jobSpan(
  trace: number,
  span: number,
  run: string,
  name?: string,
): OtlpSpan {
  return {
    ...otlpSpan({
      name: "job crm-sync",
      trace,
      span,
      from: 0,
      to: 9000,
      failed: true,
    }),
    events: [
      {
        name: "exception",
        timeUnixNano: nano("09:00:00", 5000),
        attributes: [
          attribute("exception.type", "RuntimeError"),
          attribute("ctxflow.pipeline.id", run),
          ...(name === undefined
            ? []
            : [attribute("ctxflow.pipeline.name", name)]),
        ],
      },
    ],
  } as OtlpSpan;
}

describe("a run-level error on the exception event", () => {
  it("the crm-sync-003 shape is failed in the list, the filter, the groups, the detail and Health", async () => {
    const tenant = await seedTenant(admin, "rt-run-error");
    const cookie = await seedSession(admin, tenant);
    const api = `/api/v1/environments/${tenant.environmentId}`;
    const pipeline = { id: "crm-sync-003", name: "crm-sync" };
    const ok = { id: "crm-sync-004", name: "crm-sync" };
    const send = async (...spans: OtlpSpan[]) =>
      expect(
        (await postTraces(server, tenant.secret, requestBody("svc", ...spans)))
          .status,
      ).toBe(200);
    // Failed: the step is fine, the error is raised outside it, on the unmarked job span.
    await send(jobSpan(1, 1, "crm-sync-003", "crm-sync"), {
      ...stepSpan({
        name: "extract",
        trace: 1,
        span: 2,
        parent: 1,
        from: 100,
        to: 2000,
        pipeline,
      }),
    });
    // Ok control: same shape, no error.
    await send(
      otlpSpan({ name: "job crm-sync", trace: 2, span: 3, from: 0, to: 9000 }),
      stepSpan({
        name: "extract",
        trace: 2,
        span: 4,
        parent: 3,
        from: 100,
        to: 2000,
        pipeline: ok,
      }),
    );
    // A failed step that a retry took over: the run-level error is not taken over by a retry.
    await send(
      jobSpan(3, 5, "crm-sync-005", "crm-sync"),
      stepSpan({
        name: "load",
        trace: 3,
        span: 6,
        parent: 5,
        attempt: 1,
        failed: true,
        pipeline: { id: "crm-sync-005", name: "crm-sync" },
        inputs: [{ kind: "page", id: "p1" }],
      }),
      stepSpan({
        name: "load",
        trace: 3,
        span: 7,
        parent: 5,
        attempt: 2,
        from: 3000,
        to: 4000,
        pipeline: { id: "crm-sync-005", name: "crm-sync" },
        inputs: [{ kind: "page", id: "p1" }],
      }),
    );

    const list = await getJson<AnalyticsPipelineRunPage>(
      server,
      cookie,
      `${api}/pipelines?${WINDOW}&limit=50`,
    );
    expect(
      Object.fromEntries(list.items.map((r) => [r.ref, r.status])),
    ).toEqual({
      "crm-sync-003": "failed",
      "crm-sync-004": "ok",
      "crm-sync-005": "failed",
    });
    const failed = await getJson<AnalyticsPipelineRunPage>(
      server,
      cookie,
      `${api}/pipelines?${WINDOW}&status=failed`,
    );
    expect(failed.items.map((r) => r.ref).sort()).toEqual([
      "crm-sync-003",
      "crm-sync-005",
    ]);
    const okOnly = await getJson<AnalyticsPipelineRunPage>(
      server,
      cookie,
      `${api}/pipelines?${WINDOW}&status=ok`,
    );
    expect(okOnly.items.map((r) => r.ref)).toEqual(["crm-sync-004"]);
    const groups = await getJson<PipelineGroupPage>(
      server,
      cookie,
      `${api}/pipelines?${WINDOW}&groupBy=name&limit=10`,
    );
    expect(groups.groups[0]).toMatchObject({
      key: "crm-sync",
      runs: 3,
      failedRuns: 2,
    });
    const detail = await getJson<PipelineRunDetail>(
      server,
      cookie,
      `${api}/pipelines/crm-sync-003`,
    );
    expect(detail.status).toBe("failed");
    expect(detail.runErrors).toEqual([
      expect.objectContaining({
        type: "RuntimeError",
        span: expect.objectContaining({ spanRef: expect.any(String) }),
      }),
    ]);
    const health = await getJson<HealthSummary>(
      server,
      cookie,
      `${api}/health?${RECENT_WINDOW}`,
    );
    expect(health.data.pipelines.failedRuns.value).toMatchObject({
      numerator: 2,
      denominator: 3,
    });
  });

  it("a run whose only span is a failed job span with no step is failed, has zero steps and counts in Health", async () => {
    const tenant = await seedTenant(admin, "rt-run-no-step");
    const cookie = await seedSession(admin, tenant);
    const api = `/api/v1/environments/${tenant.environmentId}`;
    const marked = (span: OtlpSpan): OtlpSpan => ({
      ...span,
      attributes: [
        attribute("ctxflow.pipeline.id", "solo-001"),
        attribute("ctxflow.pipeline.name", "solo"),
      ],
    });
    const res = await postTraces(
      server,
      tenant.secret,
      requestBody("svc", marked(jobSpan(1, 1, "solo-001", "solo"))),
    );
    expect(res.status).toBe(200);

    const list = await getJson<AnalyticsPipelineRunPage>(
      server,
      cookie,
      `${api}/pipelines?${WINDOW}&limit=50`,
    );
    expect(list.items).toHaveLength(1);
    expect(list.items[0]).toMatchObject({
      ref: "solo-001",
      status: "failed",
      stepCount: 0,
      stepNameCount: 0,
      failedSteps: 0,
    });
    const failed = await getJson<AnalyticsPipelineRunPage>(
      server,
      cookie,
      `${api}/pipelines?${WINDOW}&status=failed`,
    );
    expect(failed.items.map((r) => r.ref)).toEqual(["solo-001"]);
    const detail = await getJson<PipelineRunDetail>(
      server,
      cookie,
      `${api}/pipelines/solo-001`,
    );
    expect(detail.status).toBe("failed");
    expect(detail.steps).toEqual([]);
    expect(detail.runErrors).toEqual([
      expect.objectContaining({
        type: "RuntimeError",
        span: expect.objectContaining({ spanRef: expect.any(String) }),
      }),
    ]);
    const health = await getJson<HealthSummary>(
      server,
      cookie,
      `${api}/health?${RECENT_WINDOW}`,
    );
    expect(health.data.pipelines.failedRuns.value).toMatchObject({
      numerator: 1,
      denominator: 1,
    });
  });

  it("a non-agent span marked with the conversation id does not add a turn next to the agent turn", async () => {
    const tenant = await seedTenant(admin, "rt-conv-marked-root");
    const cookie = await seedSession(admin, tenant);
    const api = `/api/v1/environments/${tenant.environmentId}`;
    const conversation = attribute("ctxflow.conversation.id", "s-marked");
    const root: OtlpSpan = otlpSpan({
      name: "GET /chat",
      trace: 1,
      span: 1,
      from: 0,
      to: 5000,
      kind: 2,
      attributes: [conversation],
    });
    const agent = agentSpan({
      agent: "support",
      trace: 1,
      span: 2,
      parent: 1,
      from: 100,
      to: 4000,
      attributes: [conversation],
    });
    const res = await postTraces(
      server,
      tenant.secret,
      requestBody("svc", root, agent),
    );
    expect(res.status).toBe(200);

    const conversations = await getJson<Page<AnalyticsConversationSummaryBody>>(
      server,
      cookie,
      `${api}/conversations?${WINDOW}&limit=100`,
    );
    const found = conversations.items.find((c) => c.key === "s-marked");
    if (found === undefined) throw new Error("no conversation s-marked");
    const turns = await getJson<Page<AnalyticsTurnSummary>>(
      server,
      cookie,
      `${api}/conversations/${found.ref}/turns`,
    );
    expect(turns.items.map((t) => t.ref)).toEqual([
      `${traceOf(1)}-${spanOf(2)}`,
    ]);
  });
});

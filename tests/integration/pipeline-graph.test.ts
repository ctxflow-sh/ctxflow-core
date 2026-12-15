import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  getJson,
  getRaw,
  postTraces,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { otlpSpan, requestBody, stepSpan } from "./pipeline-spans.ts";
import { seedSession, seedTenant } from "./seed.ts";
import type {
  PipelineRunGraph,
  RunItemPath,
  RunItemsPage,
} from "../../shared/pipelines";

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

const pipeline = { id: "site-1", name: "ingest-site" };
const page = (id: string) => ({ kind: "page", id, hash: `h-${id}` });
const section = (id: string) => ({ kind: "section", id, hash: `h-${id}` });
const chunk = (id: string) => ({ kind: "chunk", id, hash: `h-${id}` });

/** One ingest-page: steps under a non-step `ingest.run` span, with `split-chunks` of 0 ms that starts with `embed-chunks`. */
async function seedRun(tenant: Awaited<ReturnType<typeof seedTenant>>) {
  const step = (
    name: string,
    span: number,
    from: number,
    to: number,
    rest: Partial<Parameters<typeof stepSpan>[0]> = {},
  ) =>
    stepSpan({
      name,
      trace: 1,
      span,
      parent: 2,
      from,
      to,
      pipeline,
      ...rest,
    });
  const res = await postTraces(
    server,
    tenant.secret,
    requestBody(
      "svc",
      stepSpan({
        name: "ingest-site",
        trace: 1,
        span: 1,
        from: 0,
        to: 9000,
        pipeline,
      }),
      otlpSpan({
        name: "ingest.run",
        trace: 1,
        span: 2,
        parent: 1,
        from: 0,
        to: 9000,
      }),
      step("fetch-page", 3, 100, 200, { outputs: [page("p1")] }),
      step("extract-sections", 4, 300, 400, {
        inputs: [page("p1")],
        outputs: [section("s1"), section("s2")],
      }),
      step("split-chunks", 5, 500, 500, {
        inputs: [section("s1"), section("s2")],
        outputs: [chunk("c1"), chunk("c2"), chunk("c3")],
      }),
      step("embed-chunks", 6, 500, 700, { inputs: [chunk("c1"), chunk("c2")] }),
      step("write-manifest", 7, 800, 900),
    ),
  );
  expect(res.status).toBe(200);
}

describe("the step graph of a run", () => {
  it("builds nodes, data and order edges, items and the item path", async () => {
    const tenant = await seedTenant(admin, "rt-step-graph");
    const cookie = await seedSession(admin, tenant);
    const api = `/api/v1/environments/${tenant.environmentId}/pipelines/site-1`;
    await seedRun(tenant);

    const graph = await getJson<PipelineRunGraph>(
      server,
      cookie,
      `${api}/graph`,
    );
    expect(graph.truncated).toBe(false);
    // The parent of the 0 ms step is the step above `ingest.run`, not its next sibling.
    expect(
      Object.fromEntries(graph.nodes.map((n) => [n.id, n.parent])),
    ).toEqual({
      "ingest-site": null,
      "fetch-page": "ingest-site",
      "extract-sections": "ingest-site",
      "split-chunks": "ingest-site",
      "embed-chunks": "ingest-site",
      "write-manifest": "ingest-site",
    });
    expect(graph.edges.map((e) => [e.kind, e.from, e.to, e.items])).toEqual([
      [
        "data",
        "extract-sections",
        "split-chunks",
        [{ kind: "section", count: 2 }],
      ],
      ["data", "fetch-page", "extract-sections", [{ kind: "page", count: 1 }]],
      ["data", "split-chunks", "embed-chunks", [{ kind: "chunk", count: 2 }]],
      ["order", "embed-chunks", "write-manifest", []],
    ]);

    const edge = graph.edges.find((e) => e.to === "embed-chunks")!;
    const items = await getJson<RunItemsPage>(
      server,
      cookie,
      `${api}/items?edge=${encodeURIComponent(edge.id)}`,
    );
    expect(items.items.map((i) => i.ref)).toEqual(["c1", "c2"]);
    expect(items.kinds).toEqual([
      { kind: "chunk", count: 3 },
      { kind: "page", count: 1 },
      { kind: "section", count: 2 },
    ]);
    const first = await getJson<RunItemsPage>(
      server,
      cookie,
      `${api}/items?kind=chunk&limit=2`,
    );
    expect(first.items.map((i) => i.ref)).toEqual(["c1", "c2"]);
    const second = await getJson<RunItemsPage>(
      server,
      cookie,
      `${api}/items?kind=chunk&limit=2&cursor=${first.nextCursor}`,
    );
    expect(second.items.map((i) => i.ref)).toEqual(["c3"]);
    expect(second.nextCursor).toBeNull();

    const path = await getJson<RunItemPath>(
      server,
      cookie,
      `${api}/items/path?kind=section&ref=s1`,
    );
    expect(path.nodes).toEqual([
      "embed-chunks",
      "extract-sections",
      "fetch-page",
      "split-chunks",
    ]);
    // c3 has no consumer (lost at split-chunks); c1 and c2 reach embed-chunks, which outputs nothing.
    expect(path.ends).toEqual([
      { node: "embed-chunks", kind: "chunk" },
      { node: "split-chunks", kind: "chunk" },
    ]);
    expect(path.executions).toHaveLength(4);
  }, 120_000);

  it("answers NOT_FOUND for an unknown run or item, and does not cross tenants", async () => {
    const mine = await seedTenant(admin, "rt-step-graph-a");
    const other = await seedTenant(admin, "rt-step-graph-b");
    await seedRun(mine);
    const cookie = await seedSession(admin, mine);
    const theirs = await seedSession(admin, other);
    const base = (t: typeof mine) =>
      `/api/v1/environments/${t.environmentId}/pipelines`;
    for (const tail of ["graph", "items", "items/path?kind=page&ref=p1"]) {
      expect(
        (await getRaw(server, cookie, `${base(mine)}/nope/${tail}`)).status,
      ).toBe(404);
      expect(
        (await getRaw(server, theirs, `${base(other)}/site-1/${tail}`)).status,
      ).toBe(404);
      expect(
        (await getRaw(server, theirs, `${base(mine)}/site-1/${tail}`)).status,
      ).not.toBe(200);
    }
    expect(
      (
        await getRaw(
          server,
          cookie,
          `${base(mine)}/site-1/items/path?kind=page&ref=zzz`,
        )
      ).status,
    ).toBe(404);
  }, 120_000);
});

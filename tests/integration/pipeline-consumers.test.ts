import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  getJson,
  postTraces,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { requestBody, spanOf, stepSpan } from "./pipeline-spans.ts";
import { seedSession, seedTenant } from "./seed.ts";
import type {
  AnalyticsRunItemsPage as RunItemsPage,
  AnalyticsProvenanceGraph as ProvenanceGraph,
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

const pipeline = { id: "consumers-1", name: "consumers" };
const chunk = (id: string) => ({ kind: "chunk", id, hash: `h-${id}` });

describe("consumers of the items of a run", () => {
  it("a step that took two items is a consumer of both; truncation is false when nothing was cut", async () => {
    const tenant = await seedTenant(admin, "pl-consumers");
    const cookie = await seedSession(admin, tenant);
    const step = (
      name: string,
      span: number,
      from: number,
      rest: Partial<Parameters<typeof stepSpan>[0]> = {},
    ) =>
      stepSpan({
        name,
        trace: 1,
        span,
        parent: 1,
        from,
        to: from + 50,
        pipeline,
        ...rest,
      });
    const res = await postTraces(
      server,
      tenant.secret,
      requestBody(
        "svc",
        stepSpan({
          name: "root",
          trace: 1,
          span: 1,
          from: 0,
          to: 9000,
          pipeline,
        }),
        step("split", 2, 100, {
          outputs: [chunk("c1"), chunk("c2"), chunk("c3")],
        }),
        // One span takes two of the items; another takes only the first; a third only c3.
        step("embed", 3, 300, { inputs: [chunk("c1"), chunk("c2")] }),
        step("audit", 4, 400, { inputs: [chunk("c1")] }),
        step("archive", 5, 500, { inputs: [chunk("c3")] }),
      ),
    );
    expect(res.status).toBe(200);

    const env = `/api/v1/environments/${tenant.environmentId}`;
    // The page asks for c1 and c2 only.
    const url = `${env}/pipelines/${pipeline.id}/items?kind=chunk&limit=2`;
    const page = await getJson<RunItemsPage>(server, cookie, url);
    expect(page.truncated).toBe(false);
    const consumers = Object.fromEntries(
      page.items.map((i) => [i.ref, [...i.consumedBy].sort()]),
    );
    expect(consumers).toEqual({
      c1: ["audit", "embed"],
      c2: ["embed"],
    });
    // Deterministic: the same read returns the same answer.
    expect(await getJson<RunItemsPage>(server, cookie, url)).toEqual(page);

    // Forward provenance of each of the two items reaches the one span that took both.
    const embedSpan = spanOf(3);
    for (const [ref, steps] of [
      ["c1", ["audit", "embed"]],
      ["c2", ["embed"]],
    ] as const) {
      const graph = await getJson<ProvenanceGraph>(
        server,
        cookie,
        `${env}/provenance?start=artifact&kind=chunk&ref=${ref}&direction=forward`,
      );
      const taken = graph.nodes.filter((n) => n.type === "step");
      expect(taken.map((n) => n.name).sort(), ref).toEqual([...steps]);
      expect(
        taken.find((n) => n.name === "embed")?.spanId,
        `${ref} embed span`,
      ).toBe(embedSpan);
      expect(graph.bounds.hopsCut, ref).toBe(false);
      expect(graph.bounds.nodesCut, ref).toBe(0);
    }
  }, 120_000);
});

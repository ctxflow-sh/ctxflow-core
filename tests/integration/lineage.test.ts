import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  getJson,
  postTraces,
  startServer,
  waitNormalized,
  type RunningServer,
} from "./harness.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";
import { UNNAMED_TOOL, type TurnDetail } from "../../shared/agent-read";
import type { OmissionPage } from "../../shared/omissions";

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

/** Wall clock of the scenario: `nano("08:10:05")` is 2027-01-15T08:10:05Z. */
const DAY = "2027-01-15";
const nano = (time: string, plusMs = 0) =>
  String(BigInt(Date.parse(`${DAY}T${time}Z`) + plusMs) * 1_000_000n);

/** The stable ref of a turn row, the id of the turn in the read API. */
async function turnRefOf(turnId: number): Promise<string> {
  const [row] = await admin<{ ref: string }[]>`
    select ref from turn where id = ${turnId}`;
  if (row === undefined) throw new Error(`no turn ${turnId}`);
  return row.ref;
}

/** `stale_context` omissions of the environment as `GET .../omissions` returns them. */
async function staleOmissions(tenant: Tenant, cookie: string) {
  return getJson<OmissionPage>(
    server,
    cookie,
    `/api/environments/${tenant.environmentId}/omissions?kind=stale_context`,
  );
}

describe("lineage golden timeline (POST /v1/traces, GET .../turns/:id, /metrics, /omissions)", () => {
  it("gives stale_context to a record read at v7 after the pipeline wrote v8, and current to one read at the written v8 (data.write, C-E)", async () => {
    const tenant = await seedTenant(admin, "lineage-record-write");
    const cookie = await seedSession(admin, tenant);
    const source = "GET /customers/{id}";
    // The writer says it changed records 1003 and 1004 to v8; the read (1003 at v7, 1004 at v8)
    // comes after it.
    expect(
      (
        await postTraces(
          server,
          tenant.secret,
          recordWriteBody(source, ["1003", "1004"], ["8", "8"], "08:00:00"),
        )
      ).status,
    ).toBe(200);
    expect(
      (
        await postTraces(
          server,
          tenant.secret,
          recordReadBody(
            "rec",
            "08:05:00",
            source,
            ["1003", "1004"],
            ["7", "8"],
          ),
        )
      ).status,
    ).toBe(200);
    await waitNormalized(admin, tenant);
    const rows = await admin<{ id: number }[]>`
      select id::int as id from turn where environment_id = ${tenant.environmentId}`;
    expect(rows).toHaveLength(1);
    const [row] = rows;
    if (row === undefined) throw new Error("no turn");
    const detail = await getJson<TurnDetail>(
      server,
      cookie,
      `/api/environments/${tenant.environmentId}/turns/${await turnRefOf(row.id)}`,
    );
    const lineages = Object.fromEntries(
      detail.toolCalls
        .flatMap((c) => c.contextItems)
        .map((i) => [i.ref, i.lineage]),
    );
    expect(Object.keys(lineages)).toHaveLength(2);
    expect(lineages[`${source}/1003`]).toMatchObject({
      sourceState: "stale",
      sourceReasonCode: "version_mismatch",
    });
    expect(lineages[`${source}/1004`]).toMatchObject({
      sourceState: "current",
      sourceReasonCode: "version_match",
    });
    const stale = await staleOmissions(tenant, cookie);
    expect(stale.items).toHaveLength(1);
    expect(stale.items[0]).toMatchObject({
      kind: "stale_context",
      reasonCode: "version_mismatch",
      turnId: row?.id,
    });

    // The provenance graph (7-1): the write is a step whose outputs are the record versions, and
    // an item resolves to the version it declares when the graph has it.
    const steps = await admin<{ name: string; status: string }[]>`
      select name, status from step where environment_id = ${tenant.environmentId}`;
    expect(steps).toEqual([{ name: "data.write", status: "ok" }]);
    const outputs = await admin<{ record: string; version_key: string }[]>`
      select a.artifact_ref as record, v.version_key
      from artifact_edge e
      join artifact_version v on v.id = e.output_version_id
      join artifact a on a.id = v.artifact_id
      where e.environment_id = ${tenant.environmentId} order by 1`;
    expect(outputs).toEqual([
      { record: `${source}/1003`, version_key: "v:8" },
      { record: `${source}/1004`, version_key: "v:8" },
    ]);
    const resolved = await admin<
      { item_ref: string; in_graph: boolean; version_key: string | null }[]
    >`
      select i.item_ref,
        exists (select 1 from artifact a where a.environment_id = i.environment_id
          and a.kind = 'record' and a.artifact_ref = i.item_ref) as in_graph,
        (select v.version_key from artifact_version v join artifact a on a.id = v.artifact_id
          where a.environment_id = i.environment_id and a.kind = 'record'
            and a.artifact_ref = i.item_ref
            and v.version_key = 'v:' || (i.declared_c1 ->> 'ctxflow.source_version')) as version_key
      from context_item i where i.environment_id = ${tenant.environmentId} order by 1`;
    expect(resolved).toEqual([
      { item_ref: `${source}/1003`, in_graph: true, version_key: null },
      { item_ref: `${source}/1004`, in_graph: true, version_key: "v:8" },
    ]);
  }, 180_000);

  it("gives current to a record read that starts in the same millisecond as the end of the write of that version (OTel ms floor)", async () => {
    const tenant = await seedTenant(admin, "lineage-record-ms-tie");
    const cookie = await seedSession(admin, tenant);
    const source = "GET /orders/{id}";
    // v8 was written earlier, so a read judged before the v9 write would find v8 and be stale.
    expect(
      (
        await postTraces(
          server,
          tenant.secret,
          recordWriteBody(source, ["2001"], ["8"], "08:09:00"),
        )
      ).status,
    ).toBe(200);
    // The write ends at T + 0.010384 ms; the read starts at T (the OTel SDK floors a start to the ms),
    // so its start is before the end of the write although the read came after it.
    expect(
      (
        await postTraces(
          server,
          tenant.secret,
          recordWriteBody(source, ["2001"], ["9"], "08:10:00", 10_384n),
        )
      ).status,
    ).toBe(200);
    expect(
      (
        await postTraces(
          server,
          tenant.secret,
          recordReadBody("tie", "08:10:00", source, ["2001"], ["9"]),
        )
      ).status,
    ).toBe(200);
    await waitNormalized(admin, tenant);
    const rows = await admin<{ id: number }[]>`
      select id::int as id from turn where environment_id = ${tenant.environmentId}`;
    expect(rows).toHaveLength(1);
    const [row] = rows;
    if (row === undefined) throw new Error("no turn");
    const detail = await getJson<TurnDetail>(
      server,
      cookie,
      `/api/environments/${tenant.environmentId}/turns/${await turnRefOf(row.id)}`,
    );
    const lineages = Object.fromEntries(
      detail.toolCalls
        .flatMap((c) => c.contextItems)
        .map((i) => [i.ref, i.lineage]),
    );
    expect(lineages[`${source}/2001`]).toMatchObject({
      sourceState: "current",
      sourceReasonCode: "version_match",
    });
    expect((await staleOmissions(tenant, cookie)).items).toHaveLength(0);
  }, 180_000);
});

/** One OTLP span of the operations scenario; `from` and `to` are ms after 08:00:00. */
function opSpan(
  trace: string,
  id: string,
  parent: string,
  name: string,
  kind: number,
  from: number,
  to: number,
  attrs: Record<string, Attr>,
) {
  return {
    traceId: trace,
    spanId: id,
    parentSpanId: parent,
    name,
    kind,
    startTimeUnixNano: nano("08:00:00", from),
    endTimeUnixNano: nano("08:00:00", to),
    attributes: Object.entries(attrs).map(([k, v]) => attribute(k, v)),
    status: { code: 0 },
  };
}

describe("operations of a turn (POST /v1/traces, GET .../turns/:id, 6-2)", () => {
  it("shows the HTTP POST, DB UPDATE and MCP resources/read calls under their tool with the read/write mark, and an unnamed tool as unknown", async () => {
    const tenant = await seedTenant(admin, "turn-operations");
    const cookie = await seedSession(admin, tenant);
    const trace = "5".repeat(32);
    const identity = { "session.id": "s-ops", "user.id": "ops-user" };
    const [turn, tool, post, update, read, unnamed] = [
      "5a00000000000001",
      "5a00000000000002",
      "5a00000000000003",
      "5a00000000000004",
      "5a00000000000005",
      "5a00000000000006",
    ] as const;
    const res = await postTraces(server, tenant.secret, {
      resourceSpans: [
        {
          resource: { attributes: [attribute("service.name", "ops-agent")] },
          scopeSpans: [
            {
              scope: { name: "ctxflow-otel" },
              spans: [
                opSpan(trace, turn, "", "agent.turn", 1, -1000, 3000, identity),
                opSpan(trace, tool, turn, "agent.tool_call", 1, 0, 1000, {
                  ...identity,
                  "tool.name": "update_order",
                }),
                // C-B: an HTTP POST client call of the tool.
                opSpan(trace, post, tool, "POST", 3, 100, 220, {
                  "http.request.method": "POST",
                  "url.template": "/customers/{id}",
                  "server.address": "api.example.com",
                  "http.response.status_code": 201,
                }),
                // C-D: a database UPDATE of the tool.
                opSpan(
                  trace,
                  update,
                  tool,
                  "UPDATE client.orders",
                  3,
                  300,
                  340,
                  {
                    "db.system.name": "postgresql",
                    "db.operation.name": "UPDATE",
                    "db.collection.name": "client.orders",
                  },
                ),
                // The tool with no name.
                opSpan(
                  trace,
                  unnamed,
                  turn,
                  "agent.tool_call",
                  1,
                  1500,
                  1600,
                  identity,
                ),
              ],
            },
          ],
        },
        {
          resource: { attributes: [attribute("service.name", "files-mcp")] },
          scopeSpans: [
            {
              scope: { name: "mcp-server" },
              spans: [
                // C-G: an MCP server span, no resource uri.
                opSpan(trace, read, tool, "resources/read", 2, 500, 520, {
                  "mcp.method.name": "resources/read",
                }),
              ],
            },
          ],
        },
      ],
    });
    expect(res.status).toBe(200);
    await waitNormalized(admin, tenant);
    const rows = await admin<{ ref: string }[]>`
      select ref from turn where environment_id = ${tenant.environmentId}`;
    expect(rows).toHaveLength(1);
    const detail = await getJson<TurnDetail>(
      server,
      cookie,
      `/api/environments/${tenant.environmentId}/turns/${rows[0]?.ref}`,
    );
    const tools = Object.fromEntries(
      detail.toolCalls.map((c) => [c.toolName, c]),
    );
    expect(Object.keys(tools).sort()).toEqual([UNNAMED_TOOL, "update_order"]);
    const ops = tools["update_order"]?.activity.operations ?? [];
    expect(ops.map((o) => o.method)).toEqual([
      "POST",
      "UPDATE",
      "resources/read",
    ]);
    expect(ops[0]).toMatchObject({
      protocol: "http",
      method: "POST",
      target: "/customers/{id}",
      targetTemplate: "/customers/{id}",
      templateDerived: false,
      host: "api.example.com",
      statusCode: 201,
      status: "ok",
      access: "write",
      accessBasis: "method",
      durationMs: 120,
    });
    expect(ops[1]).toMatchObject({
      protocol: "db",
      system: "postgresql",
      method: "UPDATE",
      target: "client.orders",
      access: "write",
    });
    expect(ops[2]).toMatchObject({
      protocol: "mcp",
      method: "resources/read",
      sides: ["server"],
      serverName: "files-mcp",
      target: null,
      access: "read",
    });
    // The tool did write: its own mark follows its calls (D17).
    expect(tools["update_order"]).toMatchObject({ access: "write" });
    // The tool with no name is a tool call, "unknown", with no operations of its own.
    expect(tools[UNNAMED_TOOL]?.activity.operations).toEqual([]);
  }, 180_000);
});

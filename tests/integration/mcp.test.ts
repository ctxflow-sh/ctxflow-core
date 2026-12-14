import { randomUUID } from "node:crypto";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { sendJson, startServer, type RunningServer } from "./harness.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";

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

/** The operations that `meta.mcp.expose` turns into tools. */
const EXPOSED = [
  "getEnvironmentHealth",
  "getEnvironmentMetrics",
  "getIndexHealth",
  "getNeverRetrieved",
  "getOmissionSummary",
  "getPipelineRun",
  "getProvenance",
  "getRecordDetail",
  "getRecordsRead",
  "getSourceFreshness",
  "getTrace",
  "getTurn",
  "getTurnText",
  "getUsage",
  "listActionCalls",
  "listAppCallGroups",
  "listCatalogChunks",
  "listCatalogDocuments",
  "listConversationTurns",
  "listConversations",
  "listEnvironmentAgents",
  "listEnvironments",
  "listOmissions",
  "listPipelineRuns",
  "listProjects",
  "listSpans",
  "listToolStats",
  "listTraces",
  "searchEndUser",
];

interface McpTool {
  name: string;
  inputSchema?: { properties?: Record<string, unknown>; required?: string[] };
  annotations?: { readOnlyHint?: boolean };
}

interface ToolResult {
  isError?: boolean;
  content: { type: string; text: string }[];
}

/** Creates a service key through the management procedure, as the signed-in owner. */
async function createServiceKey(
  cookie: string,
  body: { name: string; role: string; projectId?: string },
): Promise<string> {
  const res = await sendJson(
    server,
    cookie,
    "POST",
    "/api/v1/organization/service-keys",
    body,
  );
  expect(res.status).toBe(200);
  return ((await res.json()) as { secret: string }).secret;
}

/** One JSON-RPC call to `/api/v1/mcp` over Streamable HTTP (no `Authorization` when `secret` is undefined). */
function rpc(
  secret: string | undefined,
  method: string,
  params: unknown,
): Promise<Response> {
  return fetch(`${server.baseUrl}/api/v1/mcp`, {
    method: "POST",
    headers: {
      "content-type": "application/json",
      accept: "application/json, text/event-stream",
      ...(secret === undefined ? {} : { authorization: `Bearer ${secret}` }),
    },
    body: JSON.stringify({ jsonrpc: "2.0", id: 1, method, params }),
  });
}

async function result<T>(res: Response): Promise<T> {
  expect(res.status).toBe(200);
  return ((await res.json()) as { result: T }).result;
}

async function callTool(
  secret: string,
  name: string,
  args: unknown,
): Promise<ToolResult> {
  return result<ToolResult>(
    await rpc(secret, "tools/call", { name, arguments: args }),
  );
}

async function tenantWithKey(
  label: string,
  projectId?: (tenant: Tenant) => string,
): Promise<{ tenant: Tenant; secret: string }> {
  const tenant = await seedTenant(admin, label);
  const cookie = await seedSession(admin, tenant);
  const secret = await createServiceKey(cookie, {
    name: "mcp",
    role: "admin",
    ...(projectId === undefined ? {} : { projectId: projectId(tenant) }),
  });
  return { tenant, secret };
}

describe("MCP server", () => {
  it("lists exactly the exposed operations, read-only for GET", async () => {
    const { secret } = await tenantWithKey("mcp-list");
    await result(
      await rpc(secret, "initialize", {
        protocolVersion: "2025-06-18",
        capabilities: {},
        clientInfo: { name: "it", version: "0" },
      }),
    );
    const { tools } = await result<{ tools: McpTool[] }>(
      await rpc(secret, "tools/list", {}),
    );
    expect(tools.map((t) => t.name).sort()).toEqual([...EXPOSED].sort());
    for (const tool of tools) {
      expect(typeof tool.annotations?.readOnlyHint, tool.name).toBe("boolean");
    }
    expect(
      tools.find((t) => t.name === "listProjects")?.annotations?.readOnlyHint,
    ).toBe(true);
    const trace = tools.find((t) => t.name === "getTrace")?.inputSchema;
    expect(Object.keys(trace?.properties ?? {}).sort()).toEqual([
      "environmentId",
      "span",
      "traceRef",
    ]);
    const provenance = tools.find(
      (t) => t.name === "getProvenance",
    )?.inputSchema;
    expect(Object.keys(provenance?.properties ?? {})).toEqual(
      expect.arrayContaining(["environmentId", "start", "turn", "run", "ref"]),
    );
    expect(provenance?.required?.sort()).toEqual(["environmentId", "start"]);
    expect(trace?.required?.sort()).toEqual(["environmentId", "traceRef"]);
    expect(
      tools.find((t) => t.name === "searchEndUser")?.annotations?.readOnlyHint,
    ).toBe(false);
  });

  it("calls a tool with the permissions of the key", async () => {
    const { tenant, secret } = await tenantWithKey("mcp-call");
    const out = await callTool(secret, "listProjects", {});
    expect(out.isError, JSON.stringify(out)).toBeFalsy();
    const projects = JSON.parse(out.content[0]?.text ?? "null") as {
      id: string;
    }[];
    expect(projects.map((p) => p.id)).toEqual([tenant.projectId]);
  });

  it("answers a denied call as a tool error with the code", async () => {
    const { tenant, secret } = await tenantWithKey(
      "mcp-denied",
      (t) => t.projectId,
    );
    const otherProject = randomUUID();
    const otherEnvironment = `env-q-${randomUUID()}`;
    await admin`insert into project (id, tenant_id, name, slug) values (${otherProject}, ${tenant.tenantId}, 'q', ${`q-${otherProject}`})`;
    await admin`insert into environment (id, tenant_id, project_id, name, slug) values (${otherEnvironment}, ${tenant.tenantId}, ${otherProject}, 'prod', 'prod')`;

    const out = await callTool(secret, "getEnvironmentHealth", {
      environmentId: otherEnvironment,
      from: "1970-01-01T00:00:00Z",
      to: "2100-01-01T00:00:00Z",
    });
    expect(out.isError).toBe(true);
    expect(
      (JSON.parse(out.content[0]?.text ?? "{}") as { code: string }).code,
    ).toBe("NOT_FOUND");

    const invalid = await callTool(secret, "getEnvironmentHealth", {});
    expect(invalid.isError).toBe(true);
    expect(
      (JSON.parse(invalid.content[0]?.text ?? "{}") as { code: string }).code,
    ).toBe("VALIDATION");
  });

  it("serves only POST", async () => {
    const { secret } = await tenantWithKey("mcp-method");
    for (const method of ["GET", "DELETE"]) {
      const res = await fetch(`${server.baseUrl}/api/v1/mcp`, {
        method,
        headers: { authorization: `Bearer ${secret}` },
      });
      expect(res.status, method).toBe(405);
    }
  });

  it("requires a key", async () => {
    const none = await rpc(undefined, "tools/list", {});
    expect(none.status).toBe(401);
    expect(none.headers.get("www-authenticate")).toBe(
      `Bearer resource_metadata="${server.baseUrl}/.well-known/oauth-protected-resource/api/v1/mcp"`,
    );
    const bad = await rpc("ctxs_unknown", "tools/list", {});
    expect(bad.status).toBe(401);
  });
});

import { randomUUID } from "node:crypto";
import postgres from "postgres";
import { z } from "zod";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { sendJson, startServer, type RunningServer } from "./harness.ts";
import {
  contractProcedures,
  readCases,
  requestOf,
  seedReadWorld,
  type Ids,
  type ReadCase,
} from "./reads-fixtures.ts";
import { api, seedWorld, snapshotTenant, type World } from "./world.ts";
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

/** The operations that `meta.mcp.expose` turns into tools: derived from the contract. */
const EXPOSED = contractProcedures()
  .filter((p) => p.expose)
  .map((p) => p.operationId);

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
    expect(EXPOSED.length).toBeGreaterThan(0);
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

/** The `code` of the text of a tool error. */
const toolErrorCode = (text: string): string =>
  z.object({ code: z.string() }).parse(JSON.parse(text)).code;

/** Placeholder ids: the tables are built before the world exists and only use names and flags. */
const PLACEHOLDER: Ids = {
  projectId: "p",
  env: "e",
  recordEnv: "e",
  actionEnv: "e",
  conversationRef: "c",
  turnRef: "t",
  traceRef: "AAAAAAAAAAAAAAAAAAAAAA",
  runRef: "r",
};

/** Tools whose scenario answer holds no rows: omissions (none in the scenarios) and the index-only reads of an empty slice. */
const NO_DATA = new Set<string>(["listOmissions"]);

/** The tools of the table of read cases (the same cases as `reads-access.test.ts`). */
const toolRows = (keep: (c: ReadCase) => boolean = () => true): [string][] =>
  readCases(PLACEHOLDER)
    .filter((c) => c.mcp && keep(c))
    .map((c) => [c.operationId]);

describe("every MCP tool, called through /api/v1/mcp with a service key", () => {
  let world: World;
  let ids: Ids;
  let foreign: Ids;

  beforeAll(async () => {
    world = await seedWorld(admin, server);
    ids = await seedReadWorld(admin, server, world);
    const b = world.B.tenant;
    foreign = {
      ...PLACEHOLDER,
      projectId: b.projectId,
      env: b.environmentId,
      recordEnv: b.environmentId,
      actionEnv: b.environmentId,
    };
  }, 300_000);

  const caseOf = (operationId: string, of: Ids): ReadCase => {
    const found = readCases(of).find((c) => c.operationId === operationId);
    if (found === undefined) throw new Error(`no case ${operationId}`);
    return found;
  };

  it("has a case for each tool the contract exposes", () => {
    expect(
      toolRows()
        .map(([n]) => n)
        .sort(),
    ).toEqual([...EXPOSED].sort());
  });

  it.each(toolRows())(
    "%s returns what its REST route returns (real data) and changes nothing",
    async (op) => {
      const c = caseOf(op, ids);
      const before = await snapshotTenant(admin, world.A.tenant.tenantId);
      const { path, body } = requestOf(c);
      const key = world.A.serviceKeys.admin;
      const rest = await api(
        server,
        { bearer: key.secret },
        c.method,
        path,
        body,
      );
      expect(rest.status).toBe(200);
      // two empty answers would be equal: the cases with data must not be empty
      if (!NO_DATA.has(op)) {
        expect(JSON.stringify(rest.body), op).not.toMatch(
          /^(\[\]|\{\}|null|\{"items":\[\]|\{"erasures":\[\])/,
        );
      }
      const tool = await callTool(key.secret, op, c.args);
      expect(tool.isError, JSON.stringify(tool)).toBeFalsy();
      expect(JSON.parse(tool.content[0]?.text ?? "null")).toEqual(rest.body);
      expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
        before,
      );
    },
  );

  it.each(toolRows((c) => c.scoped))(
    "%s with another organization's ids is a NOT_FOUND tool error that leaks nothing",
    async (op) => {
      const c = caseOf(op, foreign);
      const beforeB = await snapshotTenant(admin, world.B.tenant.tenantId);
      const tool = await callTool(world.A.serviceKeys.admin.secret, op, c.args);
      expect(tool.isError).toBe(true);
      const text = tool.content[0]?.text ?? "";
      expect(toolErrorCode(text)).toBe("NOT_FOUND");
      for (const secret of [
        foreign.projectId,
        foreign.env,
        world.B.tenant.tenantId,
      ]) {
        expect(text).not.toContain(secret);
      }
      expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
        beforeB,
      );
    },
  );

  it("refuses searchEndUser to a viewer key with FORBIDDEN, as the REST route does", async () => {
    const c = caseOf("searchEndUser", ids);
    const viewer = world.A.serviceKeys.viewer;
    const { path, body } = requestOf(c);
    const rest = await api(
      server,
      { bearer: viewer.secret },
      "POST",
      path,
      body,
    );
    expect(rest.status).toBe(403);
    const tool = await callTool(viewer.secret, c.operationId, c.args);
    expect(tool.isError).toBe(true);
    expect(toolErrorCode(tool.content[0]?.text ?? "")).toBe("FORBIDDEN");
  });
});

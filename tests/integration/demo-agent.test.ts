/**
 * Block: demo agent (`instance.demoAgent.get`, `demoAgent.create`, `demoAgent.session`). Written from
 * `catalogue/keys-credentials-demo.md`, `shared/contract/demo-agent.ts` and `shared/demo-agent/**`.
 * Rules R6 (session answers 503 when the service is unreachable) and R7 (a 5xx leaves no persisted
 * effect) apply.
 */
import { createHash } from "node:crypto";
import {
  createServer,
  type IncomingMessage,
  type Server,
  type ServerResponse,
} from "node:http";
import { createServer as createNetServer } from "node:net";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { z } from "zod";
import { projectSchema } from "../../shared/contract/projects";
import { spanPageSchema } from "../../shared/trace-read";
import {
  EMBED_TOKEN_MAX_SECONDS,
  projectRegistrationSchema,
  verifyEmbedToken,
} from "../../shared/demo-agent/protocol";
import { postTraces, startServer, type RunningServer } from "./harness.ts";
import { seedSession, seedTenant, seedUser, type Tenant } from "./seed.ts";
import {
  allCredentials,
  api,
  seedWorld,
  snapshotTenant,
  type ApiResponse,
  type Credential,
  type TenantSnapshot,
  type World,
} from "./world.ts";

const SECRET = "demo-shared-secret-0123456789-abcdef";

/** One request the stub of the demo service received. */
interface StubCall {
  method: string;
  path: string;
  authorization: string | undefined;
  body: unknown;
}

/** How the stub answers the project endpoints. */
type StubMode = "ok" | "get-500" | "get-drop" | "put-500" | "put-drop";

/**
 * STUB OF AN EXTERNAL SERVICE. The demo agent is a third party (`shared/demo-agent/protocol.ts`
 * is the contract the core and the service share), so the test runs a small local HTTP server
 * that speaks that protocol. It validates the registration it receives with the protocol schema.
 */
interface DemoStub {
  url: string;
  calls: StubCall[];
  state: {
    chat: boolean;
    needsKey: boolean;
    needsReadKey: boolean;
    mode: StubMode;
  };
  close: () => Promise<void>;
}

async function startDemoStub(secret: string, chat = true): Promise<DemoStub> {
  const calls: StubCall[] = [];
  const state: DemoStub["state"] = {
    chat,
    needsKey: true,
    needsReadKey: true,
    mode: "ok",
  };
  const json = (res: ServerResponse, status: number, body: unknown): void => {
    res.writeHead(status, { "content-type": "application/json" });
    res.end(JSON.stringify(body));
  };
  const handle = (
    req: IncomingMessage,
    res: ServerResponse,
    raw: string,
  ): void => {
    const method = req.method ?? "GET";
    const path = req.url ?? "/";
    const parsed: unknown = raw === "" ? undefined : JSON.parse(raw);
    calls.push({
      method,
      path,
      authorization: req.headers.authorization,
      body: parsed,
    });
    if (req.headers.authorization !== `Bearer ${secret}`)
      return json(res, 401, { error: "unauthorized" });
    if (method === "GET" && path === "/v1/health")
      return json(res, 200, { protocol: 1, chat: state.chat });
    const isProject = /^\/v1\/projects\/[0-9a-f-]{36}$/.test(path);
    if (!isProject) return json(res, 404, {});
    const failing = method === "GET" ? "get" : "put";
    if (state.mode === `${failing}-drop`) {
      req.socket.destroy();
      return;
    }
    if (state.mode === `${failing}-500`)
      return json(res, 500, { error: "boom" });
    if (
      method === "PUT" &&
      !projectRegistrationSchema.safeParse(parsed).success
    )
      return json(res, 400, { error: "bad registration" });
    return json(res, 200, {
      registered: true,
      needsKey: state.needsKey,
      needsReadKey: state.needsReadKey,
    });
  };
  const server: Server = createServer((req, res) => {
    let raw = "";
    req.on("data", (chunk: Buffer) => (raw += chunk.toString()));
    req.on("end", () => handle(req, res, raw));
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const address = server.address();
  if (address === null || typeof address === "string")
    throw new Error("stub has no port");
  return {
    url: `http://127.0.0.1:${address.port}`,
    calls,
    state,
    close: () =>
      new Promise<void>((resolve) => {
        server.closeAllConnections();
        server.close(() => resolve());
      }),
  };
}

/** A port nobody listens on: the demo service is down. */
async function closedPort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const probe = createNetServer();
    probe.once("error", reject);
    probe.listen(0, "127.0.0.1", () => {
      const address = probe.address();
      const port = typeof address === "object" && address ? address.port : 0;
      probe.close(() => resolve(port));
    });
  });
}

let admin: postgres.Sql;
let off: RunningServer;
let on: RunningServer;
let onStub: DemoStub;
let world: World;
const cleanup: (() => Promise<void> | void)[] = [];

/** Starts a server configured with the demo service at `url` (the demo is off when `url` is undefined). */
async function serverWith(
  extra: Record<string, string>,
): Promise<RunningServer> {
  const server = await startServer(extra);
  cleanup.push(() => void server.process.kill("SIGTERM"));
  return server;
}

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  off = await startServer();
  cleanup.push(() => void off.process.kill("SIGTERM"));
  world = await seedWorld(admin, off);
  onStub = await startDemoStub(SECRET);
  cleanup.push(() => onStub.close());
  on = await serverWith({
    CTXFLOW_DEMO_AGENT_URL: onStub.url,
    CTXFLOW_DEMO_AGENT_SECRET: SECRET,
  });
});

afterAll(async () => {
  for (const fn of cleanup) await fn();
  await admin.end();
});

const errorEnvelope = z.object({
  defined: z.boolean(),
  code: z.string(),
  status: z.number(),
  message: z.string(),
  data: z.unknown().optional(),
});

/** Asserts the error envelope (rule R4): status and catalogue code. */
function expectError(res: ApiResponse, status: number, code: string): void {
  expect(res.status).toBe(status);
  const body = errorEnvelope.parse(res.body);
  expect(body.code).toBe(code);
  expect(body.status).toBe(status);
}

const statusSchema = z.object({ enabled: z.boolean(), chat: z.boolean() });
const createdSchema = z.object({
  project: projectSchema,
  environmentId: z.string(),
  sampleSpans: z.number().int().nonnegative(),
});
const sessionSchema = z.object({
  projectId: z.string(),
  environmentId: z.string(),
  embedUrl: z.url(),
  token: z.string().min(1),
  origin: z.url(),
  expiresAt: z.iso.datetime(),
});

const CREATE = "/api/v1/demo-agent/project";
const SESSION = "/api/v1/demo-agent/session";
const STATUS = "/api/v1/demo-agent";

function credentialOf(name: string): Credential {
  const found = allCredentials(world.A).find((c) => c.name === name);
  if (found === undefined) throw new Error(`unknown credential ${name}`);
  return found.credential;
}

/** An organization of its own (no demo project yet) and its owner. */
async function freshOrg(
  label: string,
): Promise<{ tenant: Tenant; cookie: string }> {
  const tenant = await seedTenant(admin, label);
  return { tenant, cookie: await seedSession(admin, tenant) };
}

const sha256 = (secret: string): string =>
  createHash("sha256").update(secret).digest("hex");

async function snapshots(): Promise<[TenantSnapshot, TenantSnapshot]> {
  return [
    await snapshotTenant(admin, world.A.tenant.tenantId),
    await snapshotTenant(admin, world.B.tenant.tenantId),
  ];
}

/** The calls the stub got to the project endpoints (health left out). */
function projectCalls(stub: DemoStub): string[] {
  return stub.calls
    .filter((c) => c.path !== "/v1/health")
    .map(
      (c) => `${c.method} ${c.path.replace(/[0-9a-f-]{36}$/, "{projectId}")}`,
    );
}

interface DemoRows {
  projectId: string;
  devId: string;
}

async function demoOf(tenantId: string): Promise<DemoRows> {
  const [project] = await admin<
    { id: string }[]
  >`select id from project where tenant_id = ${tenantId} and kind = 'demo'`;
  const [dev] = await admin<
    { id: string }[]
  >`select id from environment where project_id = ${project?.id ?? ""} and slug = 'dev'`;
  if (project === undefined || dev === undefined)
    throw new Error("no demo project");
  return { projectId: project.id, devId: dev.id };
}

/** `endedAt` (ms) of every span of an environment, read through the API (default window: the last 24 h of reception). */
async function devSpanEnds(
  credential: Credential,
  environmentId: string,
): Promise<number[]> {
  const ends: number[] = [];
  let cursor: string | null = null;
  do {
    const res = await api(
      on,
      credential,
      "GET",
      `/api/v1/environments/${environmentId}/spans?limit=100${cursor === null ? "" : `&cursor=${encodeURIComponent(cursor)}`}`,
    );
    expect(res.status, JSON.stringify(res.body)).toBe(200);
    const page = spanPageSchema.parse(res.body);
    for (const span of page.items)
      if (span.endedAt !== null) ends.push(Date.parse(span.endedAt));
    cursor = page.nextCursor;
  } while (cursor !== null);
  return ends;
}

describe("status of the demo agent (instance.demoAgent.get)", () => {
  it("is off, with no call to a service, when the URL is unset", async () => {
    const res = await fetch(`${off.baseUrl}${STATUS}`);
    expect(res.status).toBe(200);
    expect(statusSchema.parse(await res.json())).toEqual({
      enabled: false,
      chat: false,
    });
  });

  it.each([
    [
      "a secret shorter than 32 characters",
      {
        CTXFLOW_DEMO_AGENT_URL: "http://127.0.0.1:9",
        CTXFLOW_DEMO_AGENT_SECRET: "short",
      },
    ],
    [
      "a URL that is not a URL",
      {
        CTXFLOW_DEMO_AGENT_URL: "not a url",
        CTXFLOW_DEMO_AGENT_SECRET: SECRET,
      },
    ],
  ])("is off when the configuration is invalid: %s", async (_label, env) => {
    const server = await serverWith(env);
    const res = await fetch(`${server.baseUrl}${STATUS}`);
    expect(res.status).toBe(200);
    expect(statusSchema.parse(await res.json())).toEqual({
      enabled: false,
      chat: false,
    });
  });

  it("is enabled and can chat when the service answers its health check with the shared secret, and caches that for a minute", async () => {
    const stub = await startDemoStub(SECRET);
    cleanup.push(() => stub.close());
    const server = await serverWith({
      CTXFLOW_DEMO_AGENT_URL: stub.url,
      CTXFLOW_DEMO_AGENT_SECRET: SECRET,
    });
    const first = await fetch(`${server.baseUrl}${STATUS}`);
    expect(statusSchema.parse(await first.json())).toEqual({
      enabled: true,
      chat: true,
    });
    const health = stub.calls.filter((c) => c.path === "/v1/health");
    expect(health).toHaveLength(1);
    expect(health[0]?.authorization).toBe(`Bearer ${SECRET}`);

    // the service loses its AI keys: the answer within the minute is the cached one
    stub.state.chat = false;
    const second = await fetch(`${server.baseUrl}${STATUS}`);
    expect(statusSchema.parse(await second.json())).toEqual({
      enabled: true,
      chat: true,
    });
    expect(stub.calls.filter((c) => c.path === "/v1/health")).toHaveLength(1);
  });

  it("is enabled with chat false when the service has no AI keys or is down", async () => {
    const noChat = await startDemoStub(SECRET, false);
    cleanup.push(() => noChat.close());
    const withoutKeys = await serverWith({
      CTXFLOW_DEMO_AGENT_URL: noChat.url,
      CTXFLOW_DEMO_AGENT_SECRET: SECRET,
    });
    const down = await serverWith({
      CTXFLOW_DEMO_AGENT_URL: `http://127.0.0.1:${await closedPort()}`,
      CTXFLOW_DEMO_AGENT_SECRET: SECRET,
    });
    for (const server of [withoutKeys, down]) {
      const res = await fetch(`${server.baseUrl}${STATUS}`);
      expect(res.status).toBe(200);
      expect(statusSchema.parse(await res.json())).toEqual({
        enabled: true,
        chat: false,
      });
    }
  });
});

describe("create the demo project (demoAgent.create)", () => {
  it.each([
    ["cookie:member", 403, "FORBIDDEN"],
    ["cookie:viewer", 403, "FORBIDDEN"],
    ["service-key:admin", 403, "FORBIDDEN"],
    ["personal-token:owner", 403, "FORBIDDEN"],
    ["ingest-key", 401, "UNAUTHORIZED"],
  ])("%s gets %i %s and nothing changes", async (name, status, code) => {
    const before = await snapshots();
    const res = await api(on, credentialOf(name), "POST", CREATE, {});
    expectError(res, status, code);
    expect(await snapshots()).toEqual(before);
  });

  it("answers 404 NOT_FOUND when the demo agent is not configured, before any write", async () => {
    const { tenant, cookie } = await freshOrg("demo-off");
    const before = await snapshotTenant(admin, tenant.tenantId);
    const res = await api(off, { cookie }, "POST", CREATE, {});
    expectError(res, 404, "NOT_FOUND");
    expect(await snapshotTenant(admin, tenant.tenantId)).toEqual(before);
  });

  it("creates the project with its three environments and sample spans, once per organization", async () => {
    const { B } = world;
    const { tenant, cookie } = await freshOrg("demo-create");
    const owner = { cookie };
    // a standard project made through the API: the oracle of the default retentions
    const std = await api(on, owner, "POST", "/api/v1/projects", {
      name: "standard",
    });
    expect(std.status).toBe(200);
    const stdProject = projectSchema.parse(std.body);
    const stdEnvs = await admin<
      { slug: string; ledger_retention_days: number | null }[]
    >`select slug, ledger_retention_days from environment where project_id = ${stdProject.id}`;
    const beforeA = await snapshotTenant(admin, tenant.tenantId);
    const beforeB = await snapshotTenant(admin, B.tenant.tenantId);
    const keysBefore =
      await admin`select id from api_key where tenant_id = ${tenant.tenantId} order by id`;
    const credentialsBefore =
      await admin`select id from apikey where reference_id = ${tenant.tenantId} order by id`;

    const res = await api(on, owner, "POST", CREATE, {});
    expect(res.status).toBe(200);
    const created = createdSchema.parse(res.body);
    expect(created.project).toMatchObject({
      tenantId: tenant.tenantId,
      name: "demo-agent",
      kind: "demo",
      deletedAt: null,
      textRetentionDays: stdProject.textRetentionDays,
    });
    expect(created.sampleSpans).toBeGreaterThan(0);

    // database: the project, its environments, the sample data in Development only
    const [row] = await admin<
      {
        id: string;
        name: string;
        slug: string;
        kind: string;
        text_retention_days: number;
      }[]
    >`select id, name, slug, kind, text_retention_days from project where id = ${created.project.id}`;
    expect(row).toMatchObject({
      id: created.project.id,
      name: "demo-agent",
      slug: created.project.slug,
      kind: "demo",
      text_retention_days: stdProject.textRetentionDays,
    });
    const envs = await admin<
      {
        id: string;
        name: string;
        slug: string;
        ledger_retention_days: number | null;
      }[]
    >`select id, name, slug, ledger_retention_days from environment where project_id = ${created.project.id} order by created_at`;
    expect(envs.map((e) => [e.name, e.slug])).toEqual([
      ["Development", "dev"],
      ["Staging", "staging"],
      ["Production", "prod"],
    ]);
    for (const env of envs) {
      const same = stdEnvs.find((e) => e.slug === env.slug);
      expect(env.ledger_retention_days, env.slug).toBe(
        same?.ledger_retention_days,
      );
    }
    expect(envs[0]?.id).toBe(created.environmentId);
    const [dev] = await admin<
      { n: number }[]
    >`select count(*)::int as n from evidence_event where environment_id = ${created.environmentId} and kind = 'span'`;
    expect(dev?.n).toBe(created.sampleSpans);
    const [others] = await admin<
      { n: number }[]
    >`select count(*)::int as n from evidence_event where project_id = ${created.project.id} and environment_id <> ${created.environmentId}`;
    expect(others?.n).toBe(0);

    // must not change: no key of any kind, nothing of the organization row, nothing of B
    expect(
      await admin`select id from api_key where tenant_id = ${tenant.tenantId} order by id`,
    ).toEqual(keysBefore);
    expect(
      await admin`select id from apikey where reference_id = ${tenant.tenantId} order by id`,
    ).toEqual(credentialsBefore);
    const afterA = await snapshotTenant(admin, tenant.tenantId);
    expect(afterA["api_key"]).toBe(beforeA["api_key"]);
    expect(afterA["apikey"]).toBe(beforeA["apikey"]);
    expect(afterA["organization"]).toBe(beforeA["organization"]);
    expect(await snapshotTenant(admin, B.tenant.tenantId)).toEqual(beforeB);

    // read back: the project, its environments and the sample spans of Development
    const projects = z
      .array(projectSchema)
      .parse((await api(on, owner, "GET", "/api/v1/projects")).body);
    expect(projects.find((p) => p.id === created.project.id)).toEqual(
      created.project,
    );
    expect(projects).toHaveLength(3);
    const environments = z
      .array(z.looseObject({ id: z.string() }))
      .parse(
        (
          await api(
            on,
            owner,
            "GET",
            `/api/v1/projects/${created.project.id}/environments`,
          )
        ).body,
      );
    expect(environments.map((e) => e.id).sort()).toEqual(
      envs.map((e) => e.id).sort(),
    );
    expect(await devSpanEnds(owner, created.environmentId)).toHaveLength(
      created.sampleSpans,
    );

    // a second create is a CONFLICT and persists nothing
    const before = await snapshotTenant(admin, tenant.tenantId);
    const again = await api(on, owner, "POST", CREATE, {});
    expectError(again, 409, "CONFLICT");
    expect(await snapshotTenant(admin, tenant.tenantId)).toEqual(before);
  });

  it("shifts the sample spans by whole days so that the last one ends at least 60 s and less than 24 h + 60 s before the call", async () => {
    const { tenant, cookie } = await freshOrg("demo-window");
    const callStart = Date.now();
    const res = await api(on, { cookie }, "POST", CREATE, {});
    const callEnd = Date.now();
    expect(res.status).toBe(200);
    const created = createdSchema.parse(res.body);
    const ends = await devSpanEnds({ cookie }, created.environmentId);
    expect(ends.length).toBeGreaterThan(0);
    const last = Math.max(...ends);
    expect(last).toBeLessThanOrEqual(callEnd - 60_000);
    expect(last).toBeGreaterThan(callStart - 86_400_000 - 60_000);
    expect(tenant.tenantId).toBe(created.project.tenantId);
  });

  it("lets an admin create it, and takes the next free name when demo-agent is in use", async () => {
    const { B } = world;
    const std = await api(
      on,
      { cookie: B.cookies.owner },
      "POST",
      "/api/v1/projects",
      { name: "demo-agent" },
    );
    expect(std.status).toBe(200);
    const res = await api(on, { cookie: B.cookies.admin }, "POST", CREATE, {});
    expect(res.status).toBe(200);
    const created = createdSchema.parse(res.body);
    expect(created.project.name).toBe("demo-agent-2");
    expect(created.project.kind).toBe("demo");
    const rows = await admin<
      { kind: string }[]
    >`select kind from project where tenant_id = ${B.tenant.tenantId} order by name`;
    expect(rows.map((r) => r.kind).sort()).toEqual([
      "demo",
      "standard",
      "standard",
    ]);
  });
});

describe("open an embed session (demoAgent.session)", () => {
  // Each test runs alone: the demo project of organization A is made here, not by an earlier test.
  beforeAll(async () => {
    const res = await api(
      on,
      { cookie: world.A.cookies.owner },
      "POST",
      CREATE,
      {},
    );
    expect(res.status).toBe(200);
  });

  it("walks the keys the service asks for: both, then the read key only, then none", async () => {
    const { A, B } = world;
    const { projectId, devId } = await demoOf(A.tenant.tenantId);
    const beforeB = await snapshotTenant(admin, B.tenant.tenantId);
    const ingestKeys = () =>
      admin<
        { id: string; name: string; hash: string; created_by: string | null }[]
      >`select id, name, hash, created_by from api_key where environment_id = ${devId} order by created_at`;
    const readKeys = () =>
      admin<
        { id: string; enabled: boolean; metadata: string; expires_at: Date }[]
      >`select id, enabled, metadata, expires_at from apikey where reference_id = ${A.tenant.tenantId} and config_id = 'service' and name = 'demo-agent-read' order by created_at`;
    const registered = (): z.infer<typeof projectRegistrationSchema> => {
      const put = onStub.calls.filter((c) => c.method === "PUT").at(-1);
      return projectRegistrationSchema.parse(put?.body);
    };

    // 1. the service holds nothing: it needs an ingest key and a read key
    onStub.state.needsKey = true;
    onStub.state.needsReadKey = true;
    onStub.calls.length = 0;
    const beforeIngest = await ingestKeys();
    const res = await api(
      on,
      { cookie: A.cookies.member },
      "POST",
      SESSION,
      {},
    );
    expect(res.status).toBe(200);
    const session = sessionSchema.parse(res.body);
    expect(session).toMatchObject({
      projectId,
      environmentId: devId,
      origin: onStub.url,
    });
    expect(session.embedUrl).toBe(
      `${onStub.url}/embed?t=${encodeURIComponent(session.token)}`,
    );
    const claims = await verifyEmbedToken(session.token, SECRET, {
      audience: onStub.url,
      now: Math.floor(Date.now() / 1000),
    });
    expect(claims).toMatchObject({
      sub: A.userIds.member,
      tid: A.tenant.tenantId,
      pid: projectId,
      eid: devId,
    });
    expect(claims.exp - claims.iat).toBeLessThanOrEqual(
      EMBED_TOKEN_MAX_SECONDS,
    );
    expect(session.expiresAt).toBe(new Date(claims.exp * 1000).toISOString());

    // the calls to the service, in order, all with the shared secret
    expect(projectCalls(onStub)).toEqual([
      "GET /v1/projects/{projectId}",
      "PUT /v1/projects/{projectId}",
    ]);
    for (const call of onStub.calls)
      expect(call.authorization).toBe(`Bearer ${SECRET}`);
    const first = registered();
    expect(first).toMatchObject({
      tenantId: A.tenant.tenantId,
      environmentId: devId,
      otlpEndpoint: `${on.baseUrl}/v1/traces`,
    });
    expect(first.ingestKey).toBeDefined();
    expect(first.readAccess).toBeDefined();

    // persisted: one ingest key named demo-agent, one viewer read key limited to the demo project
    const afterIngest = await ingestKeys();
    expect(afterIngest).toHaveLength(beforeIngest.length + 1);
    expect(afterIngest.at(-1)).toMatchObject({
      name: "demo-agent",
      hash: sha256(first.ingestKey ?? ""),
      created_by: A.userIds.member,
    });
    const reads1 = await readKeys();
    expect(reads1).toHaveLength(1);
    expect(reads1[0]?.enabled).toBe(true);
    expect(JSON.parse(reads1[0]?.metadata ?? "{}")).toEqual({
      role: "viewer",
      projectId,
      createdBy: A.userIds.member,
    });
    expect(reads1[0]?.expires_at.toISOString()).toBe(
      first.readAccess?.expiresAt,
    );
    // the keys the service got work
    expect(
      (await postTraces(on, first.ingestKey, { resourceSpans: [] })).status,
    ).toBe(200);
    const readCredential = { bearer: first.readAccess?.key ?? "" };
    const visible = z
      .array(z.looseObject({ id: z.string() }))
      .parse((await api(on, readCredential, "GET", "/api/v1/projects")).body);
    expect(visible.map((p) => p.id)).toEqual([projectId]);
    expectError(
      await api(on, readCredential, "POST", "/api/v1/projects", { name: "x" }),
      403,
      "FORBIDDEN",
    );
    // read back
    const listed = await api(
      on,
      { cookie: A.cookies.owner },
      "GET",
      `/api/v1/projects/${projectId}/environments/${devId}/api-keys`,
    );
    expect(
      z
        .array(z.looseObject({ name: z.string() }))
        .parse(listed.body)
        .map((k) => k.name),
    ).toContain("demo-agent");

    // 2. the service keeps its ingest key but needs a new read key: the old one is revoked
    onStub.state.needsKey = false;
    onStub.calls.length = 0;
    const res2 = await api(
      on,
      { cookie: A.cookies.admin },
      "POST",
      SESSION,
      {},
    );
    expect(res2.status).toBe(200);
    const second = registered();
    expect(second.ingestKey).toBeUndefined();
    expect(second.readAccess).toBeDefined();
    expect(await ingestKeys()).toEqual(afterIngest);
    const reads2 = await readKeys();
    expect(reads2.map((k) => k.enabled)).toEqual([false, true]);
    expect(reads2[0]?.id).toBe(reads1[0]?.id);
    expectError(
      await api(on, readCredential, "GET", "/api/v1/projects"),
      401,
      "UNAUTHORIZED",
    );
    expect(
      (
        await api(
          on,
          { bearer: second.readAccess?.key ?? "" },
          "GET",
          "/api/v1/projects",
        )
      ).status,
    ).toBe(200);
    const serviceKeys = z
      .array(
        z.looseObject({
          name: z.string(),
          projectId: z.string().nullable(),
          revokedAt: z.string().nullable(),
        }),
      )
      .parse(
        (
          await api(
            on,
            { cookie: A.cookies.owner },
            "GET",
            "/api/v1/organization/service-keys",
          )
        ).body,
      )
      .filter((k) => k.name === "demo-agent-read");
    expect(serviceKeys.map((k) => k.projectId)).toEqual([projectId, projectId]);
    expect(serviceKeys.filter((k) => k.revokedAt === null)).toHaveLength(1);

    // 3. the service holds both: nothing is minted, nothing changes in the database
    onStub.state.needsReadKey = false;
    onStub.calls.length = 0;
    const before3 = await snapshotTenant(admin, A.tenant.tenantId);
    const res3 = await api(
      on,
      { cookie: A.cookies.owner },
      "POST",
      SESSION,
      {},
    );
    expect(res3.status).toBe(200);
    // The catalogue does not say whether the registration is sent when nothing was minted:
    // when it is, it carries no key.
    const puts = onStub.calls.filter((c) => c.method === "PUT");
    for (const put of puts) {
      const body = projectRegistrationSchema.parse(put.body);
      expect(body.ingestKey).toBeUndefined();
      expect(body.readAccess).toBeUndefined();
    }
    expect(await snapshotTenant(admin, A.tenant.tenantId)).toEqual(before3);
    expect(sessionSchema.parse(res3.body).token).not.toBe(session.token);

    expect(await snapshotTenant(admin, B.tenant.tenantId)).toEqual(beforeB);
  });

  it.each([
    ["cookie:viewer", 403, "FORBIDDEN"],
    ["service-key:admin", 403, "FORBIDDEN"],
    ["personal-token:owner", 403, "FORBIDDEN"],
    ["ingest-key", 401, "UNAUTHORIZED"],
  ])(
    "%s gets %i %s, and the service is not called",
    async (name, status, code) => {
      const before = await snapshots();
      onStub.calls.length = 0;
      const res = await api(on, credentialOf(name), "POST", SESSION, {});
      expectError(res, status, code);
      expect(projectCalls(onStub)).toEqual([]);
      expect(await snapshots()).toEqual(before);
    },
  );

  it("answers 404 NOT_FOUND when the organization has no demo project, and writes nothing", async () => {
    const { tenant, cookie } = await freshOrg("demo-none");
    const before = await snapshotTenant(admin, tenant.tenantId);
    onStub.calls.length = 0;
    const res = await api(on, { cookie }, "POST", SESSION, {});
    expectError(res, 404, "NOT_FOUND");
    expect(projectCalls(onStub)).toEqual([]);
    expect(await snapshotTenant(admin, tenant.tenantId)).toEqual(before);
  });

  it("answers 404 NOT_FOUND when the demo agent is off, cannot chat, or is down, and writes nothing", async () => {
    const noChat = await startDemoStub(SECRET, false);
    cleanup.push(() => noChat.close());
    const withoutKeys = await serverWith({
      CTXFLOW_DEMO_AGENT_URL: noChat.url,
      CTXFLOW_DEMO_AGENT_SECRET: SECRET,
    });
    const down = await serverWith({
      CTXFLOW_DEMO_AGENT_URL: `http://127.0.0.1:${await closedPort()}`,
      CTXFLOW_DEMO_AGENT_SECRET: SECRET,
    });
    const before = await snapshots();
    for (const server of [off, withoutKeys, down]) {
      const res = await api(
        server,
        { cookie: world.A.cookies.owner },
        "POST",
        SESSION,
        {},
      );
      expectError(res, 404, "NOT_FOUND");
    }
    expect(
      noChat.calls.filter((c) => c.path.startsWith("/v1/projects")),
    ).toEqual([]);
    expect(await snapshots()).toEqual(before);
  });

  /** R6 and R7: the service fails after its health check. The answer is 503 UNAVAILABLE and nothing is persisted. */
  it.each<[string, StubMode]>([
    ["answers the read of the project with a 500", "get-500"],
    ["drops the connection on the read of the project", "get-drop"],
    ["answers the registration with a 500", "put-500"],
    ["drops the connection on the registration", "put-drop"],
  ])(
    "answers 503 UNAVAILABLE and persists nothing when the service %s (R6, R7)",
    async (_label, mode) => {
      const { A } = world;
      onStub.state.needsKey = true;
      onStub.state.needsReadKey = true;
      onStub.state.mode = mode;
      try {
        const before = await snapshots();
        const keysBefore =
          await admin`select id, revoked_at from api_key where tenant_id = ${A.tenant.tenantId} order by id`;
        const readsBefore =
          await admin`select id, enabled from apikey where reference_id = ${A.tenant.tenantId} order by id`;
        const res = await api(
          on,
          { cookie: A.cookies.owner },
          "POST",
          SESSION,
          {},
        );
        expectError(res, 503, "UNAVAILABLE");
        expect(
          await admin`select id, revoked_at from api_key where tenant_id = ${A.tenant.tenantId} order by id`,
        ).toEqual(keysBefore);
        expect(
          await admin`select id, enabled from apikey where reference_id = ${A.tenant.tenantId} order by id`,
        ).toEqual(readsBefore);
        expect(await snapshots()).toEqual(before);
      } finally {
        onStub.state.mode = "ok";
      }
    },
  );

  it("answers 409 NO_ACTIVE_ORGANIZATION to a session without an active organization", async () => {
    const user = await seedUser(admin);
    onStub.calls.length = 0;
    for (const path of [CREATE, SESSION]) {
      const res = await api(on, { cookie: user.cookie }, "POST", path, {});
      expectError(res, 409, "NO_ACTIVE_ORGANIZATION");
    }
    expect(projectCalls(onStub)).toEqual([]);
  });

  it("answers 401 UNAUTHORIZED without credentials", async () => {
    for (const path of [CREATE, SESSION]) {
      const before = await snapshots();
      // an empty cookie with the `Origin` the CSRF check wants: a write with no credential
      const res = await api(on, { cookie: "" }, "POST", path, {});
      expectError(res, 401, "UNAUTHORIZED");
      expect(await snapshots()).toEqual(before);
    }
  });
});

import { randomUUID } from "node:crypto";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { z } from "zod";
import { parseOrgRole, type OrgRole } from "../../shared/access";
import {
  getRaw,
  postTraces,
  sendJson,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";
import {
  PERSONAL_TOKENS,
  allCredentials,
  api,
  seedWorld,
  snapshotTenant,
  type ApiResponse,
  type Credential,
  type TenantSnapshot,
  type World,
  type WorldOrg,
} from "./world.ts";
import {
  zCredentialsCreatedPersonalToken,
  zCredentialsCreatedServiceKey,
  zCredentialsPersonalToken,
  zCredentialsServiceKey,
} from "../../app/src/generated/api/zod.gen";

let admin: postgres.Sql;
let server: RunningServer;
let world: World;

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
  world = await seedWorld(admin, server);
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

const OTLP = { resourceSpans: [] };

interface Created {
  id: string;
  secret: string;
}

/** A tenant with an owner session, as every test here starts. */
async function tenantWithOwner(
  label: string,
): Promise<{ tenant: Tenant; cookie: string }> {
  const tenant = await seedTenant(admin, label);
  return { tenant, cookie: await seedSession(admin, tenant) };
}

/** Creates a service key through the management procedure, as the signed-in owner. */
async function createServiceKey(
  cookie: string,
  body: { name: string; role: string; projectId?: string },
): Promise<Created> {
  const res = await sendJson(
    server,
    cookie,
    "POST",
    "/api/v1/organization/service-keys",
    body,
  );
  expect(res.status).toBe(200);
  return (await res.json()) as Created;
}

/** Creates a personal token through the management procedure, as the signed-in user. */
async function createPersonalToken(cookie: string): Promise<Created> {
  const res = await sendJson(
    server,
    cookie,
    "POST",
    "/api/v1/account/personal-tokens",
    { name: "it", expiresInDays: 30 },
  );
  expect(res.status).toBe(200);
  return (await res.json()) as Created;
}

/** A request with `Authorization: Bearer <secret>` and nothing else (no cookie, no `Origin`). */
function withKey(
  secret: string,
  path: string,
  init: { method?: string; body?: unknown } = {},
): Promise<Response> {
  return fetch(`${server.baseUrl}${path}`, {
    method: init.method ?? "GET",
    headers: {
      authorization: `Bearer ${secret}`,
      ...(init.body === undefined
        ? {}
        : { "content-type": "application/json" }),
    },
    ...(init.body === undefined ? {} : { body: JSON.stringify(init.body) }),
  });
}

async function codeOf(res: Response): Promise<string> {
  return ((await res.json()) as { code: string }).code;
}

/** Seeds another owner, so that the organization may lose its first owner (the database keeps one owner). */
async function keepAnOwner(tenant: Tenant): Promise<void> {
  await seedSession(admin, tenant);
}

/** Adds a second project, with one environment, to the tenant. */
async function seedSecondProject(
  tenant: Tenant,
): Promise<{ projectId: string; environmentId: string }> {
  const projectId = randomUUID();
  const environmentId = `env-q-${randomUUID()}`;
  await admin`insert into project (id, tenant_id, name, slug) values (${projectId}, ${tenant.tenantId}, 'q', ${`q-${projectId}`})`;
  await admin`insert into environment (id, tenant_id, project_id, name, slug) values (${environmentId}, ${tenant.tenantId}, ${projectId}, 'prod', 'prod')`;
  return { projectId, environmentId };
}

/** Waits for the next database minute when less than 2 s of this one remain, so a rate-limit test does not straddle a window change. */
async function awaitWindowRoom(): Promise<void> {
  const [row] =
    await admin`select 60 - extract(epoch from now())::numeric % 60 as left`;
  const left = Number(row?.left);
  if (left < 2) await new Promise((r) => setTimeout(r, (left + 0.2) * 1000));
}

describe("scope of a key", () => {
  it("refuses a key limited to one project on the procedures that act on the organization", async () => {
    const { tenant, cookie } = await tenantWithOwner("bearer-org-scope");
    const projectKey = await createServiceKey(cookie, {
      name: "p",
      role: "admin",
      projectId: tenant.projectId,
    });
    const orgKey = await createServiceKey(cookie, {
      name: "o",
      role: "admin",
    });

    const create = await withKey(projectKey.secret, "/api/v1/projects", {
      method: "POST",
      body: { name: "from-project-key" },
    });
    expect(create.status).toBe(403);
    expect(await codeOf(create)).toBe("FORBIDDEN");
    const usage = await withKey(projectKey.secret, "/api/v1/usage");
    expect(usage.status).toBe(403);
    expect(await codeOf(usage)).toBe("FORBIDDEN");

    expect((await withKey(orgKey.secret, "/api/v1/usage")).status).toBe(200);
    const created = await withKey(orgKey.secret, "/api/v1/projects", {
      method: "POST",
      body: { name: "from-org-key" },
    });
    expect(created.status).toBe(200);
  });

  it("gives a service key created without an expiry one of at most 90 days", async () => {
    const { cookie } = await tenantWithOwner("bearer-default-expiry");
    const key = await createServiceKey(cookie, { name: "d", role: "viewer" });

    const res = await getRaw(
      server,
      cookie,
      "/api/v1/organization/service-keys",
    );
    const keys = (await res.json()) as {
      id: string;
      expiresAt: string | null;
    }[];
    const expiresAt = keys.find((k) => k.id === key.id)?.expiresAt;
    expect(expiresAt).not.toBeNull();
    const days = (Date.parse(expiresAt ?? "") - Date.now()) / 86_400_000;
    expect(days).toBeGreaterThan(89);
    expect(days).toBeLessThanOrEqual(90);
  });
});

describe("authentication by key", () => {
  it("lets a service key and a personal token read a public procedure", async () => {
    const { tenant, cookie } = await tenantWithOwner("bearer-read");
    const service = await createServiceKey(cookie, {
      name: "ci",
      role: "viewer",
    });
    const personal = await createPersonalToken(cookie);

    for (const { secret } of [service, personal]) {
      const res = await withKey(secret, "/api/v1/projects");
      expect(res.status).toBe(200);
      const projects = (await res.json()) as { id: string }[];
      expect(projects.map((p) => p.id)).toEqual([tenant.projectId]);
    }
  });

  it("refuses a role that lacks the permission of a public write with FORBIDDEN", async () => {
    const { cookie } = await tenantWithOwner("bearer-role");
    const viewer = await createServiceKey(cookie, {
      name: "v",
      role: "viewer",
    });
    const admin = await createServiceKey(cookie, { name: "a", role: "admin" });

    const denied = await withKey(viewer.secret, "/api/v1/projects", {
      method: "POST",
      body: { name: "from-viewer" },
    });
    expect(denied.status).toBe(403);
    expect(await codeOf(denied)).toBe("FORBIDDEN");

    const created = await withKey(admin.secret, "/api/v1/projects", {
      method: "POST",
      body: { name: "from-admin" },
    });
    expect(created.status).toBe(200);
  });

  it("answers UNAUTHORIZED with WWW-Authenticate to an unknown, revoked or expired key", async () => {
    const { cookie } = await tenantWithOwner("bearer-dead");
    const revoked = await createServiceKey(cookie, {
      name: "r",
      role: "viewer",
    });
    const expired = await createServiceKey(cookie, {
      name: "e",
      role: "viewer",
    });
    const revoke = await sendJson(
      server,
      cookie,
      "POST",
      `/api/v1/organization/service-keys/${revoked.id}/revoke`,
      {},
    );
    expect(revoke.status).toBe(200);
    await admin`update apikey set expires_at = now() - interval '1 minute' where id = ${expired.id}`;

    const unknown = `ctxs_${"x".repeat(64)}`;
    for (const secret of [unknown, revoked.secret, expired.secret]) {
      const res = await withKey(secret, "/api/v1/projects");
      expect(res.status).toBe(401);
      expect(await codeOf(res)).toBe("UNAUTHORIZED");
      expect(res.headers.get("www-authenticate")).toBe("Bearer");
    }
  });

  it("answers RATE_LIMITED with Retry-After to a key at its limit, and leaves the cookie alone", async () => {
    const { tenant, cookie } = await tenantWithOwner("bearer-rate");
    await awaitWindowRoom();
    const service = await createServiceKey(cookie, {
      name: "ci",
      role: "viewer",
    });
    // The limit is fixed (`API_KEY_RATE_LIMIT`): put the key's counter at it, in the current window.
    await admin`update apikey set request_count = 600, rate_prev_count = 0, rate_window_start = to_timestamp(floor(extract(epoch from now()) / 60) * 60) where id = ${service.id}`;

    const limited = await withKey(service.secret, "/api/v1/projects");
    expect(limited.status).toBe(429);
    expect(await codeOf(limited)).toBe("RATE_LIMITED");
    expect(limited.headers.get("www-authenticate")).toBeNull();
    const retryAfter = Number(limited.headers.get("retry-after"));
    expect(retryAfter).toBeGreaterThanOrEqual(1);
    expect(retryAfter).toBeLessThanOrEqual(60);

    // The export route resolves the key the same way.
    const exported = await withKey(
      service.secret,
      `/api/v1/projects/${tenant.projectId}/export`,
    );
    expect(exported.status).toBe(429);

    // A refused request is not counted, and a session is not limited at all.
    const [row] =
      await admin`select request_count from apikey where id = ${service.id}`;
    expect(row?.request_count).toBe(600);
    for (const _ of [1, 2, 3, 4]) {
      const res = await fetch(`${server.baseUrl}/api/v1/projects`, {
        headers: { cookie },
      });
      expect(res.status).toBe(200);
    }
  });

  it("slides the window: a key that was full before is allowed again, and the count rolls", async () => {
    const { cookie } = await tenantWithOwner("bearer-slide");
    await awaitWindowRoom();
    const service = await createServiceKey(cookie, {
      name: "ci",
      role: "viewer",
    });
    // Full two windows ago and idle since: nothing of it weighs now.
    await admin`update apikey set request_count = 600, rate_prev_count = 600, rate_window_start = to_timestamp((floor(extract(epoch from now()) / 60) - 2) * 60) where id = ${service.id}`;
    expect((await withKey(service.secret, "/api/v1/projects")).status).toBe(
      200,
    );
    let [row] =
      await admin`select request_count, rate_prev_count from apikey where id = ${service.id}`;
    expect([row?.request_count, row?.rate_prev_count]).toEqual([1, 0]);

    // Half full in the previous window: it weighs less than the limit, so it is allowed and rolls.
    await admin`update apikey set request_count = 300, rate_prev_count = 0, rate_window_start = to_timestamp((floor(extract(epoch from now()) / 60) - 1) * 60) where id = ${service.id}`;
    expect((await withKey(service.secret, "/api/v1/projects")).status).toBe(
      200,
    );
    [row] =
      await admin`select request_count, rate_prev_count from apikey where id = ${service.id}`;
    expect([row?.request_count, row?.rate_prev_count]).toEqual([1, 300]);
  });

  it("rejects a personal token with FORBIDDEN once its user left the organization", async () => {
    const { tenant, cookie } = await tenantWithOwner("bearer-left");
    const token = await createPersonalToken(cookie);
    expect((await withKey(token.secret, "/api/v1/projects")).status).toBe(200);

    await keepAnOwner(tenant);
    await admin`delete from member where organization_id = ${tenant.tenantId} and user_id = (select reference_id from apikey where id = ${token.id})`;

    const res = await withKey(token.secret, "/api/v1/projects");
    expect(res.status).toBe(403);
    expect(await codeOf(res)).toBe("FORBIDDEN");
  });

  it("reads the role of a personal token from the membership, not from the token", async () => {
    const { tenant, cookie } = await tenantWithOwner("bearer-live-role");
    const token = await createPersonalToken(cookie);
    const create = () =>
      withKey(token.secret, "/api/v1/projects", {
        method: "POST",
        body: { name: `p-${randomUUID()}` },
      });
    expect((await create()).status).toBe(200);

    await keepAnOwner(tenant);
    await admin`update member set role = 'viewer' where organization_id = ${tenant.tenantId} and user_id = (select reference_id from apikey where id = ${token.id})`;

    expect((await create()).status).toBe(403);
  });

  it("limits a project key to its project: the list, the project and its environments", async () => {
    const { tenant, cookie } = await tenantWithOwner("bearer-project");
    const other = await seedSecondProject(tenant);
    const key = await createServiceKey(cookie, {
      name: "p",
      role: "admin",
      projectId: tenant.projectId,
    });

    const list = await withKey(key.secret, "/api/v1/projects");
    expect(list.status).toBe(200);
    expect(((await list.json()) as { id: string }[]).map((p) => p.id)).toEqual([
      tenant.projectId,
    ]);

    const own = await withKey(
      key.secret,
      `/api/v1/environments/${tenant.environmentId}/status`,
    );
    expect(own.status).toBe(200);

    for (const path of [
      `/api/v1/environments/${other.environmentId}/status`,
      `/api/v1/projects/${other.projectId}`,
      `/api/v1/projects/${other.projectId}/environments`,
    ]) {
      const res = await withKey(key.secret, path);
      expect(res.status, path).toBe(404);
      expect(await codeOf(res)).toBe("NOT_FOUND");
    }
  });

  it("keeps keys off the internal procedures", async () => {
    const { cookie } = await tenantWithOwner("bearer-internal");
    const service = await createServiceKey(cookie, {
      name: "a",
      role: "admin",
    });
    const personal = await createPersonalToken(cookie);

    for (const { secret } of [service, personal]) {
      // `permission()` procedure: the key is valid but this is not an endpoint for keys.
      const guarded = await withKey(
        secret,
        "/api/v1/organization/service-keys",
      );
      expect(guarded.status).toBe(403);
      expect(await codeOf(guarded)).toBe("FORBIDDEN");
      // `session()` procedure: a key is no session.
      const sessionOnly = await withKey(
        secret,
        "/api/v1/account/personal-tokens",
      );
      expect(sessionOnly.status).toBe(401);
      expect(await codeOf(sessionOnly)).toBe("UNAUTHORIZED");
      // No middleware of its own: it reads the session only, so a key is no caller.
      const entitlements = await withKey(secret, "/api/v1/entitlements");
      expect(entitlements.status).toBe(401);
      expect(await codeOf(entitlements)).toBe("UNAUTHORIZED");
    }
  });

  it("refuses the end-user erasure writes to a service key and lets a personal token do them", async () => {
    const { tenant, cookie } = await tenantWithOwner("bearer-erasure");
    const service = await createServiceKey(cookie, {
      name: "a",
      role: "admin",
    });
    const personal = await createPersonalToken(cookie);
    const base = `/api/v1/projects/${tenant.projectId}/end-users`;
    const body = { userId: "end-user-1" };
    // The erasure needs data of the user to hide: one root span that names them.
    const now = BigInt(Date.now()) * 1_000_000n;
    const ingested = await postTraces(server, tenant.secret, {
      resourceSpans: [
        {
          resource: { attributes: [] },
          scopeSpans: [
            {
              scope: { name: "it" },
              spans: [
                {
                  traceId: "ab".repeat(16),
                  spanId: "cd".repeat(8),
                  name: "agent",
                  kind: 1,
                  startTimeUnixNano: (now - 1_000_000_000n).toString(),
                  endTimeUnixNano: now.toString(),
                  status: { code: 1 },
                  attributes: [
                    {
                      key: "openinference.span.kind",
                      value: { stringValue: "AGENT" },
                    },
                    { key: "user.id", value: { stringValue: body.userId } },
                  ],
                },
              ],
            },
          ],
        },
      ],
    });
    expect(ingested.status).toBe(200);

    for (const path of [`${base}/erase`, `${base}/erase/cancel`]) {
      const res = await withKey(service.secret, path, { method: "POST", body });
      expect(res.status, path).toBe(403);
      expect(await codeOf(res)).toBe("FORBIDDEN");
    }

    const erase = await withKey(personal.secret, `${base}/erase`, {
      method: "POST",
      body,
    });
    expect(erase.status).toBe(200);
    const cancel = await withKey(personal.secret, `${base}/erase/cancel`, {
      method: "POST",
      body,
    });
    expect(cancel.status).toBe(200);
  });
});

describe("CSRF and cookies", () => {
  it("exempts a write with a key and no cookie, and keeps it for a cookie", async () => {
    const { cookie } = await tenantWithOwner("bearer-csrf");
    const key = await createServiceKey(cookie, { name: "a", role: "admin" });
    const url = `${server.baseUrl}/api/v1/projects`;
    const json = { "content-type": "application/json" };
    const body = (name: string) => JSON.stringify({ name });

    const bearerOnly = await fetch(url, {
      method: "POST",
      headers: { ...json, authorization: `Bearer ${key.secret}` },
      body: body("by-key"),
    });
    expect(bearerOnly.status).toBe(200);

    const cookieOnly = await fetch(url, {
      method: "POST",
      headers: { ...json, cookie },
      body: body("by-cookie"),
    });
    expect(cookieOnly.status).toBe(403);

    const both = await fetch(url, {
      method: "POST",
      headers: { ...json, cookie, authorization: `Bearer ${key.secret}` },
      body: body("by-both"),
    });
    expect(both.status).toBe(403);
  });
});

describe("ingest keys stay apart", () => {
  it("rejects a service key and a personal token on /v1/traces and /v1/whoami", async () => {
    const { cookie } = await tenantWithOwner("bearer-ingest");
    const service = await createServiceKey(cookie, {
      name: "a",
      role: "admin",
    });
    const personal = await createPersonalToken(cookie);

    for (const { secret } of [service, personal]) {
      expect((await postTraces(server, secret, OTLP)).status).toBe(401);
      const whoami = await withKey(secret, "/v1/whoami");
      expect(whoami.status).toBe(401);
    }
  });

  it("rejects an ingest key on /api/v1", async () => {
    const tenant = await seedTenant(admin, "bearer-ingest-key");
    const res = await withKey(tenant.secret, "/api/v1/projects");
    expect(res.status).toBe(401);
    expect(await codeOf(res)).toBe("UNAUTHORIZED");
  });
});

// ---------------------------------------------------------------------------------------------
// Lifecycles and tables of the credential management API.
// ---------------------------------------------------------------------------------------------

const SERVICE_KEYS = "/api/v1/organization/service-keys";
const PERSONAL = "/api/v1/account/personal-tokens";
const DAY_MS = 86_400_000;

interface CredentialRow {
  id: string;
  config_id: string;
  reference_id: string;
  name: string | null;
  start: string | null;
  prefix: string | null;
  key: string;
  enabled: boolean;
  expires_at: Date | null;
  created_at: Date;
  updated_at: Date;
  metadata: string | null;
  request_count: number;
  last_request: Date | null;
  rate_window_start: Date | null;
  rate_prev_count: number;
}

async function credentialRow(id: string): Promise<CredentialRow | undefined> {
  const [row] = await admin<
    CredentialRow[]
  >`select * from apikey where id = ${id}`;
  return row;
}

async function mustRow(id: string): Promise<CredentialRow> {
  const row = await credentialRow(id);
  if (row === undefined) throw new Error(`apikey ${id} not found`);
  return row;
}

/** Tables whose digest differs between two snapshots. */
function changedTables(
  before: TenantSnapshot,
  after: TenantSnapshot,
): string[] {
  return [...new Set([...Object.keys(before), ...Object.keys(after)])]
    .filter((t) => before[t] !== after[t])
    .sort();
}

const errorEnvelope = z.object({
  defined: z.boolean(),
  code: z.string(),
  status: z.number(),
  message: z.string(),
  data: z.unknown().optional(),
});

/** Asserts the error envelope: status and error code. Returns the `data` of the error. */
function expectError(res: ApiResponse, status: number, code: string): unknown {
  expect(res.status).toBe(status);
  const body = errorEnvelope.parse(res.body);
  expect(body.code).toBe(code);
  expect(body.status).toBe(status);
  return body.data;
}

const issuesSchema = z.object({
  issues: z.array(z.object({ path: z.array(z.unknown()) })),
});

/** Asserts a 400 VALIDATION with an issue whose path holds `field`. */
function expectInvalid(res: ApiResponse, field: string): void {
  const data = issuesSchema.parse(expectError(res, 400, "VALIDATION"));
  expect(data.issues.some((i) => i.path.includes(field))).toBe(true);
}

function credentialOf(org: WorldOrg, name: string): Credential {
  const found = allCredentials(org).find((c) => c.name === name);
  if (found === undefined) throw new Error(`unknown credential ${name}`);
  return found.credential;
}

/** The role named by a string of a table row, or a thrown error. */
function roleOf(value: string): OrgRole {
  const role = parseOrgRole(value.replace("cookie:", ""));
  if (role === null) throw new Error(`not a role: ${value}`);
  return role;
}

function expectDaysFromNow(date: Date | null, days: number): void {
  expect(date).not.toBeNull();
  expect(
    Math.abs((date?.getTime() ?? 0) - (Date.now() + days * DAY_MS)),
  ).toBeLessThan(120_000);
}

async function snapshots(): Promise<[TenantSnapshot, TenantSnapshot]> {
  return [
    await snapshotTenant(admin, world.A.tenant.tenantId),
    await snapshotTenant(admin, world.B.tenant.tenantId),
  ];
}

describe("service key lifecycle", () => {
  it("walks create, use, rate limit, revoke and the use of a revoked key", async () => {
    const { A } = world;
    const owner = { cookie: A.cookies.owner };
    await awaitWindowRoom();
    const [beforeA, beforeB] = await snapshots();

    // 1. create (credentials.serviceKeys.create)
    const create = await api(server, owner, "POST", SERVICE_KEYS, {
      name: "  ci  ",
      role: "member",
      projectId: A.tenant.projectId,
      expiresInDays: 30,
    });
    expect(create.status).toBe(200);
    const key = zCredentialsCreatedServiceKey.parse(create.body);
    expect(key.secret.startsWith("ctxs_")).toBe(true);
    expect(key).toMatchObject({
      name: "ci",
      start: key.secret.slice(0, 9),
      role: "member",
      projectId: A.tenant.projectId,
      createdBy: A.userIds.owner,
      lastUsedAt: null,
      revokedAt: null,
    });
    const row = await mustRow(key.id);
    expect(row).toMatchObject({
      config_id: "service",
      reference_id: A.tenant.tenantId,
      name: "ci",
      prefix: "ctxs_",
      start: key.secret.slice(0, 9),
      enabled: true,
      request_count: 0,
      last_request: null,
      rate_window_start: null,
      rate_prev_count: 0,
    });
    expect(row.key).not.toBe(key.secret);
    expect(row.key).not.toContain(key.secret);
    expect(JSON.parse(row.metadata ?? "{}")).toEqual({
      role: "member",
      projectId: A.tenant.projectId,
      createdBy: A.userIds.owner,
    });
    expect(row.created_at.toISOString()).toBe(key.createdAt);
    expect(row.expires_at?.toISOString()).toBe(key.expiresAt);
    expectDaysFromNow(row.expires_at, 30);
    const [afterA, afterB] = await snapshots();
    expect(changedTables(beforeA, afterA)).toEqual(["apikey"]);
    expect(afterB).toEqual(beforeB);
    const listed = z
      .array(zCredentialsServiceKey)
      .parse((await api(server, owner, "GET", SERVICE_KEYS)).body);
    const { secret: _secret, ...summary } = key;
    expect(listed[0]).toEqual(summary);

    // 2. use: the counters of the verify and of the rate window
    const use = () =>
      api(server, { bearer: key.secret }, "GET", "/api/v1/projects");
    expect((await use()).status).toBe(200);
    const used1 = await mustRow(key.id);
    expect(used1.request_count).toBe(1);
    expect(used1.rate_prev_count).toBe(0);
    expect(used1.last_request).not.toBeNull();
    expect(
      (used1.rate_window_start?.getTime() ?? 1) % 60_000,
      "window aligned to 60 s",
    ).toBe(0);
    expect((await use()).status).toBe(200);
    const used2 = await mustRow(key.id);
    expect(used2.request_count).toBe(2);
    expect(used2.rate_window_start).toEqual(used1.rate_window_start);
    const afterUse = (
      await api(server, owner, "GET", SERVICE_KEYS).then((r) =>
        z.array(zCredentialsServiceKey).parse(r.body),
      )
    ).find((k) => k.id === key.id);
    expect(afterUse?.lastUsedAt).toBe(used2.last_request?.toISOString());
    expect(await snapshotTenant(admin, A.tenant.tenantId)).toEqual(afterA);

    // 3. rate limit: the counter is put at the fixed limit by SQL (600 real requests are not worth it here)
    await awaitWindowRoom();
    await admin`update apikey set request_count = 600, rate_prev_count = 0, rate_window_start = to_timestamp(floor(extract(epoch from now()) / 60) * 60) where id = ${key.id}`;
    const limited = await use();
    expectError(limited, 429, "RATE_LIMITED");
    expect(Number(limited.headers.get("retry-after"))).toBeGreaterThanOrEqual(
      1,
    );
    const limitedRow = await mustRow(key.id);
    expect(limitedRow.request_count).toBe(600);
    // the verify step ran before the limit: last_request moved
    expect(limitedRow.last_request?.getTime()).toBeGreaterThan(
      used2.last_request?.getTime() ?? Infinity,
    );
    await admin`update apikey set request_count = 0, rate_prev_count = 0 where id = ${key.id}`;

    // 4. revoke (credentials.serviceKeys.revoke)
    const beforeRevoke = await snapshotTenant(admin, A.tenant.tenantId);
    const rowBefore = await mustRow(key.id);
    const revoke = await api(
      server,
      { cookie: A.cookies.admin },
      "POST",
      `${SERVICE_KEYS}/${key.id}/revoke`,
      {},
    );
    expect(revoke.status).toBe(200);
    const revoked = zCredentialsServiceKey.parse(revoke.body);
    const revokedRow = await mustRow(key.id);
    expect(revokedRow.enabled).toBe(false);
    expect(revoked.revokedAt).toBe(revokedRow.updated_at.toISOString());
    expect({
      ...revokedRow,
      enabled: true,
      updated_at: rowBefore.updated_at,
    }).toEqual(rowBefore);
    expect(revoked).toMatchObject({
      id: key.id,
      name: "ci",
      role: "member",
      projectId: A.tenant.projectId,
    });
    expect(
      changedTables(
        beforeRevoke,
        await snapshotTenant(admin, A.tenant.tenantId),
      ),
    ).toEqual(["apikey"]);
    const listedRevoked = z
      .array(zCredentialsServiceKey)
      .parse((await api(server, owner, "GET", SERVICE_KEYS)).body)
      .find((k) => k.id === key.id);
    expect(listedRevoked?.revokedAt).toBe(revoked.revokedAt);

    // the first revocation time is kept on a repeat (200 with the same revokedAt)
    const repeat = await api(
      server,
      owner,
      "POST",
      `${SERVICE_KEYS}/${key.id}/revoke`,
      {},
    );
    expect(repeat.status).toBe(200);
    expect(zCredentialsServiceKey.parse(repeat.body).revokedAt).toBe(
      revoked.revokedAt,
    );
    expect((await mustRow(key.id)).updated_at).toEqual(revokedRow.updated_at);

    // 5. the revoked key: 401 and no write
    const beforeDead = await mustRow(key.id);
    const dead = await use();
    expectError(dead, 401, "UNAUTHORIZED");
    expect(dead.headers.get("www-authenticate")).toBe("Bearer");
    expect(await mustRow(key.id)).toEqual(beforeDead);
    expect((await snapshots())[1]).toEqual(beforeB);
  });

  it("removes an expired key on its next use and answers 401", async () => {
    const { A } = world;
    const owner = { cookie: A.cookies.owner };
    const minted = await api(server, owner, "POST", SERVICE_KEYS, {
      name: "short",
      role: "viewer",
      expiresInDays: 1,
    });
    expect(minted.status).toBe(200);
    const key = zCredentialsCreatedServiceKey.parse(minted.body);
    expect(
      (await api(server, { bearer: key.secret }, "GET", "/api/v1/projects"))
        .status,
    ).toBe(200);
    // time passes: the expiry is moved into the past
    await admin`update apikey set expires_at = now() - interval '1 minute' where id = ${key.id}`;
    const res = await api(
      server,
      { bearer: key.secret },
      "GET",
      "/api/v1/projects",
    );
    expectError(res, 401, "UNAUTHORIZED");
    expect(res.headers.get("www-authenticate")).toBe("Bearer");
    expect(await credentialRow(key.id)).toBeUndefined();
    const listed = z
      .array(zCredentialsServiceKey)
      .parse((await api(server, owner, "GET", SERVICE_KEYS)).body);
    expect(listed.map((k) => k.id)).not.toContain(key.id);
  });
});

describe("personal token lifecycle", () => {
  it("walks create, use, revoke by the owner only, and the use of a revoked token", async () => {
    const { A, B } = world;
    const owner = { cookie: A.cookies.owner };
    const [beforeA, beforeB] = await snapshots();

    // 1. create (credentials.personalTokens.create)
    const create = await api(server, owner, "POST", PERSONAL, {
      name: " scripts ",
      expiresInDays: 7,
    });
    expect(create.status).toBe(200);
    const token = zCredentialsCreatedPersonalToken.parse(create.body);
    expect(token.secret.startsWith("ctxp_")).toBe(true);
    expect(token).toMatchObject({
      name: "scripts",
      start: token.secret.slice(0, 9),
      organizationId: A.tenant.tenantId,
      lastUsedAt: null,
      revokedAt: null,
    });
    expect("role" in token).toBe(false);
    const row = await mustRow(token.id);
    expect(row).toMatchObject({
      config_id: "personal",
      reference_id: A.userIds.owner,
      name: "scripts",
      prefix: "ctxp_",
      start: token.secret.slice(0, 9),
      enabled: true,
      request_count: 0,
      last_request: null,
    });
    expect(row.key).not.toContain(token.secret);
    expect(JSON.parse(row.metadata ?? "{}")).toEqual({
      organizationId: A.tenant.tenantId,
    });
    expect(row.expires_at?.toISOString()).toBe(token.expiresAt);
    expectDaysFromNow(row.expires_at, 7);
    const [afterA, afterB] = await snapshots();
    expect(changedTables(beforeA, afterA)).toEqual([PERSONAL_TOKENS]);
    expect(afterB).toEqual(beforeB);
    const list = z
      .array(zCredentialsPersonalToken)
      .parse((await api(server, owner, "GET", PERSONAL)).body);
    const { secret: _secret, ...summary } = token;
    expect(list[0]).toEqual(summary);

    // 2. use
    const use = () =>
      api(server, { bearer: token.secret }, "GET", "/api/v1/projects");
    expect((await use()).status).toBe(200);
    const used = await mustRow(token.id);
    expect(used.request_count).toBe(1);
    expect(used.last_request).not.toBeNull();
    const listedUsed = z
      .array(zCredentialsPersonalToken)
      .parse((await api(server, owner, "GET", PERSONAL)).body)
      .find((t) => t.id === token.id);
    expect(listedUsed?.lastUsedAt).toBe(used.last_request?.toISOString());

    // 3. who cannot revoke it: a Bearer call (session only), another user, another organization, a service-key id
    const beforeRefused = await snapshots();
    const refused: [string, Credential, string, number, string][] = [
      [
        "its own bearer",
        { bearer: token.secret },
        token.id,
        401,
        "UNAUTHORIZED",
      ],
      ["another user", { cookie: A.cookies.admin }, token.id, 404, "NOT_FOUND"],
      [
        "another organization",
        { cookie: B.cookies.owner },
        token.id,
        404,
        "NOT_FOUND",
      ],
      ["a service-key id", owner, A.serviceKeys.admin.id, 404, "NOT_FOUND"],
      ["an unknown id", owner, "no-such-token", 404, "NOT_FOUND"],
    ];
    for (const [label, credential, id, status, code] of refused) {
      const res = await api(
        server,
        credential,
        "POST",
        `${PERSONAL}/${id}/revoke`,
        {},
      );
      expect(res.status, label).toBe(status);
      expectError(res, status, code);
    }
    expect(await snapshots()).toEqual(beforeRefused);
    expect((await mustRow(token.id)).enabled).toBe(true);

    // 4. revoke by the owner
    const rowBefore = await mustRow(token.id);
    const revoke = await api(
      server,
      owner,
      "POST",
      `${PERSONAL}/${token.id}/revoke`,
      {},
    );
    expect(revoke.status).toBe(200);
    const revoked = zCredentialsPersonalToken.parse(revoke.body);
    const revokedRow = await mustRow(token.id);
    expect(revokedRow.enabled).toBe(false);
    expect(revoked.revokedAt).toBe(revokedRow.updated_at.toISOString());
    expect({
      ...revokedRow,
      enabled: true,
      updated_at: rowBefore.updated_at,
    }).toEqual(rowBefore);
    expect(
      changedTables(afterA, await snapshotTenant(admin, A.tenant.tenantId)),
    ).toEqual([PERSONAL_TOKENS]);
    const listedRevoked = z
      .array(zCredentialsPersonalToken)
      .parse((await api(server, owner, "GET", PERSONAL)).body)
      .find((t) => t.id === token.id);
    expect(listedRevoked?.revokedAt).toBe(revoked.revokedAt);
    expect((await snapshots())[1]).toEqual(beforeB);

    // 5. the revoked token is dead and writes nothing
    const beforeDead = await mustRow(token.id);
    expectError(await use(), 401, "UNAUTHORIZED");
    expect(await mustRow(token.id)).toEqual(beforeDead);
  });

  it("removes an expired token on its next use and answers 401", async () => {
    const { A } = world;
    const owner = { cookie: A.cookies.owner };
    const minted = await api(server, owner, "POST", PERSONAL, {
      name: "short",
      expiresInDays: 1,
    });
    expect(minted.status).toBe(200);
    const token = zCredentialsCreatedPersonalToken.parse(minted.body);
    await admin`update apikey set expires_at = now() - interval '1 minute' where id = ${token.id}`;
    const res = await api(
      server,
      { bearer: token.secret },
      "GET",
      "/api/v1/projects",
    );
    expectError(res, 401, "UNAUTHORIZED");
    expect(await credentialRow(token.id)).toBeUndefined();
    const list = z
      .array(zCredentialsPersonalToken)
      .parse((await api(server, owner, "GET", PERSONAL)).body);
    expect(list.map((t) => t.id)).not.toContain(token.id);
  });

  it("lists only the tokens of the caller, never those of another user or organization", async () => {
    const { A, B } = world;
    const ids = async (cookie: string): Promise<string[]> =>
      z
        .array(zCredentialsPersonalToken)
        .parse((await api(server, { cookie }, "GET", PERSONAL)).body)
        .map((t) => t.id);
    const owner = await ids(A.cookies.owner);
    expect(owner).toContain(A.personalToken.id);
    expect(owner).not.toContain(B.personalToken.id);
    expect(await ids(A.cookies.admin)).not.toContain(A.personalToken.id);
    expect(await ids(B.cookies.owner)).toContain(B.personalToken.id);
  });
});

describe("rate limit on every route a key can reach", () => {
  const ROUTES: [string, "GET" | "POST", (o: WorldOrg) => string, unknown][] = [
    ["projects list", "GET", () => "/api/v1/projects", undefined],
    ["usage", "GET", () => "/api/v1/usage", undefined],
    [
      "project export",
      "GET",
      (o) => `/api/v1/projects/${o.tenant.projectId}/export`,
      undefined,
    ],
    [
      "ingest keys list",
      "GET",
      (o) =>
        `/api/v1/projects/${o.tenant.projectId}/environments/${o.tenant.environmentId}/api-keys`,
      undefined,
    ],
    [
      "ingest key create",
      "POST",
      (o) =>
        `/api/v1/projects/${o.tenant.projectId}/environments/${o.tenant.environmentId}/api-keys`,
      { name: "limited" },
    ],
  ];

  it.each(ROUTES)(
    "%s answers 429 RATE_LIMITED with Retry-After to a key at its limit and changes nothing",
    async (_label, method, pathOf, body) => {
      const { A } = world;
      const minted = await api(
        server,
        { cookie: A.cookies.owner },
        "POST",
        SERVICE_KEYS,
        { name: "rl", role: "admin" },
      );
      expect(minted.status).toBe(200);
      const key = zCredentialsCreatedServiceKey.parse(minted.body);
      const [beforeA, beforeB] = await snapshots();
      await awaitWindowRoom();
      await admin`update apikey set request_count = 600, rate_prev_count = 0, rate_window_start = to_timestamp(floor(extract(epoch from now()) / 60) * 60) where id = ${key.id}`;
      const res = await api(
        server,
        { bearer: key.secret },
        method,
        pathOf(A),
        body,
      );
      expectError(res, 429, "RATE_LIMITED");
      expect(Number(res.headers.get("retry-after"))).toBeGreaterThanOrEqual(1);
      expect((await mustRow(key.id)).request_count).toBe(600);
      expect(await snapshots()).toEqual([beforeA, beforeB]);
    },
  );
});

describe("roles on the credential endpoints", () => {
  /** Create of a service key: `apiKey:create` through a session; every key is refused by the audience gate. */
  const SERVICE_CREATE: [string, number, string | null][] = [
    ["cookie:owner", 200, null],
    ["cookie:admin", 200, null],
    ["cookie:member", 200, null],
    ["cookie:viewer", 403, "FORBIDDEN"],
    ["service-key:admin", 403, "FORBIDDEN"],
    ["personal-token:owner", 403, "FORBIDDEN"],
    ["ingest-key", 401, "UNAUTHORIZED"],
  ];

  it.each(SERVICE_CREATE)(
    "%s creating a service key gets %i",
    async (name, status, code) => {
      const { A } = world;
      const [beforeA, beforeB] = await snapshots();
      const res = await api(
        server,
        credentialOf(A, name),
        "POST",
        SERVICE_KEYS,
        { name: `by-${name}`, role: "viewer" },
      );
      if (code === null) {
        expect(res.status).toBe(200);
        const key = zCredentialsCreatedServiceKey.parse(res.body);
        expect(
          JSON.parse((await mustRow(key.id)).metadata ?? "{}"),
        ).toMatchObject({
          role: "viewer",
          createdBy: A.userIds[roleOf(name)],
        });
      } else {
        expectError(res, status, code);
        expect(await snapshots()).toEqual([beforeA, beforeB]);
      }
    },
  );

  /** Revoke of a service key: `apiKey:revoke` through a session. */
  const SERVICE_REVOKE: [string, number, string | null][] = [
    ["cookie:owner", 200, null],
    ["cookie:admin", 200, null],
    ["cookie:member", 200, null],
    ["cookie:viewer", 403, "FORBIDDEN"],
    ["service-key:admin", 403, "FORBIDDEN"],
    ["personal-token:owner", 403, "FORBIDDEN"],
    ["ingest-key", 401, "UNAUTHORIZED"],
  ];

  it.each(SERVICE_REVOKE)(
    "%s revoking a service key gets %i",
    async (name, status, code) => {
      const { A } = world;
      const minted = await api(
        server,
        { cookie: A.cookies.owner },
        "POST",
        SERVICE_KEYS,
        { name: "to-revoke", role: "viewer" },
      );
      expect(minted.status).toBe(200);
      const key = zCredentialsCreatedServiceKey.parse(minted.body);
      const [beforeA, beforeB] = await snapshots();
      const res = await api(
        server,
        credentialOf(A, name),
        "POST",
        `${SERVICE_KEYS}/${key.id}/revoke`,
        {},
      );
      if (code === null) {
        expect(res.status).toBe(200);
        expect((await mustRow(key.id)).enabled).toBe(false);
      } else {
        expectError(res, status, code);
        expect((await mustRow(key.id)).enabled).toBe(true);
        expect(await snapshots()).toEqual([beforeA, beforeB]);
      }
    },
  );

  /** Create of a personal token: any member of the organization through a session; a key is refused by the audience gate (403), an ingest key is no caller (401). */
  const PERSONAL_CREATE: [string, number][] = [
    ["cookie:owner", 200],
    ["cookie:admin", 200],
    ["cookie:member", 200],
    ["cookie:viewer", 200],
    ["service-key:admin", 403],
    ["personal-token:owner", 403],
    ["ingest-key", 401],
  ];

  it.each(PERSONAL_CREATE)(
    "%s creating a personal token gets %i",
    async (name, status) => {
      const { A } = world;
      const [beforeA, beforeB] = await snapshots();
      const res = await api(server, credentialOf(A, name), "POST", PERSONAL, {
        name: `by-${name}`,
        expiresInDays: 5,
      });
      if (status === 200) {
        expect(res.status).toBe(200);
        const token = zCredentialsCreatedPersonalToken.parse(res.body);
        expect((await mustRow(token.id)).reference_id).toBe(
          A.userIds[roleOf(name)],
        );
        expect(token.organizationId).toBe(A.tenant.tenantId);
      } else {
        expectError(res, status, status === 403 ? "FORBIDDEN" : "UNAUTHORIZED");
        expect(await snapshots()).toEqual([beforeA, beforeB]);
      }
    },
  );
});

describe("role ceiling of a service key", () => {
  const CEILING: [string, string, number][] = [
    ["owner", "admin", 200],
    ["owner", "member", 200],
    ["owner", "viewer", 200],
    ["admin", "admin", 200],
    ["admin", "viewer", 200],
    ["member", "member", 200],
    ["member", "viewer", 200],
    ["member", "admin", 403],
  ];

  it.each(CEILING)(
    "a %s asking for a key of role %s gets %i",
    async (creator, asked, status) => {
      const { A } = world;
      const [beforeA, beforeB] = await snapshots();
      const res = await api(
        server,
        { cookie: A.cookies[roleOf(creator)] },
        "POST",
        SERVICE_KEYS,
        { name: `${creator}-${asked}`, role: asked },
      );
      if (status === 200) {
        expect(res.status).toBe(200);
        const key = zCredentialsCreatedServiceKey.parse(res.body);
        expect(key.role).toBe(asked);
        expect(
          JSON.parse((await mustRow(key.id)).metadata ?? "{}"),
        ).toMatchObject({
          role: asked,
        });
      } else {
        expectError(res, 403, "FORBIDDEN");
        expect(await snapshots()).toEqual([beforeA, beforeB]);
      }
    },
  );

  it("never mints a key with the role owner", async () => {
    const { A } = world;
    const [beforeA, beforeB] = await snapshots();
    const res = await api(
      server,
      { cookie: A.cookies.owner },
      "POST",
      SERVICE_KEYS,
      {
        name: "o",
        role: "owner",
      },
    );
    expectInvalid(res, "role");
    expect(await snapshots()).toEqual([beforeA, beforeB]);
  });
});

describe("expiry of a service key and of a personal token", () => {
  it("defaults and caps the service key expiry at the instance maximum (90 days)", async () => {
    const { A } = world;
    const owner = { cookie: A.cookies.owner };
    const max = await api(server, owner, "POST", SERVICE_KEYS, {
      name: "max",
      role: "viewer",
      expiresInDays: 90,
    });
    expect(max.status).toBe(200);
    expectDaysFromNow(
      (await mustRow(zCredentialsCreatedServiceKey.parse(max.body).id))
        .expires_at,
      90,
    );
    const def = await api(server, owner, "POST", SERVICE_KEYS, {
      name: "default",
      role: "viewer",
    });
    expect(def.status).toBe(200);
    expectDaysFromNow(
      (await mustRow(zCredentialsCreatedServiceKey.parse(def.body).id))
        .expires_at,
      90,
    );
    const [beforeA, beforeB] = await snapshots();
    const over = await api(server, owner, "POST", SERVICE_KEYS, {
      name: "over",
      role: "viewer",
      expiresInDays: 91,
    });
    expectInvalid(over, "expiresInDays");
    expect(await snapshots()).toEqual([beforeA, beforeB]);
  });

  it("accepts a personal token of exactly 365 days", async () => {
    const { A } = world;
    const res = await api(
      server,
      { cookie: A.cookies.owner },
      "POST",
      PERSONAL,
      {
        name: "year",
        expiresInDays: 365,
      },
    );
    expect(res.status).toBe(200);
    expectDaysFromNow(
      (await mustRow(zCredentialsCreatedPersonalToken.parse(res.body).id))
        .expires_at,
      365,
    );
  });
});

describe("invalid input of the credential endpoints", () => {
  const BAD_SERVICE: [string, unknown, string][] = [
    ["name missing", { role: "viewer" }, "name"],
    ["name empty", { name: "", role: "viewer" }, "name"],
    ["name blank", { name: "   ", role: "viewer" }, "name"],
    ["name above 80", { name: "n".repeat(81), role: "viewer" }, "name"],
    ["role missing", { name: "x" }, "role"],
    ["role unknown", { name: "x", role: "root" }, "role"],
    [
      "projectId empty",
      { name: "x", role: "viewer", projectId: "" },
      "projectId",
    ],
    [
      "expiresInDays zero",
      { name: "x", role: "viewer", expiresInDays: 0 },
      "expiresInDays",
    ],
    [
      "expiresInDays negative",
      { name: "x", role: "viewer", expiresInDays: -1 },
      "expiresInDays",
    ],
    [
      "expiresInDays fractional",
      { name: "x", role: "viewer", expiresInDays: 1.5 },
      "expiresInDays",
    ],
    // A JSON body is strict, a number sent as a string is refused
    [
      'expiresInDays a string ("7")',
      { name: "x", role: "viewer", expiresInDays: "7" },
      "expiresInDays",
    ],
    [
      "expiresInDays above the bound",
      { name: "x", role: "viewer", expiresInDays: 36_501 },
      "expiresInDays",
    ],
  ];

  it.each(BAD_SERVICE)(
    "service key create: %s gets 400 VALIDATION and nothing changes",
    async (_label, body, field) => {
      const [beforeA, beforeB] = await snapshots();
      const res = await api(
        server,
        { cookie: world.A.cookies.owner },
        "POST",
        SERVICE_KEYS,
        body,
      );
      expectInvalid(res, field);
      expect(await snapshots()).toEqual([beforeA, beforeB]);
    },
  );

  const BAD_PERSONAL: [string, unknown, string][] = [
    ["name missing", { expiresInDays: 5 }, "name"],
    ["name above 80", { name: "n".repeat(81), expiresInDays: 5 }, "name"],
    ["expiresInDays missing", { name: "x" }, "expiresInDays"],
    ["expiresInDays zero", { name: "x", expiresInDays: 0 }, "expiresInDays"],
    [
      "expiresInDays above 365",
      { name: "x", expiresInDays: 366 },
      "expiresInDays",
    ],
    [
      "expiresInDays fractional",
      { name: "x", expiresInDays: 1.5 },
      "expiresInDays",
    ],
  ];

  it.each(BAD_PERSONAL)(
    "personal token create: %s gets 400 VALIDATION and nothing changes",
    async (_label, body, field) => {
      const [beforeA, beforeB] = await snapshots();
      const res = await api(
        server,
        { cookie: world.A.cookies.owner },
        "POST",
        PERSONAL,
        body,
      );
      expectInvalid(res, field);
      expect(await snapshots()).toEqual([beforeA, beforeB]);
    },
  );

  it("answers 404 NOT_FOUND to a service key limited to an unknown project and mints nothing", async () => {
    const [beforeA, beforeB] = await snapshots();
    const res = await api(
      server,
      { cookie: world.A.cookies.owner },
      "POST",
      SERVICE_KEYS,
      {
        name: "x",
        role: "viewer",
        projectId: randomUUID(),
      },
    );
    expectError(res, 404, "NOT_FOUND");
    expect(await snapshots()).toEqual([beforeA, beforeB]);
  });

  it("answers 404 NOT_FOUND to a service key limited to the project of another organization", async () => {
    const [beforeA, beforeB] = await snapshots();
    const res = await api(
      server,
      { cookie: world.A.cookies.owner },
      "POST",
      SERVICE_KEYS,
      {
        name: "x",
        role: "viewer",
        projectId: world.B.tenant.projectId,
      },
    );
    expectError(res, 404, "NOT_FOUND");
    expect(await snapshots()).toEqual([beforeA, beforeB]);
  });
});

describe("another organization's credentials", () => {
  it("lists only the service keys of the organization and revokes none of another one", async () => {
    const { A, B } = world;
    const owner = { cookie: A.cookies.owner };
    const listed = z
      .array(zCredentialsServiceKey)
      .parse((await api(server, owner, "GET", SERVICE_KEYS)).body)
      .map((k) => k.id);
    expect(listed).toContain(A.serviceKeys.admin.id);
    for (const key of Object.values(B.serviceKeys))
      expect(listed).not.toContain(key.id);

    const [beforeA, beforeB] = await snapshots();
    // a key of B, a personal token (of B and of A), and an unknown id are all "not found" on the service-key revoke
    for (const id of [
      B.serviceKeys.admin.id,
      B.personalToken.id,
      A.personalToken.id,
      "no-such-key",
    ]) {
      const res = await api(
        server,
        owner,
        "POST",
        `${SERVICE_KEYS}/${id}/revoke`,
        {},
      );
      expectError(res, 404, "NOT_FOUND");
    }
    expect(await snapshots()).toEqual([beforeA, beforeB]);
    expect((await mustRow(B.serviceKeys.admin.id)).enabled).toBe(true);
  });
});

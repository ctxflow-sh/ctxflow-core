import { randomUUID } from "node:crypto";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  getRaw,
  postTraces,
  sendJson,
  startServer,
  type RunningServer,
} from "./harness.ts";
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

import { randomUUID } from "node:crypto";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { gzipSync } from "node:zlib";
import { isContractProcedure } from "@orpc/contract";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { z } from "zod";
import { contract } from "../../shared/contract/index.ts";
import { postTraces, startServer, type RunningServer } from "./harness.ts";
import { api, seedWorld, snapshotTenant, type World } from "./world.ts";

let admin: postgres.Sql;
let server: RunningServer;
/** A second server with a small ingest body limit and a notices file. */
let limited: RunningServer;
let world: World;
let noticesDir: string;

const NOTICES = `third-party notices of the integration test ${randomUUID()}\n`;
const INGEST_LIMIT = 2000;

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  noticesDir = mkdtempSync(join(tmpdir(), "ctxflow-it-notices-"));
  writeFileSync(join(noticesDir, "notices.txt"), NOTICES);
  server = await startServer();
  limited = await startServer({
    CTXFLOW_INGEST_MAX_BODY_BYTES: String(INGEST_LIMIT),
    CTXFLOW_NOTICES_FILE: join(noticesDir, "notices.txt"),
  });
  world = await seedWorld(admin, server);
}, 300_000);

afterAll(async () => {
  server?.process.kill("SIGTERM");
  limited?.process.kill("SIGTERM");
  await admin.end();
  rmSync(noticesDir, { recursive: true, force: true });
});

/** The error envelope of every error under `/api/v1` (contract: `shared/contract/errors.ts`, rule R4). */
const envelopeSchema = z.object({
  defined: z.boolean(),
  code: z.string(),
  status: z.number(),
  message: z.string(),
  data: z.unknown().optional(),
});

function expectEnvelope(
  body: unknown,
  status: number,
): z.infer<typeof envelopeSchema> {
  const parsed = envelopeSchema.parse(body);
  expect(parsed.status).toBe(status);
  return parsed;
}

const tenantA = (): string => world.A.tenant.tenantId;

/** Raw request with explicit headers (the `api` helper always sends a valid Origin for a cookie). */
function raw(
  method: string,
  path: string,
  headers: Record<string, string>,
  body?: string | Blob,
  base: RunningServer = server,
): Promise<Response> {
  return fetch(`${base.baseUrl}${path}`, {
    method,
    headers,
    ...(body === undefined ? {} : { body }),
  });
}

describe("unknown routes and wrong methods under /api/v1 answer the error envelope (R4)", () => {
  it.each([
    [
      "Bearer service key",
      () => ({ bearer: world.A.serviceKeys.admin.secret }),
    ],
    ["session cookie", () => ({ cookie: world.A.cookies.owner })],
  ] as const)(
    "GET /api/v1/<unknown> with a %s -> 404, defined: false",
    async (_name, credential) => {
      const before = await snapshotTenant(admin, tenantA());
      const res = await api(
        server,
        credential(),
        "GET",
        `/api/v1/no-such-route-${randomUUID()}`,
      );
      expect(res.status).toBe(404);
      expect(res.headers.get("content-type")).toContain("json");
      expect(expectEnvelope(res.body, 404).defined).toBe(false);
      expect(await snapshotTenant(admin, tenantA())).toEqual(before);
    },
  );

  it.each([
    ["POST", "/api/v1/projects/x/no-such-action", "cookie"],
    ["DELETE", "/api/v1/health", "bearer"],
    ["PUT", "/api/v1/health", "bearer"],
    ["PATCH", "/api/v1/health", "bearer"],
    ["POST", "/api/v1/health", "bearer"],
  ] as const)(
    "%s %s (%s) matches no procedure -> 404, defined: false",
    async (method, path, kind) => {
      const before = await snapshotTenant(admin, tenantA());
      const credential =
        kind === "cookie"
          ? { cookie: world.A.cookies.owner }
          : { bearer: world.A.serviceKeys.admin.secret };
      const res = await api(server, credential, method, path, {});
      expect(res.status).toBe(404);
      expect(expectEnvelope(res.body, 404).defined).toBe(false);
      expect(await snapshotTenant(admin, tenantA())).toEqual(before);
    },
  );
});

describe("body size", () => {
  it("an ingest body over CTXFLOW_INGEST_MAX_BODY_BYTES -> 413, OTLP status body code 3, no event written", async () => {
    const before = await snapshotTenant(admin, tenantA());
    const res = await postTraces(limited, world.A.ingestKey, {
      resourceSpans: [],
      pad: "x".repeat(INGEST_LIMIT * 2),
    });
    expect(res.status).toBe(413);
    expect(res.headers.get("content-type")).toContain("application/json");
    expect(await res.json()).toMatchObject({ code: 3 });
    expect(await snapshotTenant(admin, tenantA())).toEqual(before);
  });

  it("an ingest gzip body that inflates over the limit -> 413 (limit applies after decompression)", async () => {
    const before = await snapshotTenant(admin, tenantA());
    const body = gzipSync(
      JSON.stringify({ resourceSpans: [], pad: "x".repeat(INGEST_LIMIT * 20) }),
    );
    expect(body.length).toBeLessThan(INGEST_LIMIT);
    const res = await raw(
      "POST",
      "/v1/traces",
      {
        "content-type": "application/json",
        "content-encoding": "gzip",
        authorization: `Bearer ${world.A.ingestKey}`,
      },
      new Blob([body]),
      limited,
    );
    expect(res.status).toBe(413);
    expect(await res.json()).toMatchObject({ code: 3 });
    expect(await snapshotTenant(admin, tenantA())).toEqual(before);
  });

  it("an ingest body within the limit is still accepted on the same server", async () => {
    const res = await postTraces(limited, world.A.ingestKey, {
      resourceSpans: [],
    });
    expect(res.status).toBe(200);
    expect(await res.json()).toEqual({ partialSuccess: {} });
  });
});

describe("bodies of the wrong shape answer 400 VALIDATION (contract: errors.VALIDATION)", () => {
  const credentials = [
    [
      "cookie",
      () => ({ cookie: world.A.cookies.owner, origin: server.baseUrl }),
    ],
    [
      "Bearer",
      () => ({ authorization: `Bearer ${world.A.serviceKeys.admin.secret}` }),
    ],
  ] as const;

  it.each(credentials)(
    "well-formed JSON of the wrong shape with %s -> 400 VALIDATION naming the field",
    async (_name, headers) => {
      const before = await snapshotTenant(admin, tenantA());
      const res = await raw(
        "POST",
        "/api/v1/projects",
        { ...headers(), "content-type": "application/json" },
        JSON.stringify({ name: 5 }),
      );
      expect(res.status).toBe(400);
      const envelope = expectEnvelope(await res.json(), 400);
      expect(envelope.code).toBe("VALIDATION");
      const data = z
        .object({
          issues: z.array(
            z.object({
              path: z.array(z.union([z.string(), z.number()])),
              message: z.string(),
            }),
          ),
        })
        .parse(envelope.data);
      expect(data.issues.some((i) => i.path[0] === "name")).toBe(true);
      expect(await snapshotTenant(admin, tenantA())).toEqual(before);
    },
  );
});

describe("CSRF on cookie mutations (README: server/middleware/csrf.ts)", () => {
  const projectId = (): string => world.A.tenant.projectId;
  const mutations: {
    name: string;
    method: string;
    path: () => string;
    body: () => string;
  }[] = [
    {
      name: "POST create",
      method: "POST",
      path: () => "/api/v1/projects",
      body: () => JSON.stringify({ name: `csrf-${randomUUID()}` }),
    },
    {
      name: "PATCH rename",
      method: "PATCH",
      path: () => `/api/v1/projects/${projectId()}`,
      body: () => JSON.stringify({ name: "csrf-renamed" }),
    },
    {
      name: "DELETE",
      method: "DELETE",
      path: () => `/api/v1/projects/${projectId()}`,
      body: () => "{}",
    },
  ];
  const refusals: { name: string; headers: () => Record<string, string> }[] = [
    { name: "no Origin", headers: () => ({ cookie: world.A.cookies.owner }) },
    {
      name: "foreign Origin",
      headers: () => ({
        cookie: world.A.cookies.owner,
        origin: "https://evil.example",
      }),
    },
    {
      name: "Origin of the same host on another port",
      headers: () => ({
        cookie: world.A.cookies.owner,
        origin: server.baseUrl.replace(/:\d+$/, ":1"),
      }),
    },
    {
      name: "Origin null",
      headers: () => ({ cookie: world.A.cookies.owner, origin: "null" }),
    },
    {
      name: "foreign Referer and no Origin",
      headers: () => ({
        cookie: world.A.cookies.owner,
        referer: "https://evil.example/page",
      }),
    },
    {
      name: "Bearer key together with a session cookie, no Origin",
      headers: () => ({
        cookie: world.A.cookies.owner,
        authorization: `Bearer ${world.A.serviceKeys.admin.secret}`,
      }),
    },
  ];

  describe.each(mutations)("$name", (mutation) => {
    it.each(refusals)("$name -> 403, nothing changed", async (refusal) => {
      const before = await snapshotTenant(admin, tenantA());
      const res = await raw(
        mutation.method,
        mutation.path(),
        { ...refusal.headers(), "content-type": "application/json" },
        mutation.body(),
      );
      expect(res.status).toBe(403);
      expectEnvelope(await res.json(), 403);
      expect(await snapshotTenant(admin, tenantA())).toEqual(before);
    });
  });

  it("a cookie mutation with a body that is not application/json -> 415, nothing changed", async () => {
    const before = await snapshotTenant(admin, tenantA());
    const res = await raw(
      "POST",
      "/api/v1/projects",
      {
        cookie: world.A.cookies.owner,
        origin: server.baseUrl,
        "content-type": "text/plain",
      },
      JSON.stringify({ name: `csrf-${randomUUID()}` }),
    );
    expect(res.status).toBe(415);
    expectEnvelope(await res.json(), 415);
    expect(await snapshotTenant(admin, tenantA())).toEqual(before);
  });

  it("a cookie mutation with the Origin of BETTER_AUTH_URL succeeds: response, row and read back", async () => {
    const name = `csrf-ok-${randomUUID()}`;
    const res = await api(
      server,
      { cookie: world.A.cookies.owner },
      "POST",
      "/api/v1/projects",
      { name },
    );
    expect(res.status).toBe(200);
    const created = z
      .object({ id: z.string(), tenantId: z.string(), name: z.string() })
      .parse(res.body);
    expect(created).toMatchObject({ tenantId: tenantA(), name });
    const rows =
      await admin`select name, tenant_id from project where id = ${created.id}`;
    expect(rows).toEqual([{ name, tenant_id: tenantA() }]);
    const back = await api(
      server,
      { cookie: world.A.cookies.owner },
      "GET",
      `/api/v1/projects/${created.id}`,
    );
    expect(back.status).toBe(200);
    expect(back.body).toMatchObject({ id: created.id, name });
  });

  it("a Bearer mutation needs no Origin (api() sends none): response, row and read back", async () => {
    const name = `bearer-ok-${randomUUID()}`;
    const res = await api(
      server,
      { bearer: world.A.serviceKeys.admin.secret },
      "POST",
      "/api/v1/projects",
      { name },
    );
    expect(res.status).toBe(200);
    const created = z
      .object({ id: z.string(), tenantId: z.string(), name: z.string() })
      .parse(res.body);
    expect(created).toMatchObject({ tenantId: tenantA(), name });
    const rows =
      await admin`select name, tenant_id from project where id = ${created.id}`;
    expect(rows).toEqual([{ name, tenant_id: tenantA() }]);
    const back = await api(
      server,
      { bearer: world.A.serviceKeys.admin.secret },
      "GET",
      `/api/v1/projects/${created.id}`,
    );
    expect(back.status).toBe(200);
    expect(back.body).toMatchObject({ id: created.id, name });
  });

  it("a Bearer mutation with a foreign Origin and no cookie is not refused for it (the Origin check is skipped)", async () => {
    const name = `bearer-foreign-${randomUUID()}`;
    const res = await raw(
      "POST",
      "/api/v1/projects",
      {
        authorization: `Bearer ${world.A.serviceKeys.admin.secret}`,
        origin: "https://evil.example",
        "content-type": "application/json",
      },
      JSON.stringify({ name }),
    );
    expect(res.status).toBe(200);
    expect(
      await admin`select 1 from project where name = ${name} and tenant_id = ${tenantA()}`,
    ).toHaveLength(1);
  });
});

describe("GET /api/v1/openapi.json (README: public spec)", () => {
  /** Every procedure of the contract that is `done` and `public`, as `METHOD path` and operationId. */
  function publicProcedures(
    node: unknown,
    found: { key: string; operationId: string }[] = [],
  ) {
    if (isContractProcedure(node)) {
      const def = node["~orpc"];
      if (def.meta.status === "done" && def.meta.audience === "public") {
        found.push({
          key: `${String(def.route.method)} ${String(def.route.path)}`,
          operationId: String(def.route.operationId),
        });
      }
    } else if (typeof node === "object" && node !== null) {
      for (const child of Object.values(node)) publicProcedures(child, found);
    }
    return found;
  }

  it("serves JSON, without credentials, that lists every public procedure of the contract and no other", async () => {
    const res = await fetch(`${server.baseUrl}/api/v1/openapi.json`);
    expect(res.status).toBe(200);
    expect(res.headers.get("content-type")).toContain("json");
    const doc = z
      .object({
        openapi: z.string(),
        paths: z.record(z.string(), z.record(z.string(), z.unknown())),
      })
      .parse(await res.json());
    const documented = new Map<string, string>();
    for (const [path, item] of Object.entries(doc.paths)) {
      for (const [method, op] of Object.entries(item)) {
        const parsed = z.object({ operationId: z.string() }).safeParse(op);
        if (!parsed.success) continue;
        documented.set(
          `${method.toUpperCase()} ${path.replace(/^\/api\/v1/, "")}`,
          parsed.data.operationId,
        );
      }
    }
    const expected = new Map(
      publicProcedures(contract).map((p) => [p.key, p.operationId]),
    );
    expect(expected.size).toBeGreaterThan(0);
    expect(Object.fromEntries(documented)).toEqual(
      Object.fromEntries(expected),
    );
  });
});

describe("GET /third-party-notices.txt (README: CTXFLOW_NOTICES_FILE)", () => {
  it("serves the file named by CTXFLOW_NOTICES_FILE as text, without credentials", async () => {
    const res = await fetch(`${limited.baseUrl}/third-party-notices.txt`);
    expect(res.status).toBe(200);
    expect(res.headers.get("content-type")).toContain("text/plain");
    expect(await res.text()).toBe(NOTICES);
  });
});

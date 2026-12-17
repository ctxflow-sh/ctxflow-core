import { randomUUID } from "node:crypto";
import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { z } from "zod";
import type { OrgRole } from "../../shared/access";
import { ingestHealthSchema } from "../../shared/instance-health";
import {
  authProvidersSchema,
  legalLinksSchema,
  rebuildStatusSchema,
} from "../../shared/instance";
import { usageSchema } from "../../shared/limits";
import { spawn } from "node:child_process";
import {
  createEmptyInstance,
  type EmptyInstance,
} from "../support/empty-instance.ts";
import { builtServerEnv, startBuiltServer } from "../support/server.ts";
import { postTraces, startServer, type RunningServer } from "./harness.ts";
import { AUTH_SECRET, seedSession, seedTenant, type Tenant } from "./seed.ts";
import {
  api,
  apiCredentials,
  seedWorld,
  snapshotTenant,
  type World,
} from "./world.ts";

/**
 * Instance reads (catalogue `oauth-license-instance.md`, section "License, entitlements and
 * instance"): health, ingest health, legal links, sign-in methods, rebuild status, usage,
 * entitlements, the OpenAPI document and the third-party notices.
 */

let admin: postgres.Sql;
/** Default server: no instance admin, no legal links, ingest health off. */
let server: RunningServer;
/** The owner of org A is the instance admin of this server. */
let adminServer: RunningServer;
let legalServer: RunningServer;
/** An instance with no event in its ledger and its own admin (a copy of the test database). */
let empty: EmptyInstance;
let emptyAdmin: postgres.Sql;
let emptyServer: RunningServer;
let emptyTenant: Tenant;
let staleServer: RunningServer;
let noticesServer: RunningServer;
let emptyCookie = "";
let world: World;
const NOTICES_TEXT = "Third-party notices of the instance test\nline two\n";

const servers: RunningServer[] = [];
async function start(env: Record<string, string> = {}): Promise<RunningServer> {
  const s = await startServer(env);
  servers.push(s);
  return s;
}

const EMPTY_ADMIN_EMAIL = `instance-admin-${randomUUID()}@example.test`;

beforeAll(async () => {
  // The copy of the database is made before any server connects to the template.
  empty = await createEmptyInstance({
    adminUrl: inject("adminUrl"),
    appUrl: inject("appUrl"),
  });
  emptyAdmin = postgres(empty.adminUrl);
  // A fresh instance has no ledger event: the copy keeps none of the template's tenants.
  await emptyAdmin`truncate organization cascade`;
  admin = postgres(inject("adminUrl"));
  server = await start();
  world = await seedWorld(admin, server);
  const [owner] = await admin<
    { email: string }[]
  >`select email from "user" where id = ${world.A.userIds.owner}`;
  adminServer = await start({
    CTXFLOW_INSTANCE_ADMINS: owner?.email ?? "",
  });
  legalServer = await start({
    CTXFLOW_LEGAL_TERMS_URL: "https://example.test/terms",
    CTXFLOW_LEGAL_PRIVACY_URL: "https://example.test/privacy",
    CTXFLOW_LEGAL_TERMS_VERSION: "2026-01",
  });
  emptyTenant = await seedTenant(emptyAdmin, "instance-empty");
  emptyCookie = await seedSession(
    emptyAdmin,
    emptyTenant,
    undefined,
    "owner",
    EMPTY_ADMIN_EMAIL,
  );
  const onEmpty = async (
    env: Record<string, string>,
  ): Promise<RunningServer> => {
    const s = await startBuiltServer(empty.appUrl, AUTH_SECRET, {
      CTXFLOW_INSTANCE_ADMINS: EMPTY_ADMIN_EMAIL,
      ...env,
    });
    servers.push(s);
    return s;
  };
  emptyServer = await onEmpty({ CTXFLOW_INGEST_STALE_HOURS: "24" });
  // A threshold of 3.6 microseconds: any event is older than that.
  staleServer = await onEmpty({ CTXFLOW_INGEST_STALE_HOURS: "0.000000001" });
  const dir = mkdtempSync(join(tmpdir(), "ctxflow-notices-"));
  const file = join(dir, "notices.txt");
  writeFileSync(file, NOTICES_TEXT);
  noticesServer = await start({ CTXFLOW_NOTICES_FILE: file });
});

afterAll(async () => {
  for (const s of servers) s.process.kill("SIGTERM");
  await admin?.end();
  await emptyAdmin?.end();
  await empty?.drop();
});

const errorSchema = z.object({
  defined: z.boolean(),
  code: z.string(),
  status: z.number(),
  message: z.string(),
});

/** One OTLP span with a fresh span id. */
function oneSpan(n: number) {
  return {
    resourceSpans: [
      {
        resource: { attributes: [] },
        scopeSpans: [
          {
            scope: { name: "it" },
            spans: [
              {
                traceId: "0af7651916cd43dd8448eb211c80319c",
                spanId: n.toString(16).padStart(16, "0"),
                name: "ingest",
                kind: 1,
                startTimeUnixNano: "1700000000000000000",
                endTimeUnixNano: "1700000001000000000",
                attributes: [
                  { key: "ctxflow.source_id", value: { stringValue: "doc-1" } },
                ],
              },
            ],
          },
        ],
      },
    ],
  };
}

describe("health (contract getHealth, public)", () => {
  it("answers 200 {status ok, db ok, semconv} with no credential and writes nothing", async () => {
    const before = await snapshotTenant(admin, world.A.tenant.tenantId);
    const res = await fetch(`${server.baseUrl}/api/v1/health`);
    expect(res.status).toBe(200);
    const body = z
      .object({
        status: z.literal("ok"),
        db: z.literal("ok"),
        semconv: z.string().min(1),
      })
      .parse(await res.json());
    expect(body.semconv).not.toBe("");
    expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
      before,
    );
  });
});

describe("ingest health (contract getIngestHealth)", () => {
  it("is 200 off while CTXFLOW_INGEST_STALE_HOURS is unset", async () => {
    const res = await fetch(`${server.baseUrl}/api/v1/health/ingest`);
    expect(res.status).toBe(200);
    expect(ingestHealthSchema.parse(await res.json())).toEqual({
      status: "off",
      stale: false,
      ageSeconds: null,
      staleAfterHours: null,
    });
  });

  it("lifecycle on an instance with an empty ledger: empty, then fresh after an ingest, then stale past the threshold; rebuild stays at zero", async () => {
    const rebuild = async () =>
      api(emptyServer, { cookie: emptyCookie }, "GET", "/api/v1/rebuild");
    const [events] = await emptyAdmin<
      { n: number }[]
    >`select count(*)::int as n from evidence_event`;
    expect(events?.n).toBe(0);

    const none = await fetch(`${emptyServer.baseUrl}/api/v1/health/ingest`);
    expect(none.status).toBe(200);
    expect(ingestHealthSchema.parse(await none.json())).toEqual({
      status: "empty",
      stale: false,
      ageSeconds: null,
      staleAfterHours: 24,
    });
    expect(rebuildStatusSchema.parse((await rebuild()).body)).toEqual({
      pending: 0,
      capped: false,
    });

    const ingest = await postTraces(
      emptyServer,
      emptyTenant.secret,
      oneSpan(0x1001),
    );
    expect(ingest.status).toBe(200);
    const fresh = await fetch(`${emptyServer.baseUrl}/api/v1/health/ingest`);
    expect(fresh.status).toBe(200);
    const body = ingestHealthSchema.parse(await fresh.json());
    expect(body).toMatchObject({
      status: "fresh",
      stale: false,
      staleAfterHours: 24,
    });
    expect(body.ageSeconds ?? 99999).toBeLessThan(600);
    expect(rebuildStatusSchema.parse((await rebuild()).body)).toEqual({
      pending: 0,
      capped: false,
    });

    const stale = await fetch(`${staleServer.baseUrl}/api/v1/health/ingest`);
    expect(stale.status).toBe(503);
    const refusal = z
      .object({ code: z.string(), data: ingestHealthSchema })
      .parse(await stale.json());
    expect(refusal.code).toBe("INGEST_STALE");
    expect(refusal.data).toMatchObject({
      status: "stale",
      stale: true,
      staleAfterHours: 1e-9,
    });
    expect(refusal.data.ageSeconds).not.toBeNull();
  });

  it("does not boot with an invalid CTXFLOW_INGEST_STALE_HOURS", async () => {
    const child = spawn("node", [".output/server/index.mjs"], {
      stdio: ["ignore", "ignore", "pipe"],
      env: builtServerEnv(inject("appUrl"), AUTH_SECRET, 0, {
        CTXFLOW_INGEST_STALE_HOURS: "not-a-number",
      }),
    });
    let stderr = "";
    child.stderr.on("data", (chunk: Buffer) => (stderr += chunk.toString()));
    try {
      // The kill timer is shorter than the test timeout, so a hung boot fails here.
      const code = await new Promise<number | null>((resolve, reject) => {
        const timer = setTimeout(() => resolve(null), 20_000);
        child.once("error", (error) => {
          clearTimeout(timer);
          reject(error);
        });
        child.once("close", (exitCode) => {
          clearTimeout(timer);
          resolve(exitCode);
        });
      });
      expect(code).not.toBeNull();
      expect(code).not.toBe(0);
      expect(stderr).toContain("CTXFLOW_INGEST_STALE_HOURS must be");
    } finally {
      child.kill("SIGKILL");
    }
  });
});

describe("legal links (contract getLegalLinks)", () => {
  it("is null while no terms URL is configured", async () => {
    const res = await fetch(`${server.baseUrl}/api/v1/legal`);
    expect(res.status).toBe(200);
    expect(await res.json()).toBeNull();
  });

  it("returns the configured terms, privacy and version", async () => {
    const res = await fetch(`${legalServer.baseUrl}/api/v1/legal`);
    expect(res.status).toBe(200);
    expect(legalLinksSchema.parse(await res.json())).toEqual({
      termsUrl: "https://example.test/terms",
      privacyUrl: "https://example.test/privacy",
      termsVersion: "2026-01",
    });
  });
});

describe("sign-in methods (contract getAuthProviders)", () => {
  it("reports magic link and mail on, password and OAuth off, and who may set up", async () => {
    const plain = await fetch(`${server.baseUrl}/api/v1/auth-providers`);
    expect(plain.status).toBe(200);
    expect(authProvidersSchema.parse(await plain.json())).toEqual({
      password: false,
      setupOpen: false,
      setupAdminConfigured: false,
      magicLink: true,
      mail: true,
      google: false,
      github: false,
    });
    const configured = await fetch(
      `${adminServer.baseUrl}/api/v1/auth-providers`,
    );
    expect(authProvidersSchema.parse(await configured.json())).toMatchObject({
      setupAdminConfigured: true,
    });
  });
});

describe("rebuild status (contract getRebuildStatus, instance admin only)", () => {
  const refused: { name: string; target: "plain" | "admin"; role: OrgRole }[] =
    [
      { name: "owner when no admin is listed", target: "plain", role: "owner" },
      ...(["admin", "member", "viewer"] as const).map((role) => ({
        name: `${role} of the org, not listed as instance admin`,
        target: "admin" as const,
        role,
      })),
    ];
  it.each(refused)("$name: 403 FORBIDDEN, nothing changed", async (row) => {
    const org = world.A;
    const before = await snapshotTenant(admin, org.tenant.tenantId);
    const beforeB = await snapshotTenant(admin, world.B.tenant.tenantId);
    const res = await api(
      row.target === "plain" ? server : adminServer,
      { cookie: org.cookies[row.role] },
      "GET",
      "/api/v1/rebuild",
    );
    expect(res.status).toBe(403);
    expect(errorSchema.parse(res.body)).toMatchObject({ code: "FORBIDDEN" });
    expect(await snapshotTenant(admin, org.tenant.tenantId)).toEqual(before);
    expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
      beforeB,
    );
  });

  it("answers 401 UNAUTHORIZED with no session", async () => {
    const res = await fetch(`${adminServer.baseUrl}/api/v1/rebuild`);
    expect(res.status).toBe(401);
    expect(errorSchema.parse(await res.json())).toMatchObject({
      code: "UNAUTHORIZED",
    });
  });
});

describe("usage (contract getUsage)", () => {
  const utcMonth = (): string => new Date().toISOString().slice(0, 7);

  it("lifecycle: an accepted span raises this month's count of that org only, as the counter row says", async () => {
    const { A, B } = world;
    const read = async (org: typeof A) => {
      const res = await api(
        server,
        { cookie: org.cookies.viewer },
        "GET",
        "/api/v1/usage",
      );
      expect(res.status).toBe(200);
      return usageSchema.parse(res.body);
    };
    const beforeA = await read(A);
    const beforeB = await read(B);
    expect(beforeA.month).toBe(utcMonth());
    expect(beforeA.quota).toBeNull();
    expect(beforeA.hardCap).toBeNull();
    expect(beforeA.exports).toMatchObject({ used: 0, limit: null });
    expect(Date.parse(beforeA.resetsAt)).toBeGreaterThan(Date.now());
    expect(Date.parse(beforeA.exports.resetsAt)).toBeGreaterThan(Date.now());
    expect(Date.parse(beforeA.exports.resetsAt)).toBeLessThanOrEqual(
      Date.parse(beforeA.resetsAt),
    );

    const ingest = await postTraces(server, A.ingestKey, oneSpan(0x2001));
    expect(ingest.status).toBe(200);

    const afterA = await read(A);
    expect(afterA.spans).toBe(beforeA.spans + 1);
    expect(await read(B)).toEqual(beforeB);
    const [row] = await admin<{ n: string | null }[]>`
      select sum(spans)::text as n from usage_counter
      where tenant_id = ${A.tenant.tenantId} and month = ${`${utcMonth()}-01`}`;
    expect(Number(row?.n)).toBe(afterA.spans);
  });

  it("reads 200 for every management credential of the org (viewer cookie to personal token)", async () => {
    for (const { name, credential } of apiCredentials(world.A)) {
      const res = await api(server, credential, "GET", "/api/v1/usage");
      expect(res.status, name).toBe(200);
      usageSchema.parse(res.body);
    }
  });

  it("answers 401 for the ingest key and for no credential", async () => {
    const ingest = await api(
      server,
      { bearer: world.A.ingestKey },
      "GET",
      "/api/v1/usage",
    );
    expect(ingest.status).toBe(401);
    const none = await fetch(`${server.baseUrl}/api/v1/usage`);
    expect(none.status).toBe(401);
    expect(errorSchema.parse(await none.json())).toMatchObject({
      code: "UNAUTHORIZED",
    });
  });
});

describe("OpenAPI document and third-party notices", () => {
  it("serves the public OpenAPI document with the public procedures only", async () => {
    const res = await fetch(`${server.baseUrl}/api/v1/openapi.json`);
    expect(res.status).toBe(200);
    expect(res.headers.get("content-type")).toContain("json");
    const doc = z
      .object({
        openapi: z.string().regex(/^3\./),
        paths: z.record(z.string(), z.unknown()),
      })
      .parse(await res.json());
    const paths = Object.keys(doc.paths);
    const has = (suffix: string): boolean =>
      paths.some((p) => p.endsWith(suffix));
    // `usage` and `health` are `audience: public`; license, legal and rebuild are internal.
    expect(has("/usage")).toBe(true);
    expect(has("/health")).toBe(true);
    for (const internal of [
      "/license",
      "/legal",
      "/rebuild",
      "/entitlements",
    ]) {
      expect(has(internal), internal).toBe(false);
    }
  });

  it("serves the notices file named by CTXFLOW_NOTICES_FILE as text", async () => {
    const res = await fetch(`${noticesServer.baseUrl}/third-party-notices.txt`);
    expect(res.status).toBe(200);
    expect(res.headers.get("content-type")).toContain("text/plain");
    expect(await res.text()).toBe(NOTICES_TEXT);
  });
});

import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { z } from "zod";
import { ingestHealthSchema } from "../../shared/instance-health";
import { legalLinksSchema } from "../../shared/instance";
import { pendingErasureListSchema } from "../../shared/end-user-erasure";
import { environmentSettingsSchema } from "../../shared/tenancy";
import { startServer, type RunningServer } from "./harness.ts";
import {
  alignReceived,
  chunkScenario,
  envelopeOf,
  ingestSpans,
  readOk,
} from "./reads-fixtures.ts";
import {
  api,
  apiCredentials,
  seedWorld,
  snapshotTenant,
  type World,
} from "./world.ts";

let admin: postgres.Sql;
let server: RunningServer;
/** The same build with the ingest check on and the sign-in terms configured. */
let configured: RunningServer;
let world: World;

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
  configured = await startServer({
    CTXFLOW_INGEST_STALE_HOURS: "1",
    CTXFLOW_LEGAL_TERMS_URL: "https://example.test/terms",
    CTXFLOW_LEGAL_PRIVACY_URL: "https://example.test/privacy",
    CTXFLOW_LEGAL_TERMS_VERSION: "2026-01",
  });
  world = await seedWorld(admin, server);
  await ingestSpans(server, world.A.ingestKey, chunkScenario());
  await alignReceived(admin, world.A.tenant.environmentId);
}, 300_000);

afterAll(async () => {
  server?.process.kill("SIGTERM");
  configured?.process.kill("SIGTERM");
  await admin.end();
});

describe("health.get (GET /api/v1/health)", () => {
  it("answers 200 ok without a credential, and the same for every credential", async () => {
    const anon = await fetch(`${server.baseUrl}/api/v1/health`);
    expect(anon.status).toBe(200);
    const body = z
      .object({
        status: z.literal("ok"),
        db: z.literal("ok"),
        semconv: z.string(),
      })
      .parse(await anon.json());
    expect(body.semconv).not.toBe("");
    const signed = await api(
      server,
      { cookie: world.A.cookies.viewer },
      "GET",
      "/api/v1/health",
    );
    expect(signed.body).toEqual(body);
  });
});

describe("health.ingest (GET /api/v1/health/ingest)", () => {
  it("answers 200 off while CTXFLOW_INGEST_STALE_HOURS is unset (README: Ingest health)", async () => {
    const res = await fetch(`${server.baseUrl}/api/v1/health/ingest`);
    expect(res.status).toBe(200);
    const body = ingestHealthSchema.parse(await res.json());
    expect(body).toMatchObject({
      status: "off",
      stale: false,
      staleAfterHours: null,
    });
  });

  it("answers 200 fresh with the threshold and a small age once an event was ingested", async () => {
    await ingestSpans(
      configured,
      world.A.ingestKey,
      chunkScenario().slice(0, 1),
    );
    const res = await fetch(`${configured.baseUrl}/api/v1/health/ingest`);
    expect(res.status).toBe(200);
    const body = ingestHealthSchema.parse(await res.json());
    expect(body).toMatchObject({
      status: "fresh",
      stale: false,
      staleAfterHours: 1,
    });
    expect(body.ageSeconds).not.toBeNull();
    expect(body.ageSeconds ?? 99_999).toBeLessThan(3600);
  });

  it("holds no tenant data: only the four fields", async () => {
    const res = await fetch(`${configured.baseUrl}/api/v1/health/ingest`);
    expect(Object.keys((await res.json()) as object).sort()).toEqual([
      "ageSeconds",
      "stale",
      "staleAfterHours",
      "status",
    ]);
  });
});

describe("legal.get (GET /api/v1/legal)", () => {
  it("is null when no terms acceptance is required", async () => {
    const res = await fetch(`${server.baseUrl}/api/v1/legal`);
    expect(res.status).toBe(200);
    expect(await res.json()).toBeNull();
  });

  it("returns the terms and privacy links and the terms version when they are configured", async () => {
    const res = await fetch(`${configured.baseUrl}/api/v1/legal`);
    expect(res.status).toBe(200);
    expect(legalLinksSchema.parse(await res.json())).toEqual({
      termsUrl: "https://example.test/terms",
      privacyUrl: "https://example.test/privacy",
      termsVersion: "2026-01",
    });
  });
});

describe("settings.get (GET .../projects/{projectId}/environments/{environmentId}/settings)", () => {
  const pathOf = (projectId: string, environmentId: string) =>
    `/api/v1/projects/${projectId}/environments/${environmentId}/settings`;

  it("reads the retention of the ledger: forever (null) by default, then what the owner set", async () => {
    const own = pathOf(world.A.tenant.projectId, world.A.tenant.environmentId);
    for (const { name, credential } of apiCredentials(world.A)) {
      const res = await api(server, credential, "GET", own);
      expect([name, res.status]).toEqual([name, 200]);
      expect(environmentSettingsSchema.parse(res.body)).toEqual({
        ledgerRetentionDays: null,
      });
    }
    // the owner changes the retention (a mutation: response, rows, read back, other tenant)
    const beforeA = await snapshotTenant(admin, world.A.tenant.tenantId);
    const beforeB = await snapshotTenant(admin, world.B.tenant.tenantId);
    const set = await api(
      server,
      { cookie: world.A.cookies.owner },
      "PATCH",
      own,
      { ledgerRetentionDays: 30 },
    );
    expect(set.status).toBe(200);
    expect(environmentSettingsSchema.parse(set.body)).toEqual({
      ledgerRetentionDays: 30,
    });
    const [row] = await admin<
      { days: number | null }[]
    >`select ledger_retention_days as days from environment where id = ${world.A.tenant.environmentId}`;
    expect(row?.days).toBe(30);
    expect(
      await readOk(
        server,
        { cookie: world.A.cookies.viewer },
        own,
        environmentSettingsSchema,
      ),
    ).toEqual({ ledgerRetentionDays: 30 });
    const afterA = await snapshotTenant(admin, world.A.tenant.tenantId);
    const changedTables = Object.keys({ ...beforeA, ...afterA }).filter(
      (t) => beforeA[t] !== afterA[t],
    );
    expect(changedTables).toEqual(["environment"]);
    expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
      beforeB,
    );
  });

  it("answers 404 for an environment of another organization under our project", async () => {
    const res = await api(
      server,
      { cookie: world.A.cookies.owner },
      "GET",
      pathOf(world.A.tenant.projectId, world.B.tenant.environmentId),
    );
    expect(res.status).toBe(404);
    expect(envelopeOf(res.body).code).toBe("NOT_FOUND");
  });
});

describe("endUsers.erasures (GET .../projects/{projectId}/end-users/erasures)", () => {
  const url = (projectId: string) =>
    `/api/v1/projects/${projectId}/end-users/erasures`;
  const own = () => url(world.A.tenant.projectId);
  const owner = () => ({ cookie: world.A.cookies.owner });

  it("is empty when nothing is pending", async () => {
    expect(
      await readOk(server, owner(), own(), pendingErasureListSchema),
    ).toEqual({ erasures: [] });
  });

  it("lists the pending erasures with who asked and when they are erased for good, and drops a cancelled one", async () => {
    const projectBase = `/api/v1/projects/${world.A.tenant.projectId}/end-users`;
    for (const userId of ["alice", "bob"]) {
      const res = await api(server, owner(), "POST", `${projectBase}/erase`, {
        userId,
      });
      expect([userId, res.status]).toEqual([userId, 200]);
    }
    const before = await snapshotTenant(admin, world.A.tenant.tenantId);
    const list = await readOk(
      server,
      { cookie: world.A.cookies.admin },
      own(),
      pendingErasureListSchema,
    );
    expect(list.erasures.map((e) => e.userId).sort()).toEqual(["alice", "bob"]);
    for (const e of list.erasures) {
      expect(e.requestedBy).toBe("it");
      expect(Date.parse(e.eraseAt)).toBeGreaterThan(Date.parse(e.requestedAt));
    }
    // contract: oldest first
    const asked = list.erasures.map((e) => Date.parse(e.requestedAt));
    expect(asked).toEqual([...asked].sort((a, b) => a - b));
    expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
      before,
    );

    const cancel = await api(
      server,
      owner(),
      "POST",
      `${projectBase}/erase/cancel`,
      { userId: "alice" },
    );
    expect(cancel.status).toBe(200);
    const after = await readOk(
      server,
      owner(),
      own(),
      pendingErasureListSchema,
    );
    expect(after.erasures.map((e) => e.userId)).toEqual(["bob"]);
  });
});

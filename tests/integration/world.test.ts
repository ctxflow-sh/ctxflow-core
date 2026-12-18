import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { postTraces, startServer, type RunningServer } from "./harness.ts";
import {
  PERSONAL_TOKENS,
  allCredentials,
  api,
  apiCredentials,
  seedWorld,
  snapshotTenant,
  type TenantSnapshot,
  type World,
} from "./world.ts";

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

function idsOf(body: unknown): string[] {
  if (!Array.isArray(body)) throw new Error("not a list");
  return body.map((item: unknown) => {
    if (typeof item === "object" && item !== null && "id" in item) {
      if (typeof item.id === "string") return item.id;
    }
    throw new Error("item without id");
  });
}

/** Tables whose digest differs between two snapshots (union of their keys). */
function changed(before: TenantSnapshot, after: TenantSnapshot): string[] {
  return [...new Set([...Object.keys(before), ...Object.keys(after)])]
    .filter((t) => before[t] !== after[t])
    .sort();
}

describe("seedWorld", () => {
  it("seeds two organizations with the identities and credentials of every role", async () => {
    for (const org of [world.A, world.B]) {
      const members = await admin<
        { user_id: string; role: string }[]
      >`select user_id, role from member where organization_id = ${org.tenant.tenantId}`;
      const roleOf = new Map(members.map((m) => [m.user_id, m.role]));
      expect(roleOf.size).toBe(4);
      for (const role of ["owner", "admin", "member", "viewer"] as const) {
        expect(roleOf.get(org.userIds[role]), role).toBe(role);
      }
      const keyRows = await admin<
        { id: string; metadata: string }[]
      >`select id, metadata from apikey where id = any(${Object.values(org.serviceKeys).map((k) => k.id)})`;
      for (const role of ["viewer", "member", "admin"] as const) {
        const row = keyRows.find((k) => k.id === org.serviceKeys[role].id);
        expect(JSON.parse(row?.metadata ?? "{}"), role).toMatchObject({
          role,
        });
      }
      const personal =
        await admin`select id from apikey where id = ${org.personalToken.id} and config_id = 'personal'`;
      expect(personal).toHaveLength(1);
      const envs =
        await admin`select id from environment where id = ${org.tenant.environmentId} and project_id = ${org.tenant.projectId}`;
      expect(envs).toHaveLength(1);
      const ingest = await postTraces(server, org.ingestKey, {
        resourceSpans: [],
      });
      expect(ingest.status).toBe(200);
    }
    expect(world.A.tenant.tenantId).not.toBe(world.B.tenant.tenantId);
  });

  it("lets every credential of A list A's projects and gets 404 on B's project", async () => {
    const credentials = apiCredentials(world.A);
    expect(credentials).toHaveLength(8);
    expect(allCredentials(world.A)).toHaveLength(9);
    for (const { name, credential } of credentials) {
      const list = await api(server, credential, "GET", "/api/v1/projects");
      expect(list.status, name).toBe(200);
      expect(idsOf(list.body), name).toEqual([world.A.tenant.projectId]);

      const own = await api(
        server,
        credential,
        "GET",
        `/api/v1/projects/${world.A.tenant.projectId}`,
      );
      expect(own.status, name).toBe(200);

      const other = await api(
        server,
        credential,
        "GET",
        `/api/v1/projects/${world.B.tenant.projectId}`,
      );
      expect(other.status, name).toBe(404);
    }
  });
});

describe("snapshotTenant", () => {
  const ALL_TABLES = [
    "account",
    "api_key",
    "apikey",
    PERSONAL_TOKENS,
    "environment",
    "member",
    "organization",
    "project",
    "session",
    "user",
  ];

  it("covers the rows of the organization and of its users", async () => {
    const snapshot = await snapshotTenant(admin, world.A.tenant.tenantId);
    expect(Object.keys(snapshot)).toEqual(
      expect.arrayContaining(ALL_TABLES.filter((t) => t !== "account")),
    );
  });

  it("is equal across reads and differs, in the project table only, after a rename", async () => {
    const { A, B } = world;
    const before = await snapshotTenant(admin, A.tenant.tenantId);
    const beforeB = await snapshotTenant(admin, B.tenant.tenantId);

    // Reads by cookie and by Bearer key leave the snapshot as it was.
    const path = `/api/v1/projects/${A.tenant.projectId}`;
    for (const credential of [
      { cookie: A.cookies.viewer },
      { bearer: A.serviceKeys.viewer.secret },
    ]) {
      expect((await api(server, credential, "GET", path)).status).toBe(200);
    }
    expect(await snapshotTenant(admin, A.tenant.tenantId)).toEqual(before);

    const rename = await api(
      server,
      { cookie: A.cookies.owner },
      "PATCH",
      path,
      { name: "renamed-by-world-test" },
    );
    expect(rename.status).toBe(200);
    expect(rename.body).toMatchObject({
      id: A.tenant.projectId,
      name: "renamed-by-world-test",
    });

    const [row] = await admin<
      { name: string }[]
    >`select name from project where id = ${A.tenant.projectId}`;
    expect(row?.name).toBe("renamed-by-world-test");

    const readBack = await api(
      server,
      { cookie: A.cookies.viewer },
      "GET",
      path,
    );
    expect(readBack.body).toMatchObject({ name: "renamed-by-world-test" });

    const after = await snapshotTenant(admin, A.tenant.tenantId);
    expect(changed(before, after)).toEqual(["project"]);
    expect(await snapshotTenant(admin, B.tenant.tenantId)).toEqual(beforeB);
  });

  it("is equal after a refused write: a viewer cookie and a viewer service key get 403", async () => {
    const { A, B } = world;
    const path = `/api/v1/projects/${A.tenant.projectId}`;
    const before = await snapshotTenant(admin, A.tenant.tenantId);
    const beforeB = await snapshotTenant(admin, B.tenant.tenantId);
    for (const credential of [
      { cookie: A.cookies.viewer },
      { bearer: A.serviceKeys.viewer.secret },
    ]) {
      const res = await api(server, credential, "PATCH", path, {
        name: "denied",
      });
      expect(res.status).toBe(403);
    }
    expect(await snapshotTenant(admin, A.tenant.tenantId)).toEqual(before);
    expect(await snapshotTenant(admin, B.tenant.tenantId)).toEqual(beforeB);
  });

  it("changes only the personal-token rows when a personal token is revoked", async () => {
    const { A, B } = world;
    const before = await snapshotTenant(admin, A.tenant.tenantId);
    const beforeB = await snapshotTenant(admin, B.tenant.tenantId);
    const revoke = await api(
      server,
      { cookie: A.cookies.owner },
      "POST",
      `/api/v1/account/personal-tokens/${A.personalToken.id}/revoke`,
      {},
    );
    expect(revoke.status).toBe(200);
    const after = await snapshotTenant(admin, A.tenant.tenantId);
    expect(changed(before, after)).toEqual([PERSONAL_TOKENS]);
    expect(await snapshotTenant(admin, B.tenant.tenantId)).toEqual(beforeB);
    const dead = await api(
      server,
      { bearer: A.personalToken.secret },
      "GET",
      "/api/v1/projects",
    );
    expect(dead.status).toBe(401);
  });
});

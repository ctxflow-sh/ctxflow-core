/**
 * Block: ingest API keys (`projectEnvironments.apiKeys.*`), their use on `POST /v1/traces` and
 * `GET /v1/whoami`. Written from `catalogue/keys-credentials-demo.md` and `shared/contract/**`.
 */
import { createHash } from "node:crypto";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { z } from "zod";
import { parseOrgRole } from "../../shared/access";
import { apiKeySummarySchema, createdApiKeySchema } from "../../shared/tenancy";
import { whoamiResponseSchema } from "../../shared/whoami";
import { postTraces, startServer, type RunningServer } from "./harness.ts";
import { seedSession, seedTenant } from "./seed.ts";
import {
  allCredentials,
  api,
  seedWorld,
  snapshotTenant,
  type ApiResponse,
  type Credential,
  type World,
  type WorldOrg,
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

const SECRET_RE = /^ctx_[0-9a-f]{8}_[A-Za-z0-9_-]{43}$/;
const EMPTY_BATCH = { resourceSpans: [] };

interface KeyRow {
  id: string;
  tenant_id: string;
  project_id: string;
  environment_id: string;
  name: string;
  prefix: string;
  hash: string;
  created_by: string | null;
  created_at: Date;
  last_used_at: Date | null;
  revoked_at: Date | null;
  last_rejected_at: Date | null;
  last_rejection_reason: string | null;
  replaced_by_id: string | null;
}

async function keyRow(id: string): Promise<KeyRow> {
  const [row] = await admin<KeyRow[]>`select * from api_key where id = ${id}`;
  if (row === undefined) throw new Error(`api_key ${id} not found`);
  return row;
}

async function keyCount(environmentId: string): Promise<number> {
  const [row] = await admin<
    { n: number }[]
  >`select count(*)::int as n from api_key where environment_id = ${environmentId}`;
  return row?.n ?? 0;
}

const keysPath = (org: WorldOrg): string =>
  `/api/v1/projects/${org.tenant.projectId}/environments/${org.tenant.environmentId}/api-keys`;

const sha256 = (secret: string): string =>
  createHash("sha256").update(secret).digest("hex");

/** Polls until `read` returns a value: a rejection is recorded in the background. */
async function eventually<T>(read: () => Promise<T | null>): Promise<T> {
  for (let i = 0; i < 50; i++) {
    const value = await read();
    if (value !== null) return value;
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error("condition not reached in 5 s");
}

const errorEnvelope = z.object({
  defined: z.boolean(),
  code: z.string(),
  status: z.number(),
  message: z.string(),
  data: z.unknown().optional(),
});

/** Asserts the error envelope (rule R4): status and catalogue code. Returns the `data` of the error. */
function expectError(res: ApiResponse, status: number, code: string): unknown {
  expect(res.status).toBe(status);
  const body = errorEnvelope.parse(res.body);
  expect(body.code).toBe(code);
  expect(body.status).toBe(status);
  return body.data;
}

const wireError = z.object({ code: z.number(), message: z.string() });

/** Asserts the 401 of the key endpoints: `{code: 16, message: "unauthenticated"}` and `WWW-Authenticate: Bearer`. */
async function expectUnauthenticated(res: Response): Promise<void> {
  expect(res.status).toBe(401);
  expect(wireError.parse(await res.json())).toEqual({
    code: 16,
    message: "unauthenticated",
  });
  expect(res.headers.get("www-authenticate")).toBe("Bearer");
}

async function listKeys(
  credential: Credential,
  org: WorldOrg,
): Promise<z.infer<typeof apiKeySummarySchema>[]> {
  const res = await api(server, credential, "GET", keysPath(org));
  expect(res.status).toBe(200);
  return z.array(apiKeySummarySchema).parse(res.body);
}

async function createKey(
  credential: Credential,
  org: WorldOrg,
  name: string,
): Promise<z.infer<typeof createdApiKeySchema>> {
  const res = await api(server, credential, "POST", keysPath(org), { name });
  expect(res.status).toBe(200);
  return createdApiKeySchema.parse(res.body);
}

/** Summary of a created key without its secret, as the list returns it. */
function summaryOf(
  created: z.infer<typeof createdApiKeySchema>,
): z.infer<typeof apiKeySummarySchema> {
  const { secret: _secret, ...summary } = created;
  return summary;
}

describe("ingest key lifecycle: create, use, rotate, revoke", () => {
  it("walks the life of a key with response, database and read back at each step", async () => {
    const { A, B } = world;
    const owner = { cookie: A.cookies.owner };
    const beforeB = await snapshotTenant(admin, B.tenant.tenantId);
    const seedKeyBefore = await keyRow(A.tenant.keyId);
    const [envBefore] =
      await admin`select * from environment where id = ${A.tenant.environmentId}`;
    const countBefore = await keyCount(A.tenant.environmentId);

    // 1. create (apiKeys.create)
    const k1 = await createKey(owner, A, "  first  ");
    expect(k1.name).toBe("first");
    expect(k1.secret).toMatch(SECRET_RE);
    expect(k1.prefix).toBe(k1.secret.slice(0, 12));
    expect(k1).toMatchObject({
      lastUsedAt: null,
      revokedAt: null,
      lastRejectedAt: null,
      lastRejectionReason: null,
      replacedById: null,
    });
    const row1 = await keyRow(k1.id);
    expect(row1).toMatchObject({
      tenant_id: A.tenant.tenantId,
      project_id: A.tenant.projectId,
      environment_id: A.tenant.environmentId,
      name: "first",
      prefix: k1.prefix,
      hash: sha256(k1.secret),
      created_by: A.userIds.owner,
      last_used_at: null,
      revoked_at: null,
      last_rejected_at: null,
      last_rejection_reason: null,
      replaced_by_id: null,
    });
    expect(row1.created_at.toISOString()).toBe(k1.createdAt);
    // the secret itself is stored nowhere in the row
    expect(JSON.stringify(row1)).not.toContain(k1.secret);
    expect(await keyCount(A.tenant.environmentId)).toBe(countBefore + 1);
    expect(await keyRow(A.tenant.keyId)).toEqual(seedKeyBefore);
    expect(
      (
        await admin`select * from environment where id = ${A.tenant.environmentId}`
      )[0],
    ).toEqual(envBefore);
    expect(await snapshotTenant(admin, B.tenant.tenantId)).toEqual(beforeB);
    const list1 = await listKeys(owner, A);
    expect(list1[0]).toEqual(summaryOf(k1));
    expect(JSON.stringify(list1)).not.toContain(k1.secret);
    expect(JSON.stringify(list1)).not.toContain(row1.hash);

    // 2. use on /v1/whoami: read-only, no touch
    const whoami = await api(
      server,
      { bearer: k1.secret },
      "GET",
      "/v1/whoami",
    );
    expect(whoami.status).toBe(200);
    expect(whoami.headers.get("cache-control")).toContain("no-store");
    expect(whoamiResponseSchema.parse(whoami.body)).toEqual({
      project: { name: "world-a" },
      environment: { name: "prod", kind: "production" },
      lastEventAt: null,
    });
    expect((await keyRow(k1.id)).last_used_at).toBeNull();

    // 3. use on /v1/traces: last_used_at is set, and written at most once a minute
    expect((await postTraces(server, k1.secret, EMPTY_BATCH)).status).toBe(200);
    const used = (await keyRow(k1.id)).last_used_at;
    expect(used).not.toBeNull();
    expect((await postTraces(server, k1.secret, EMPTY_BATCH)).status).toBe(200);
    expect((await keyRow(k1.id)).last_used_at).toEqual(used);
    const listUsed = (await listKeys(owner, A)).find((k) => k.id === k1.id);
    expect(listUsed?.lastUsedAt).toBe(used?.toISOString());

    // 4. rotate (apiKeys.rotate): the old key keeps working
    const oldBefore = await keyRow(k1.id);
    const rotated = await api(
      server,
      { cookie: A.cookies.admin },
      "POST",
      `${keysPath(A)}/${k1.id}/rotate`,
      { name: "second" },
    );
    expect(rotated.status).toBe(200);
    const k2 = createdApiKeySchema.parse(rotated.body);
    expect(k2).toMatchObject({ name: "second", replacedById: null });
    expect(k2.secret).toMatch(SECRET_RE);
    expect(k2.id).not.toBe(k1.id);
    expect(await keyRow(k2.id)).toMatchObject({
      tenant_id: A.tenant.tenantId,
      environment_id: A.tenant.environmentId,
      hash: sha256(k2.secret),
      prefix: k2.prefix,
      created_by: A.userIds.admin,
      revoked_at: null,
      replaced_by_id: null,
    });
    expect(await keyRow(k1.id)).toEqual({
      ...oldBefore,
      replaced_by_id: k2.id,
    });
    const list2 = await listKeys(owner, A);
    expect(list2[0]).toEqual(summaryOf(k2));
    expect(list2.find((k) => k.id === k1.id)).toMatchObject({
      replacedById: k2.id,
      revokedAt: null,
    });
    for (const key of [k1, k2]) {
      expect((await postTraces(server, key.secret, EMPTY_BATCH)).status).toBe(
        200,
      );
    }
    // an already replaced key cannot be rotated again: 409, nothing changed
    const snapA = await snapshotTenant(admin, A.tenant.tenantId);
    const again = await api(
      server,
      owner,
      "POST",
      `${keysPath(A)}/${k1.id}/rotate`,
      { name: "third" },
    );
    expectError(again, 409, "CONFLICT");
    expect(await snapshotTenant(admin, A.tenant.tenantId)).toEqual(snapA);
    expect(await snapshotTenant(admin, B.tenant.tenantId)).toEqual(beforeB);

    // 5. revoke the replacement (apiKeys.revoke): the old key is unlinked and rotatable again
    const k2Before = await keyRow(k2.id);
    const revoked = await api(
      server,
      { cookie: A.cookies.member },
      "POST",
      `${keysPath(A)}/${k2.id}/revoke`,
      {},
    );
    expect(revoked.status).toBe(200);
    const revokedSummary = apiKeySummarySchema.parse(revoked.body);
    expect(revokedSummary).toMatchObject({ id: k2.id, replacedById: null });
    expect(revokedSummary.revokedAt).not.toBeNull();
    const k2After = await keyRow(k2.id);
    expect(k2After.revoked_at?.toISOString()).toBe(revokedSummary.revokedAt);
    expect({ ...k2After, revoked_at: null }).toEqual({
      ...k2Before,
      revoked_at: null,
    });
    expect((await keyRow(k1.id)).replaced_by_id).toBeNull();
    expect((await keyRow(k1.id)).revoked_at).toBeNull();
    const list3 = await listKeys(owner, A);
    expect(list3.find((k) => k.id === k2.id)?.revokedAt).toBe(
      revokedSummary.revokedAt,
    );
    expect(list3.find((k) => k.id === k1.id)?.replacedById).toBeNull();
    expect(await keyRow(A.tenant.keyId)).toEqual(seedKeyBefore);

    // 6. the revoked key: whoami writes nothing, ingestion records the rejection
    await expectUnauthenticated(
      await fetch(`${server.baseUrl}/v1/whoami`, {
        headers: { authorization: `Bearer ${k2.secret}` },
      }),
    );
    expect((await keyRow(k2.id)).last_rejected_at).toBeNull();
    const usedBefore = (await keyRow(k2.id)).last_used_at;
    await expectUnauthenticated(
      await postTraces(server, k2.secret, EMPTY_BATCH),
    );
    const rejected = await eventually(async () => {
      const row = await keyRow(k2.id);
      return row.last_rejected_at === null ? null : row;
    });
    expect(rejected.last_rejection_reason).toBe("revoked");
    expect(rejected.last_used_at).toEqual(usedBefore);
    expect(rejected.revoked_at).toEqual(k2After.revoked_at);
    const listRejected = (await listKeys(owner, A)).find((k) => k.id === k2.id);
    expect(listRejected).toMatchObject({
      lastRejectionReason: "revoked",
      lastRejectedAt: rejected.last_rejected_at?.toISOString(),
    });

    // 7. a second revoke is a 404 and changes nothing
    const snapAfterRevoke = await snapshotTenant(admin, A.tenant.tenantId);
    const second = await api(
      server,
      owner,
      "POST",
      `${keysPath(A)}/${k2.id}/revoke`,
      {},
    );
    expectError(second, 404, "NOT_FOUND");
    expect(await snapshotTenant(admin, A.tenant.tenantId)).toEqual(
      snapAfterRevoke,
    );

    // 8. the old key is active again: rotate works, and revoking the rotated one unlinks it again
    const rotatedAgain = await api(
      server,
      owner,
      "POST",
      `${keysPath(A)}/${k1.id}/rotate`,
      { name: "third" },
    );
    expect(rotatedAgain.status).toBe(200);
    const k3 = createdApiKeySchema.parse(rotatedAgain.body);
    expect((await keyRow(k1.id)).replaced_by_id).toBe(k3.id);

    // revoked old key keeps its link: k1 is revoked after being replaced by k3, then k3 is revoked
    // (a separate pair: k1 itself is needed below)
    const p1 = await createKey(owner, A, "pair-old");
    const rotatedPair = await api(
      server,
      owner,
      "POST",
      `${keysPath(A)}/${p1.id}/rotate`,
      { name: "pair-new" },
    );
    expect(rotatedPair.status).toBe(200);
    const p2 = createdApiKeySchema.parse(rotatedPair.body);
    expect(
      (await api(server, owner, "POST", `${keysPath(A)}/${p1.id}/revoke`, {}))
        .status,
    ).toBe(200);
    expect((await keyRow(p1.id)).replaced_by_id).toBe(p2.id);
    expect(
      (await api(server, owner, "POST", `${keysPath(A)}/${p2.id}/revoke`, {}))
        .status,
    ).toBe(200);
    // the update of a revoke touches live rows only: the revoked old key keeps its link
    expect((await keyRow(p1.id)).replaced_by_id).toBe(p2.id);

    // 9. a wrong secret of a unique prefix is attributed; the next good use clears it at once
    const wrong = `${k1.prefix}_${"A".repeat(43)}`;
    await expectUnauthenticated(await postTraces(server, wrong, EMPTY_BATCH));
    const wrongRow = await eventually(async () => {
      const row = await keyRow(k1.id);
      return row.last_rejected_at === null ? null : row;
    });
    expect(wrongRow.last_rejection_reason).toBe("wrong_secret");
    expect((await postTraces(server, k1.secret, EMPTY_BATCH)).status).toBe(200);
    const recovered = await keyRow(k1.id);
    expect(recovered.last_used_at?.getTime()).toBeGreaterThanOrEqual(
      wrongRow.last_rejected_at?.getTime() ?? Infinity,
    );
    expect(recovered.hash).toBe(sha256(k1.secret));
    expect(recovered.revoked_at).toBeNull();

    expect(await snapshotTenant(admin, B.tenant.tenantId)).toEqual(beforeB);
  });

  it("reports the newest event of the environment as lastEventAt on /v1/whoami", async () => {
    const tenant = await seedTenant(admin, "whoami-event");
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
                  attributes: [],
                },
              ],
            },
          ],
        },
      ],
    });
    expect(ingested.status).toBe(200);
    const [newest] = await admin<
      { received_at: Date }[]
    >`select received_at from evidence_event where environment_id = ${tenant.environmentId} order by seq desc limit 1`;
    const res = await api(
      server,
      { bearer: tenant.secret },
      "GET",
      "/v1/whoami",
    );
    expect(res.status).toBe(200);
    const body = whoamiResponseSchema.parse(res.body);
    expect(body.lastEventAt).not.toBeNull();
    expect(Date.parse(body.lastEventAt ?? "")).toBe(
      newest?.received_at.getTime(),
    );
  });

  it("trims the name and accepts exactly 80 characters", async () => {
    const owner = { cookie: world.A.cookies.owner };
    const padded = await createKey(owner, world.A, "   padded   ");
    expect(padded.name).toBe("padded");
    const long = await createKey(owner, world.A, "n".repeat(80));
    expect((await keyRow(long.id)).name).toBe("n".repeat(80));
  });
});

/** Expected result of each credential on the write endpoints (`apiKey:create` / `apiKey:revoke`). */
const WRITE_ROLES: [string, 200 | 401 | 403][] = [
  ["cookie:owner", 200],
  ["cookie:admin", 200],
  ["cookie:member", 200],
  ["cookie:viewer", 403],
  ["service-key:viewer", 403],
  ["service-key:member", 200],
  ["service-key:admin", 200],
  ["personal-token:owner", 200],
  ["ingest-key", 401],
];

function credentialOf(org: WorldOrg, name: string): Credential {
  const found = allCredentials(org).find((c) => c.name === name);
  if (found === undefined) throw new Error(`unknown credential ${name}`);
  return found.credential;
}

/** `created_by` of a key made by the credential: the user of a cookie or token, null for a service key. */
function creatorOf(org: WorldOrg, name: string): string | null {
  if (name.startsWith("service-key:")) return null;
  if (name === "personal-token:owner") return org.userIds.owner;
  const role = parseOrgRole(name.replace("cookie:", ""));
  if (role === null) throw new Error(`no creator for ${name}`);
  return org.userIds[role];
}

describe("roles on the key endpoints", () => {
  it.each(WRITE_ROLES)(
    "%s: list, create, rotate and revoke answer as the role table says",
    async (name, status) => {
      const { A, B } = world;
      const caller = credentialOf(A, name);
      const owner = { cookie: A.cookies.owner };
      const target = await createKey(owner, A, `target-${name}`);
      const toRevoke = await createKey(owner, A, `revoke-${name}`);
      const snapA = await snapshotTenant(admin, A.tenant.tenantId);
      const snapB = await snapshotTenant(admin, B.tenant.tenantId);
      const countBefore = await keyCount(A.tenant.environmentId);

      // list (`apiKey:read`): every role of the organization; an ingest key is no caller
      const list = await api(server, caller, "GET", keysPath(A));
      expect(list.status).toBe(status === 401 ? 401 : 200);
      if (status === 401) expectError(list, 401, "UNAUTHORIZED");

      const create = await api(server, caller, "POST", keysPath(A), {
        name: `by-${name}`,
      });
      const rotate = await api(
        server,
        caller,
        "POST",
        `${keysPath(A)}/${target.id}/rotate`,
        { name: `rot-${name}` },
      );
      const revoke = await api(
        server,
        caller,
        "POST",
        `${keysPath(A)}/${toRevoke.id}/revoke`,
        {},
      );

      if (status === 200) {
        expect(create.status).toBe(200);
        const created = createdApiKeySchema.parse(create.body);
        expect((await keyRow(created.id)).created_by).toBe(creatorOf(A, name));
        expect(rotate.status).toBe(200);
        const rotated = createdApiKeySchema.parse(rotate.body);
        expect((await keyRow(target.id)).replaced_by_id).toBe(rotated.id);
        expect(revoke.status).toBe(200);
        expect((await keyRow(toRevoke.id)).revoked_at).not.toBeNull();
        expect(await keyCount(A.tenant.environmentId)).toBe(countBefore + 2);
        const listed = await listKeys(owner, A);
        expect(listed.map((k) => k.id)).toEqual(
          expect.arrayContaining([created.id, rotated.id]),
        );
      } else {
        const code = status === 403 ? "FORBIDDEN" : "UNAUTHORIZED";
        for (const res of [create, rotate, revoke])
          expectError(res, status, code);
        expect(await snapshotTenant(admin, A.tenant.tenantId)).toEqual(snapA);
        expect(await keyCount(A.tenant.environmentId)).toBe(countBefore);
      }
      expect(await snapshotTenant(admin, B.tenant.tenantId)).toEqual(snapB);
    },
  );

  it("answers 401 UNAUTHORIZED to a request without credentials and changes nothing", async () => {
    const { A, B } = world;
    const snapA = await snapshotTenant(admin, A.tenant.tenantId);
    const snapB = await snapshotTenant(admin, B.tenant.tenantId);
    const res = await fetch(`${server.baseUrl}${keysPath(A)}`);
    expectError(
      {
        status: res.status,
        body: await res.json(),
        headers: res.headers,
      },
      401,
      "UNAUTHORIZED",
    );
    expect(await snapshotTenant(admin, A.tenant.tenantId)).toEqual(snapA);
    expect(await snapshotTenant(admin, B.tenant.tenantId)).toEqual(snapB);
  });
});

describe("another organization's ids", () => {
  const CALLERS = ["cookie:owner", "service-key:admin", "personal-token:owner"];

  it.each(CALLERS)(
    "%s of A gets 404 NOT_FOUND on the keys, project and environment of B, and nothing changes",
    async (name) => {
      const { A, B } = world;
      const caller = credentialOf(A, name);
      const bKeys = keysPath(B);
      // A's project with B's environment, and A's environment with B's key
      const crossEnv = `/api/v1/projects/${A.tenant.projectId}/environments/${B.tenant.environmentId}/api-keys`;
      const bKey = B.tenant.keyId;
      const calls: [string, "GET" | "POST", string, unknown][] = [
        ["list B", "GET", bKeys, undefined],
        ["create B", "POST", bKeys, { name: "x" }],
        ["rotate B", "POST", `${bKeys}/${bKey}/rotate`, { name: "x" }],
        ["revoke B", "POST", `${bKeys}/${bKey}/revoke`, {}],
        ["list cross env", "GET", crossEnv, undefined],
        ["create cross env", "POST", crossEnv, { name: "x" }],
        [
          "rotate B key in A env",
          "POST",
          `${keysPath(A)}/${bKey}/rotate`,
          { name: "x" },
        ],
        ["revoke B key in A env", "POST", `${keysPath(A)}/${bKey}/revoke`, {}],
      ];
      const snapA = await snapshotTenant(admin, A.tenant.tenantId);
      const snapB = await snapshotTenant(admin, B.tenant.tenantId);
      const bKeyBefore = await keyRow(bKey);
      for (const [label, method, path, body] of calls) {
        const res = await api(server, caller, method, path, body);
        expect(res.status, label).toBe(404);
        expectError(res, 404, "NOT_FOUND");
      }
      expect(await snapshotTenant(admin, A.tenant.tenantId)).toEqual(snapA);
      expect(await snapshotTenant(admin, B.tenant.tenantId)).toEqual(snapB);
      expect(await keyRow(bKey)).toEqual(bKeyBefore);
    },
  );

  it("limits a service key of one project to it: another project of the same organization is 404", async () => {
    const { A } = world;
    const madeProject = await api(
      server,
      { cookie: A.cookies.owner },
      "POST",
      "/api/v1/projects",
      { name: `second-${Date.now()}` },
    );
    expect(madeProject.status).toBe(200);
    const projectId = z.object({ id: z.string() }).parse(madeProject.body).id;
    const [env] = await admin<
      { id: string }[]
    >`select id from environment where project_id = ${projectId} order by created_at limit 1`;
    const envId = env?.id ?? "";
    expect(envId).not.toBe("");
    const minted = await api(
      server,
      { cookie: A.cookies.owner },
      "POST",
      "/api/v1/organization/service-keys",
      { name: "limited", role: "admin", projectId: A.tenant.projectId },
    );
    expect(minted.status).toBe(200);
    const bearer = z.object({ secret: z.string() }).parse(minted.body).secret;
    const limited = { bearer };
    const otherPath = `/api/v1/projects/${projectId}/environments/${envId}/api-keys`;

    const snapA = await snapshotTenant(admin, A.tenant.tenantId);
    for (const [method, path, body] of [
      ["GET", otherPath, undefined],
      ["POST", otherPath, { name: "x" }],
    ] as const) {
      const res = await api(server, limited, method, path, body);
      expectError(res, 404, "NOT_FOUND");
    }
    expect(await snapshotTenant(admin, A.tenant.tenantId)).toEqual(snapA);
    expect(await keyCount(envId)).toBe(0);

    const own = await api(server, limited, "POST", keysPath(A), { name: "ok" });
    expect(own.status).toBe(200);
  });

  it("answers 404 NOT_FOUND to a create on a soft-deleted environment and persists nothing", async () => {
    const tenant = await seedTenant(admin, "keys-deleted-env");
    const cookie = await seedSession(admin, tenant);
    // State the key API cannot build in one step: the environment is marked deleted directly.
    await admin`update environment set deleted_at = now() where id = ${tenant.environmentId}`;
    const before = await snapshotTenant(admin, tenant.tenantId);
    const res = await api(
      server,
      { cookie },
      "POST",
      `/api/v1/projects/${tenant.projectId}/environments/${tenant.environmentId}/api-keys`,
      { name: "x" },
    );
    expectError(res, 404, "NOT_FOUND");
    expect(await snapshotTenant(admin, tenant.tenantId)).toEqual(before);
  });
});

describe("invalid input", () => {
  const BAD_BODIES: [string, unknown][] = [
    ["name missing", {}],
    ["name empty", { name: "" }],
    ["name blank after trim", { name: "    " }],
    ["name above 80 characters", { name: "n".repeat(81) }],
    ["name of the wrong type", { name: 5 }],
  ];

  it.each(BAD_BODIES)(
    "create and rotate answer 400 VALIDATION with issues on name: %s",
    async (_label, body) => {
      const { A, B } = world;
      const owner = { cookie: A.cookies.owner };
      const target = await createKey(owner, A, "to-rotate");
      const snapA = await snapshotTenant(admin, A.tenant.tenantId);
      const snapB = await snapshotTenant(admin, B.tenant.tenantId);
      for (const path of [keysPath(A), `${keysPath(A)}/${target.id}/rotate`]) {
        const res = await api(server, owner, "POST", path, body);
        const data = z
          .object({
            issues: z.array(z.object({ path: z.array(z.unknown()) })),
          })
          .parse(expectError(res, 400, "VALIDATION"));
        expect(data.issues.some((i) => i.path.includes("name"))).toBe(true);
      }
      expect(await snapshotTenant(admin, A.tenant.tenantId)).toEqual(snapA);
      expect(await snapshotTenant(admin, B.tenant.tenantId)).toEqual(snapB);
    },
  );
});

describe("a request the key cannot authenticate", () => {
  const BAD_KEYS: [string, string | undefined][] = [
    ["no key", undefined],
    ["malformed secret", "ctx_zzzz"],
    ["unknown well-formed secret", `ctx_deadbeef_${"A".repeat(43)}`],
    ["a service key", undefined],
  ];

  it.each(BAD_KEYS)(
    "%s gets 401 on /v1/traces and /v1/whoami and writes nothing",
    async (label) => {
      const { A, B } = world;
      const secret =
        label === "a service key"
          ? A.serviceKeys.admin.secret
          : BAD_KEYS.find(([l]) => l === label)?.[1];
      const snapA = await snapshotTenant(admin, A.tenant.tenantId);
      const snapB = await snapshotTenant(admin, B.tenant.tenantId);
      const headers: Record<string, string> =
        secret === undefined ? {} : { authorization: `Bearer ${secret}` };
      await expectUnauthenticated(
        await postTraces(server, secret, EMPTY_BATCH),
      );
      await expectUnauthenticated(
        await fetch(`${server.baseUrl}/v1/whoami`, { headers }),
      );
      // The rejection write of an unknown or malformed key is not made at all, so there is no late
      // write to wait for; the pause only gives a wrongly written row time to appear before the check.
      await new Promise((r) => setTimeout(r, 300));
      expect(await snapshotTenant(admin, A.tenant.tenantId)).toEqual(snapA);
      expect(await snapshotTenant(admin, B.tenant.tenantId)).toEqual(snapB);
    },
  );
});

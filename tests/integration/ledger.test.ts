/**
 * The evidence ledger (catalogue `ingest-ledger.md`): chain rows written by ingest, chain verify (valid
 * chain, each kind of tampering, who may call it, other organization).
 */
import { createHash } from "node:crypto";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { chainVerifyResponseSchema } from "../../shared/chain-verify";
import { postTraces, startServer, type RunningServer } from "./harness.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";
import {
  allCredentials,
  api,
  seedWorld,
  snapshotTenant,
  type World,
} from "./world.ts";

let admin: postgres.Sql;
/** Superuser connection with triggers off (`session_replication_role = replica`): the append-only triggers also stop the superuser. */
let su: postgres.Sql;
let server: RunningServer;
let world: World;

const TRACE = "0af7651916cd43dd8448eb211c80319c";

const sha256 = (text: string): string =>
  createHash("sha256").update(text).digest("hex");

/** Canonical JSON of the catalogue: keys sorted by UTF-16 code unit, no whitespace. */
function canonicalJson(value: unknown): string {
  if (value === null || typeof value !== "object") {
    return JSON.stringify(value);
  }
  if (Array.isArray(value)) return `[${value.map(canonicalJson).join(",")}]`;
  return `{${Object.entries(value)
    .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))
    .map(([k, v]) => `${JSON.stringify(k)}:${canonicalJson(v)}`)
    .join(",")}}`;
}

/** An OTLP/JSON request with one resource, one scope and spans `ids` (all of one trace). */
function request(ids: string[], service = "svc") {
  return {
    resourceSpans: [
      {
        resource: {
          attributes: [
            { key: "service.name", value: { stringValue: service } },
          ],
        },
        scopeSpans: [
          {
            scope: { name: "it" },
            spans: ids.map((spanId) => ({
              traceId: TRACE,
              spanId,
              parentSpanId: "",
              name: "work",
              kind: 1,
              startTimeUnixNano: "1700000000000000000",
              endTimeUnixNano: "1700000001000000000",
              attributes: [],
              status: { code: 0 },
            })),
          },
        ],
      },
    ],
  };
}

interface EventRow {
  seq: number;
  kind: string;
  received_at: Date;
  event_time: Date | null;
  trace_id: string | null;
  span_id: string | null;
  content_hash: string;
  payload: Record<string, unknown>;
  hash: string;
  prev_hash: string | null;
}

async function events(t: Tenant): Promise<EventRow[]> {
  return admin<EventRow[]>`
    select seq::int as seq, kind, received_at, event_time, trace_id, span_id,
           content_hash, payload, hash, prev_hash
    from evidence_event where environment_id = ${t.environmentId} order by seq`;
}

/** Hash of `row` by the formula of the catalogue, given the previous row's hash. */
function hashOf(row: EventRow, previous: string | null, t: Tenant): string {
  return sha256(
    (previous ?? "") +
      canonicalJson({
        environment: t.environmentId,
        kind: row.kind,
        payload: row.payload,
        project: t.projectId,
        receivedAt: row.received_at.toISOString(),
        seq: row.seq,
        tenant: t.tenantId,
        v: 1,
      }),
  );
}

/** Asserts gapless seq, prev_hash linkage, content_hash and hash against the formulas of the catalogue. */
function expectChain(rows: EventRow[], t: Tenant): void {
  let previous: string | null = null;
  rows.forEach((row, i) => {
    expect(row.seq, `seq of row ${i}`).toBe(i + 1);
    expect(row.prev_hash, `prev_hash of seq ${row.seq}`).toBe(previous);
    expect(row.content_hash, `content_hash of seq ${row.seq}`).toBe(
      sha256(canonicalJson(row.payload)),
    );
    expect(row.hash, `hash of seq ${row.seq}`).toBe(hashOf(row, previous, t));
    previous = row.hash;
  });
}

async function ingest(t: Tenant, body: unknown): Promise<void> {
  const res = await postTraces(server, t.secret, body);
  expect(res.status).toBe(200);
}

async function ownTenant(
  label: string,
): Promise<{ t: Tenant; cookie: string }> {
  const t = await seedTenant(admin, label);
  return { t, cookie: await seedSession(admin, t) };
}

async function verifyRaw(cookie: string, t: Tenant) {
  return api(
    server,
    { cookie },
    "GET",
    `/api/v1/environments/${t.environmentId}/chain/verify`,
  );
}

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  su = postgres(inject("adminUrl"), {
    max: 1,
    connection: { session_replication_role: "replica" },
  });
  server = await startServer();
  world = await seedWorld(admin, server);
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await su.end();
  await admin.end();
});

describe("ledger rows written by POST /v1/traces", () => {
  it("keeps seq gapless and hash-linked over several requests, in slices of 500, and verifies", async () => {
    const { t, cookie } = await ownTenant("rows");
    const empty = await verifyRaw(cookie, t);
    expect(empty.status).toBe(200);
    expect(empty.body).toEqual({ ok: true, checked: 0 });

    // 600 spans in one request: more than one slice of 500 rows
    const ids = Array.from({ length: 600 }, (_, i) =>
      (i + 1).toString(16).padStart(16, "0"),
    );
    await ingest(t, request(ids));
    const rows = await events(t);
    expect(rows).toHaveLength(602);
    expect(rows.slice(0, 2).map((r) => r.kind)).toEqual(["resource", "scope"]);
    expect(rows.slice(2).every((r) => r.kind === "span")).toBe(true);
    expect(rows.slice(2).map((r) => r.span_id)).toEqual(ids);
    expectChain(rows, t);
    expect(new Set(rows.map((r) => r.received_at.getTime())).size).toBe(1);

    await ingest(t, request(["00000000000000f1"]));
    const after = await events(t);
    expect(after).toHaveLength(603);
    expect(after.slice(0, 602)).toEqual(rows);
    expectChain(after, t);
    expect(after[602]?.prev_hash).toBe(rows[601]?.hash);
    const [head] = await admin<
      { seq: number; hash: string }[]
    >`select seq::int as seq, hash from evidence_chain_head where environment_id = ${t.environmentId}`;
    expect(head).toEqual({ seq: 603, hash: after[602]?.hash });
    expect(
      await admin`select spans::int as spans from usage_counter where environment_id = ${t.environmentId}`,
    ).toEqual([{ spans: 601 }]);

    const verified = await verifyRaw(cookie, t);
    expect(verified.status).toBe(200);
    expect(verified.body).toEqual({ ok: true, checked: 603 });
    // verify is read-only: no row changed
    expect(await events(t)).toEqual(after);
  });

  it("serializes concurrent requests of one chain: no gap, no fork, chain verifies", async () => {
    const { t, cookie } = await ownTenant("concurrent");
    const responses = await Promise.all(
      Array.from({ length: 6 }, (_, i) =>
        postTraces(server, t.secret, request([`c${i}`.repeat(8)])),
      ),
    );
    expect(responses.map((r) => r.status)).toEqual([
      200, 200, 200, 200, 200, 200,
    ]);
    const rows = await events(t);
    expect(rows.filter((r) => r.kind === "span")).toHaveLength(6);
    expectChain(rows, t);
    const [head] = await admin<
      { seq: number }[]
    >`select seq::int as seq from evidence_chain_head where environment_id = ${t.environmentId}`;
    expect(head?.seq).toBe(rows.length);
    const verified = await verifyRaw(cookie, t);
    expect(verified.body).toEqual({ ok: true, checked: rows.length });
  });

  it("writes only the chain of the key: the other environment and organization are untouched", async () => {
    const { t } = await ownTenant("isolation");
    const beforeA = await snapshotTenant(admin, world.A.tenant.tenantId);
    const beforeB = await snapshotTenant(admin, world.B.tenant.tenantId);
    await ingest(t, request(["a1a1a1a1a1a1a1a1"]));
    expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
      beforeA,
    );
    expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
      beforeB,
    );
    expect(
      await admin`select count(*)::int as n from evidence_event where tenant_id = ${t.tenantId}`,
    ).toEqual([{ n: 3 }]);
  });
});

/*
 * Tampered chains stay in the shared database after the tests (the ledger is append-only, so the test cannot
 * repair them). They are harmless to the rest of the suite: every tenant of this file is a fresh one, and the
 * global jobs (the scheduled sweeps run through `runTaskUntil`) act per organization on what the retention
 * and purge rules select (old events, deleted projects), which these young, live tenants do not match.
 * Chain verify is per environment, so a broken chain here never shows in another test's verify.
 */
describe("chain verify: tampering (done as superuser: a state the API cannot reach)", () => {
  /** A chain of 5 rows: resource, scope and three spans (seq 3, 4, 5). */
  async function chainOfFive(label: string) {
    const own = await ownTenant(label);
    await ingest(
      own.t,
      request(["b1b1b1b1b1b1b1b1", "b2b2b2b2b2b2b2b2", "b3b3b3b3b3b3b3b3"]),
    );
    const rows = await events(own.t);
    expect(rows).toHaveLength(5);
    expectChain(rows, own.t);
    const ok = await verifyRaw(own.cookie, own.t);
    expect(ok.body).toEqual({ ok: true, checked: 5 });
    return { ...own, rows };
  }

  type Tamper = (t: Tenant, rows: EventRow[]) => Promise<void>;
  const cases: { name: string; reason: string; seq: number; tamper: Tamper }[] =
    [
      {
        name: "a deleted row",
        reason: "gap in seq",
        seq: 4,
        tamper: async (t) => {
          await su`delete from evidence_event where environment_id = ${t.environmentId} and seq = 4`;
        },
      },
      {
        name: "a wrong prev_hash",
        reason: "prev_hash mismatch",
        seq: 4,
        tamper: async (t) => {
          await su`update evidence_event set prev_hash = ${"0".repeat(64)} where environment_id = ${t.environmentId} and seq = 4`;
        },
      },
      {
        name: "an unknown kind",
        reason: "unknown kind",
        seq: 4,
        tamper: async (t) => {
          await su`update evidence_event set kind = 'bogus' where environment_id = ${t.environmentId} and seq = 4`;
        },
      },
      {
        name: "a tombstone with the payload of a span",
        reason: "malformed tombstone",
        seq: 4,
        tamper: async (t) => {
          await su`update evidence_event set redacted_at = now() where environment_id = ${t.environmentId} and seq = 4`;
        },
      },
      {
        name: "an edited payload",
        reason: "hash mismatch",
        seq: 4,
        tamper: async (t) => {
          await su`update evidence_event set payload = jsonb_set(payload, '{span,name}', '"edited"') where environment_id = ${t.environmentId} and seq = 4`;
        },
      },
      {
        name: "an edited hash",
        reason: "hash mismatch",
        seq: 4,
        tamper: async (t) => {
          await su`update evidence_event set hash = ${"f".repeat(64)} where environment_id = ${t.environmentId} and seq = 4`;
        },
      },
      {
        name: "an edited content_hash",
        reason: "content_hash mismatch",
        seq: 4,
        tamper: async (t) => {
          await su`update evidence_event set content_hash = ${"e".repeat(64)} where environment_id = ${t.environmentId} and seq = 4`;
        },
      },
      {
        name: "an indexed column that differs from the payload",
        reason: "indexed columns do not match the payload",
        seq: 4,
        tamper: async (t) => {
          await su`update evidence_event set trace_id = ${"1".repeat(32)} where environment_id = ${t.environmentId} and seq = 4`;
        },
      },
      {
        name: "a span whose resource is not in the chain (forged with valid hashes, last row)",
        reason: "span references a missing resource or scope",
        seq: 5,
        tamper: async (t) => {
          await su`update evidence_event
          set payload = jsonb_set(payload, '{resource_hash}', to_jsonb(${"d".repeat(64)}::text))
          where environment_id = ${t.environmentId} and seq = 5`;
          const rows = await events(t);
          const last = rows[4];
          const before = rows[3];
          if (!last || !before) throw new Error("rows");
          const hash = hashOf(last, before.hash, t);
          await su`update evidence_event set content_hash = ${sha256(canonicalJson(last.payload))}, hash = ${hash}
          where environment_id = ${t.environmentId} and seq = 5`;
          await su`update evidence_chain_head set hash = ${hash} where environment_id = ${t.environmentId}`;
        },
      },
      {
        name: "a head with another hash",
        reason: "chain head mismatch",
        seq: 5,
        tamper: async (t) => {
          await su`update evidence_chain_head set hash = ${"a".repeat(64)} where environment_id = ${t.environmentId}`;
        },
      },
      {
        name: "a head with another seq",
        reason: "chain head mismatch",
        seq: 5,
        tamper: async (t) => {
          await su`update evidence_chain_head set seq = 3 where environment_id = ${t.environmentId}`;
        },
      },
    ];

  it.each(cases)(
    "answers 200 ok:false with the reason and seq for $name",
    async ({ reason, seq, tamper, name }) => {
      const { t, cookie, rows } = await chainOfFive(
        `tamper-${name.slice(0, 12)}`,
      );
      const beforeB = await snapshotTenant(admin, world.B.tenant.tenantId);
      await tamper(t, rows);
      const before = await snapshotTenant(admin, t.tenantId);

      const res = await verifyRaw(cookie, t);
      expect(res.status).toBe(200);
      expect(chainVerifyResponseSchema.parse(res.body)).toEqual({
        ok: false,
        checked: 0,
        error: { seq, reason },
      });
      // read-only: nothing changed, and another organization is not affected
      expect(await snapshotTenant(admin, t.tenantId)).toEqual(before);
      expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
        beforeB,
      );
    },
  );
});

describe("chain verify: who may call it", () => {
  const ALLOWED = new Set([
    "cookie:owner",
    "cookie:admin",
    "service-key:admin",
    "personal-token:owner",
  ]);

  it("lets owners and admins verify (valid chain), refuses members and viewers with 403 and the ingest key with 401, and changes nothing", async () => {
    const { A, B } = world;
    await ingest(A.tenant, request(["d1d1d1d1d1d1d1d1", "d2d2d2d2d2d2d2d2"]));
    const rows = await events(A.tenant);
    expectChain(rows, A.tenant);
    const beforeA = await snapshotTenant(admin, A.tenant.tenantId);
    const beforeB = await snapshotTenant(admin, B.tenant.tenantId);
    const path = `/api/v1/environments/${A.tenant.environmentId}/chain/verify`;

    for (const { name, credential } of allCredentials(A)) {
      const res = await api(server, credential, "GET", path);
      if (ALLOWED.has(name)) {
        expect(res.status, name).toBe(200);
        expect(chainVerifyResponseSchema.parse(res.body), name).toEqual({
          ok: true,
          checked: rows.length,
        });
      } else if (name === "ingest-key") {
        expect(res.status, name).toBe(401);
        expect(res.body, name).toMatchObject({
          code: "UNAUTHORIZED",
          status: 401,
        });
      } else {
        expect(res.status, name).toBe(403);
        expect(res.body, name).toMatchObject({
          code: "FORBIDDEN",
          status: 403,
        });
      }
    }
    const anonymous = await fetch(`${server.baseUrl}${path}`);
    expect(anonymous.status).toBe(401);

    expect(await snapshotTenant(admin, A.tenant.tenantId)).toEqual(beforeA);
    expect(await snapshotTenant(admin, B.tenant.tenantId)).toEqual(beforeB);
    expect(await events(A.tenant)).toEqual(rows);
  });

  it("answers 404 for the environment of another organization and for an unknown one", async () => {
    const { A, B } = world;
    await ingest(B.tenant, request(["e1e1e1e1e1e1e1e1"]));
    const beforeA = await snapshotTenant(admin, A.tenant.tenantId);
    const beforeB = await snapshotTenant(admin, B.tenant.tenantId);
    const credentials = allCredentials(A).filter(({ name }) =>
      ALLOWED.has(name),
    );
    expect(credentials).toHaveLength(4);
    for (const { name, credential } of credentials) {
      for (const environmentId of [
        B.tenant.environmentId,
        "env-does-not-exist",
      ]) {
        const res = await api(
          server,
          credential,
          "GET",
          `/api/v1/environments/${environmentId}/chain/verify`,
        );
        expect(res.status, `${name} ${environmentId}`).toBe(404);
        expect(res.body, name).toMatchObject({
          code: "NOT_FOUND",
          status: 404,
        });
      }
    }
    expect(await snapshotTenant(admin, A.tenant.tenantId)).toEqual(beforeA);
    expect(await snapshotTenant(admin, B.tenant.tenantId)).toEqual(beforeB);
  });
});

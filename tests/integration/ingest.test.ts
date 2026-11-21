import { spawn, type ChildProcess } from "node:child_process";
import { createServer } from "node:net";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { seedTenant, type Tenant } from "./seed.ts";

let admin: postgres.Sql;
let server: ChildProcess;
let baseUrl = "";
let tenant: Tenant;
let revoked: Tenant;

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

async function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const probe = createServer();
    probe.once("error", reject);
    probe.listen(0, () => {
      const address = probe.address();
      const port = typeof address === "object" && address ? address.port : 0;
      probe.close(() => resolve(port));
    });
  });
}

/** OTLP/JSON request with one span; `extra` adds attributes to it. */
function otlp(
  spanId: string,
  extra: { key: string; value: { stringValue: string } }[] = [],
) {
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
                spanId,
                name: "ingest",
                kind: 1,
                startTimeUnixNano: "1700000000000000000",
                endTimeUnixNano: "1700000001000000000",
                attributes: [
                  { key: "ctxflow.source_id", value: { stringValue: "doc-1" } },
                  ...extra,
                ],
              },
            ],
          },
        ],
      },
    ],
  };
}

function post(secret: string | undefined, body: unknown): Promise<Response> {
  return fetch(`${baseUrl}/v1/traces`, {
    method: "POST",
    headers: {
      "content-type": "application/json",
      ...(secret === undefined ? {} : { authorization: `Bearer ${secret}` }),
    },
    body: JSON.stringify(body),
  });
}

async function chain(t: Tenant) {
  return admin<
    { seq: number; kind: string; hash: string; prev_hash: string | null }[]
  >`
    select seq, kind, hash, prev_hash from evidence_event
    where tenant_id = ${t.tenantId} order by seq`;
}

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  tenant = await seedTenant(admin, "ing");
  revoked = await seedTenant(admin, "rev");
  await admin`update api_key set revoked_at = now() where id = ${revoked.keyId}`;

  const port = await freePort();
  baseUrl = `http://127.0.0.1:${port}`;
  server = spawn("node", [".output/server/index.mjs"], {
    stdio: ["ignore", "ignore", "inherit"],
    env: {
      ...process.env,
      NODE_ENV: "production",
      PORT: String(port),
      HOST: "127.0.0.1",
      NUXT_DATABASE_URL: inject("appUrl"),
      BETTER_AUTH_SECRET: "integration-test-secret-0123456789abcdef",
      BETTER_AUTH_URL: baseUrl,
    },
  });
  for (let i = 0; i < 240; i++) {
    const ok = await fetch(`${baseUrl}/api/health`)
      .then(
        async (r) => ((await r.json()) as { status?: string }).status === "ok",
      )
      .catch(() => false);
    if (ok) return;
    await sleep(500);
  }
  throw new Error("the Nuxt server did not become healthy");
});

afterAll(async () => {
  server?.kill("SIGTERM");
  await admin.end();
});

/** Rows of the whole ledger (all tenants), so "nothing written" does not depend on test order. */
async function totalEvents(): Promise<number> {
  const [row] = await admin<
    { n: number }[]
  >`select count(*)::int as n from evidence_event`;
  return row?.n ?? 0;
}

/** OTLP error body: `google.rpc.Status` as JSON. */
async function status(
  res: Response,
): Promise<{ code: number; message: string }> {
  return (await res.json()) as { code: number; message: string };
}

describe("POST /v1/traces", () => {
  it("answers 401 for an unknown or missing key and writes nothing", async () => {
    const before = await totalEvents();
    const wrong = await post(
      "ctx_00000000_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
      otlp("00f067aa0ba902b7"),
    );
    expect(wrong.status).toBe(401);
    expect((await status(wrong)).code).toBe(16);
    const missing = await post(undefined, otlp("00f067aa0ba902b7"));
    expect(missing.status).toBe(401);
    expect((await status(missing)).code).toBe(16);
    expect(await totalEvents()).toBe(before);
  });

  it("answers 401 for a revoked key and writes nothing", async () => {
    const before = await totalEvents();
    const res = await post(revoked.secret, otlp("00f067aa0ba902b7"));
    expect(res.status).toBe(401);
    expect((await status(res)).code).toBe(16);
    expect(await totalEvents()).toBe(before);
  });

  it("rejects a span with a content attribute and appends nothing", async () => {
    const before = await totalEvents();
    const res = await post(
      tenant.secret,
      otlp("00f067aa0ba902b7", [
        { key: "input.value", value: { stringValue: "customer secret" } },
      ]),
    );
    expect(res.status).toBe(400);
    const body = await status(res);
    expect(body.code).toBe(3);
    expect(body.message).toContain("input.value");
    expect(body.message).not.toContain("customer secret");
    expect(await totalEvents()).toBe(before);
  });

  it("appends a valid span as one event linked to the previous hash", async () => {
    const own = await seedTenant(admin, "valid");
    const first = await post(own.secret, otlp("00f067aa0ba902b7"));
    expect(first.status).toBe(200);
    const afterFirst = await chain(own);
    expect(afterFirst.map((e) => e.kind)).toEqual([
      "resource",
      "scope",
      "span",
    ]);
    expect(afterFirst[0]?.prev_hash).toBeNull();

    // Same resource and scope: they are stored once, so only the span is new.
    const second = await post(own.secret, otlp("b7ad6b7169203331"));
    expect(second.status).toBe(200);
    const afterSecond = await chain(own);
    expect(afterSecond).toHaveLength(afterFirst.length + 1);
    const previous = afterFirst.at(-1);
    const added = afterSecond.at(-1);
    expect(added?.kind).toBe("span");
    expect(added?.prev_hash).toBe(previous?.hash);
  });
});

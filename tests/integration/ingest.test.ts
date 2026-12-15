import { gzipSync } from "node:zlib";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  postTraces,
  sendJson,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";

let admin: postgres.Sql;
let server: RunningServer;
let revoked: Tenant;

/** OTLP/JSON request with one span; `extra` adds attributes to it. */
function otlp(spanId: string, extra: { key: string; value: object }[] = []) {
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
  return postTraces(server, secret, body);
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
  revoked = await seedTenant(admin, "rev");
  await admin`update api_key set revoked_at = now() where id = ${revoked.keyId}`;

  server = await startServer();
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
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

  it("with Store text off, accepts a span with a content attribute, stores the span and no text", async () => {
    const own = await seedTenant(admin, "no-text");
    const cookie = await seedSession(admin, own);
    const off = await sendJson(
      server,
      cookie,
      "PATCH",
      `/api/v1/projects/${own.projectId}/settings`,
      { storeText: false },
    );
    expect(off.status).toBe(200);
    expect(await off.json()).toEqual({
      storeText: false,
      textRetentionDays: 30,
    });
    const res = await post(
      own.secret,
      otlp("00f067aa0ba902b7", [
        { key: "input.value", value: { stringValue: "customer secret" } },
      ]),
    );
    expect(res.status).toBe(200);
    expect((await chain(own)).map((e) => e.kind)).toEqual([
      "resource",
      "scope",
      "span",
    ]);
    const [texts] = await admin<{ n: number }[]>`
      select count(*)::int as n from span_text where tenant_id = ${own.tenantId}`;
    expect(texts?.n).toBe(0);
    const [leak] = await admin<{ n: number }[]>`
      select count(*)::int as n from evidence_event
      where tenant_id = ${own.tenantId} and payload::text like '%customer secret%'`;
    expect(leak?.n).toBe(0);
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

  it("leaves out an attribute with a very long nested key, fast, and stores none of it", async () => {
    const own = await seedTenant(admin, "long-key");
    const longKey = "x".repeat(3_000_000);
    const leaves: string[] = [];
    let size = 0;
    while (size < 1_800_000) {
      const leaf = `{"key":"${leaves.length.toString(36)}"}`;
      leaves.push(leaf);
      size += leaf.length + 1;
    }
    // The leaves are spliced in as text: a 150k-entry object tree is slow to stringify.
    const leafMarker = "__leaves__";
    const wrapper = {
      key: "wrapper",
      value: {
        kvlistValue: {
          values: [
            {
              key: longKey,
              value: { kvlistValue: { values: [{ key: leafMarker }] } },
            },
          ],
        },
      },
    };
    const body = JSON.stringify(otlp("00f067aa0ba902b7", [wrapper])).replace(
      `{"key":"${leafMarker}"}`,
      leaves.join(","),
    );
    const started = performance.now();
    const res = await fetch(`${server.baseUrl}/v1/traces`, {
      method: "POST",
      headers: {
        "content-type": "application/json",
        authorization: `Bearer ${own.secret}`,
      },
      body,
    });
    expect(performance.now() - started).toBeLessThan(1000);
    expect(res.status).toBe(200);
    const [stored] = await admin<{ n: number }[]>`
      select count(*)::int as n from evidence_event
      where tenant_id = ${own.tenantId} and payload::text like '%wrapper%'`;
    expect(stored?.n).toBe(0);
  });

  it("answers 413 to bodies that decode to millions of objects, with and without gzip", async () => {
    const own = await seedTenant(admin, "amplify");
    const send = (
      body: Uint8Array<ArrayBuffer>,
      type: string,
      gzipped: boolean,
    ): Promise<Response> =>
      fetch(`${server.baseUrl}/v1/traces`, {
        method: "POST",
        headers: {
          "content-type": type,
          authorization: `Bearer ${own.secret}`,
          ...(gzipped ? { "content-encoding": "gzip" } : {}),
        },
        body: gzipped ? gzipSync(body) : body,
      });
    const flood = Buffer.from(
      `{"resourceSpans":[${Array(1_700_000).fill("{}").join(",")}]}`,
    );
    // Protobuf: 2.6 million empty `resource_spans` (field 1, length 0).
    const empties = Buffer.alloc(5_200_000);
    for (let i = 0; i < empties.length; i += 2) empties[i] = 0x0a;

    const plainJson = await send(flood, "application/json", false);
    expect(plainJson.status).toBe(413);
    expect(await status(plainJson)).toEqual({
      code: 3,
      message: "request has too many elements",
    });
    const plainProto = await send(empties, "application/x-protobuf", false);
    expect(plainProto.status).toBe(413);

    const gzJson = await send(flood, "application/json", true);
    expect(gzJson.status).toBe(413);
    expect((await status(gzJson)).code).toBe(3);
    const gzProto = await send(empties, "application/x-protobuf", true);
    expect(gzProto.status).toBe(413);
  });
});

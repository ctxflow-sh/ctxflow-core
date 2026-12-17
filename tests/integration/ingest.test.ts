/**
 * Accepted ingest and its side effects (catalogue `ingest-ledger.md`): `POST /v1/traces` with JSON, store
 * text on and off, duplicate spans, left-out attributes, empty exports. Formats and the rejections matrix
 * are in `ingest-wire.test.ts`; chain rows and chain verify are in `ledger.test.ts`.
 */
import { createHash } from "node:crypto";
import { gzipSync } from "node:zlib";
import postgres from "postgres";
import { z } from "zod";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { chainVerifyResponseSchema } from "../../shared/chain-verify";
import { environmentCapabilitiesSchema } from "../../shared/capabilities";
import { spanPageSchema, traceDetailSchema } from "../../shared/trace-read";
import { postTraces, startServer, type RunningServer } from "./harness.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";
import { api, seedWorld, snapshotTenant, type World } from "./world.ts";

let admin: postgres.Sql;
let server: RunningServer;
let world: World;

const TRACE = "0af7651916cd43dd8448eb211c80319c";
const OTHER_TRACE = "5b8efff798038103d269b633813fc60c";

type Attr = { key: string; value: Record<string, unknown> };
const str = (key: string, value: string): Attr => ({
  key,
  value: { stringValue: value },
});

interface SpanIn {
  traceId?: string;
  spanId: string;
  parentSpanId?: string;
  name?: string;
  kind?: number;
  start?: string;
  end?: string;
  status?: { code: number; message?: string };
  droppedAttributesCount?: number;
  attributes?: Attr[];
  events?: unknown[];
  links?: unknown[];
}

interface RequestIn {
  resource?: Attr[];
  resourceDropped?: number;
  scope?: { name: string; version?: string };
  spans: SpanIn[];
}

/** One OTLP/JSON request: one resource, one scope, the given spans. */
function request(r: RequestIn) {
  return {
    resourceSpans: [
      {
        resource: {
          attributes: r.resource ?? [],
          ...(r.resourceDropped === undefined
            ? {}
            : { droppedAttributesCount: r.resourceDropped }),
        },
        scopeSpans: [
          {
            scope: r.scope ?? { name: "it" },
            spans: r.spans.map((s) => ({
              traceId: s.traceId ?? TRACE,
              spanId: s.spanId,
              parentSpanId: s.parentSpanId ?? "",
              name: s.name ?? "work",
              kind: s.kind ?? 1,
              startTimeUnixNano: s.start ?? "1700000000000000000",
              endTimeUnixNano: s.end ?? "1700000001000000000",
              attributes: s.attributes ?? [],
              ...(s.droppedAttributesCount === undefined
                ? {}
                : { droppedAttributesCount: s.droppedAttributesCount }),
              events: s.events ?? [],
              links: s.links ?? [],
              status: s.status ?? { code: 0 },
            })),
          },
        ],
      },
    ],
  };
}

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

/** `stableRef(environmentId, ...parts)` of the catalogue: base64url of the first 16 bytes of sha256 over the parts joined by NUL. */
function stableRef(environmentId: string, ...parts: string[]): string {
  return createHash("sha256")
    .update([environmentId, ...parts].join("\0"))
    .digest()
    .subarray(0, 16)
    .toString("base64url");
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

/** Asserts gapless seq, prev_hash linkage, content_hash and hash against the formulas of the catalogue. */
function expectChain(rows: EventRow[], t: Tenant): void {
  let previous: string | null = null;
  rows.forEach((row, i) => {
    expect(row.seq, `seq of row ${i}`).toBe(i + 1);
    expect(row.prev_hash, `prev_hash of seq ${row.seq}`).toBe(previous);
    expect(row.content_hash, `content_hash of seq ${row.seq}`).toBe(
      sha256(canonicalJson(row.payload)),
    );
    const envelope = canonicalJson({
      environment: t.environmentId,
      kind: row.kind,
      payload: row.payload,
      project: t.projectId,
      receivedAt: row.received_at.toISOString(),
      seq: row.seq,
      tenant: t.tenantId,
      v: 1,
    });
    expect(row.hash, `hash of seq ${row.seq}`).toBe(
      sha256((previous ?? "") + envelope),
    );
    previous = row.hash;
  });
}

/** `[{key, value}]` of the span of a ledger row, as the ledger stored it. */
function spanOf(row: EventRow): Record<string, unknown> {
  const span = row.payload.span;
  if (typeof span !== "object" || span === null || Array.isArray(span)) {
    throw new Error(`seq ${row.seq} is not a span`);
  }
  return Object.fromEntries(Object.entries(span));
}

function post(secret: string | undefined, body: unknown): Promise<Response> {
  return postTraces(server, secret, body);
}

/** A tenant with its owner cookie. */
async function ownTenant(
  label: string,
): Promise<{ t: Tenant; cookie: string }> {
  const t = await seedTenant(admin, label);
  return { t, cookie: await seedSession(admin, t) };
}

async function readJson(res: Response): Promise<unknown> {
  return (await res.json()) as unknown;
}

/** Asserts the success response of the catalogue for a JSON request. */
async function expectAccepted(res: Response): Promise<void> {
  expect(res.status).toBe(200);
  expect(res.headers.get("content-type")).toContain("application/json");
  expect(await readJson(res)).toEqual({ partialSuccess: {} });
}

async function getSpans(cookie: string, t: Tenant) {
  const res = await api(
    server,
    { cookie },
    "GET",
    `/api/v1/environments/${t.environmentId}/spans?limit=100`,
  );
  expect(res.status).toBe(200);
  return spanPageSchema.parse(res.body);
}

async function getTrace(cookie: string, t: Tenant, traceId: string) {
  const res = await api(
    server,
    { cookie },
    "GET",
    `/api/v1/environments/${t.environmentId}/traces/${stableRef(t.environmentId, traceId)}`,
  );
  expect(res.status).toBe(200);
  return traceDetailSchema.parse(res.body);
}

async function ignoredAttributes(cookie: string, t: Tenant) {
  const res = await api(
    server,
    { cookie },
    "GET",
    `/api/v1/environments/${t.environmentId}/capabilities`,
  );
  expect(res.status).toBe(200);
  return environmentCapabilitiesSchema.parse(res.body).ignoredAttributes;
}

async function verify(cookie: string, t: Tenant) {
  const res = await api(
    server,
    { cookie },
    "GET",
    `/api/v1/environments/${t.environmentId}/chain/verify`,
  );
  expect(res.status).toBe(200);
  return chainVerifyResponseSchema.parse(res.body);
}

async function setStoreText(
  cookie: string,
  t: Tenant,
  storeText: boolean,
): Promise<void> {
  const res = await api(
    server,
    { cookie },
    "PATCH",
    `/api/v1/projects/${t.projectId}/settings`,
    { storeText },
  );
  expect(res.status).toBe(200);
  expect(res.body).toEqual({ storeText, textRetentionDays: 30 });
}

const currentMonth = (): string => `${new Date().toISOString().slice(0, 7)}-01`;

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
  world = await seedWorld(admin, server);
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

const rpcStatusSchema = z.object({ code: z.number(), message: z.string() });

/** OTLP error body: `google.rpc.Status` as JSON. */
async function status(
  res: Response,
): Promise<{ code: number; message: string }> {
  return rpcStatusSchema.parse(JSON.parse(await res.text()));
}

describe("POST /v1/traces: accepted JSON, store text on", () => {
  it("walks the life of a chain: three requests, ledger rows, projection, counters, read back", async () => {
    const { t, cookie } = await ownTenant("lifecycle");
    const beforeB = await snapshotTenant(admin, world.B.tenant.tenantId);

    // Request 1: a resource, a scope, two spans of one trace (a root with content, a child).
    const first = await post(
      t.secret,
      request({
        resource: [str("service.name", "svc-a")],
        scope: { name: "scope-a", version: "1.2.3" },
        spans: [
          {
            spanId: "aaaaaaaaaaaaaaa1",
            name: "root",
            kind: 2,
            status: { code: 2, message: "boom" },
            attributes: [
              str("ctxflow.end_user.id", "user-1"),
              str("input.value", "secret prompt"),
              str("app.plain", "kept"),
              { key: "app.count", value: { intValue: "42" } },
              { key: "app.ok", value: { boolValue: true } },
            ],
            events: [
              {
                timeUnixNano: "1700000000500000000",
                name: "exception",
                attributes: [
                  str("exception.type", "ValueError"),
                  str("exception.message", "bad value"),
                ],
              },
            ],
            links: [
              {
                traceId: OTHER_TRACE,
                spanId: "bbbbbbbbbbbbbbb1",
                attributes: [str("app.link", "x")],
              },
            ],
          },
          {
            spanId: "aaaaaaaaaaaaaaa2",
            parentSpanId: "aaaaaaaaaaaaaaa1",
            name: "child",
            kind: 1,
            start: "1700000000100000000",
            end: "1700000000600000000",
            status: { code: 1 },
          },
        ],
      }),
    );
    // 1. response
    await expectAccepted(first);

    // 2. side effects: ledger
    const rows1 = await events(t);
    expect(rows1.map((r) => r.kind)).toEqual([
      "resource",
      "scope",
      "span",
      "span",
    ]);
    expectChain(rows1, t);
    expect(new Set(rows1.map((r) => r.received_at.getTime())).size).toBe(1);
    const [resource, scope, root, child] = rows1;
    if (!resource || !scope || !root || !child) throw new Error("rows");
    expect(resource.payload).toEqual({
      attributes: [{ key: "service.name", value: { stringValue: "svc-a" } }],
      droppedAttributesCount: 0,
      schemaUrl: "",
    });
    expect(scope.payload).toEqual({
      name: "scope-a",
      version: "1.2.3",
      attributes: [],
      droppedAttributesCount: 0,
      schemaUrl: "",
    });
    for (const r of [resource, scope]) {
      expect([r.event_time, r.trace_id, r.span_id]).toEqual([null, null, null]);
    }
    for (const r of [root, child]) {
      expect(r.payload).toMatchObject({
        resource_hash: resource.content_hash,
        scope_hash: scope.content_hash,
      });
      expect(r.trace_id).toBe(TRACE);
      expect(r.event_time?.getTime()).toBe(
        r === root ? 1_700_000_000_000 : 1_700_000_000_100,
      );
    }
    expect([root.span_id, child.span_id]).toEqual([
      "aaaaaaaaaaaaaaa1",
      "aaaaaaaaaaaaaaa2",
    ]);
    // payload rules: content is not in the ledger, everything else is, as sent
    expect(spanOf(root)).toMatchObject({
      traceId: TRACE,
      spanId: "aaaaaaaaaaaaaaa1",
      parentSpanId: "",
      name: "root",
      kind: 2,
      startTimeUnixNano: "1700000000000000000",
      endTimeUnixNano: "1700000001000000000",
      droppedAttributesCount: 0,
      status: { code: 2, message: "" },
      attributes: [
        { key: "ctxflow.end_user.id", value: { stringValue: "user-1" } },
        { key: "app.plain", value: { stringValue: "kept" } },
        { key: "app.count", value: { intValue: "42" } },
        { key: "app.ok", value: { boolValue: true } },
      ],
      events: [
        {
          timeUnixNano: "1700000000500000000",
          name: "exception",
          attributes: [
            { key: "exception.type", value: { stringValue: "ValueError" } },
          ],
          droppedAttributesCount: 0,
        },
      ],
      links: [
        {
          traceId: OTHER_TRACE,
          spanId: "bbbbbbbbbbbbbbb1",
          attributes: [{ key: "app.link", value: { stringValue: "x" } }],
          droppedAttributesCount: 0,
        },
      ],
    });
    expect(spanOf(child)).toMatchObject({
      parentSpanId: "aaaaaaaaaaaaaaa1",
      kind: 1,
      status: { code: 1, message: "" },
    });
    const ledgerText = JSON.stringify(rows1.map((r) => r.payload));
    for (const content of ["secret prompt", "bad value", "boom"]) {
      expect(ledgerText).not.toContain(content);
    }
    const [head] = await admin<
      { seq: number; hash: string }[]
    >`select seq::int as seq, hash from evidence_chain_head where environment_id = ${t.environmentId}`;
    expect(head).toEqual({ seq: 4, hash: child.hash });
    const usage = await admin<
      { month: string; spans: number }[]
    >`select month::text as month, spans::int as spans from usage_counter where environment_id = ${t.environmentId}`;
    expect(usage).toEqual([{ month: currentMonth(), spans: 2 }]);
    expect(
      await admin`select user_ref, trace_id, first_seq::int as first_seq from end_user_trace where environment_id = ${t.environmentId}`,
    ).toEqual([{ user_ref: "user-1", trace_id: TRACE, first_seq: 3 }]);
    const [cursor] = await admin<
      { last_seq: number; projection_tag: string | null }[]
    >`select last_seq::int as last_seq, projection_tag from span_rebuild_cursor where environment_id = ${t.environmentId}`;
    expect(cursor?.last_seq).toBe(4);
    expect(cursor?.projection_tag).toMatch(/^span-projection@\d+\+semconv@/);
    const [key] = await admin<
      { last_used_at: Date | null }[]
    >`select last_used_at from api_key where id = ${t.keyId}`;
    expect(key?.last_used_at).toBeInstanceOf(Date);
    const [env] = await admin<
      { ignored: unknown }[]
    >`select ignored_attributes as ignored from environment where id = ${t.environmentId}`;
    expect(env?.ignored).toEqual({});

    // 2. side effects: projection
    const spanRows = await admin<
      {
        seq: number;
        span_id: string;
        trace_id: string;
        trace_ref: string;
        span_ref: string;
        parent_span_id: string | null;
        name: string;
        kind: string;
        service_name: string | null;
        scope_name: string | null;
        scope_version: string | null;
        status: string;
        duration_ms: number | null;
        end_user_ref: string | null;
        received_at: Date;
        started_at: string | null;
      }[]
    >`select seq::int as seq, span_id, trace_id, trace_ref, span_ref, parent_span_id, name, kind,
             service_name, scope_name, scope_version, status, duration_ms, end_user_ref, received_at, started_at
      from span where environment_id = ${t.environmentId} order by seq`;
    expect(spanRows).toHaveLength(2);
    const [spanRoot, spanChild] = spanRows;
    expect(spanRoot).toMatchObject({
      seq: 3,
      span_id: "aaaaaaaaaaaaaaa1",
      trace_id: TRACE,
      trace_ref: stableRef(t.environmentId, TRACE),
      span_ref: stableRef(t.environmentId, TRACE, "aaaaaaaaaaaaaaa1"),
      parent_span_id: null,
      name: "root",
      kind: "server",
      service_name: "svc-a",
      scope_name: "scope-a",
      scope_version: "1.2.3",
      status: "error",
      duration_ms: 1000,
      end_user_ref: "user-1",
    });
    expect(spanRoot?.received_at).toEqual(root.received_at);
    expect(Date.parse(spanRoot?.started_at ?? "")).toBe(1_700_000_000_000);
    expect(spanChild).toMatchObject({
      seq: 4,
      parent_span_id: "aaaaaaaaaaaaaaa1",
      kind: "internal",
      status: "ok",
      duration_ms: 500,
      end_user_ref: null,
    });
    expect(
      await admin`select position, name, exception_type, exception_message from span_event where environment_id = ${t.environmentId}`,
    ).toEqual([
      {
        position: 0,
        name: "exception",
        exception_type: "ValueError",
        exception_message: null,
      },
    ]);
    expect(
      await admin`select position, linked_trace_id, linked_span_id from span_link where environment_id = ${t.environmentId}`,
    ).toEqual([
      {
        position: 0,
        linked_trace_id: OTHER_TRACE,
        linked_span_id: "bbbbbbbbbbbbbbb1",
      },
    ]);
    // 2. side effects: text
    const texts = await admin<
      {
        seq: number;
        location: string;
        position: number;
        key: string;
        value: string | null;
        bytes: number;
        truncated: boolean;
        expired_at: Date | null;
      }[]
    >`select seq::int as seq, location, position, key, value, bytes, truncated, expired_at
      from span_text where environment_id = ${t.environmentId} order by location, key`;
    expect(texts).toEqual([
      {
        seq: 3,
        location: "event",
        position: 0,
        key: "exception.message",
        value: "bad value",
        bytes: 9,
        truncated: false,
        expired_at: null,
      },
      {
        seq: 3,
        location: "span",
        position: 0,
        key: "input.value",
        value: "secret prompt",
        bytes: 13,
        truncated: false,
        expired_at: null,
      },
      {
        seq: 3,
        location: "status",
        position: 0,
        key: "status.message",
        value: "boom",
        bytes: 4,
        truncated: false,
        expired_at: null,
      },
    ]);

    // 3. read back
    const spans = await getSpans(cookie, t);
    expect(spans.items).toHaveLength(2);
    const byId = new Map(spans.items.map((s) => [s.spanId, s]));
    expect(byId.get("aaaaaaaaaaaaaaa1")).toMatchObject({
      traceId: TRACE,
      traceRef: spanRoot?.trace_ref,
      spanRef: spanRoot?.span_ref,
      parentSpanId: null,
      name: "root",
      kind: "server",
      serviceName: "svc-a",
      scopeName: "scope-a",
      scopeVersion: "1.2.3",
      durationMs: 1000,
      status: "error",
    });
    expect(Date.parse(byId.get("aaaaaaaaaaaaaaa1")?.startedAt ?? "")).toBe(
      1_700_000_000_000,
    );
    expect(byId.get("aaaaaaaaaaaaaaa2")).toMatchObject({
      parentSpanId: "aaaaaaaaaaaaaaa1",
      name: "child",
      durationMs: 500,
      status: "ok",
    });
    const trace = await getTrace(cookie, t, TRACE);
    expect(trace.summary).toMatchObject({
      traceId: TRACE,
      name: "root",
      spanCount: 2,
      errorCount: 1,
      rootCount: 1,
      serviceNames: ["svc-a"],
    });

    // Request 2: same resource and scope, one span of a new trace. Only the span is new.
    const second = await post(
      t.secret,
      request({
        resource: [str("service.name", "svc-a")],
        scope: { name: "scope-a", version: "1.2.3" },
        spans: [
          { traceId: OTHER_TRACE, spanId: "bbbbbbbbbbbbbbb1", name: "other" },
        ],
      }),
    );
    await expectAccepted(second);
    const rows2 = await events(t);
    expect(rows2.map((r) => r.kind)).toEqual([
      "resource",
      "scope",
      "span",
      "span",
      "span",
    ]);
    expectChain(rows2, t);
    expect(rows2.slice(0, 4)).toEqual(rows1);
    expect(rows2[4]?.prev_hash).toBe(child.hash);
    expect(rows2[4]?.payload).toMatchObject({
      resource_hash: resource.content_hash,
      scope_hash: scope.content_hash,
    });
    const [usage2] = await admin<
      { spans: number }[]
    >`select spans::int as spans from usage_counter where environment_id = ${t.environmentId}`;
    expect(usage2?.spans).toBe(3);
    // no end-user key on this span: the lookup keeps its single pair
    expect(
      await admin`select count(*)::int as n from end_user_trace where environment_id = ${t.environmentId}`,
    ).toEqual([{ n: 1 }]);

    // Request 3: another resource content. A new resource row, the scope is reused.
    const third = await post(
      t.secret,
      request({
        resource: [str("service.name", "svc-b")],
        scope: { name: "scope-a", version: "1.2.3" },
        spans: [
          { traceId: OTHER_TRACE, spanId: "bbbbbbbbbbbbbbb2", name: "third" },
        ],
      }),
    );
    await expectAccepted(third);
    const rows3 = await events(t);
    expect(rows3.slice(5).map((r) => r.kind)).toEqual(["resource", "span"]);
    expectChain(rows3, t);
    expect(rows3.slice(0, 5)).toEqual(rows2);
    expect(await verify(cookie, t)).toEqual({ ok: true, checked: 7 });
    const [head3] = await admin<
      { seq: number; hash: string }[]
    >`select seq::int as seq, hash from evidence_chain_head where environment_id = ${t.environmentId}`;
    expect(head3).toEqual({ seq: 7, hash: rows3[6]?.hash });
    const [usage3] = await admin<
      { spans: number }[]
    >`select spans::int as spans from usage_counter where environment_id = ${t.environmentId}`;
    expect(usage3?.spans).toBe(4);
    expect((await getSpans(cookie, t)).items).toHaveLength(4);

    // must not change
    expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
      beforeB,
    );
  });
});

describe("POST /v1/traces: store text off", () => {
  /** One span with content on every channel, content-derived attributes and gated keys. */
  const withContent = (spanId: string, input = "secret prompt") =>
    request({
      spans: [
        {
          spanId,
          name: "work",
          status: { code: 2, message: "boom" },
          attributes: [
            str("ctxflow.conversation.id", "c1"),
            str("ctxflow.conversation.title", "My title"),
            str("input.value", input),
            str("retrieval.documents.0.document.content", "Hello   World"),
            str("url.full", "https://user:pw@example.com:8443/a/b?q=1"),
            str("app.plain", "kept"),
          ],
          events: [
            {
              timeUnixNano: "1700000000500000000",
              name: "exception",
              attributes: [str("exception.message", "bad value")],
            },
          ],
        },
      ],
    });

  it("accepts the span, stores no text, drops the gated keys, keeps the derived attributes; with text on the same span stores both", async () => {
    const off = await ownTenant("text-off");
    const on = await ownTenant("text-on");
    await setStoreText(off.cookie, off.t, false);
    const beforeOn = await snapshotTenant(admin, on.t.tenantId);

    await expectAccepted(
      await post(off.t.secret, withContent("cccccccccccccc01")),
    );
    await expectAccepted(
      await post(on.t.secret, withContent("cccccccccccccc01")),
    );

    for (const { t, label } of [
      { t: off.t, label: "off" },
      { t: on.t, label: "on" },
    ]) {
      const rows = await events(t);
      expect(
        rows.map((r) => r.kind),
        label,
      ).toEqual(["resource", "scope", "span"]);
      expectChain(rows, t);
      const span = rows[2];
      if (!span) throw new Error("span row");
      const keys = JSON.stringify(spanOf(span).attributes);
      // content never reaches the ledger, whatever the setting
      for (const content of [
        "secret prompt",
        "bad value",
        "boom",
        "user:pw",
        "Hello   World",
      ]) {
        expect(
          JSON.stringify(span.payload),
          `${label} ${content}`,
        ).not.toContain(content);
      }
      expect(spanOf(span).status).toEqual({ code: 2, message: "" });
      // derived attributes are written in both modes
      const attrs = z
        .array(z.object({ key: z.string(), value: z.unknown() }))
        .parse(spanOf(span).attributes);
      const byKey = new Map(attrs.map((a) => [a.key, a.value]));
      expect(byKey.get("app.plain"), label).toEqual({ stringValue: "kept" });
      expect(
        byKey.get("ctxflow_core.hash.retrieval.documents.0.document.content"),
        label,
      ).toEqual({
        stringValue: sha256("Hello World"),
      });
      expect(byKey.get("url.scheme"), label).toEqual({ stringValue: "https" });
      expect(byKey.get("server.address"), label).toEqual({
        stringValue: "example.com",
      });
      expect(byKey.get("url.path"), label).toEqual({ stringValue: "/a/b" });
      expect(byKey.get("ctxflow_core.derived.url_source"), label).toEqual({
        stringValue: "url.full",
      });
      expect(byKey.get("server.port"), label).toEqual({ intValue: "8443" });
      // the gated key is in the ledger only when text is on
      expect(keys.includes("ctxflow.conversation.title"), label).toBe(
        label === "on",
      );
      const [row] = await admin<
        { conversation_key: string | null; conversation_title: string | null }[]
      >`select conversation_key, conversation_title from span where environment_id = ${t.environmentId}`;
      expect(row, label).toEqual({
        conversation_key: "c1",
        conversation_title: label === "on" ? "My title" : null,
      });
      expect(
        await admin`select exception_message from span_event where environment_id = ${t.environmentId}`,
        label,
      ).toEqual([{ exception_message: null }]);
    }

    // gated keys are not counted as left out: the first count of the environment is the marker's
    await expectAccepted(
      await post(
        off.t.secret,
        request({
          spans: [
            {
              spanId: "cccccccccccccc09",
              attributes: [str("ctxflow.marker", "x")],
            },
          ],
        }),
      ),
    );
    await expect
      .poll(async () => (await ignoredAttributes(off.cookie, off.t)).total, {
        timeout: 15_000,
      })
      .toBeGreaterThan(0);
    const counted = await ignoredAttributes(off.cookie, off.t);
    expect(counted.total).toBe(1);
    expect(counted.topKeys.map((k) => k.key)).toEqual(["ctxflow.marker"]);

    expect(
      await admin`select count(*)::int as n from span_text where environment_id = ${off.t.environmentId}`,
    ).toEqual([{ n: 0 }]);
    const texts = await admin<
      { location: string; key: string; value: string | null }[]
    >`select location, key, value from span_text where environment_id = ${on.t.environmentId} order by location, key`;
    expect(texts.map((x) => `${x.location}:${x.key}`)).toEqual([
      "event:exception.message",
      "span:input.value",
      "span:retrieval.documents.0.document.content",
      "span:url.full",
      "status:status.message",
    ]);
    const urlText = texts.find((x) => x.key === "url.full")?.value;
    expect(urlText).toContain("example.com");
    expect(urlText).not.toContain("user:pw");

    // read back: both spans are listed
    for (const { t, cookie, ids } of [
      { ...off, ids: ["cccccccccccccc01", "cccccccccccccc09"] },
      { ...on, ids: ["cccccccccccccc01"] },
    ]) {
      const spans = await getSpans(cookie, t);
      expect(spans.items.map((s) => s.spanId).sort()).toEqual(ids);
    }

    // text on, then off: text of the earlier span stays as it was, the later span has none
    const textRows = () =>
      admin`select id::int as id, seq::int as seq, location, key, value, bytes, truncated, expired_at from span_text where environment_id = ${on.t.environmentId} order by id`;
    const stored = await textRows();
    await setStoreText(on.cookie, on.t, false);
    await expectAccepted(
      await post(on.t.secret, withContent("cccccccccccccc02")),
    );
    expect(await textRows()).toEqual(stored);
    expect((await getSpans(on.cookie, on.t)).items).toHaveLength(2);
    expect(await snapshotTenant(admin, on.t.tenantId)).not.toEqual(beforeOn);
  });

  it("answers 400 to a NUL in content when text is on, accepts it when text is off (rule difference of the catalogue)", async () => {
    const off = await ownTenant("nul-off");
    const on = await ownTenant("nul-on");
    await setStoreText(off.cookie, off.t, false);
    const body = request({
      spans: [
        {
          spanId: "dddddddddddddd01",
          attributes: [str("input.value", "a\u0000b")],
        },
      ],
    });

    const beforeOn = await snapshotTenant(admin, on.t.tenantId);
    const refused = await post(on.t.secret, body);
    expect(refused.status).toBe(400);
    expect(await status(refused)).toEqual({
      code: 3,
      message: "strings must be well-formed UTF-8 text without U+0000",
    });
    expect(await snapshotTenant(admin, on.t.tenantId)).toEqual(beforeOn);

    await expectAccepted(await post(off.t.secret, body));
    expect((await events(off.t)).map((r) => r.kind)).toEqual([
      "resource",
      "scope",
      "span",
    ]);
    expect(
      await admin`select count(*)::int as n from span_text where environment_id = ${off.t.environmentId}`,
    ).toEqual([{ n: 0 }]);
  });
});

describe("POST /v1/traces: duplicate span", () => {
  it("appends the span again, keeps both copies, reads the latest, counts both", async () => {
    const { t, cookie } = await ownTenant("dup");
    const beforeB = await snapshotTenant(admin, world.B.tenant.tenantId);
    const body = (name: string, input: string) =>
      request({
        spans: [
          {
            spanId: "eeeeeeeeeeeeee01",
            name,
            attributes: [
              str("ctxflow.end_user.id", "user-9"),
              str("input.value", input),
            ],
          },
        ],
      });

    await expectAccepted(await post(t.secret, body("first", "one")));
    const afterFirst = await events(t);
    expect(afterFirst.map((r) => r.kind)).toEqual([
      "resource",
      "scope",
      "span",
    ]);

    // identical resend
    await expectAccepted(await post(t.secret, body("first", "one")));
    const afterSecond = await events(t);
    expect(afterSecond.map((r) => r.kind)).toEqual([
      "resource",
      "scope",
      "span",
      "span",
    ]);
    expectChain(afterSecond, t);
    expect(afterSecond.slice(0, 3)).toEqual(afterFirst);
    expect(afterSecond[3]?.content_hash).toBe(afterSecond[2]?.content_hash);
    expect(afterSecond[3]?.seq).toBe(4);
    expect(
      await admin`select seq::int as seq from span where environment_id = ${t.environmentId} order by seq`,
    ).toEqual([{ seq: 3 }, { seq: 4 }]);
    expect(
      await admin`select seq::int as seq, value from span_text where environment_id = ${t.environmentId} order by seq`,
    ).toEqual([
      { seq: 3, value: "one" },
      { seq: 4, value: "one" },
    ]);
    expect(
      await admin`select spans::int as spans from usage_counter where environment_id = ${t.environmentId}`,
    ).toEqual([{ spans: 2 }]);
    expect(
      await admin`select user_ref, first_seq::int as first_seq from end_user_trace where environment_id = ${t.environmentId}`,
    ).toEqual([{ user_ref: "user-9", first_seq: 3 }]);

    // changed content under the same ids: the read shows the newest copy
    await expectAccepted(await post(t.secret, body("renamed", "two")));
    const rows = await events(t);
    expect(rows).toHaveLength(5);
    expectChain(rows, t);
    expect(rows[4]?.content_hash).not.toBe(rows[2]?.content_hash);
    const spans = await getSpans(cookie, t);
    expect(spans.items).toHaveLength(1);
    expect(spans.items[0]).toMatchObject({
      spanId: "eeeeeeeeeeeeee01",
      name: "renamed",
    });
    const trace = await getTrace(cookie, t, TRACE);
    expect(trace.summary.spanCount).toBe(1);
    expect(trace.spans.map((s) => s.name)).toEqual(["renamed"]);
    expect(
      await admin`select spans::int as spans from usage_counter where environment_id = ${t.environmentId}`,
    ).toEqual([{ spans: 3 }]);
    expect(
      await admin`select first_seq::int as first_seq from end_user_trace where environment_id = ${t.environmentId}`,
    ).toEqual([{ first_seq: 3 }]);
    expect(await verify(cookie, t)).toEqual({ ok: true, checked: 5 });
    expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
      beforeB,
    );
  });
});

describe("POST /v1/traces: attributes left out", () => {
  it("drops unknown ctxflow.* keys, over-limit attributes, resource end-user ids; counts them; the request is still 200", async () => {
    const { t, cookie } = await ownTenant("ignored");
    const many = Array.from({ length: 130 }, (_, i) => str(`app.k${i}`, "v"));
    const res = await post(
      t.secret,
      request({
        resource: [str("service.name", "svc"), str("user.id", "someone")],
        spans: [
          {
            spanId: "ffffffffffffff01",
            droppedAttributesCount: 2,
            attributes: [
              str("ctxflow.foo", "x"),
              str("ctxflow.foo", "y"),
              str("ctxflow_core.bar", "z"),
              {
                key: "ctxflow.unknown_top",
                value: {
                  kvlistValue: { values: [str("ctxflow.llm.model", "m")] },
                },
              },
              str("k".repeat(257), "long"),
              str("app.plain", "kept"),
            ],
          },
          { spanId: "ffffffffffffff02", attributes: many },
        ],
      }),
    );
    await expectAccepted(res);

    const rows = await events(t);
    expectChain(rows, t);
    const [resource, , a, b] = rows;
    if (!resource || !a || !b) throw new Error("rows");
    expect(resource.payload).toMatchObject({
      attributes: [{ key: "service.name", value: { stringValue: "svc" } }],
      droppedAttributesCount: 1,
    });
    expect(spanOf(a).attributes).toEqual([
      { key: "app.plain", value: { stringValue: "kept" } },
    ]);
    // sent 2, plus ctxflow.foo (twice: duplicates of unknown keys do not reject), ctxflow_core.bar,
    // ctxflow.unknown_top (nested ctxflow.* under an unknown top-level key: left out whole, ADR-015) and the long key
    expect(spanOf(a).droppedAttributesCount).toBe(2 + 5);
    expect(spanOf(b).attributes).toHaveLength(128);
    expect(spanOf(b).droppedAttributesCount).toBe(2);
    const stored = JSON.stringify(rows.map((r) => r.payload));
    for (const leaked of [
      "ctxflow.foo",
      "ctxflow_core.bar",
      "ctxflow.unknown_top",
      "ctxflow.llm.model",
      "someone",
      "k".repeat(257),
    ]) {
      expect(stored).not.toContain(leaked);
    }

    // the tally is written in the background: poll the read
    await expect
      .poll(async () => (await ignoredAttributes(cookie, t)).total, {
        timeout: 15_000,
      })
      .toBe(8);
    const summary = await ignoredAttributes(cookie, t);
    expect(summary.byReason).toEqual({ unknown_key: 5, over_limit: 3 });
    expect(summary.topKeys).toContainEqual({
      key: "ctxflow.foo",
      reason: "unknown_key",
      count: 2,
    });
    expect(summary.topKeys).toContainEqual({
      key: "ctxflow.unknown_top",
      reason: "unknown_key",
      count: 1,
    });
    expect(summary.topKeys.length).toBeLessThanOrEqual(10);
    expect(summary.lastSeen).not.toBeNull();
    const [env] = await admin<
      { ignored: { days?: Record<string, unknown> } }[]
    >`select ignored_attributes as ignored from environment where id = ${t.environmentId}`;
    expect(Object.keys(env?.ignored.days ?? {})).toEqual([
      new Date().toISOString().slice(0, 10),
    ]);
  });

  it("does not count the left-out attributes of a refused request", async () => {
    const { t, cookie } = await ownTenant("ignored-refused");
    const before = await snapshotTenant(admin, t.tenantId);
    const refused = await post(
      t.secret,
      request({
        spans: [
          {
            spanId: "not-a-span-id",
            attributes: [str("ctxflow.refused", "x")],
          },
        ],
      }),
    );
    expect(refused.status).toBe(400);
    expect(await snapshotTenant(admin, t.tenantId)).toEqual(before);

    await expectAccepted(
      await post(
        t.secret,
        request({
          spans: [
            {
              spanId: "ffffffffffffff03",
              attributes: [str("ctxflow.counted", "x")],
            },
          ],
        }),
      ),
    );
    await expect
      .poll(async () => (await ignoredAttributes(cookie, t)).total, {
        timeout: 15_000,
      })
      .toBe(1);
    // the counted key is there, the refused request's key is not
    const summary = await ignoredAttributes(cookie, t);
    expect(summary.byReason).toEqual({ unknown_key: 1, over_limit: 0 });
    expect(summary.topKeys.map((k) => k.key)).toEqual(["ctxflow.counted"]);
  });
});

describe("POST /v1/traces: empty export", () => {
  it.each([
    ["no resourceSpans", { resourceSpans: [] }],
    [
      "an empty scopeSpans",
      {
        resourceSpans: [
          {
            resource: { attributes: [] },
            scopeSpans: [{ scope: { name: "s" }, spans: [] }],
          },
        ],
      },
    ],
  ])(
    "accepts %s, writes nothing to the chain, touches the key",
    async (_name, body) => {
      const { t } = await ownTenant("empty");
      const before = await snapshotTenant(admin, t.tenantId);
      const beforeB = await snapshotTenant(admin, world.B.tenant.tenantId);
      const [key0] = await admin<
        { last_used_at: Date | null }[]
      >`select last_used_at from api_key where id = ${t.keyId}`;
      expect(key0?.last_used_at).toBeNull();

      await expectAccepted(await post(t.secret, body));

      expect(await snapshotTenant(admin, t.tenantId)).toEqual(before);
      expect(await events(t)).toEqual([]);
      for (const table of [
        "usage_counter",
        "span",
        "span_text",
        "end_user_trace",
        "span_rebuild_cursor",
      ]) {
        expect(
          await admin`select count(*)::int as n from ${admin(table)} where environment_id = ${t.environmentId}`,
          table,
        ).toEqual([{ n: 0 }]);
      }
      // the key is touched before the response
      const [key1] = await admin<
        { last_used_at: Date | null }[]
      >`select last_used_at from api_key where id = ${t.keyId}`;
      expect(key1?.last_used_at).toBeInstanceOf(Date);
      expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
        beforeB,
      );
    },
  );

  it("counts the left-out resource attributes of a request with no span", async () => {
    const { t, cookie } = await ownTenant("empty-ignored");
    const res = await post(t.secret, {
      resourceSpans: [
        {
          resource: { attributes: [str("user.id", "someone")] },
          scopeSpans: [],
        },
      ],
    });
    await expectAccepted(res);
    expect(await events(t)).toEqual([]);
    await expect
      .poll(async () => (await ignoredAttributes(cookie, t)).total, {
        timeout: 15_000,
      })
      .toBe(1);
  });
});

describe("POST /v1/traces: gzip body", () => {
  it("stores a gzip JSON request as the plain one and answers the same", async () => {
    const { t, cookie } = await ownTenant("gzip-basic");
    const res = await fetch(`${server.baseUrl}/v1/traces`, {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "content-encoding": "gzip",
        authorization: `Bearer ${t.secret}`,
      },
      body: gzipSync(
        JSON.stringify(request({ spans: [{ spanId: "99999999999999a1" }] })),
      ),
    });
    await expectAccepted(res);
    expect((await events(t)).map((r) => r.kind)).toEqual([
      "resource",
      "scope",
      "span",
    ]);
    expect((await getSpans(cookie, t)).items.map((s) => s.spanId)).toEqual([
      "99999999999999a1",
    ]);
  });
});

describe("POST /v1/traces: size limits", () => {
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
    const body = JSON.stringify(
      request({
        spans: [{ spanId: "00f067aa0ba902b7", attributes: [wrapper] }],
      }),
    ).replace(`{"key":"${leafMarker}"}`, leaves.join(","));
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

  it("answers 413 to bodies that decode to millions of objects, with and without gzip, and writes nothing", async () => {
    const own = await seedTenant(admin, "amplify");
    const before = await snapshotTenant(admin, own.tenantId);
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
    expect(await snapshotTenant(admin, own.tenantId)).toEqual(before);
  });
});

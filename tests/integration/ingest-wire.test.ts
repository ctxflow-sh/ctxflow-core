/**
 * `POST /v1/traces` on the wire (catalogue `ingest-ledger.md`): accepted formats (JSON, protobuf; plain,
 * `identity`, gzip), the rejections matrix (format x encoding x class: 400, 401, 413, 415, 429) with the
 * order of the checks, and the rejection a key records. Protobuf bodies are built with `protobufjs` from
 * the public OTLP schema (`opentelemetry-proto` v1.5.0, trace messages and `google.rpc.Status`).
 */
import { createHash } from "node:crypto";
import { gzipSync } from "node:zlib";
import postgres from "postgres";
import protobuf from "protobufjs";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { z } from "zod";
import { environmentStatusSchema } from "../../shared/environment-status";
import { spanPageSchema } from "../../shared/trace-read";
import { startServer, type RunningServer } from "./harness.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";
import { api, snapshotTenant } from "./world.ts";

let admin: postgres.Sql;
let server: RunningServer;
let limited: RunningServer;

type Format = "json" | "protobuf";
type Encoding = "identity" | "gzip";
const FORMATS: Format[] = ["json", "protobuf"];
const ENCODINGS: Encoding[] = ["identity", "gzip"];
const CONTENT_TYPE: Record<Format, string> = {
  json: "application/json",
  protobuf: "application/x-protobuf",
};

const OTLP_PROTO = `
syntax = "proto3";
message AnyValue {
  oneof value {
    string string_value = 1; bool bool_value = 2; int64 int_value = 3; double double_value = 4;
    ArrayValue array_value = 5; KeyValueList kvlist_value = 6; bytes bytes_value = 7;
  }
}
message ArrayValue { repeated AnyValue values = 1; }
message KeyValueList { repeated KeyValue values = 1; }
message KeyValue { string key = 1; AnyValue value = 2; }
message InstrumentationScope {
  string name = 1; string version = 2; repeated KeyValue attributes = 3; uint32 dropped_attributes_count = 4;
}
message Resource { repeated KeyValue attributes = 1; uint32 dropped_attributes_count = 2; }
message ExportTraceServiceRequest { repeated ResourceSpans resource_spans = 1; }
message ExportTraceServiceResponse { ExportTracePartialSuccess partial_success = 1; }
message ExportTracePartialSuccess { int64 rejected_spans = 1; string error_message = 2; }
message ResourceSpans { Resource resource = 1; repeated ScopeSpans scope_spans = 2; string schema_url = 3; }
message ScopeSpans { InstrumentationScope scope = 1; repeated Span spans = 2; string schema_url = 3; }
message Span {
  bytes trace_id = 1; bytes span_id = 2; string trace_state = 3; bytes parent_span_id = 4; fixed32 flags = 16;
  string name = 5; int32 kind = 6; fixed64 start_time_unix_nano = 7; fixed64 end_time_unix_nano = 8;
  repeated KeyValue attributes = 9; uint32 dropped_attributes_count = 10;
  message Event { fixed64 time_unix_nano = 1; string name = 2; repeated KeyValue attributes = 3; uint32 dropped_attributes_count = 4; }
  repeated Event events = 11; uint32 dropped_events_count = 12;
  message Link { bytes trace_id = 1; bytes span_id = 2; string trace_state = 3; repeated KeyValue attributes = 4; uint32 dropped_attributes_count = 5; fixed32 flags = 6; }
  repeated Link links = 13; uint32 dropped_links_count = 14;
  Status status = 15;
}
message Status { string message = 2; int32 code = 3; }
message RpcStatus { int32 code = 1; string message = 2; }
`;
const proto = protobuf.parse(OTLP_PROTO).root;
const RequestType = proto.lookupType("ExportTraceServiceRequest");
const ResponseType = proto.lookupType("ExportTraceServiceResponse");
const RpcStatusType = proto.lookupType("RpcStatus");

const rpcStatusSchema = z.object({ code: z.number(), message: z.string() });

type Json = Record<string, unknown>;
function isRecord(value: unknown): value is Json {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

const ID_KEYS = new Set(["traceId", "spanId", "parentSpanId"]);
/** The protobuf form of an OTLP/JSON request: ids are bytes, everything else maps by name. */
function protoObject(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(protoObject);
  if (!isRecord(value)) return value;
  return Object.fromEntries(
    Object.entries(value).map(([k, v]) => [
      k,
      ID_KEYS.has(k) && typeof v === "string"
        ? Buffer.from(v, "hex")
        : protoObject(v),
    ]),
  );
}

/** The plain body of a request in `format`. */
function encode(format: Format, request: Json): Uint8Array<ArrayBuffer> {
  if (format === "json") {
    return new Uint8Array(Buffer.from(JSON.stringify(request)));
  }
  const object = protoObject(request);
  if (!isRecord(object)) throw new Error("request");
  return new Uint8Array(
    RequestType.encode(RequestType.fromObject(object)).finish(),
  );
}

type Attr = { key: string; value: Json };
const str = (key: string, value: string): Attr => ({
  key,
  value: { stringValue: value },
});

const TRACE = "0af7651916cd43dd8448eb211c80319c";
function span(over: Json = {}): Json {
  return {
    traceId: TRACE,
    spanId: "1111111111111111",
    parentSpanId: "",
    name: "w",
    kind: 1,
    startTimeUnixNano: "1700000000000000000",
    endTimeUnixNano: "1700000001000000000",
    attributes: [],
    status: { code: 0 },
    ...over,
  };
}
function req(
  o: { resource?: Attr[]; scope?: Json; spans?: Json[] } = {},
): Json {
  return {
    resourceSpans: [
      {
        resource: { attributes: o.resource ?? [] },
        scopeSpans: [
          { scope: o.scope ?? { name: "it" }, spans: o.spans ?? [span()] },
        ],
      },
    ],
  };
}

const stableRef = (environmentId: string, ...parts: string[]): string =>
  createHash("sha256")
    .update([environmentId, ...parts].join("\0"))
    .digest()
    .subarray(0, 16)
    .toString("base64url");

async function ownTenant(
  label: string,
): Promise<{ t: Tenant; cookie: string }> {
  const t = await seedTenant(admin, label);
  return { t, cookie: await seedSession(admin, t) };
}

interface Sent {
  encoding?: Encoding;
  /** The body is already the wire body (not to be gzipped by the sender). */
  precompressed?: boolean;
  headers?: Record<string, string>;
  /** Value of `Authorization`; the key as Bearer when omitted, none when `null`. */
  authorization?: string | null;
}

function post(
  target: Pick<RunningServer, "baseUrl">,
  t: Tenant,
  format: Format,
  body: Uint8Array<ArrayBuffer>,
  sent: Sent = {},
): Promise<Response> {
  const wire =
    sent.encoding === "gzip" && sent.precompressed !== true
      ? new Uint8Array(gzipSync(body))
      : body;
  const authorization =
    sent.authorization === undefined
      ? `Bearer ${t.secret}`
      : sent.authorization;
  return fetch(`${target.baseUrl}/v1/traces`, {
    method: "POST",
    headers: {
      "content-type": CONTENT_TYPE[format],
      ...(sent.encoding === "gzip" ? { "content-encoding": "gzip" } : {}),
      ...(authorization === null ? {} : { authorization }),
      ...sent.headers,
    },
    body: wire,
  });
}

/** The error body of a response: JSON `{code, message}` or `google.rpc.Status` bytes. */
async function errorBody(
  res: Response,
  format: Format,
): Promise<{ code: number; message: string }> {
  if (format === "json") {
    expect(res.headers.get("content-type")).toContain("application/json");
    return rpcStatusSchema.parse(JSON.parse(await res.text()));
  }
  expect(res.headers.get("content-type")).toContain("application/x-protobuf");
  const decoded = RpcStatusType.decode(new Uint8Array(await res.arrayBuffer()));
  return rpcStatusSchema.parse(
    RpcStatusType.toObject(decoded, { defaults: true }),
  );
}

function expectMessage(actual: string, expected: string | RegExp): void {
  if (typeof expected === "string") expect(actual).toBe(expected);
  else expect(actual).toMatch(expected);
}

interface KeyState {
  last_used_at: Date | null;
  last_rejected_at: Date | null;
  last_rejection_reason: string | null;
}
async function keyState(t: Tenant): Promise<KeyState | undefined> {
  const [row] = await admin<
    KeyState[]
  >`select last_used_at, last_rejected_at, last_rejection_reason from api_key where id = ${t.keyId}`;
  return row;
}

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
  limited = await startServer({
    CTXFLOW_LIMITS_SPANS_PER_MONTH: "3",
    CTXFLOW_LIMITS_SPANS_HARD_CAP_FACTOR: "1",
    CTXFLOW_ENTITLEMENTS_CACHE_SECONDS: "0",
  });
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  limited?.process.kill("SIGTERM");
  await admin.end();
});

/** The same span, rich in value types, for every accepted format. */
const RICH_ATTRIBUTES: Attr[] = [
  str("app.string", "kept"),
  { key: "app.bool", value: { boolValue: true } },
  { key: "app.int", value: { intValue: "9007199254740993" } },
  { key: "app.double", value: { doubleValue: 1.5 } },
  {
    key: "app.array",
    value: {
      arrayValue: { values: [{ stringValue: "a" }, { intValue: "2" }] },
    },
  },
  {
    key: "app.kvlist",
    value: { kvlistValue: { values: [str("inner", "v")] } },
  },
  { key: "app.bytes", value: { bytesValue: "AQID" } },
  { key: "app.empty", value: {} },
  str("ctxflow.end_user.id", "wire-user"),
  str("input.value", "wire prompt"),
];
const RICH_BODY = (): Json =>
  req({
    resource: [str("service.name", "wire")],
    spans: [span({ attributes: RICH_ATTRIBUTES })],
  });

describe("POST /v1/traces: accepted formats", () => {
  const combos = FORMATS.flatMap((format) =>
    (["absent", "identity", "gzip"] as const).map(
      (encoding) => [format, encoding] as const,
    ),
  );
  /** content hashes of the three ledger rows per combination */
  const stored = new Map<string, string[]>();

  it.each(combos)(
    "%s with Content-Encoding %s: 200, ledger, projection, counters, read back",
    async (format, encoding) => {
      const { t, cookie } = await ownTenant(`wire-${format}-${encoding}`);
      const body = encode(format, RICH_BODY());
      const res = await post(server, t, format, body, {
        encoding: encoding === "gzip" ? "gzip" : "identity",
        headers:
          encoding === "identity" ? { "content-encoding": "identity" } : {},
      });

      // 1. response
      expect(res.status).toBe(200);
      expect(res.headers.get("content-type")).toContain(CONTENT_TYPE[format]);
      if (format === "json") {
        expect(await res.text()).toBe('{"partialSuccess":{}}');
      } else {
        const bytes = new Uint8Array(await res.arrayBuffer());
        expect(Buffer.from(bytes).toString("hex")).toBe("0a00");
        const decoded = ResponseType.toObject(ResponseType.decode(bytes), {
          defaults: true,
        });
        expect(decoded).toMatchObject({ partialSuccess: {} });
      }

      // 2. side effects
      const rows = await admin<
        {
          seq: number;
          kind: string;
          content_hash: string;
          hash: string;
          prev_hash: string | null;
          trace_id: string | null;
          span_id: string | null;
          payload: { span?: { attributes: unknown; spanId: string } };
        }[]
      >`select seq::int as seq, kind, content_hash, hash, prev_hash, trace_id, span_id, payload
        from evidence_event where environment_id = ${t.environmentId} order by seq`;
      expect(rows.map((r) => [r.seq, r.kind])).toEqual([
        [1, "resource"],
        [2, "scope"],
        [3, "span"],
      ]);
      expect(rows[0]?.prev_hash).toBeNull();
      expect(rows[1]?.prev_hash).toBe(rows[0]?.hash);
      expect(rows[2]?.prev_hash).toBe(rows[1]?.hash);
      expect([rows[2]?.trace_id, rows[2]?.span_id]).toEqual([
        TRACE,
        "1111111111111111",
      ]);
      // attribute values are stored as sent, whatever the format; content is split off
      expect(rows[2]?.payload.span?.attributes).toEqual(
        RICH_ATTRIBUTES.filter((a) => a.key !== "input.value"),
      );
      stored.set(
        `${format}/${encoding}`,
        rows.map((r) => r.content_hash),
      );
      expect(
        await admin`select seq::int as seq, span_id, name from span where environment_id = ${t.environmentId}`,
      ).toEqual([{ seq: 3, span_id: "1111111111111111", name: "w" }]);
      expect(
        await admin`select seq::int as seq, location, key, value from span_text where environment_id = ${t.environmentId}`,
      ).toEqual([
        { seq: 3, location: "span", key: "input.value", value: "wire prompt" },
      ]);
      expect(
        await admin`select spans::int as spans from usage_counter where environment_id = ${t.environmentId}`,
      ).toEqual([{ spans: 1 }]);
      expect(
        await admin`select user_ref, first_seq::int as first_seq from end_user_trace where environment_id = ${t.environmentId}`,
      ).toEqual([{ user_ref: "wire-user", first_seq: 3 }]);
      expect((await keyState(t))?.last_used_at).toBeInstanceOf(Date);

      // 3. read back
      const spans = await api(
        server,
        { cookie },
        "GET",
        `/api/v1/environments/${t.environmentId}/spans?limit=10`,
      );
      expect(spans.status).toBe(200);
      const page = spanPageSchema.parse(spans.body);
      expect(page.items).toHaveLength(1);
      expect(page.items[0]).toMatchObject({
        traceId: TRACE,
        spanId: "1111111111111111",
        traceRef: stableRef(t.environmentId, TRACE),
        serviceName: "wire",
        durationMs: 1000,
      });
    },
  );

  it("stores the same content, byte for byte in the hashes, for every format and encoding", () => {
    expect([...stored.keys()].sort()).toEqual(
      combos.map(([f, e]) => `${f}/${e}`).sort(),
    );
    const reference = stored.get("json/absent");
    expect(reference).toHaveLength(3);
    for (const [name, hashes] of stored)
      expect(hashes, name).toEqual(reference);
  });

  it("accepts a media type with parameters and in upper case, and a Content-Encoding in upper case", async () => {
    const variants: Record<string, string>[] = [
      { "content-type": "application/json; charset=utf-8" },
      { "content-type": "APPLICATION/JSON" },
      { "content-type": "application/x-protobuf; proto=otlp" },
      { "content-encoding": "IDENTITY" },
      { "content-encoding": "GZIP" },
    ];
    for (const headers of variants) {
      const { t } = await ownTenant("wire-headers");
      const asProto = headers["content-type"]?.includes("protobuf") === true;
      const plain = encode(asProto ? "protobuf" : "json", req());
      const gz = headers["content-encoding"] === "GZIP";
      const res = await fetch(`${server.baseUrl}/v1/traces`, {
        method: "POST",
        headers: {
          "content-type": CONTENT_TYPE[asProto ? "protobuf" : "json"],
          authorization: `Bearer ${t.secret}`,
          ...headers,
        },
        body: gz ? new Uint8Array(gzipSync(plain)) : plain,
      });
      expect(res.status, JSON.stringify(headers)).toBe(200);
      expect(
        await admin`select kind from evidence_event where environment_id = ${t.environmentId} order by seq`,
      ).toEqual([{ kind: "resource" }, { kind: "scope" }, { kind: "span" }]);
    }
  });

  it("accepts an empty protobuf body as an export with no span: 200, nothing written, key touched", async () => {
    const { t } = await ownTenant("wire-empty-proto");
    const before = await snapshotTenant(admin, t.tenantId);
    const res = await post(server, t, "protobuf", new Uint8Array(0));
    expect(res.status).toBe(200);
    expect(res.headers.get("content-type")).toContain("application/x-protobuf");
    expect(Buffer.from(await res.arrayBuffer()).toString("hex")).toBe("0a00");
    expect(await snapshotTenant(admin, t.tenantId)).toEqual(before);
    // the key is touched before the response
    expect((await keyState(t))?.last_used_at).toBeInstanceOf(Date);
  });
});

interface Rejection {
  name: string;
  status: number;
  code: number;
  message: string | RegExp;
  formats?: Format[];
  encodings?: Encoding[];
  body: (format: Format) => Uint8Array<ArrayBuffer>;
  sent?: Sent;
  headers?: Record<string, string>;
}

const nested = (depth: number): Json => {
  let value: Json = { stringValue: "leaf" };
  for (let i = 0; i < depth; i++) value = { arrayValue: { values: [value] } };
  return value;
};
const withSpanAttrs = (attributes: Attr[]) => (format: Format) =>
  encode(format, req({ spans: [span({ attributes })] }));
const valid = (format: Format) => encode(format, req());
const MIB = 1024 * 1024;
const zeros = (n: number): Uint8Array<ArrayBuffer> =>
  new Uint8Array(Buffer.alloc(n));
const KNOWN_UNKNOWN_ENCODING = "Content-Encoding must be gzip or identity";

const REJECTIONS: Rejection[] = [
  // 401: the key (check 1)
  ...(
    [
      ["no Authorization header", null],
      ["a malformed token", "Bearer nope"],
      [
        "a well-formed key that does not exist",
        "Bearer ctx_00000000_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
      ],
      ["a scheme other than Bearer", "Basic Zm9vOmJhcg=="],
    ] as const
  ).map(([name, authorization]): Rejection => ({
    name: `401 ${name}`,
    status: 401,
    code: 16,
    message: "unauthenticated",
    body: valid,
    sent: { authorization },
  })),
  // 415: the encoding (check 3); the content-type 415 has its own test (its body is JSON)
  ...["br", "x-gzip", "deflate"].map((encoding): Rejection => ({
    name: `415 Content-Encoding ${encoding}`,
    status: 415,
    code: 3,
    message: KNOWN_UNKNOWN_ENCODING,
    encodings: ["identity"],
    body: valid,
    headers: { "content-encoding": encoding },
  })),
  // 413: sizes (check 4) and counts (check 5)
  {
    name: "413 body over the limit",
    status: 413,
    code: 3,
    message: "request body too large",
    encodings: ["identity"],
    body: () => zeros(5 * MIB + 1),
  },
  {
    name: "413 inflated body over the limit",
    status: 413,
    code: 3,
    message: "request body too large",
    encodings: ["gzip"],
    sent: { precompressed: true },
    body: () => new Uint8Array(gzipSync(zeros(6 * MIB))),
  },
  {
    name: "413 inflated body over 100 times the compressed size and 256 KiB",
    status: 413,
    code: 3,
    message: "request body too large",
    encodings: ["gzip"],
    sent: { precompressed: true },
    body: () => new Uint8Array(gzipSync(zeros(300 * 1024))),
  },
  {
    name: "413 more than 20000 spans",
    status: 413,
    code: 3,
    message: "request has too many elements",
    body: (format) =>
      encode(
        format,
        req({
          spans: Array.from({ length: 20_001 }, (_, i) =>
            span({ spanId: (i + 1).toString(16).padStart(16, "0") }),
          ),
        }),
      ),
  },
  // 400: malformed bodies (check 4 and 5)
  {
    name: "400 malformed gzip",
    status: 400,
    code: 3,
    message: "malformed gzip body",
    encodings: ["gzip"],
    sent: { precompressed: true },
    body: () => new Uint8Array(Buffer.from("this is not gzip data at all")),
  },
  {
    name: "400 malformed json",
    status: 400,
    code: 3,
    message: "malformed json request",
    formats: ["json"],
    body: () => new Uint8Array(Buffer.from('{"resourceSpans": [')),
  },
  {
    name: "400 malformed protobuf",
    status: 400,
    code: 3,
    message: "malformed protobuf request",
    formats: ["protobuf"],
    body: () => new Uint8Array([0x0a, 0xff, 0xff]),
  },
  {
    name: "400 schema failure",
    status: 400,
    code: 3,
    message: /^invalid ExportTraceServiceRequest( at .+)?$/,
    formats: ["json"],
    body: () =>
      new Uint8Array(Buffer.from(JSON.stringify({ resourceSpans: "no" }))),
  },
  {
    name: "400 negative timestamp",
    status: 400,
    code: 3,
    message: /^invalid ExportTraceServiceRequest( at .+)?$/,
    formats: ["json"],
    body: (format) =>
      encode(format, req({ spans: [span({ startTimeUnixNano: "-1" })] })),
  },
  // 400: ids (check 6)
  {
    name: "400 all-zero trace id",
    status: 400,
    code: 3,
    message: /^span \d+: invalid trace id$/,
    body: (format) =>
      encode(format, req({ spans: [span({ traceId: "0".repeat(32) })] })),
  },
  {
    name: "400 trace id of the wrong length",
    status: 400,
    code: 3,
    message:
      "invalid ExportTraceServiceRequest at resourceSpans.0.scopeSpans.0.spans.0.traceId",
    body: (format) =>
      encode(format, req({ spans: [span({ traceId: "ab".repeat(15) })] })),
  },
  {
    name: "400 all-zero span id",
    status: 400,
    code: 3,
    message: /^span \d+: invalid span id$/,
    body: (format) =>
      encode(format, req({ spans: [span({ spanId: "0".repeat(16) })] })),
  },
  {
    name: "400 all-zero parent span id",
    status: 400,
    code: 3,
    message: /^span \d+: invalid parent span id$/,
    body: (format) =>
      encode(format, req({ spans: [span({ parentSpanId: "0".repeat(16) })] })),
  },
  {
    name: "400 invalid id in a link",
    status: 400,
    code: 3,
    message: /^span \d+: invalid id in link 0$/,
    body: (format) =>
      encode(
        format,
        req({
          spans: [
            span({
              links: [{ traceId: "0".repeat(32), spanId: "2222222222222222" }],
            }),
          ],
        }),
      ),
  },
  // 400: attributes (checks of the strip order)
  {
    name: "400 repeated attribute key",
    status: 400,
    code: 3,
    message: "attribute key app.dup is repeated",
    body: withSpanAttrs([str("app.dup", "a"), str("app.dup", "b")]),
  },
  {
    name: "400 nested ctxflow key under a plain top-level key",
    status: 400,
    code: 3,
    message: /^attribute key .+ is reserved and only valid at the top level$/,
    body: withSpanAttrs([
      {
        key: "app.wrapper",
        value: { kvlistValue: { values: [str("ctxflow.llm.model", "m")] } },
      },
    ]),
  },
  {
    name: "400 non-ASCII attribute key",
    status: 400,
    code: 3,
    message: /^attribute key .+ must be plain ASCII without format characters$/,
    body: withSpanAttrs([str("app.claveñ", "a")]),
  },
  {
    name: "400 value nested deeper than 32",
    status: 400,
    code: 3,
    message: "attribute value is nested too deeply",
    body: withSpanAttrs([{ key: "app.deep", value: nested(40) }]),
  },
  {
    name: "400 NUL in a string",
    status: 400,
    code: 3,
    message: "strings must be well-formed UTF-8 text without U+0000",
    body: withSpanAttrs([str("app.nul", "a\u0000b")]),
  },
  {
    name: "400 lone surrogate in a string",
    status: 400,
    code: 3,
    message: "strings must be well-formed UTF-8 text without U+0000",
    formats: ["json"],
    body: withSpanAttrs([str("app.lone", "a\ud800b")]),
  },
  {
    name: "400 known key of the wrong type",
    status: 400,
    code: 3,
    message: /^.+: attribute .*ctxflow\.llm\.tokens\.input.*$/,
    body: withSpanAttrs([str("ctxflow.llm.tokens.input", "many")]),
  },
  {
    name: "400 int64 out of range",
    status: 400,
    code: 3,
    message: "int64 value out of range",
    formats: ["json"],
    body: withSpanAttrs([
      { key: "app.big", value: { intValue: "9223372036854775808" } },
    ]),
  },
  {
    name: "400 more than one AnyValue member",
    status: 400,
    code: 3,
    message: "attribute value has more than one member",
    formats: ["json"],
    body: withSpanAttrs([
      { key: "app.two", value: { stringValue: "a", boolValue: true } },
    ]),
  },
  {
    name: "400 bytesValue that is not base64",
    status: 400,
    code: 3,
    message: "bytesValue is not valid base64",
    formats: ["json"],
    body: withSpanAttrs([{ key: "app.b", value: { bytesValue: "***" } }]),
  },
  // 400: content in a resource or a scope, whatever the store-text setting
  {
    name: "400 content in a resource",
    status: 400,
    code: 3,
    message: /^attribute .+ carries content and is not accepted$/,
    body: (format) =>
      encode(format, req({ resource: [str("input.value", "secret")] })),
  },
  {
    name: "400 content in a scope",
    status: 400,
    code: 3,
    message: /^attribute .+ carries content and is not accepted$/,
    body: (format) =>
      encode(
        format,
        req({
          scope: { name: "it", attributes: [str("output.value", "secret")] },
        }),
      ),
  },
];

const matrix = REJECTIONS.flatMap((row) =>
  (row.formats ?? FORMATS).flatMap((format) =>
    (row.encodings ?? ENCODINGS).map(
      (encoding) =>
        [
          `${row.name} [${format}, ${encoding}]`,
          row,
          format,
          encoding,
        ] as const,
    ),
  ),
);

describe("POST /v1/traces: rejections matrix (format x encoding x class)", () => {
  let target: { t: Tenant; cookie: string };
  beforeAll(async () => {
    target = await ownTenant("wire-reject");
  });

  it.each(matrix)(
    "%s: status, body, headers; nothing written",
    async (_n, row, format, encoding) => {
      const { t } = target;
      const beforeSnapshot = await snapshotTenant(admin, t.tenantId);
      const beforeKey = await keyState(t);

      const res = await post(server, t, format, row.body(format), {
        ...row.sent,
        encoding,
        headers: row.headers,
      });

      expect(res.status).toBe(row.status);
      const body = await errorBody(res, format);
      expect(body.code).toBe(row.code);
      expectMessage(body.message, row.message);
      if (row.status === 401) {
        expect(res.headers.get("www-authenticate")).toBe("Bearer");
      }
      expect(res.headers.get("retry-after")).toBeNull();
      // nothing written: rows of the tenant, the key (not touched, nothing recorded)
      expect(await snapshotTenant(admin, t.tenantId)).toEqual(beforeSnapshot);
      const afterKey = await keyState(t);
      if (row.status === 401) {
        // a rejection is recorded after the response: only the touch (before it) is checked here
        expect(afterKey?.last_used_at).toEqual(beforeKey?.last_used_at);
      } else {
        expect(afterKey).toEqual(beforeKey);
      }
    },
  );
});

describe("POST /v1/traces: 415 Content-Type and the order of the checks", () => {
  const CT_MESSAGE =
    "Content-Type must be application/x-protobuf or application/json";

  it.each([
    ["text/plain"],
    ["application/xml"],
    ["multipart/form-data"],
    [null],
  ])(
    "answers 415 with a JSON body for Content-Type %s, and writes nothing",
    async (contentType) => {
      const { t } = await ownTenant("wire-ct");
      const before = await snapshotTenant(admin, t.tenantId);
      const beforeKey = await keyState(t);
      const res = await fetch(`${server.baseUrl}/v1/traces`, {
        method: "POST",
        headers: {
          authorization: `Bearer ${t.secret}`,
          ...(contentType === null ? {} : { "content-type": contentType }),
        },
        body: valid("json"),
      });
      expect(res.status).toBe(415);
      expect(res.headers.get("content-type")).toContain("application/json");
      expect(await errorBody(res, "json")).toEqual({
        code: 3,
        message: CT_MESSAGE,
      });
      expect(await snapshotTenant(admin, t.tenantId)).toEqual(before);
      expect(await keyState(t)).toEqual(beforeKey);
    },
  );

  it("answers 415 with a JSON body also to a protobuf-looking body with an unsupported type", async () => {
    const { t } = await ownTenant("wire-ct-proto");
    const res = await fetch(`${server.baseUrl}/v1/traces`, {
      method: "POST",
      headers: {
        authorization: `Bearer ${t.secret}`,
        "content-type": "application/octet-stream",
      },
      body: valid("protobuf"),
    });
    expect(res.status).toBe(415);
    expect(await errorBody(res, "json")).toEqual({
      code: 3,
      message: CT_MESSAGE,
    });
  });

  const order: {
    name: string;
    headers: Record<string, string>;
    authorization?: string;
    body: () => Uint8Array<ArrayBuffer>;
    status: number;
    message: string;
  }[] = [
    {
      name: "a bad key wins over a bad Content-Type (check 1 before 2)",
      headers: { "content-type": "text/plain" },
      authorization:
        "Bearer ctx_00000000_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
      body: () => valid("json"),
      status: 401,
      message: "unauthenticated",
    },
    {
      name: "a bad key wins over a bad Content-Encoding (check 1 before 3)",
      headers: { "content-type": "application/json", "content-encoding": "br" },
      authorization: "Bearer nope",
      body: () => valid("json"),
      status: 401,
      message: "unauthenticated",
    },
    {
      name: "a bad Content-Type wins over a bad Content-Encoding (check 2 before 3)",
      headers: { "content-type": "text/plain", "content-encoding": "br" },
      body: () => valid("json"),
      status: 415,
      message: CT_MESSAGE,
    },
    {
      name: "a bad Content-Encoding wins over an oversized body (check 3 before 4)",
      headers: { "content-type": "application/json", "content-encoding": "br" },
      body: () => zeros(5 * MIB + 1),
      status: 415,
      message: KNOWN_UNKNOWN_ENCODING,
    },
    {
      name: "an oversized body wins over a malformed one (check 4 before 5)",
      headers: { "content-type": "application/json" },
      body: () => zeros(5 * MIB + 1),
      status: 413,
      message: "request body too large",
    },
  ];

  it.each(order)(
    "$name",
    async ({ headers, authorization, body, status, message }) => {
      const { t } = await ownTenant("wire-order");
      const before = await snapshotTenant(admin, t.tenantId);
      const res = await fetch(`${server.baseUrl}/v1/traces`, {
        method: "POST",
        headers: {
          authorization: authorization ?? `Bearer ${t.secret}`,
          ...headers,
        },
        body: body(),
      });
      expect(res.status).toBe(status);
      expect(await errorBody(res, "json")).toMatchObject({
        code: status === 401 ? 16 : 3,
        message,
      });
      expect(await snapshotTenant(admin, t.tenantId)).toEqual(before);
    },
  );
});

describe("POST /v1/traces: the rejection a key records (401)", () => {
  const wrongSecretOf = (t: Tenant): string =>
    `${t.secret.slice(0, 12)}_${"A".repeat(43)}`;

  it("records 'revoked', shows it in the status, and the next accepted request touches the key again", async () => {
    const { t, cookie } = await ownTenant("wire-revoked");
    const revoke = await api(
      server,
      { cookie },
      "POST",
      `/api/v1/projects/${t.projectId}/environments/${t.environmentId}/api-keys/${t.keyId}/revoke`,
      {},
    );
    expect(revoke.status).toBe(200);
    const first = await post(server, t, "json", valid("json"));
    expect(first.status).toBe(401);
    expect(await errorBody(first, "json")).toEqual({
      code: 16,
      message: "unauthenticated",
    });
    await expect
      .poll(async () => (await keyState(t))?.last_rejection_reason, {
        timeout: 10_000,
      })
      .toBe("revoked");
    const recorded = await keyState(t);
    expect(recorded?.last_rejected_at).toBeInstanceOf(Date);
    expect(recorded?.last_used_at).toBeNull();
    expect(
      await admin`select count(*)::int as n from evidence_event where environment_id = ${t.environmentId}`,
    ).toEqual([{ n: 0 }]);

    // a protobuf request with the revoked key is refused the same way
    const second = await post(server, t, "protobuf", valid("protobuf"));
    expect(second.status).toBe(401);
    expect(await errorBody(second, "protobuf")).toEqual({
      code: 16,
      message: "unauthenticated",
    });

    const status = await api(
      server,
      { cookie },
      "GET",
      `/api/v1/environments/${t.environmentId}/status`,
    );
    expect(status.status).toBe(200);
    expect(environmentStatusSchema.parse(status.body)).toMatchObject({
      state: "rejected",
      rejection: { keyId: t.keyId, reason: "revoked" },
    });
  });

  it("records 'wrong_secret' for a known prefix with another secret, and not for anything that cannot be attributed", async () => {
    const { t, cookie } = await ownTenant("wire-wrong");
    expect((await post(server, t, "json", valid("json"))).status).toBe(200);
    const used = (await keyState(t))?.last_used_at;
    expect(used).toBeInstanceOf(Date);

    const notAttributable = [
      null,
      "Bearer nope",
      "Bearer ctx_00000000_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
      "Basic Zm9vOmJhcg==",
    ];
    for (const authorization of notAttributable) {
      const res = await post(server, t, "json", valid("json"), {
        authorization,
      });
      expect(res.status).toBe(401);
    }

    const wrong = await post(server, t, "json", valid("json"), {
      authorization: `Bearer ${wrongSecretOf(t)}`,
    });
    expect(wrong.status).toBe(401);
    await expect
      .poll(async () => (await keyState(t))?.last_rejection_reason, {
        timeout: 10_000,
      })
      .toBe("wrong_secret");
    const recorded = await keyState(t);
    expect(recorded?.last_rejected_at).toBeInstanceOf(Date);
    expect(recorded?.last_used_at).toEqual(used);
    expect(
      await admin`select count(*)::int as n from evidence_event where environment_id = ${t.environmentId}`,
    ).toEqual([{ n: 3 }]);

    const status = await api(
      server,
      { cookie },
      "GET",
      `/api/v1/environments/${t.environmentId}/status`,
    );
    expect(environmentStatusSchema.parse(status.body)).toMatchObject({
      state: "rejected",
      rejection: { keyId: t.keyId, reason: "wrong_secret" },
    });

    // the next accepted request touches the key again, even within the minute
    expect((await post(server, t, "json", valid("json"))).status).toBe(200);
    expect((await keyState(t))?.last_used_at?.getTime() ?? 0).toBeGreaterThan(
      used?.getTime() ?? 0,
    );
  });
});

describe("POST /v1/traces: 429 monthly span limit", () => {
  const combos = FORMATS.flatMap((format) =>
    ENCODINGS.map((encoding) => [format, encoding] as const),
  );
  const fourSpans = (format: Format) =>
    encode(
      format,
      req({
        spans: ["a1", "a2", "a3", "a4"].map((s) =>
          span({ spanId: s.repeat(8) }),
        ),
      }),
    );

  it.each(combos)(
    "%s %s: a request below the cap is accepted whole, the next one is refused with 429 and retry-after, nothing is written",
    async (format, encoding) => {
      const { t } = await ownTenant("wire-cap");
      // used 0 is below the cap (3): the request is accepted in full although it takes the count over it
      const first = await post(limited, t, format, fourSpans(format), {
        encoding,
      });
      expect(first.status).toBe(200);
      expect(
        await admin`select spans::int as spans from usage_counter where environment_id = ${t.environmentId}`,
      ).toEqual([{ spans: 4 }]);
      expect((await keyState(t))?.last_used_at).toBeInstanceOf(Date);

      const before = await snapshotTenant(admin, t.tenantId);
      const beforeKey = await keyState(t);
      const res = await post(limited, t, format, valid(format), { encoding });
      expect(res.status).toBe(429);
      expect(await errorBody(res, format)).toEqual({
        code: 8,
        message:
          "monthly span limit reached: ingest resumes at the start of next month (UTC)",
      });
      const now = new Date();
      const nextMonth = Date.UTC(
        now.getUTCFullYear(),
        now.getUTCMonth() + 1,
        1,
      );
      const retryAfter = Number(res.headers.get("retry-after"));
      expect(Number.isInteger(retryAfter)).toBe(true);
      expect(retryAfter).toBeGreaterThanOrEqual(1);
      expect(
        Math.abs(retryAfter - Math.ceil((nextMonth - now.getTime()) / 1000)),
      ).toBeLessThanOrEqual(5);
      expect(await snapshotTenant(admin, t.tenantId)).toEqual(before);
      expect(await keyState(t)).toEqual(beforeKey);

      // an export with no span is not checked against the cap
      const empty = await post(
        limited,
        t,
        format,
        encode(format, { resourceSpans: [] }),
        { encoding },
      );
      expect(empty.status).toBe(200);
      expect(await snapshotTenant(admin, t.tenantId)).toEqual(before);
    },
  );

  it("checks the body before the cap: an invalid request at the cap is 400, not 429", async () => {
    const { t } = await ownTenant("wire-cap-order");
    expect((await post(limited, t, "json", fourSpans("json"))).status).toBe(
      200,
    );
    const before = await snapshotTenant(admin, t.tenantId);
    const res = await post(
      limited,
      t,
      "json",
      encode("json", req({ spans: [span({ traceId: "0".repeat(32) })] })),
    );
    expect(res.status).toBe(400);
    expect(await snapshotTenant(admin, t.tenantId)).toEqual(before);
  });

  it("counts per organization: another organization at 0 is accepted", async () => {
    const { t } = await ownTenant("wire-cap-other");
    expect((await post(limited, t, "json", valid("json"))).status).toBe(200);
  });
});

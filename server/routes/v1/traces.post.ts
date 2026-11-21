import type { H3Event } from "h3";
import { promisify } from "node:util";
import { gunzip } from "node:zlib";
import { sql } from "drizzle-orm";
import {
  Rejection,
  TooLarge,
  decodeTraceRequest,
  encodeRpcStatusProto,
  encodeTraceResponseProto,
  toLedgerBatch,
  type WireFormat,
} from "../../ingest";
import { LedgerLimitError, appendSpans } from "../../ledger";

const gunzipAsync = promisify(gunzip);

/** Maximum body size, also after decompression. */
const MAX_BODY_BYTES = 5 * 1024 * 1024;

/** google.rpc.Code values used in OTLP error bodies. */
const RPC_INVALID_ARGUMENT = 3;
const RPC_UNAUTHENTICATED = 16;
const RPC_UNAVAILABLE = 14;

/** Seconds a client should wait before it retries after a 503. */
const RETRY_AFTER_SECONDS = 5;

/**
 * OTLP/HTTP trace ingestion. Authenticated by project API key (`Authorization: Bearer`), which
 * fixes tenant, project and environment. Accepts `application/x-protobuf` and `application/json`,
 * optionally gzip. Errors carry an OTLP `google.rpc.Status` body in the request's format. This
 * route lives outside `/api/`, so the CSRF middleware does not apply (no cookies are read).
 */
export default defineEventHandler(async (event) => {
  const format = wireFormat(event);
  try {
    return await ingest(event, format);
  } catch (error) {
    // Anything that is not a client mistake is retryable: OTLP exporters retry 503, not 500.
    console.error(`ingest: unavailable (${describeError(error)})`);
    setResponseHeader(event, "retry-after", RETRY_AFTER_SECONDS);
    return fail(
      event,
      format ?? "json",
      503,
      RPC_UNAVAILABLE,
      "temporarily unavailable, retry later",
    );
  }
});

async function ingest(event: H3Event, format: WireFormat | undefined) {
  const secret = /^Bearer +(\S+)$/i.exec(
    getRequestHeader(event, "authorization") ?? "",
  )?.[1];
  const key = secret === undefined ? null : await resolveApiKey(secret);
  if (key === null) {
    setResponseHeader(event, "www-authenticate", "Bearer");
    return fail(
      event,
      format ?? "json",
      401,
      RPC_UNAUTHENTICATED,
      "unauthenticated",
    );
  }
  if (format === undefined) {
    return fail(
      event,
      "json",
      415,
      RPC_INVALID_ARGUMENT,
      "Content-Type must be application/x-protobuf or application/json",
    );
  }
  const encoding = (
    getRequestHeader(event, "content-encoding") ?? "identity"
  ).toLowerCase();
  if (encoding !== "gzip" && encoding !== "identity") {
    return fail(
      event,
      format,
      415,
      RPC_INVALID_ARGUMENT,
      "Content-Encoding must be gzip or identity",
    );
  }

  try {
    const wire = await readLimited(event);
    if (wire === null)
      return fail(
        event,
        format,
        413,
        RPC_INVALID_ARGUMENT,
        "request body too large",
      );
    let body: Uint8Array = wire;
    if (encoding === "gzip") {
      try {
        body = await gunzipAsync(wire, { maxOutputLength: MAX_BODY_BYTES });
      } catch (error) {
        if (error instanceof RangeError) {
          return fail(
            event,
            format,
            413,
            RPC_INVALID_ARGUMENT,
            "request body too large",
          );
        }
        throw new Rejection("malformed gzip body");
      }
    }
    const batch = toLedgerBatch(decodeTraceRequest(body, format));
    if (batch.spans.length > 0) {
      await appendSpans(
        {
          tenantId: key.tenantId,
          projectId: key.projectId,
          environmentId: key.environmentId,
        },
        batch,
      );
    }
  } catch (error) {
    if (error instanceof TooLarge || error instanceof LedgerLimitError) {
      return fail(event, format, 413, RPC_INVALID_ARGUMENT, error.message);
    }
    if (error instanceof Rejection) {
      return fail(event, format, 400, RPC_INVALID_ARGUMENT, error.message);
    }
    throw error;
  }
  // Best effort: a failure to record the use of the key must not fail an accepted request.
  await touchKey(key.tenantId, key.projectId, key.keyId).catch(
    (error: unknown) => {
      console.error(
        `ingest: last_used_at not updated (${describeError(error)})`,
      );
    },
  );

  if (format === "protobuf") {
    setResponseHeader(event, "content-type", "application/x-protobuf");
    return Buffer.from(encodeTraceResponseProto());
  }
  setResponseHeader(event, "content-type", "application/json");
  return { partialSuccess: {} };
}

/**
 * Name and Postgres code of the innermost error, never its message: Drizzle wraps a failed
 * query in a message that holds the SQL and its parameters (which here would be span payloads).
 */
function describeError(error: unknown): string {
  let current: unknown = error;
  while (
    typeof current === "object" &&
    current !== null &&
    "cause" in current &&
    current.cause
  ) {
    current = current.cause;
  }
  if (typeof current !== "object" || current === null) return "unknown";
  const name =
    "name" in current && typeof current.name === "string"
      ? current.name
      : "Error";
  const code =
    "code" in current && typeof current.code === "string"
      ? ` code=${current.code}`
      : "";
  return `${name}${code}`;
}

/** Wire format from `Content-Type`, or undefined when unsupported. */
function wireFormat(event: H3Event): WireFormat | undefined {
  const type = (getRequestHeader(event, "content-type") ?? "")
    .split(";")[0]
    ?.trim()
    .toLowerCase();
  if (type === "application/x-protobuf") return "protobuf";
  if (type === "application/json") return "json";
  return undefined;
}

/** OTLP error response: `google.rpc.Status` as protobuf or JSON, matching the request. */
function fail(
  event: H3Event,
  format: WireFormat,
  status: number,
  code: number,
  message: string,
) {
  setResponseStatus(event, status);
  if (format === "protobuf") {
    setResponseHeader(event, "content-type", "application/x-protobuf");
    return Buffer.from(encodeRpcStatusProto(code, message));
  }
  setResponseHeader(event, "content-type", "application/json");
  return { code, message };
}

/** Reads the request body, or null when it exceeds {@link MAX_BODY_BYTES} (also when chunked). */
async function readLimited(event: H3Event): Promise<Buffer | null> {
  const declared = Number(getRequestHeader(event, "content-length") ?? 0);
  if (declared > MAX_BODY_BYTES) return null;
  const chunks: Uint8Array[] = [];
  let size = 0;
  for await (const chunk of event.node.req) {
    const part: Uint8Array =
      typeof chunk === "string" ? Buffer.from(chunk) : chunk;
    size += part.length;
    if (size > MAX_BODY_BYTES) return null;
    chunks.push(part);
  }
  return Buffer.concat(chunks);
}

/** Sets `last_used_at`, at most once per minute per key. */
async function touchKey(
  tenantId: string,
  projectId: string,
  keyId: string,
): Promise<void> {
  await withTenant(
    { tenantId },
    async (tx) => {
      await tx.execute(
        sql`update api_key set last_used_at = now()
          where id = ${keyId} and (last_used_at is null or last_used_at < now() - interval '1 minute')`,
      );
    },
    { projectId },
  );
}

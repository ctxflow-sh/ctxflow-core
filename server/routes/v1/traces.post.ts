import type { H3Event } from "h3";
import { promisify } from "node:util";
import { gunzip } from "node:zlib";
import { sql } from "drizzle-orm";
import {
  Rejection,
  decodeTraceRequest,
  encodeRpcStatusProto,
  encodeTraceResponseProto,
  toLedgerSpans,
  type WireFormat,
} from "../../ingest";
import { appendSpans } from "../../ledger";

const gunzipAsync = promisify(gunzip);

/** Maximum body size, also after decompression. */
const MAX_BODY_BYTES = 5 * 1024 * 1024;

/** google.rpc.Code values used in OTLP error bodies. */
const RPC_INVALID_ARGUMENT = 3;
const RPC_UNAUTHENTICATED = 16;

/**
 * OTLP/HTTP trace ingestion. Authenticated by project API key (`Authorization: Bearer`), which
 * fixes tenant, project and environment. Accepts `application/x-protobuf` and `application/json`,
 * optionally gzip. Errors carry an OTLP `google.rpc.Status` body in the request's format. This
 * route lives outside `/api/`, so the CSRF middleware does not apply (no cookies are read).
 */
export default defineEventHandler(async (event) => {
  const format = wireFormat(event);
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
  const chain = {
    tenantId: key.tenantId,
    projectId: key.projectId,
    environmentId: key.environmentId,
  };
  await touchKey(key.tenantId, key.projectId, key.keyId);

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
    const spans = toLedgerSpans(decodeTraceRequest(body, format));
    if (spans.length > 0) await appendSpans(chain, spans);
  } catch (error) {
    if (error instanceof Rejection) {
      return fail(event, format, 400, RPC_INVALID_ARGUMENT, error.message);
    }
    throw error;
  }

  if (format === "protobuf") {
    setResponseHeader(event, "content-type", "application/x-protobuf");
    return Buffer.from(encodeTraceResponseProto());
  }
  setResponseHeader(event, "content-type", "application/json");
  return { partialSuccess: {} };
});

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

import { nextUtcMonthStart, retryAfterSeconds } from "#shared/limits";
import type { H3Event } from "h3";
import { promisify } from "node:util";
import { gunzip } from "node:zlib";
import {
  Rejection,
  TooLarge,
  decodeTraceRequest,
  encodeRpcStatusProto,
  encodeTraceResponseProto,
  toLedgerBatch,
  type WireFormat,
} from "../../ingest";
import {
  LedgerLimitError,
  appendSpans,
  composeAppendHooks,
} from "../../ledger";
import { projectionHook } from "../../trace/project";
import { hardCap, monthSpans } from "../../limits";
import { log } from "../../log";
import { requestNormalize } from "../../normalize";
import { projectStoresText, textHook } from "../../text/store";
import { recordIgnoredAttributes } from "../../utils/ignored-attributes";
import { background, isWorkers } from "../../utils/request-scope";

const gunzipAsync = promisify(gunzip);

/** Maximum body size, also after decompression. */
const MAX_BODY_BYTES = 5 * 1024 * 1024;

/** google.rpc.Code values used in OTLP error bodies. */
const RPC_INVALID_ARGUMENT = 3;
const RPC_UNAUTHENTICATED = 16;
const RPC_UNAVAILABLE = 14;
const RPC_RESOURCE_EXHAUSTED = 8;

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
    log.error("ingest: unavailable", { route: "/v1/traces" }, error);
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
  const authorization = getRequestHeader(event, "authorization");
  const key = await resolveBearerKey(authorization);
  if (key === null) {
    // Best effort and not awaited: lets the key list and the waiting screen say why the data
    // does not arrive, without making the 401 wait for (or fail on) the database.
    // On Workers `background` keeps the request's DB client open until it is done.
    background(
      recordApiKeyRejection(authorization).catch((error: unknown) => {
        log.error(
          "ingest: rejection not recorded",
          { route: "/v1/traces" },
          error,
        );
      }),
    );
    setResponseHeader(event, "www-authenticate", "Bearer");
    return fail(
      event,
      format ?? "json",
      401,
      RPC_UNAUTHENTICATED,
      "unauthenticated",
    );
  }
  // The key is checked before the content type on purpose: `ctxflow-edge-worker check` sends a
  // `text/plain` body and reads 401 (bad key) or 415 (good key) without ingesting anything.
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

  // Read while the body arrives; awaited only once the request is decoded.
  const storesText = projectStoresText(key);
  storesText.catch(() => {});
  try {
    const body = await readBody(event, encoding === "gzip");
    if (body === null) {
      return fail(
        event,
        format,
        413,
        RPC_INVALID_ARGUMENT,
        "request body too large",
      );
    }
    const request = decodeTraceRequest(body, format);
    // «Store text» off: content is split off and dropped here, the span is accepted.
    const ingest = toLedgerBatch(request, { storeText: await storesText });
    const chain = {
      tenantId: key.tenantId,
      projectId: key.projectId,
      environmentId: key.environmentId,
    };
    if (ingest.batch.spans.length > 0) {
      // Hard cap (`spans.per_month` x `spans.hard_cap_factor`): no value, no query. Below the cap
      // nothing is dropped; at or over it the whole request is refused and the exporter retries.
      const cap = hardCap();
      const now = new Date();
      if (cap !== null && (await monthSpans(key.tenantId, now)) >= cap) {
        setResponseHeader(
          event,
          "retry-after",
          retryAfterSeconds(now, nextUtcMonthStart(now)),
        );
        return fail(
          event,
          format,
          429,
          RPC_RESOURCE_EXHAUSTED,
          "monthly span limit reached: ingest resumes at the start of next month (UTC)",
        );
      }
      await appendSpans(
        chain,
        ingest.batch,
        composeAppendHooks(textHook(chain, ingest), projectionHook(chain)),
      );
      // Not awaited: normalization never delays or fails the OTLP response.
      requestNormalize(chain);
    }
    // Not awaited, at most one write a minute: what was left out is counted, never silent (ADR-015).
    recordIgnoredAttributes(chain, ingest.ignored);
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
  await touchApiKey(key).catch((error: unknown) => {
    log.error(
      "ingest: last_used_at not updated",
      { route: "/v1/traces" },
      error,
    );
  });

  if (format === "protobuf") {
    setResponseHeader(event, "content-type", "application/x-protobuf");
    return Buffer.from(encodeTraceResponseProto());
  }
  setResponseHeader(event, "content-type", "application/json");
  return { partialSuccess: {} };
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

/**
 * Reads the request body and gunzips it when asked; null when it is over {@link MAX_BODY_BYTES}
 * (read or decompressed). Throws {@link Rejection} for a malformed gzip body.
 */
async function readBody(
  event: H3Event,
  gzipped: boolean,
): Promise<Uint8Array | null> {
  const wire = await readLimited(event);
  if (wire === null || !gzipped) return wire;
  try {
    return await gunzipAsync(wire, { maxOutputLength: MAX_BODY_BYTES });
  } catch (error) {
    if (error instanceof RangeError) return null;
    throw new Rejection("malformed gzip body");
  }
}

/** Reads the request body, or null when it exceeds {@link MAX_BODY_BYTES} (also when chunked). */
async function readLimited(event: H3Event): Promise<Buffer | null> {
  const declared = Number(getRequestHeader(event, "content-length") ?? 0);
  if (declared > MAX_BODY_BYTES) return null;
  if (isWorkers()) {
    // Nitro has already buffered the body there and its mock request is not async-iterable.
    const body = await readRawBody(event, false);
    if (body === undefined) return Buffer.alloc(0);
    return body.length > MAX_BODY_BYTES ? null : body;
  }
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

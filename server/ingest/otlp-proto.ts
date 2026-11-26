import { Reader, Writer } from "protobufjs/minimal.js";
import { otlp } from "./otlp.generated.js";
import { assertRawCounts } from "./attributes";

/** Version of the opentelemetry-proto the messages in `otlp.proto` are copied from. */
export const OTLP_PROTO_VERSION = "v1.5.0";

/*
 * The plain `Reader`/`Writer` are used on purpose: `Reader.create`/`Writer.create` pick the
 * Buffer-based ones, whose `utf8Write`/`utf8Slice` calls fail in workerd's Buffer.
 */

/**
 * Decodes an `ExportTraceServiceRequest` into a plain object with the JSON-mapping field names
 * (camelCase), int64/fixed64 as decimal strings and bytes as `Uint8Array`. The shape is not
 * trusted: callers must validate it. Throws on malformed protobuf.
 */
export function decodeTraceRequestProto(body: Uint8Array): unknown {
  const message = otlp.ExportTraceServiceRequest.decode(new Reader(body));
  assertRawCounts(message);
  return otlp.ExportTraceServiceRequest.toObject(message, {
    longs: String,
    defaults: false,
  });
}

/** Protobuf `ExportTraceServiceResponse` with an empty `partial_success` (all spans accepted). */
export function encodeTraceResponseProto(): Uint8Array {
  return otlp.ExportTraceServiceResponse.encode(
    otlp.ExportTraceServiceResponse.fromObject({ partialSuccess: {} }),
    new Writer(),
  ).finish();
}

/** Protobuf `google.rpc.Status`, the body of an OTLP error response. */
export function encodeRpcStatusProto(
  code: number,
  message: string,
): Uint8Array {
  return otlp.RpcStatus.encode(
    otlp.RpcStatus.fromObject({ code, message }),
    new Writer(),
  ).finish();
}

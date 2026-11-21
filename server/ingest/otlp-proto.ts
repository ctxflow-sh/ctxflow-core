import protobuf from "protobufjs";
import { assertRawCounts } from "./custody";

/**
 * OTLP trace messages, a trimmed copy of opentelemetry-proto v1.5.0 (Apache-2.0):
 * `common/v1/common.proto`, `resource/v1/resource.proto`, `trace/v1/trace.proto` and
 * `collector/trace/v1/trace_service.proto`, with the same field numbers. Fields we do not read
 * (the deprecated `Status.code`, `Resource.entity_refs`) are left out: protobuf skips unknown
 * fields on decode. `google.rpc.Status` (the OTLP error body) is added. Package names are
 * flattened into one namespace. To upgrade, diff against the new tag and keep numbers equal.
 */
export const OTLP_PROTO_VERSION = "v1.5.0";

const OTLP_PROTO = `
syntax = "proto3";
package otlp;

message AnyValue {
  oneof value {
    string string_value = 1;
    bool bool_value = 2;
    int64 int_value = 3;
    double double_value = 4;
    ArrayValue array_value = 5;
    KeyValueList kvlist_value = 6;
    bytes bytes_value = 7;
  }
}
message ArrayValue { repeated AnyValue values = 1; }
message KeyValueList { repeated KeyValue values = 1; }
message KeyValue { string key = 1; AnyValue value = 2; }
message InstrumentationScope {
  string name = 1;
  string version = 2;
  repeated KeyValue attributes = 3;
  uint32 dropped_attributes_count = 4;
}
message Resource {
  repeated KeyValue attributes = 1;
  uint32 dropped_attributes_count = 2;
}
message ExportTraceServiceRequest { repeated ResourceSpans resource_spans = 1; }
message ExportTraceServiceResponse { ExportTracePartialSuccess partial_success = 1; }
message ExportTracePartialSuccess {
  int64 rejected_spans = 1;
  string error_message = 2;
}
message ResourceSpans {
  Resource resource = 1;
  repeated ScopeSpans scope_spans = 2;
  string schema_url = 3;
}
message ScopeSpans {
  InstrumentationScope scope = 1;
  repeated Span spans = 2;
  string schema_url = 3;
}
message Span {
  bytes trace_id = 1;
  bytes span_id = 2;
  string trace_state = 3;
  bytes parent_span_id = 4;
  fixed32 flags = 16;
  string name = 5;
  int32 kind = 6;
  fixed64 start_time_unix_nano = 7;
  fixed64 end_time_unix_nano = 8;
  repeated KeyValue attributes = 9;
  uint32 dropped_attributes_count = 10;
  message Event {
    fixed64 time_unix_nano = 1;
    string name = 2;
    repeated KeyValue attributes = 3;
    uint32 dropped_attributes_count = 4;
  }
  repeated Event events = 11;
  uint32 dropped_events_count = 12;
  message Link {
    bytes trace_id = 1;
    bytes span_id = 2;
    string trace_state = 3;
    repeated KeyValue attributes = 4;
    uint32 dropped_attributes_count = 5;
    fixed32 flags = 6;
  }
  repeated Link links = 13;
  uint32 dropped_links_count = 14;
  Status status = 15;
}
message Status {
  string message = 2;
  int32 code = 3;
}
message RpcStatus {
  int32 code = 1;
  string message = 2;
}
`;

const root = protobuf.parse(OTLP_PROTO).root;
const requestType = root.lookupType("otlp.ExportTraceServiceRequest");
const responseType = root.lookupType("otlp.ExportTraceServiceResponse");
const rpcStatusType = root.lookupType("otlp.RpcStatus");

/**
 * Decodes an `ExportTraceServiceRequest` into a plain object with the JSON-mapping field names
 * (camelCase), int64/fixed64 as decimal strings and bytes as `Uint8Array`. The shape is not
 * trusted: callers must validate it. Throws on malformed protobuf.
 */
export function decodeTraceRequestProto(body: Uint8Array): unknown {
  const message = requestType.decode(body);
  assertRawCounts(message);
  return requestType.toObject(message, { longs: String, defaults: false });
}

/** Protobuf `ExportTraceServiceResponse` with an empty `partial_success` (all spans accepted). */
export function encodeTraceResponseProto(): Uint8Array {
  return responseType
    .encode(responseType.fromObject({ partialSuccess: {} }))
    .finish();
}

/** Protobuf `google.rpc.Status`, the body of an OTLP error response. */
export function encodeRpcStatusProto(
  code: number,
  message: string,
): Uint8Array {
  return rpcStatusType
    .encode(rpcStatusType.fromObject({ code, message }))
    .finish();
}

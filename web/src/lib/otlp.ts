/** Where a customer sends traces, and the guide that explains how. */
import { DOCS } from "#shared/docs";

/** Getting started on the docs site. */
export const DOCS_HREF = DOCS.quickstart;

/** OTLP/HTTP traces endpoint of the server at `origin`. */
export function otlpEndpoint(origin: string): string {
  return `${origin}/v1/traces`;
}

/**
 * Exporter environment variables of the SDK sending straight to ctxflow; `apiKey` is the secret,
 * or a placeholder when it is not at hand.
 */
export function otlpSnippet(endpoint: string, apiKey: string): string {
  return `export OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=${endpoint}
export OTEL_EXPORTER_OTLP_TRACES_HEADERS="Authorization=Bearer ${apiKey}"
export OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf`;
}

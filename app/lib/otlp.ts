/** Where a customer sends traces, and the guide that explains how. */

/** Customer guide. Needs a reachable copy of the docs (the repository is private today). */
export const DOCS_HREF =
  "https://github.com/OscarRoLlo/ctxflow-core/blob/main/docs/onboarding.md";

/** OTLP/HTTP traces endpoint of the server at `origin`. */
export function otlpEndpoint(origin: string): string {
  return `${origin}/v1/traces`;
}

/** Exporter environment variables; `apiKey` is the secret, or a placeholder when it is not at hand. */
export function otlpSnippet(endpoint: string, apiKey: string): string {
  return `export OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=${endpoint}
export OTEL_EXPORTER_OTLP_TRACES_HEADERS="Authorization=Bearer ${apiKey}"
export OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf`;
}

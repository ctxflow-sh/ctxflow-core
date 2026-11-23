/** Where a customer sends traces, and the guide that explains how. */

/** Customer guide, served by the app itself (public, no sign-in needed). */
export const DOCS_HREF = "/docs/onboarding";

/** Edge quickstart: the collector path (topology A) and the direct path (topology B). */
export const QUICKSTART_HREF = "/docs/edge-quickstart";
export const QUICKSTART_COLLECTOR_HREF = `${QUICKSTART_HREF}#4a-topology-a-sdk-collector-core`;
export const QUICKSTART_DIRECT_HREF = `${QUICKSTART_HREF}#4b-topology-b-sdk-core-directly`;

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

/**
 * Variables of the recommended path: the collector holds the key and the custody key; the app only
 * knows the collector address. `coreOrigin` is the base URL of this server.
 */
export function collectorSnippet(coreOrigin: string, apiKey: string): string {
  return `# Collector (it holds the key; run it in a private network)
export CTXFLOW_CORE_ENDPOINT=${coreOrigin}
export CTXFLOW_API_KEY=${apiKey}
export CTXFLOW_HMAC_KEY="$(openssl rand -hex 32)"

# Your app (no key here)
export OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318`;
}

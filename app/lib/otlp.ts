/** Where a customer sends traces, and the guide that explains how. */
import { DOCS } from "#shared/docs";

/** Getting started on the docs site. */
export const DOCS_HREF = DOCS.quickstart;

/** The SDK guide; the collector path (topology A) and the direct path (topology B). */
export const QUICKSTART_HREF = DOCS.pythonSdk;
export const QUICKSTART_COLLECTOR_HREF = DOCS.collectorDeploy;
export const QUICKSTART_DIRECT_HREF = DOCS.whereToSend;

/** OTLP/HTTP traces endpoint of the server at `origin`. */
export function otlpEndpoint(origin: string): string {
  return `${origin}/v1/traces`;
}

/**
 * Custody key lines (ADR-014): the customer generates `CTXFLOW_HMAC_KEY` once, never us, and uses
 * the same value everywhere it is set.
 */
const HMAC_KEY_LINES = `# Generate the key once (openssl rand -hex 32); the same value in the agent, the ingestion and the collector
export CTXFLOW_HMAC_KEY=<64 hex characters>`;

/**
 * Exporter environment variables of the SDK sending straight to ctxflow; `apiKey` is the secret,
 * or a placeholder when it is not at hand. Without `custody` the SDK runs in its default mode
 * (`CTXFLOW_CUSTODY` unset, text sent, no key needed); with it the SDK removes the text (`on`).
 */
export function otlpSnippet(
  endpoint: string,
  apiKey: string,
  custody = false,
): string {
  const exporter = `export OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=${endpoint}
export OTEL_EXPORTER_OTLP_TRACES_HEADERS="Authorization=Bearer ${apiKey}"
export OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf`;
  return custody
    ? `${exporter}\n\n# Custody: the SDK removes the text
export CTXFLOW_CUSTODY=on
${HMAC_KEY_LINES}`
    : exporter;
}

/**
 * Variables of the collector path: the collector holds the API key; the app only knows the
 * collector address. Without `custody` the default collector config passes the text through; with
 * it the collector runs the custody config and removes the text in the customer's network.
 * `coreOrigin` is the base URL of this server.
 */
export function collectorSnippet(
  coreOrigin: string,
  apiKey: string,
  custody = false,
): string {
  const collector = custody
    ? `# Collector, custody config (--config=/etc/ctxflow/config.yaml --config=/etc/ctxflow/custody.yaml)
export CTXFLOW_CORE_ENDPOINT=${coreOrigin}
export CTXFLOW_API_KEY=${apiKey}
${HMAC_KEY_LINES}`
    : `# Collector (it holds the API key; run it in a private network)
export CTXFLOW_CORE_ENDPOINT=${coreOrigin}
export CTXFLOW_API_KEY=${apiKey}`;
  const app = `# Your app (no API key here)
export OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318`;
  return custody
    ? `${collector}\n\n${app}
export CTXFLOW_CUSTODY=collector
export CTXFLOW_HMAC_KEY=<the same key>`
    : `${collector}\n\n${app}`;
}

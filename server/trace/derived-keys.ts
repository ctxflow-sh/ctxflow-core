/**
 * Prefix of the derived attributes the ingest adds to a span: `{prefix}{content key}` holds the
 * plain sha256 (64 lowercase hex) of the text of that content attribute, made before the text is
 * taken off the span (ADR-016). Not a `ctxflow.*` key: those belong to the registry.
 */
export const DERIVED_HASH_PREFIX = "ctxflow_core.hash.";

/**
 * Key of the derived attribute that marks which content attribute the ingest took URL parts from
 * (`url.full` or `http.url`): the parts it added (`url.scheme`, `server.address`, `server.port`,
 * `url.path`) are the core's, not the producer's (ADR-016). Not a `ctxflow.*` key.
 */
export const DERIVED_URL_SOURCE_KEY = "ctxflow_core.derived.url_source";

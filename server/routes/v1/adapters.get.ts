import { createHash } from "node:crypto";
import {
  ADAPTER_SIGNATURE_ALGORITHM,
  publishedAdaptersResponseSchema,
  type PublishedAdapter,
} from "#shared/adapters";
import { documentOf, nameAndKind } from "../../control/adapters";
import { latestPublished } from "../../control/store";
import { log } from "../../log";

/**
 * Published adapters of the environment of the presented API key (`Authorization: Bearer`, like
 * `/v1/traces`): the latest published version of each, with its document, `config_version`,
 * signature, key id and schema id. `name` and `kind` are read from the signed document, never
 * from the mutable `adapter` row. The response carries a strong `ETag`; `If-None-Match` gives 304.
 * Outside `/api/`, so the CSRF middleware does not apply (no cookies are read).
 */
export default defineEventHandler(async (event) => {
  const key = await resolveBearerKey(getRequestHeader(event, "authorization"));
  if (key === null) {
    setResponseHeader(event, "www-authenticate", "Bearer");
    throw createError({ statusCode: 401, statusMessage: "Unauthorized" });
  }
  const scope = {
    tenantId: key.tenantId,
    projectId: key.projectId,
    environmentId: key.environmentId,
  };
  const versions = await withTenant(scope, (tx) => latestPublished(tx, scope), {
    projectId: scope.projectId,
  });
  const adapters = versions
    .flatMap((v): PublishedAdapter[] => {
      const document = documentOf(v.document);
      const id = nameAndKind(document);
      if (!id || !v.configVersion || !v.signature || !v.keyId || !v.schemaId)
        return [];
      return [
        {
          ...id,
          configVersion: v.configVersion,
          document,
          signatureAlgorithm: ADAPTER_SIGNATURE_ALGORITHM,
          signature: v.signature,
          keyId: v.keyId,
          schemaId: v.schemaId,
        },
      ];
    })
    .sort((a, b) => Number(a.name > b.name) - Number(a.name < b.name));
  // Best effort: a failure to record the use of the key must not fail the request.
  await touchApiKey(key).catch((error: unknown) => {
    log.error("adapters: last_used_at not updated", {}, error);
  });
  const text = JSON.stringify(
    publishedAdaptersResponseSchema.parse({ adapters }),
  );
  const etag = `"${createHash("sha256").update(text).digest("hex")}"`;
  setResponseHeader(event, "etag", etag);
  setResponseHeader(event, "cache-control", "private, no-cache");
  setResponseHeader(event, "content-type", "application/json");
  if (etagMatches(getRequestHeader(event, "if-none-match"), etag)) {
    setResponseStatus(event, 304);
    return null;
  }
  return text;
});

/** True when an `If-None-Match` header lists `etag` (or `*`); weak comparison, as RFC 9110 says. */
function etagMatches(header: string | undefined, etag: string): boolean {
  if (header === undefined) return false;
  return header
    .split(",")
    .map((t) => t.trim().replace(/^W\//, ""))
    .some((t) => t === "*" || t === etag);
}

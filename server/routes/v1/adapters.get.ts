import { createHash } from "node:crypto";
import {
  ADAPTER_SIGNATURE_ALGORITHM,
  type PublishedAdapter,
  type PublishedAdaptersResponse,
} from "#shared/adapters";
import { documentOf } from "../../control/adapters";
import { latestPublished } from "../../control/store";
import { adapter } from "../../db/schema";
import { and, eq, inArray } from "drizzle-orm";

/**
 * Published adapters of the environment of the presented API key (`Authorization: Bearer`, like
 * `/v1/traces`): the latest published version of each, with its document, `config_version`,
 * signature and key id. The response carries a strong `ETag`; `If-None-Match` gives 304. Outside
 * `/api/`, so the CSRF middleware does not apply (no cookies are read).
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
  const adapters = await withTenant(
    scope,
    async (tx) => {
      const versions = await latestPublished(tx, scope);
      const rows = await tx
        .select({ id: adapter.id, name: adapter.name, kind: adapter.kind })
        .from(adapter)
        .where(
          and(
            eq(adapter.environmentId, scope.environmentId),
            inArray(
              adapter.id,
              versions.map((v) => v.adapterId),
            ),
          ),
        )
        .orderBy(adapter.name);
      return rows.flatMap((row): PublishedAdapter[] => {
        const v = versions.find((x) => x.adapterId === row.id);
        if (!v?.configVersion || !v.signature || !v.keyId) return [];
        return [
          {
            name: row.name,
            kind: row.kind,
            configVersion: v.configVersion,
            document: documentOf(v.document),
            signatureAlgorithm: ADAPTER_SIGNATURE_ALGORITHM,
            signature: v.signature,
            keyId: v.keyId,
          },
        ];
      });
    },
    { projectId: scope.projectId },
  );
  const body: PublishedAdaptersResponse = { adapters };
  const text = JSON.stringify(body);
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

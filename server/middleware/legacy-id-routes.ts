import {
  createError,
  defineEventHandler,
  getRequestURL,
  sendRedirect,
} from "h3";
import { DomainError } from "../errors";
import { h3ErrorOf } from "../http/domain-to-h3";
import { requireSessionPermission } from "../http/require-permission";
import { traceTurnRefs } from "../environments/environments.service";
import type { TenantContext } from "../utils/tenant-context";

/**
 * `/projects/:id/environments/:environmentId/turns/<trace id>[/rest]`, a bare 32-hex OTel trace id
 * (what an engineer copies from a trace viewer): it names the first turn of that trace. The numeric
 * id URLs of before refs (`/conversations/<n>`, `/turns/<n>`) are not handled: there is no row to
 * read an id from, so they reach the page and the API, which answer 404 as for any unknown ref.
 */
const TRACE_ID_URL =
  /^\/projects\/([^/]+)\/environments\/([^/]+)\/turns\/([0-9a-fA-F]{32})(\/.*)?$/;

/**
 * Temporary redirect (302) from a trace id URL to the URL with the ref of the earliest turn of the
 * trace, keeping the rest of the path and the query string. The turns are read from the spans in
 * the caller's tenant (RLS), in the environment of the URL: a trace with no turn there (or in an
 * environment of another tenant) is a 404. A later turn of the trace can still arrive, so the
 * target may change. Without a usable session the request passes untouched: the app sends the
 * visitor to sign in.
 */
export default defineEventHandler(async (event) => {
  if (event.method !== "GET" && event.method !== "HEAD") return;
  const url = getRequestURL(event);
  const match = TRACE_ID_URL.exec(url.pathname);
  if (match === null) return;
  const [, projectId, environmentId, traceId, rest] = match;
  if (
    projectId === undefined ||
    environmentId === undefined ||
    traceId === undefined
  ) {
    return;
  }
  let ctx: TenantContext;
  try {
    ctx = await requireSessionPermission(event, { environment: ["read"] });
  } catch (error) {
    if (
      error instanceof DomainError &&
      (error.code === "UNAUTHORIZED" ||
        error.code === "FORBIDDEN" ||
        error.code === "NO_ACTIVE_ORGANIZATION")
    ) {
      return;
    }
    throw error;
  }
  let environment: string;
  let project: string;
  try {
    environment = decodeURIComponent(environmentId);
    project = decodeURIComponent(projectId);
  } catch {
    // A malformed percent escape names no environment.
    throw createError({ statusCode: 404, statusMessage: "Not found" });
  }
  const refs = await traceTurnRefs(ctx, {
    projectId: project,
    environmentId: environment,
    traceId: traceId.toLowerCase(),
  }).catch((error: unknown) => {
    // This page URL is outside the `/api` envelope: a refusal leaves as an h3 error.
    throw error instanceof DomainError ? h3ErrorOf(error) : error;
  });
  const [ref] = refs;
  if (ref === undefined) {
    throw createError({ statusCode: 404, statusMessage: "Turn not found" });
  }
  const base = `/projects/${projectId}/environments/${environmentId}`;
  return sendRedirect(
    event,
    `${base}/turns/${encodeURIComponent(ref)}${rest ?? ""}${url.search}`,
    302,
  );
});

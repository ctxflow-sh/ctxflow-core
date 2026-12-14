import {
  createError,
  getRouterParam,
  setResponseHeader,
  type H3Event,
} from "h3";
import { stripTrailingSlashes } from "#shared/oauth";

/** The 404 of a well-known document that this instance does not serve. */
export function wellKnownNotFound(): never {
  throw createError({ statusCode: 404, statusMessage: "Not Found" });
}

/**
 * The path after `/.well-known/<name>/`, without a trailing slash ("" for the root document).
 * Only GET and HEAD are served: any other method gets 405.
 */
export function wellKnownPath(event: H3Event): string {
  if (event.method !== "GET" && event.method !== "HEAD") {
    setResponseHeader(event, "allow", "GET, HEAD");
    throw createError({ statusCode: 405, statusMessage: "Method Not Allowed" });
  }
  return stripTrailingSlashes(getRouterParam(event, "path") ?? "");
}

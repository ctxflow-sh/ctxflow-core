import { defineEventHandler, getRequestURL, sendRedirect } from "h3";
import { LEGACY_SEGMENTS } from "#shared/legacy-routes";

/** `/projects/:id/environments/:environmentId/<old segment>[/rest]` of a view renamed in the UX pass. */
const LEGACY_VIEW =
  /^(\/projects\/[^/]+\/environments\/[^/]+)\/([^/]+)(\/.*)?$/;

/**
 * Permanent redirect (301) from the old view segments (`actions`, `catalog`, `signals`) to the new
 * ones (`tools`, `documents`, `data-received`), keeping the rest of the path and the query string,
 * so bookmarks and drill-down links from before the rename keep working.
 */
export default defineEventHandler((event) => {
  if (event.method !== "GET" && event.method !== "HEAD") return;
  const url = getRequestURL(event);
  const match = LEGACY_VIEW.exec(url.pathname);
  const base = match?.[1];
  const old = match?.[2] ?? "";
  // Own keys only: `/constructor` must not resolve to `Object.prototype.constructor`.
  const renamed = Object.hasOwn(LEGACY_SEGMENTS, old)
    ? LEGACY_SEGMENTS[old]
    : undefined;
  if (base === undefined || renamed === undefined) return;
  return sendRedirect(
    event,
    `${base}/${renamed}${match?.[3] ?? ""}${url.search}`,
    301,
  );
});

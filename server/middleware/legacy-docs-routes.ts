import { defineEventHandler, getRequestURL, sendRedirect } from "h3";
import { LEGACY_DOCS_REDIRECTS } from "#shared/docs";

/**
 * Permanent redirect (301) from the guides the app used to serve (`/docs`, `/docs/onboarding`,
 * `/docs/quickstart`) to the docs site; any other `/docs/...` path goes to its home page.
 */
export default defineEventHandler((event) => {
  if (event.method !== "GET" && event.method !== "HEAD") return;
  const { pathname } = getRequestURL(event);
  if (pathname !== "/docs" && !pathname.startsWith("/docs/")) return;
  const path = pathname.endsWith("/") ? pathname.slice(0, -1) : pathname;
  const target = Object.hasOwn(LEGACY_DOCS_REDIRECTS, path)
    ? LEGACY_DOCS_REDIRECTS[path]
    : LEGACY_DOCS_REDIRECTS["/docs"];
  if (target === undefined) return;
  return sendRedirect(event, target, 301);
});

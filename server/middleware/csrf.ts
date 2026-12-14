import {
  createError,
  defineEventHandler,
  getRequestHeader,
  getRequestURL,
} from "h3";

/**
 * CSRF guard for our own mutating API routes. A state-changing request to `/api/**` must come
 * from the app origin (`Origin`, or `Referer` when the browser sends no `Origin`) and, when it has
 * a body, be `application/json` (which a cross-site form cannot send). Better Auth keeps its own
 * checks on `/api/auth/**` (its GET magic-link verify and OAuth callback are untouched).
 */
const SAFE_METHODS = new Set(["GET", "HEAD", "OPTIONS"]);

export default defineEventHandler((event) => {
  const { pathname, origin: requestOrigin } = getRequestURL(event);
  if (!pathname.startsWith("/api/") || pathname.startsWith("/api/auth/")) {
    return;
  }
  if (SAFE_METHODS.has(event.method)) return;
  // The license server pushes org certs here, with no browser and no cookie: the signature of the
  // cert is the authentication (see `server/api/license/org-cert/index.post.ts`).
  if (pathname === "/api/license/org-cert") return;

  const appOrigin = origin(process.env.BETTER_AUTH_URL) ?? requestOrigin;
  const sender =
    getRequestHeader(event, "origin") ??
    origin(getRequestHeader(event, "referer"));
  if (sender === undefined || sender !== appOrigin) {
    throw createError({ statusCode: 403, statusMessage: "Forbidden origin" });
  }

  const length = getRequestHeader(event, "content-length");
  const hasBody =
    (length !== undefined && length !== "0") ||
    getRequestHeader(event, "transfer-encoding") !== undefined;
  const contentType = getRequestHeader(event, "content-type") ?? "";
  if (hasBody && !contentType.toLowerCase().startsWith("application/json")) {
    throw createError({
      statusCode: 415,
      statusMessage: "Content-Type must be application/json",
    });
  }
});

/** Origin of a URL string, or undefined when it is missing or invalid. */
function origin(value: string | undefined): string | undefined {
  if (value === undefined || value === "") return undefined;
  try {
    return new URL(value).origin;
  } catch {
    return undefined;
  }
}

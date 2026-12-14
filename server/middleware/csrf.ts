import {
  createError,
  defineEventHandler,
  getRequestHeader,
  getRequestURL,
} from "h3";

/**
 * CSRF guard for our own mutating API routes. A state-changing request to `/api/**` must come
 * from the app origin (`Origin`, or `Referer` when the browser sends no `Origin`) and, when it has
 * a body, be `application/json` (which a cross-site form cannot send). A request to `/api/v1/**` that
 * carries `Authorization: Bearer` and no session cookie skips the origin check. Better Auth keeps its own
 * checks on `/api/auth/**` (its GET magic-link verify and OAuth callback are untouched).
 */
const SAFE_METHODS = new Set(["GET", "HEAD", "OPTIONS"]);

/** The Better Auth session cookie, with or without the `__Secure-` prefix it gets over https. */
const SESSION_COOKIE = /(?:^|;\s*)(?:__Secure-)?better-auth\.session_token=/;

export default defineEventHandler((event) => {
  const { pathname, origin: requestOrigin } = getRequestURL(event);
  if (!pathname.startsWith("/api/") || pathname.startsWith("/api/auth/")) {
    return;
  }
  if (SAFE_METHODS.has(event.method)) return;
  // The license server pushes org certs here, with no browser and no cookie: the signature of the
  // cert is the authentication (see `server/api/license/org-cert/index.post.ts`).
  if (pathname === "/api/license/org-cert") return;
  // The MCP server only accepts `Authorization: Bearer` (its handler never reads a cookie), so there
  // is no ambient credential to protect. Exempt, so a client with no key gets the 401 that starts its
  // authentication and not a 403 for the origin it never sends.
  if (pathname === "/api/v1/mcp") return;

  // A key in `Authorization: Bearer` is no ambient credential: a browser never adds it on its own,
  // so a cross-site page cannot make a request that carries it. It is exempt from the origin check
  // only when no session cookie rides along (with a cookie, the cookie could be what authenticates).
  const keyOnly =
    pathname.startsWith("/api/v1/") &&
    /^Bearer +\S+$/i.test(getRequestHeader(event, "authorization") ?? "") &&
    !SESSION_COOKIE.test(getRequestHeader(event, "cookie") ?? "");

  const appOrigin = origin(process.env.BETTER_AUTH_URL) ?? requestOrigin;
  const sender =
    getRequestHeader(event, "origin") ??
    origin(getRequestHeader(event, "referer"));
  if (!keyOnly && (sender === undefined || sender !== appOrigin)) {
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
